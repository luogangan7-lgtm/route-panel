//go:build routepanel_center && routepanel_router && !routepanel_trial

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/center"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/coreconfig"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/standalone"
	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/adapters/provider"
	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/application"
)

func assertClean(t *testing.T, label, text string) {
	t.Helper()
	for _, needle := range []string{"SENTINEL", "hidden.example", "203.0.113.50", "iptables"} {
		if strings.Contains(text, needle) {
			t.Fatalf("%s leaked %s", label, needle)
		}
	}
}

func routerNode(name, password string) string {
	return fmt.Sprintf(`{"name":%q,"type":"hysteria2","server":"192.0.2.4","port":443,"sni":"example.org","password":%q}`, name, password)
}

func richRouter(httpURL string, allow, boot bool) []byte {
	flags := ""
	if allow {
		flags += `"allowInsecureHTTP":true,`
	}
	if boot {
		flags += `"boot":true,`
	}
	return []byte(fmt.Sprintf(`{%s"sources":[{"id":"home","type":"inline","nodes":[%s]},{"id":"feed","type":"http","url":%q,"interval":3600}],"pools":[{"id":"manual","type":"select","sources":["home","feed"]},{"id":"auto","type":"url-test","sources":["feed"],"interval":600,"tolerance":50,"timeout":5000}],"groups":[{"id":"ENTRY","type":"select","proxies":["auto","manual","DIRECT"]}],"ruleProviders":[{"id":"ads","behavior":"domain","format":"mrs","url":"https://127.0.0.1/rules.mrs","interval":3600}],"rules":[{"type":"RULE-SET","value":"ads","target":"REJECT"},{"type":"DOMAIN-SUFFIX","value":"example.org","target":"manual"}],"fallback":"ENTRY","listen":{"allowLan":false,"bindAddress":"127.0.0.1","redirPort":17990,"tproxyPort":17991,"tun":false},"dns":{"enable":true,"listen":"127.0.0.1:23453","defaultNameserver":["203.0.113.50"],"nameserver":["203.0.113.50"]}}`,
		flags, routerNode("n1", "SENTINEL-NODE-DO-NOT-USE"), httpURL))
}

type memEngine struct {
	rev, n            uint64
	change, pending   string
	running, rollback bool
	conflict          bool
	current, previous []byte
	calls             []string
	resumeErr         error
	bump              uint64
	gate              chan struct{}
}

func (m *memEngine) reply(status string) standalone.Reply {
	return standalone.Reply{Status: status, Revision: m.rev, LastChange: m.change, Running: m.running, Rollback: len(m.previous) > 0}
}

func (m *memEngine) Do(r standalone.Request) (standalone.Reply, error) {
	m.calls = append(m.calls, r.Action)
	switch r.Action {
	case "status":
		return m.reply("ok"), nil
	case "resume":
		if m.resumeErr != nil {
			m.running = true
			return standalone.Reply{}, m.resumeErr
		}
		if m.rev == 0 {
			return m.reply("conflict"), nil
		}
		if m.bump != 0 {
			m.rev = m.bump
		}
		m.running = true
		return m.reply("ok"), nil
	case "preview":
		if bytes.Equal(m.current, r.Profile) {
			return m.reply("no_change"), nil
		}
		m.n++
		m.pending = fmt.Sprintf("%064x", m.n)
		m.rollback = false
		return standalone.Reply{Status: "preview", Revision: m.rev, LastChange: m.change, Running: m.running, Rollback: len(m.previous) > 0,
			Preview: &standalone.Review{Confirm: m.pending, Expires: time.Now().Add(time.Minute).UnixMilli()}}, nil
	case "apply":
		if m.gate != nil {
			m.gate <- struct{}{}
			<-m.gate
		}
		if m.conflict || r.Confirm != m.pending || m.rollback {
			return m.reply("conflict"), nil
		}
		m.previous, m.current = m.current, append([]byte(nil), r.Profile...)
		m.rev++
		m.change = r.Confirm
		m.running = true
		m.pending = ""
		return m.reply("applied"), nil
	case "rollback":
		if len(r.Profile) != 0 || len(m.previous) == 0 {
			return m.reply("no_rollback"), nil
		}
		if r.Confirm == "" {
			m.n++
			m.pending = fmt.Sprintf("%064x", m.n)
			m.rollback = true
			return standalone.Reply{Status: "preview", Revision: m.rev, LastChange: m.change, Running: m.running, Rollback: true,
				Preview: &standalone.Review{Confirm: m.pending, Expires: time.Now().Add(time.Minute).UnixMilli()}}, nil
		}
		if r.Confirm != m.pending || !m.rollback {
			return m.reply("conflict"), nil
		}
		m.current, m.previous = append([]byte(nil), m.previous...), m.current
		m.rev++
		m.change = r.Confirm
		m.running = true
		m.pending = ""
		m.rollback = false
		return m.reply("applied"), nil
	case "stop":
		m.running = false
		return m.reply("stopped"), nil
	default:
		return m.reply("invalid_request"), nil
	}
}

type memNet struct {
	calls        []string
	plans        []networkPlan
	fail         string
	budget       int
	metered      bool
	conflictOnce bool
}

func (n *memNet) reject(op string) bool {
	if n.fail != op {
		return false
	}
	if n.budget > 0 {
		n.budget--
		return true
	}
	return !n.metered
}

func (n *memNet) Apply(_ context.Context, plan networkPlan) error {
	n.calls = append(n.calls, "apply")
	n.plans = append(n.plans, plan)
	if n.conflictOnce {
		n.conflictOnce = false
		return errNetworkConflict
	}
	if n.reject("apply") {
		return fmt.Errorf("iptables: SENTINEL-DO-NOT-USE")
	}
	return nil
}

func (n *memNet) Cleanup(context.Context) error {
	n.calls = append(n.calls, "cleanup")
	if n.reject("cleanup") {
		return fmt.Errorf("iptables: SENTINEL-DO-NOT-USE: %w", errNetworkUnavailable)
	}
	return nil
}

func (n *memNet) Restore(context.Context, networkPlan) error {
	n.calls = append(n.calls, "restore")
	if n.reject("restore") {
		return fmt.Errorf("iptables: SENTINEL-DO-NOT-USE")
	}
	return nil
}

func (n *memNet) Wired(context.Context) bool { return true }

func (n *memNet) SetBoot(context.Context, bool) error {
	n.calls = append(n.calls, "boot")
	if n.reject("boot") {
		return fmt.Errorf("jffs write SENTINEL-DO-NOT-USE")
	}
	return nil
}

func testPanel(t *testing.T, eng *memEngine, net networkLifecycle) *panel {
	t.Helper()
	home := t.TempDir()
	if os.Chmod(home, 0700) != nil {
		t.Fatal("home")
	}
	p := newPanel(t.Context(), center.Files{Home: home, Run: t.TempDir()}, net)
	if eng != nil {
		p.engine = eng.Do
	}
	return p
}

func previewRouter(t *testing.T, p *panel, doc []byte, allow bool, rev uint64) string {
	t.Helper()
	code := p.execute(panelCommand{Action: "router_preview", Data: doc, AllowHTTP: allow, Revision: rev})
	if code != "preview" || p.router == nil {
		t.Fatalf("preview %s", code)
	}
	return p.router.confirm
}

func TestRouterCompileAndView(t *testing.T) {
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, false)
	profile, pub, boot, code := prepareRouter(doc, false)
	if code != "" || boot || pub.HTTP || !pub.DNS || pub.Fallback != "ENTRY" || len(pub.Sources) != 2 || len(pub.Pools) != 2 || pub.Rules != 2 {
		t.Fatalf("compile %s boot %v http %v", code, boot, pub.HTTP)
	}
	if pub.Sources[0].ID != "home" || pub.Sources[1].ID != "feed" || pub.Sources[1].Type != "http" || pub.Pools[0].ID != "manual" || pub.Pools[1].Type != "url-test" || pub.Pools[1].Interval != 600 {
		t.Fatal("stable ids")
	}
	if pub.Listen == nil || pub.Listen.Redir != 17990 || pub.Listen.Tproxy != 17991 || pub.Listen.AllowLan || pub.Groups[0] != "ENTRY" || pub.Providers[0] != "ads" {
		t.Fatal("listen, group, or rule provider summary")
	}
	if pub.DNSHost != "127.0.0.1" || pub.DNSPort != 23453 {
		t.Fatal("dns listen summary")
	}
	raw, _ := json.Marshal(pub)
	assertClean(t, "summary", string(raw))
	bundle, err := coreconfig.Compile(profile, strings.Repeat("ab", 32))
	if err != nil || !bytes.Contains(bundle.Config, []byte("203.0.113.50")) || !bytes.Contains(bundle.Config, []byte("SENTINEL-NODE-DO-NOT-USE")) {
		t.Fatal("version 2 profile did not keep dns or the node secret")
	}
	for _, bad := range []struct{ name, old, next, want string }{
		{"include-all", `"type":"select","sources"`, `"type":"select","include-all":true,"sources"`, "router_pool"},
		{"missing member", `"sources":["home","feed"]`, `"sources":["missing"]`, "router_pool"},
		{"listen clash", `"redirPort":17990`, `"redirPort":28741`, "router_listen"},
		{"dns", `"nameserver":["203.0.113.50"]`, `"nameserver":["https://203.0.113.50/dns-query"]`, "router_dns"},
	} {
		_, _, _, got := prepareRouter(bytes.Replace(doc, []byte(bad.old), []byte(bad.next), 1), false)
		if got != bad.want {
			t.Fatalf("%s -> %s", bad.name, got)
		}
	}
}

func TestRouterHTTPConsent(t *testing.T) {
	secret := "http://hidden.example/feed?token=SENTINEL-HTTP-DO-NOT-USE"
	doc := richRouter(secret, false, false)
	for _, allowCmd := range []bool{false, true} {
		_, _, _, code := prepareRouter(doc, allowCmd)
		if code != "http_denied" {
			t.Fatalf("refused %v as %s", allowCmd, code)
		}
		assertClean(t, "http refusal", code)
	}
	allowed := richRouter(secret, true, false)
	if _, _, _, code := prepareRouter(allowed, false); code != "http_denied" {
		t.Fatalf("document flag without this command: %s", code)
	}
	profile, pub, _, code := prepareRouter(allowed, true)
	if code != "" || !pub.HTTP {
		t.Fatal("explicit http", code)
	}
	raw, _ := json.Marshal(pub)
	assertClean(t, "http summary", string(raw))
	if !bytes.Contains(profile, []byte("SENTINEL-HTTP-DO-NOT-USE")) {
		t.Fatal("private profile dropped the consented URL")
	}
	p := testPanel(t, &memEngine{}, nil)
	if got := p.execute(panelCommand{Action: "router_preview", Data: doc, Revision: 0}); got != "http_denied" {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(p.files.Home, "router")); !os.IsNotExist(err) {
		t.Fatal("refusal created router state")
	}
}

func TestRouterLifecycle(t *testing.T) {
	eng := &memEngine{}
	net := &memNet{}
	p := testPanel(t, eng, net)
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, false)
	confirm := previewRouter(t, p, doc, false, 0)
	if p.execute(panelCommand{Action: "router_apply", Confirm: "other", Revision: 0}) != "expired" || p.router == nil {
		t.Fatal("other confirm")
	}
	p.router.expires = time.Now().Add(-time.Second).UnixMilli()
	if p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}) != "expired" {
		t.Fatal("expired confirm")
	}
	confirm = previewRouter(t, p, doc, false, 0)
	if p.execute(panelCommand{Action: "router_cancel", Confirm: confirm, Revision: 0}) != "canceled" || p.router != nil {
		t.Fatal("cancel")
	}
	confirm = previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	assertClean(t, "apply", "applied")
	if eng.rev != 1 || eng.change != confirm || !eng.running || strings.Join(net.calls, ",") != "cleanup,apply,boot" {
		t.Fatalf("first generation rev %d calls %v", eng.rev, net.calls)
	}
	if again := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 1}); again != "expired" {
		t.Fatal("repeated confirm", again)
	}
	view, _ := json.Marshal(p.view("applied"))
	assertClean(t, "view", string(view))
	var seen panelView
	if json.Unmarshal(view, &seen) != nil || seen.Revision != 1 || seen.Router == nil || !seen.Router.Applied || seen.Router.Change != confirm || seen.Router.Sources[1].Type != "http" {
		t.Fatal("saved view")
	}
	info, err := os.Stat(filepath.Join(p.files.Home, "router"))
	body, rerr := os.ReadFile(filepath.Join(p.files.Home, "router"))
	if err != nil || rerr != nil || info.Mode().Perm() != 0600 || !bytes.Contains(body, []byte("SENTINEL-NODE-DO-NOT-USE")) || !bytes.Contains(body, []byte("SENTINEL-URL-DO-NOT-USE")) {
		t.Fatal("private router file")
	}
	second := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, false)
	second = bytes.Replace(second, []byte(`"tolerance":50`), []byte(`"tolerance":80`), 1)
	confirm = previewRouter(t, p, second, false, 1)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 1}); code != "applied" || eng.rev != 2 {
		t.Fatal("switch", code, eng.rev)
	}
	if strings.Join(net.calls, ",") != "cleanup,apply,boot,cleanup,apply,boot" {
		t.Fatal("switch network", net.calls)
	}
	if code := p.restoreFirewall(); code != "restored" || strings.Join(net.calls[len(net.calls)-1:], ",") != "restore" {
		t.Fatal("firewall restore", code, net.calls)
	}
	if code := p.execute(panelCommand{Action: "router_stop", Revision: 2}); code != "stopped" || eng.running {
		t.Fatal("stop", code)
	}
	if code := p.restoreFirewall(); code != "idle" {
		t.Fatal("stopped service restored firewall", code)
	}
	if strings.Join(net.calls, ",") != "cleanup,apply,boot,cleanup,apply,boot,restore,cleanup,boot" {
		t.Fatal("stop cleanup", net.calls)
	}
	if code := p.execute(panelCommand{Action: "router_start", Revision: 2}); code != "started" || !eng.running {
		t.Fatal("start", code)
	}
	if code := p.execute(panelCommand{Action: "router_rollback", Revision: 2}); code != "preview" {
		t.Fatal("rollback preview", code)
	}
	confirm = p.router.confirm
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 2}); code != "applied" || eng.rev != 3 || !eng.running {
		t.Fatal("rollback", code, eng.rev)
	}
	if net.calls[len(net.calls)-3] != "cleanup" || net.calls[len(net.calls)-2] != "apply" || net.calls[len(net.calls)-1] != "boot" {
		t.Fatal("rollback network", net.calls)
	}
	plan := net.plans[len(net.plans)-1]
	if plan.Redir != 17990 || plan.Tproxy != 17991 || plan.Mixed != routerMixed || plan.Controller != routerController || plan.AllowLan || plan.Tun || !plan.DNS || plan.Bind != "127.0.0.1" || plan.DNSHost != "127.0.0.1" || plan.DNSPort != 23453 {
		t.Fatal("network plan")
	}
}

func TestRouterNetworkFailure(t *testing.T) {
	eng := &memEngine{}
	net := &memNet{fail: "apply"}
	p := testPanel(t, eng, net)
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, false)
	confirm := previewRouter(t, p, doc, false, 0)
	code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0})
	if code != "network_failed" || eng.running || eng.calls[len(eng.calls)-1] != "stop" {
		t.Fatal(code, eng.running, eng.calls)
	}
	assertClean(t, "network failure", code)
	if strings.Join(net.calls, ",") != "cleanup,apply,cleanup,cleanup,boot" {
		t.Fatal(net.calls)
	}
	rec, err := p.files.Router(eng.change)
	if err != nil || rec.Applied {
		t.Fatal("failed apply marked the generation active")
	}
	eng = &memEngine{}
	p = testPanel(t, eng, nil)
	confirm = previewRouter(t, p, doc, false, 0)
	code = p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0})
	if code != "network_unavailable" || eng.running || !strings.Contains(strings.Join(eng.calls, ","), "stop") {
		t.Fatal(code, eng.calls)
	}
	assertClean(t, "unavailable", code)
}

func TestRouterResumeAfterReboot(t *testing.T) {
	eng := &memEngine{}
	net := &memNet{}
	p := testPanel(t, eng, net)
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, false)
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	saved := append([]byte(nil), eng.current...)
	// Reboot drops the core, the panel process, and the tmpfs rules. The saved generation stays applied.
	eng.running = false
	p.done, p.cancel = nil, nil
	oldRead, oldWrite := overcommitMemory, writeOvercommit
	defer func() { overcommitMemory, writeOvercommit = oldRead, oldWrite }()
	val := "2"
	overcommitMemory = func() string { return val }
	writeOvercommit = func() error { val = "1"; return nil }
	oldNVRAM := nvramExec
	defer func() { nvramExec = oldNVRAM }()
	vals := map[string]string{"wrs_protect_enable": "1", "qos_enable": "1", "bwdpi_enable": "1", "fc_disable": "0", "ctf_disable": "0"}
	nvramExec = func(args ...string) (string, error) {
		switch args[0] {
		case "get":
			return vals[args[1]], nil
		case "set":
			kv := strings.SplitN(args[1], "=", 2)
			vals[kv[0]] = kv[1]
			return "", nil
		case "commit":
			return "", nil
		}
		return "", fmt.Errorf("unexpected")
	}
	net.conflictOnce = true
	if code := p.resumeRouter(); code != "started" || !eng.running || val != "1" {
		t.Fatalf("resume %s running %v overcommit %s", code, eng.running, val)
	}
	if !bytes.Equal(eng.current, saved) || eng.change != confirm {
		t.Fatal("resume changed the saved generation")
	}
	if vals["fc_disable"] != "1" || vals["wrs_protect_enable"] != "0" {
		t.Fatalf("conflicts left in place %v", vals)
	}
	if code := p.execute(panelCommand{Action: "router_stop", Revision: 1}); code != "stopped" {
		t.Fatal(code)
	}
	eng.running = false
	if code := p.resumeRouter(); code != "" || eng.running {
		t.Fatalf("stopped service resumed: %s", code)
	}
}

func TestRouterBoot(t *testing.T) {
	eng := &memEngine{}
	net := &memNet{}
	p := testPanel(t, eng, net)
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, true)
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" || strings.Join(net.calls, ",") != "cleanup,apply,boot" {
		t.Fatal(code, net.calls)
	}
	eng = &memEngine{}
	net = &memNet{fail: "boot"}
	p = testPanel(t, eng, net)
	confirm = previewRouter(t, p, doc, false, 0)
	code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0})
	if code != "network_failed" || eng.running || eng.calls[len(eng.calls)-1] != "stop" || !strings.Contains(strings.Join(net.calls, ","), "boot") || !strings.Contains(strings.Join(net.calls, ","), "cleanup") {
		t.Fatal(code, net.calls, eng.running, eng.calls)
	}
	assertClean(t, "boot failure", code)
}

func TestRouterKeepsV1Source(t *testing.T) {
	eng := &memEngine{rev: 1, change: "v1change", running: true, current: []byte(`{"version":1}`)}
	net := &memNet{}
	p := testPanel(t, eng, net)
	saved := center.Source{Change: "v1change", Link: "https://example.invalid/keep-me"}
	if p.files.StageSource("", saved) != nil {
		t.Fatal("stage v1")
	}
	doc := []byte(`{"sources":[{"id":"home","type":"inline","nodes":[{"name":"n","type":"socks5","server":"127.0.0.1","port":19191}]}],"pools":[{"id":"manual","type":"select","sources":["home"]}],"fallback":"manual"}`)
	confirm := previewRouter(t, p, doc, false, 1)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 1}); code != "applied" {
		t.Fatal(code)
	}
	if got, err := p.files.Source(saved.Change); err != nil || got != saved {
		t.Fatal("version-1 source changed")
	}
	if prev, err := p.files.Previous(confirm); err != nil || prev != saved {
		t.Fatal("router marker lost the version-1 rollback source")
	}
	if code := p.execute(panelCommand{Action: "rollback", Revision: eng.rev}); code != "preview" || p.router == nil || !p.router.toV1 {
		t.Fatal("rollback to v1", code)
	}
	if code := p.execute(panelCommand{Action: "apply", Confirm: p.router.confirm, Revision: eng.rev}); code != "applied" {
		t.Fatal(code)
	}
	got, err := p.files.Source(eng.change)
	if err != nil || got.Link != saved.Link || got.Protocol != saved.Protocol {
		t.Fatal("restored source")
	}
	if net.calls[len(net.calls)-2] != "cleanup" || net.calls[len(net.calls)-1] != "boot" {
		t.Fatal("rollback to loopback left router rules")
	}
}

func TestLoopbackApplyClearsRouterRules(t *testing.T) {
	eng := &memEngine{}
	net := &memNet{}
	p := testPanel(t, eng, net)
	doc := []byte(`{"sources":[{"id":"home","type":"inline","nodes":[{"name":"n","type":"socks5","server":"127.0.0.1","port":19191}]}],"pools":[{"id":"manual","type":"select","sources":["home"]}],"fallback":"manual"}`)
	rconfirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: rconfirm, Revision: 0}); code != "applied" || eng.rev != 1 {
		t.Fatal(code, eng.rev)
	}
	yaml := []byte(syntheticPanelYAML())
	d, err := p.load(panelCommand{Action: "import", Data: yaml, Revision: 1})
	if err != nil || d == nil {
		t.Fatal(err)
	}
	if code := p.choose(d, 0); code != "preview" {
		t.Fatal(code)
	}
	before := len(net.calls)
	if code := p.execute(panelCommand{Action: "apply", Confirm: d.preview.Confirm, Revision: 1}); code != "applied" || eng.rev != 2 {
		t.Fatal(code, eng.rev)
	}
	if strings.Join(net.calls[before:], ",") != "cleanup,boot" {
		t.Fatal("loopback apply kept router rules", net.calls)
	}
	if rec, err := p.files.Router(rconfirm); err != nil || rec.Applied {
		t.Fatal("router record still marked applied", err)
	}
}

func TestLoopbackApplyCleanupFailureStopsCore(t *testing.T) {
	eng := &memEngine{}
	net := &memNet{}
	p := testPanel(t, eng, net)
	doc := []byte(`{"sources":[{"id":"home","type":"inline","nodes":[{"name":"n","type":"socks5","server":"127.0.0.1","port":19191}]}],"pools":[{"id":"manual","type":"select","sources":["home"]}],"fallback":"manual"}`)
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	yaml := []byte(syntheticPanelYAML())
	d, err := p.load(panelCommand{Action: "import", Data: yaml, Revision: 1})
	if err != nil || d == nil || p.choose(d, 0) != "preview" {
		t.Fatal(err)
	}
	net.fail = "cleanup"
	if code := p.execute(panelCommand{Action: "apply", Confirm: d.preview.Confirm, Revision: 1}); code != "network_unavailable" {
		t.Fatal(code)
	}
	if eng.running {
		t.Fatal("failed cleanup left loopback core running")
	}
}

func TestRouterConflictAndWire(t *testing.T) {
	eng := &memEngine{}
	p := testPanel(t, eng, &memNet{})
	doc := []byte(`{"sources":[{"id":"home","type":"inline","nodes":[{"name":"n","type":"socks5","server":"127.0.0.1","port":19191}]}],"pools":[{"id":"manual","type":"select","sources":["home"]}],"fallback":"manual"}`)
	confirm := previewRouter(t, p, doc, false, 0)
	eng.conflict = true
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "conflict" || eng.rev != 0 {
		t.Fatal(code, eng.rev)
	}
	s := service{p: p}
	sum := sha256Of(doc)
	body, _ := json.Marshal(map[string]any{"Action": "router_preview", "Operation": strings.Repeat("a", 32), "Size": len(doc), "Offset": 0, "Data": doc, "Digest": sum})
	out, _ := s.request(body)
	if !bytes.Contains(out, []byte("working")) {
		t.Fatal("wire")
	}
	if code := <-s.job; code != "preview" && code != "unchanged" {
		t.Fatal(code)
	}
	if out, _ = s.request([]byte(`{"Action":"router_start"}`)); len(out) != 0 {
		t.Fatal("router command without an operation id")
	}
}

func saw(calls []string, action string) bool {
	for _, call := range calls {
		if call == action {
			return true
		}
	}
	return false
}

func TestRouterFailureReclaim(t *testing.T) {
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, false)
	eng := &memEngine{}
	net := &memNet{}
	p := testPanel(t, eng, net)
	if p.execute(panelCommand{Action: "router_apply", Confirm: previewRouter(t, p, doc, false, 0), Revision: 0}) != "applied" {
		t.Fatal("seed")
	}
	if p.execute(panelCommand{Action: "router_stop", Revision: eng.rev}) != "stopped" {
		t.Fatal("seed stop")
	}
	first := append([]byte(nil), eng.current...)

	net.calls, eng.calls = nil, nil
	net.fail = "cleanup"
	code := p.execute(panelCommand{Action: "router_start", Revision: eng.rev})
	if code != "network_unavailable" || eng.running || !saw(net.calls, "cleanup") || !saw(eng.calls, "stop") {
		t.Fatal("cleanup", code, eng.running, net.calls, eng.calls)
	}
	assertClean(t, "cleanup failure", code)

	net.fail, net.calls, eng.calls = "", nil, nil
	eng.resumeErr = fmt.Errorf("resume SENTINEL-DO-NOT-USE token=hidden.example")
	code = p.execute(panelCommand{Action: "router_start", Revision: eng.rev})
	if code != "engine_failed" || eng.running || !saw(eng.calls, "stop") || !saw(net.calls, "cleanup") {
		t.Fatal("resume", code, eng.running, eng.calls, net.calls)
	}
	assertClean(t, "resume failure", code)
	eng.resumeErr = nil

	net.calls, eng.calls = nil, nil
	p.launchFn = func(bool, string) bool {
		eng.running = true
		p.done = make(chan error, 1)
		p.cancel = func() {}
		return false
	}
	code = p.execute(panelCommand{Action: "router_start", Revision: eng.rev})
	p.launchFn = nil
	if code != "engine_failed" || eng.running || !saw(eng.calls, "stop") || !saw(net.calls, "cleanup") {
		t.Fatal("launch", code, eng.running, eng.calls, net.calls)
	}
	assertClean(t, "launch failure", code)

	net.calls, eng.calls = nil, nil
	net.fail = ""
	eng.bump = 99
	code = p.execute(panelCommand{Action: "router_start", Revision: 1})
	if code != "engine_failed" || eng.running || !saw(eng.calls, "stop") || !saw(net.calls, "cleanup") ||
		saw(eng.calls, "rollback") || saw(net.calls, "apply") {
		t.Fatal("bumped revision", code, eng.rev, eng.running, eng.calls, net.calls)
	}
	assertClean(t, "bumped start", code)
	eng.bump = 0
	net.fail = ""
	if string(eng.current) != string(first) {
		t.Fatal("start failure replaced the saved profile")
	}

	net.calls, eng.calls = nil, nil
	resumed := false
	original := p.engine
	p.engine = func(r standalone.Request) (standalone.Reply, error) {
		if r.Action == "resume" {
			resumed = true
		}
		if r.Action == "status" && resumed {
			return standalone.Reply{}, fmt.Errorf("inspect SENTINEL-DO-NOT-USE token=hidden.example")
		}
		return original(r)
	}
	code = p.execute(panelCommand{Action: "router_start", Revision: eng.rev})
	if code != "engine_failed" || eng.running || !saw(eng.calls, "stop") || !saw(net.calls, "cleanup") ||
		saw(eng.calls, "rollback") || saw(net.calls, "apply") {
		t.Fatal("inspect failure", code, eng.running, eng.calls, net.calls)
	}
	assertClean(t, "inspect failure", code)
	p.engine = original

	net.calls, eng.calls = nil, nil
	p.engine = func(r standalone.Request) (standalone.Reply, error) {
		reply, err := original(r)
		if err == nil && r.Action == "resume" {
			reply.Running = false
		}
		return reply, err
	}
	code = p.execute(panelCommand{Action: "router_start", Revision: eng.rev})
	if code != "engine_failed" || eng.running || !saw(eng.calls, "stop") || !saw(net.calls, "cleanup") ||
		saw(eng.calls, "rollback") || saw(net.calls, "apply") {
		t.Fatal("resume not running", code, eng.running, eng.calls, net.calls)
	}
	assertClean(t, "resume not running", code)
	p.engine = original

	second := bytes.Replace(doc, []byte(`"tolerance":50`), []byte(`"tolerance":80`), 1)
	if p.execute(panelCommand{Action: "router_start", Revision: eng.rev}) != "started" {
		t.Fatal("restart saved generation", eng.rev, eng.running)
	}
	net.fail, net.metered, net.budget = "apply", true, 1
	confirm := previewRouter(t, p, second, false, eng.rev)
	code = p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: eng.rev})
	if code != "network_failed" || !eng.running || !bytes.Equal(eng.current, first) {
		t.Fatal("restore", code, eng.running, eng.calls, net.calls)
	}
	rec, err := p.files.Router(eng.change)
	if err != nil || string(rec.Profile) != string(first) || !rec.Applied || eng.change == confirm {
		t.Fatal("restored generation", err, rec.Applied, eng.change == confirm)
	}
	if _, err = p.files.RouterPrevious(eng.change); err != nil {
		t.Fatal("rollback copy", err)
	}
	assertClean(t, "restored switch", code)

	net.fail, net.metered, net.budget = "apply", false, 0
	third := bytes.Replace(doc, []byte(`"tolerance":50`), []byte(`"tolerance":90`), 1)
	failed := previewRouter(t, p, third, false, eng.rev)
	code = p.execute(panelCommand{Action: "router_apply", Confirm: failed, Revision: eng.rev})
	if code != "network_failed" || eng.running {
		t.Fatal("unrecoverable switch", code, eng.running)
	}
	rec, err = p.files.Router(eng.change)
	if err != nil || string(rec.Profile) != string(first) || rec.Applied {
		t.Fatal("previous profile not on disk", err, rec.Applied)
	}
	assertClean(t, "stopped switch", code)
}

func TestRouterRestoresV1(t *testing.T) {
	eng := &memEngine{rev: 1, change: "v1change", running: true, current: []byte(`{"version":1}`)}
	net := &memNet{fail: "apply"}
	p := testPanel(t, eng, net)
	saved := center.Source{Change: "v1change", Link: "https://hidden.example/keep?token=SENTINEL-DO-NOT-USE"}
	if p.files.StageSource("", saved) != nil {
		t.Fatal("stage v1")
	}
	doc := []byte(`{"sources":[{"id":"home","type":"inline","nodes":[{"name":"n","type":"socks5","server":"127.0.0.1","port":19191}]}],"pools":[{"id":"manual","type":"select","sources":["home"]}],"fallback":"manual"}`)
	confirm := previewRouter(t, p, doc, false, 1)
	code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 1})
	if code != "network_failed" || !eng.running || !bytes.Equal(eng.current, []byte(`{"version":1}`)) {
		t.Fatal(code, eng.running, eng.current)
	}
	got, err := p.files.Source(eng.change)
	if err != nil || got.Link != saved.Link {
		t.Fatal("version-1 source", err)
	}
	if !saw(net.calls, "cleanup") || code == "applied" {
		t.Fatal(net.calls, code)
	}
	assertClean(t, "v1 restore", code)
}

func TestRouterConfirmBound(t *testing.T) {
	eng := &memEngine{}
	p := testPanel(t, eng, &memNet{})
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, false)
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 3}); code != "conflict" || eng.rev != 0 || saw(eng.calls, "apply") {
		t.Fatal("command revision", code, eng.rev, eng.calls)
	}
	eng.rev = 4
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 4}); code != "expired" || saw(eng.calls, "apply") {
		t.Fatal("preview revision", code, eng.calls)
	}
	eng.rev = 0
	if code := p.routerApply(panelCommand{Confirm: confirm, Revision: 0}, standalone.Reply{Revision: 9}); code != "conflict" || p.router == nil {
		t.Fatal("state revision", code)
	}
	p.router.expires = time.Now().Add(-time.Second).UnixMilli()
	if p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}) != "expired" {
		t.Fatal("expired")
	}
	confirm = previewRouter(t, p, doc, false, 0)
	if p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}) != "applied" {
		t.Fatal("apply")
	}
	if p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: eng.rev}) != "expired" || eng.rev != 1 {
		t.Fatal("duplicate")
	}
	restarted := newPanel(t.Context(), p.files, p.network)
	restarted.engine = eng.Do
	if restarted.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: eng.rev}) != "expired" || eng.rev != 1 {
		t.Fatal("restart kept the confirm")
	}
	if _, err := restarted.files.Router(confirm); err != nil {
		t.Fatal("saved generation missing after restart", err)
	}
}

func TestRouterBusyDoesNotApply(t *testing.T) {
	eng := &memEngine{}
	p := testPanel(t, eng, &memNet{})
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, false)
	confirm := previewRouter(t, p, doc, false, 0)
	eng.gate = make(chan struct{})
	s := &service{p: p}
	body, _ := json.Marshal(map[string]any{
		"Action": "router_apply", "Operation": strings.Repeat("a", 32), "Confirm": confirm, "Revision": 0,
	})
	go s.request(body)
	<-eng.gate
	other, _ := json.Marshal(map[string]any{
		"Action": "router_apply", "Operation": strings.Repeat("b", 32), "Confirm": confirm, "Revision": 0,
	})
	out, _ := s.request(other)
	if !bytes.Contains(out, []byte("busy")) || eng.rev != 0 {
		t.Fatal("overlap", string(out), eng.rev)
	}
	assertClean(t, "busy", string(out))
	eng.gate <- struct{}{}
	select {
	case code := <-s.job:
		if code != "applied" || eng.rev != 1 {
			t.Fatal("queued apply", code, eng.rev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("apply did not finish")
	}
}

func sha256Of(doc []byte) string {
	sum := sha256.Sum256(doc)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func stagedSources(t *testing.T, p *panel) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(p.files.Home, "sources"))
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) <= sha256.Size {
		t.Fatal("short source file")
	}
	var items []center.Source
	if json.Unmarshal(raw[sha256.Size:], &items) != nil {
		t.Fatal("source file")
	}
	names := make([]string, len(items))
	for i, s := range items {
		names[i] = s.Change
	}
	return names
}

func TestRouterSourceRetention(t *testing.T) {
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, false)
	second := bytes.Replace(doc, []byte(`"tolerance":50`), []byte(`"tolerance":80`), 1)
	third := bytes.Replace(doc, []byte(`"tolerance":50`), []byte(`"tolerance":90`), 1)
	eng := &memEngine{}
	net := &memNet{}
	p := testPanel(t, eng, net)
	first := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: first, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	if got := stagedSources(t, p); len(got) != 1 || got[0] != first {
		t.Fatal("first generation", got)
	}
	// 冲突：候选来源已暂存但未发布，核对旧版本后清除；用户未再次确认不重发。
	rejected := previewRouter(t, p, second, false, eng.rev)
	eng.conflict = true
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: rejected, Revision: eng.rev}); code != "conflict" {
		t.Fatal("conflict", code)
	}
	eng.conflict = false
	if got := stagedSources(t, p); len(got) != 1 || got[0] != first {
		t.Fatal("unconfirmed source kept", got)
	}
	if _, err := p.files.Source(rejected); err == nil {
		t.Fatal("rejected link readable")
	}
	if _, err := p.files.Source(first); err != nil {
		t.Fatal("lost current source")
	}
	applies := 0
	for _, c := range eng.calls {
		if c == "apply" {
			applies++
		}
	}
	if applies != 2 {
		t.Fatal("applied again without confirmation", applies)
	}
	// 两代配置：发布第二版后保留当前与回退。
	published := previewRouter(t, p, second, false, eng.rev)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: published, Revision: eng.rev}); code != "applied" {
		t.Fatal("second", code)
	}
	if got := stagedSources(t, p); len(got) != 2 || got[0] != published || got[1] != first {
		t.Fatal("two generations", got)
	}
	// 结果不明且核对失败：不得按文件顺序猜测，暂存保持原样。
	failing := previewRouter(t, p, third, false, eng.rev)
	original := p.engine
	attempted := false
	p.engine = func(r standalone.Request) (standalone.Reply, error) {
		if r.Action == "apply" {
			attempted = true
			return standalone.Reply{}, fmt.Errorf("apply SENTINEL-DO-NOT-USE")
		}
		if r.Action == "status" && attempted {
			return standalone.Reply{}, fmt.Errorf("status SENTINEL-DO-NOT-USE")
		}
		return original(r)
	}
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: failing, Revision: eng.rev}); code != "unknown" {
		t.Fatal("unknown", code)
	}
	if got := stagedSources(t, p); len(got) != 3 || got[0] != failing || got[1] != published || got[2] != first {
		t.Fatal("guessed before read-back", got)
	}
	p.engine = original
	// 下一次核对确认旧版本仍是当前版本后才清除候选。
	if code := p.execute(panelCommand{Action: "router_cancel", Confirm: "other", Revision: eng.rev}); code != "expired" {
		t.Fatal("probe", code)
	}
	if got := stagedSources(t, p); len(got) != 2 || got[0] != published || got[1] != first {
		t.Fatal("did not settle after read-back", got)
	}
	// 中断：暂存了未发布的候选，恢复核对确认旧版本后同样清除。
	if p.files.StageSource(published, center.Source{Change: "interrupted", Local: true, Protocol: "router"}) != nil {
		t.Fatal("stage interrupted")
	}
	p.settleRecovered()
	if got := stagedSources(t, p); len(got) != 2 || got[0] != published || got[1] != first {
		t.Fatal("interrupted candidate kept", got)
	}
	// 恢复旧版本：回退产生新确认号，回退来源仍可读。
	if code := p.execute(panelCommand{Action: "router_rollback", Revision: eng.rev}); code != "preview" {
		t.Fatal("rollback preview", code)
	}
	back := p.router.confirm
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: back, Revision: eng.rev}); code != "applied" {
		t.Fatal("rollback", code)
	}
	if got := stagedSources(t, p); len(got) != 2 || got[0] != back || got[1] != published {
		t.Fatal("rollback sources", got)
	}
	if got, err := p.files.Previous(back); err != nil || got.Change != published {
		t.Fatal("lost rollback source", err)
	}
	assertClean(t, "retention", fmt.Sprint(eng.calls))
}

// rotateDNS answers synthetic A queries with rotating public addresses.
func rotateDNS(t *testing.T, ips ...netip.Addr) *atomic.Int32 {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 12 {
				continue
			}
			i := 12
			for i < n && buf[i] != 0 {
				i += 1 + int(buf[i])
			}
			if i+5 > n {
				continue
			}
			qt := binary.BigEndian.Uint16(buf[i+1 : i+3])
			i += 5
			resp := []byte{buf[0], buf[1], 0x81, 0x80, 0, 1, 0, 0, 0, 0, 0, 0}
			resp = append(resp, buf[12:i]...)
			if qt == 1 {
				ip := ips[int(calls.Add(1)-1)%len(ips)]
				resp[7] = 1
				resp = append(resp, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 0x3c, 0, 4)
				a := ip.As4()
				resp = append(resp, a[:]...)
			}
			if _, err := pc.WriteTo(resp, addr); err != nil {
				return
			}
		}
	}()
	saved := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "udp", pc.LocalAddr().String())
	}}
	t.Cleanup(func() {
		net.DefaultResolver = saved
		pc.Close()
	})
	return &calls
}

func TestPanelRotatingARecord(t *testing.T) {
	calls := rotateDNS(t, netip.MustParseAddr("8.8.4.4"), netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("9.9.9.9"))
	doc := []byte("proxies:\n  - {name: RotateSecretName, type: hysteria2, server: rotate.example.org, port: 443, password: fixture-rotate}\n")
	eng := &memEngine{}
	p := testPanel(t, eng, &memNet{})
	p.done = make(chan error, 1)
	p.cancel = func() {}
	d, err := p.load(panelCommand{Action: "import", Data: doc, Revision: 1})
	if err != nil || d == nil {
		t.Fatal(err)
	}
	if code := p.choose(d, 0); code != "preview" {
		t.Fatal(code)
	}
	first := d.preview.Confirm
	if calls.Load() != 1 || !bytes.Contains(d.profile, []byte(`"server":"8.8.4.4"`)) {
		t.Fatal("first selection did not bind the first address", calls.Load(), string(d.profile))
	}
	if code := p.choose(d, 0); code != "preview" {
		t.Fatal(code)
	}
	second := d.preview.Confirm
	if calls.Load() != 2 || first == second || !bytes.Contains(d.profile, []byte(`"server":"8.8.8.8"`)) {
		t.Fatal("reselecting the same index did not re-resolve and re-preview", calls.Load(), first, second)
	}
	if code := p.execute(panelCommand{Action: "apply", Confirm: first, Revision: 0}); code != "expired" {
		t.Fatal("old confirmation accepted", code)
	}
	if calls.Load() != 2 || eng.rev != 0 {
		t.Fatal("old confirmation changed state or resolved again", calls.Load(), eng.rev)
	}
	if code := p.execute(panelCommand{Action: "apply", Confirm: second, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	if calls.Load() != 2 || eng.rev != 1 || eng.change != second || !eng.running {
		t.Fatal("confirmation re-resolved or did not apply saved profile", calls.Load(), eng.rev)
	}
	saved := append([]byte(nil), eng.current...)
	view, _ := json.Marshal(p.view("applied"))
	if bytes.Contains(view, []byte("SENTINEL")) || bytes.Contains(view, []byte("https://")) {
		t.Fatal("view leaked a URL or token")
	}
	// A failed old confirmation leaves the current version and connection intact.
	d2, err := p.load(panelCommand{Action: "import", Data: doc, Revision: 2})
	if err != nil || d2 == nil {
		t.Fatal(err)
	}
	if code := p.choose(d2, 0); code != "preview" {
		t.Fatal(code)
	}
	old := d2.preview.Confirm
	if calls.Load() != 3 || !bytes.Contains(d2.profile, []byte(`"server":"9.9.9.9"`)) {
		t.Fatal("third selection", calls.Load())
	}
	if code := p.choose(d2, 0); code != "preview" {
		t.Fatal(code)
	}
	fresh := d2.preview.Confirm
	if calls.Load() != 4 || old == fresh || !bytes.Contains(d2.profile, []byte(`"server":"8.8.4.4"`)) {
		t.Fatal("fourth selection", calls.Load())
	}
	if code := p.execute(panelCommand{Action: "apply", Confirm: old, Revision: 1}); code != "expired" {
		t.Fatal("stale confirmation accepted", code)
	}
	if calls.Load() != 4 || eng.rev != 1 || !eng.running || !bytes.Equal(eng.current, saved) {
		t.Fatal("stale confirmation changed the current version", calls.Load(), eng.rev, eng.running)
	}
	if code := p.execute(panelCommand{Action: "apply", Confirm: fresh, Revision: 1}); code != "applied" {
		t.Fatal(code)
	}
	if calls.Load() != 4 || eng.rev != 2 || eng.change != fresh {
		t.Fatal("fresh confirmation", calls.Load(), eng.rev)
	}
}

func TestRouterSourceAddRemove(t *testing.T) {
	eng := &memEngine{}
	net := &memNet{}
	p := testPanel(t, eng, net)
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, false)
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	if code := p.execute(panelCommand{Action: "router_source_add", SourceID: "extra", SourceURL: "https://extra.example/sub?token=SENTINEL-EXTRA", SourceInterval: 3600, SourcePools: []string{"manual"}, Revision: 1}); code != "preview" || p.router == nil {
		t.Fatalf("add source: %s", code)
	}
	if len(p.router.summary.Sources) != 3 || p.router.summary.Sources[2].ID != "extra" {
		t.Fatal("new source not in preview summary")
	}
	if got := p.router.summary.Pools[0].Sources; len(got) != 3 || got[2] != "extra" {
		t.Fatalf("pool membership: %v", got)
	}
	confirm = p.router.confirm
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 1}); code != "applied" {
		t.Fatal(code)
	}
	rec, err := p.files.Router(eng.change)
	if err != nil || !bytes.Contains(rec.Profile, []byte("SENTINEL-EXTRA")) || !bytes.Contains(rec.Profile, []byte(`"sources":["home","feed","extra"]`)) {
		t.Fatal("saved profile missing extra source or pool membership")
	}
	if code := p.execute(panelCommand{Action: "router_source_add", SourceID: "feed", SourceURL: "https://x.example/s", SourceInterval: 3600, Revision: 2}); code != "router_source" {
		t.Fatal("duplicate", code)
	}
	if code := p.execute(panelCommand{Action: "router_source_add", SourceID: "nope", SourceURL: "https://x.example/s", SourceInterval: 3600, SourcePools: []string{"missing"}, Revision: 2}); code != "router_pool" {
		t.Fatal("missing pool", code)
	}
	if code := p.execute(panelCommand{Action: "router_source_add", SourceID: "short", SourceURL: "https://x.example/s", SourceInterval: 299, Revision: 2}); code != "router_source" {
		t.Fatal("short interval", code)
	}
	if code := p.execute(panelCommand{Action: "router_source_add", SourceID: "plain", SourceURL: "http://x.example/s", SourceInterval: 3600, Revision: 2}); code != "http_denied" {
		t.Fatal("http consent", code)
	}
	if code := p.execute(panelCommand{Action: "router_source_remove", SourceID: "extra", Revision: 2}); code != "preview" || p.router == nil {
		t.Fatalf("remove source: %s", code)
	}
	if len(p.router.summary.Sources) != 2 || len(p.router.summary.Pools[0].Sources) != 2 {
		t.Fatal("remove did not drop source and pool member")
	}
	confirm = p.router.confirm
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 2}); code != "applied" {
		t.Fatal(code)
	}
	if code := p.execute(panelCommand{Action: "router_source_remove", SourceID: "feed", Revision: 3}); code != "preview" || p.router == nil {
		t.Fatalf("removing a pool member must auto-substitute another remaining source, got %s", code)
	}
	if got := p.router.summary.Pools[0].Sources; len(got) != 1 || got[0] != "home" {
		t.Fatalf("pool was not refilled with the remaining source: %v", got)
	}
}

func TestRouterPoolSet(t *testing.T) {
	eng := &memEngine{}
	net := &memNet{}
	p := testPanel(t, eng, net)
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, false)
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	if code := p.execute(panelCommand{Action: "router_pool_set", SourceID: "auto", SourcePools: []string{"home", "feed"}, Revision: 1}); code != "preview" || p.router == nil {
		t.Fatalf("pool set: %s", code)
	}
	if got := p.router.summary.Pools[1].Sources; len(got) != 2 || got[0] != "home" || got[1] != "feed" {
		t.Fatalf("auto pool members: %v", got)
	}
	if got := p.router.summary.Pools[0].Sources; len(got) != 2 {
		t.Fatalf("manual pool changed: %v", got)
	}
	confirm = p.router.confirm
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 1}); code != "applied" {
		t.Fatal(code)
	}
	rec, err := p.files.Router(eng.change)
	if err != nil || !bytes.Contains(rec.Profile, []byte(`"id":"auto"`)) || !bytes.Contains(rec.Profile, []byte(`"sources":["home","feed"]`)) {
		t.Fatal("saved profile missing pool membership")
	}
	if !bytes.Contains(rec.Profile, []byte("SENTINEL-URL-DO-NOT-USE")) {
		t.Fatal("pool set dropped the saved subscription URL")
	}
	if code := p.execute(panelCommand{Action: "router_pool_set", SourceID: "auto", SourcePools: []string{"home", "feed"}, Revision: 2}); code != "unchanged" {
		t.Fatal("same membership", code)
	}
	if code := p.execute(panelCommand{Action: "router_pool_set", SourceID: "auto", SourcePools: nil, Revision: 2}); code != "router_pool" {
		t.Fatal("empty pool", code)
	}
	if code := p.execute(panelCommand{Action: "router_pool_set", SourceID: "missing", SourcePools: []string{"home"}, Revision: 2}); code != "router_pool" {
		t.Fatal("missing pool", code)
	}
	if code := p.execute(panelCommand{Action: "router_pool_set", SourceID: "auto", SourcePools: []string{"ghost"}, Revision: 2}); code != "router_pool" {
		t.Fatal("unknown source", code)
	}
	if code := p.execute(panelCommand{Action: "router_pool_set", SourceID: "auto", SourcePools: []string{"home", "home"}, Revision: 2}); code != "router_pool" {
		t.Fatal("duplicate source", code)
	}
	if code := p.execute(panelCommand{Action: "router_pool_set", SourceID: "auto", SourceURL: "https://x.example/s", SourcePools: []string{"feed"}, Revision: 2}); code != "router_pool" {
		t.Fatal("url must stay off the pool command", code)
	}
	if code := p.execute(panelCommand{Action: "router_pool_set", SourceID: "auto", SourcePools: []string{"feed"}, Revision: 1}); code != "conflict" {
		t.Fatal("stale revision", code)
	}
}

func manualRouter(httpURL string) []byte {
	return []byte(fmt.Sprintf(`{"sources":[{"id":"home","type":"http","url":%q,"interval":3600},{"id":"feed","type":"http","url":"https://127.0.0.1/feed","interval":3600}],"pools":[{"id":"pool","type":"select","sources":["home"]},{"id":"side","type":"select","sources":["feed"]}],"fallback":"pool","listen":{"allowLan":false,"bindAddress":"127.0.0.1","redirPort":0,"tproxyPort":0,"tun":false},"dns":{"enable":true,"listen":"127.0.0.1:23453","defaultNameserver":["203.0.113.50"],"nameserver":["203.0.113.50"]}}`, httpURL))
}

func TestRouterRuleAddKeepsSavedSources(t *testing.T) {
	eng := &memEngine{}
	p := testPanel(t, eng, &memNet{})
	doc := manualRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE")
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	if code := p.execute(panelCommand{Action: "router_rule_add", SourceID: "ads", SourceURL: "https://rules.example/ads.txt?token=SENTINEL-RULE", SourceInterval: 86400, SourcePools: []string{"domain", "text", "REJECT"}, Revision: 1}); code != "preview" || p.router == nil {
		t.Fatalf("rule add: %s", code)
	}
	if len(p.router.summary.Sources) != 2 || len(p.router.summary.Providers) != 1 || p.router.summary.Providers[0] != "ads" || p.router.summary.Rules != 1 || p.router.summary.Fallback != "pool" {
		t.Fatalf("rule add changed the saved subscription or fallback: %+v", p.router.summary)
	}
	raw, _ := json.Marshal(p.router.summary)
	if bytes.Contains(raw, []byte("SENTINEL")) || bytes.Contains(raw, []byte("https://")) {
		t.Fatal("rule preview echoed a URL")
	}
	if code := p.execute(panelCommand{Action: "router_rule_add", SourceID: "ads", SourceURL: "https://rules.example/ads.txt", SourceInterval: 86400, SourcePools: []string{"domain", "mrs", "REJECT"}, Revision: 1}); code != "preview" {
		t.Fatal("mrs domain should preview", code)
	}
	if code := p.execute(panelCommand{Action: "router_rule_add", SourceID: "bad", SourceURL: "https://rules.example/x.txt", SourceInterval: 86400, SourcePools: []string{"classical", "mrs", "REJECT"}, Revision: 1}); code != "router_provider" {
		t.Fatal("classical mrs", code)
	}
}

func TestRouterAutoEnableAndUseSource(t *testing.T) {
	eng := &memEngine{}
	p := testPanel(t, eng, &memNet{})
	doc := manualRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE")
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	if code := p.execute(panelCommand{Action: "router_auto_enable", SourceID: "home", Revision: 1}); code != "preview" || p.router == nil {
		t.Fatalf("auto enable: %s", code)
	}
	if len(p.router.summary.Pools) != 3 || p.router.summary.Pools[2].ID != "auto" || p.router.summary.Pools[2].Type != "url-test" || len(p.router.summary.Pools[2].Sources) != 1 || p.router.summary.Pools[2].Sources[0] != "home" {
		t.Fatalf("auto pool: %+v", p.router.summary.Pools)
	}
	if len(p.router.summary.Groups) != 1 || p.router.summary.Groups[0] != "entry" || p.router.summary.Fallback != "entry" {
		t.Fatalf("auto group: groups %v fallback %s", p.router.summary.Groups, p.router.summary.Fallback)
	}
	if got := p.router.summary.Pools[1].Sources; len(got) != 1 || got[0] != "feed" {
		t.Fatal("auto enable changed the other subscription pool")
	}
	confirm = p.router.confirm
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 1}); code != "applied" {
		t.Fatal(code)
	}
	cache := []byte("proxies:\n  - {name: Alpha, type: ss}\n  - {name: Beta, type: vmess}\n  - {name: Gamma, type: trojan}\nproxy-groups:\n  - {name: Picked, type: url-test, proxies: [Beta, Gamma]}\n")
	for _, stage := range []string{"even", "odd"} {
		dir := filepath.Join(p.files.Run, "engine", stage)
		if os.MkdirAll(filepath.Join(dir, "providers"), 0700) != nil || os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("secret: test\n"), 0600) != nil || os.WriteFile(filepath.Join(dir, "providers", "feed.yaml"), cache, 0600) != nil {
			t.Fatal("cache")
		}
	}
	if code := p.execute(panelCommand{Action: "router_use_source", SourceID: "feed", SourcePools: []string{"home"}, Revision: 2}); code != "preview" || p.router == nil {
		t.Fatalf("use source: %s", code)
	}
	if got := p.router.summary.Pools[0].Sources; len(got) != 1 || got[0] != "feed" {
		t.Fatalf("select pool stayed on the old subscription: %v", got)
	}
	if got := p.router.summary.Pools[2].Sources; len(got) != 1 || got[0] != "feed" {
		t.Fatalf("auto pool stayed on the old subscription: %v", got)
	}
	if got := p.router.summary.Pools[1].Sources; len(got) != 1 || got[0] != "feed" {
		t.Fatalf("side pool: %v", got)
	}
	var switched struct {
		Pools []struct {
			Type, Filter string
			Sources      []string
		} `json:"pools"`
	}
	if json.Unmarshal(p.router.profile, &switched) != nil {
		t.Fatal("switched profile unreadable")
	}
	filtered := false
	for _, pool := range switched.Pools {
		if pool.Type == "url-test" && len(pool.Sources) == 1 && pool.Sources[0] == "feed" {
			filtered = strings.Contains(pool.Filter, "Beta") && strings.Contains(pool.Filter, "Gamma") && !strings.Contains(pool.Filter, "Alpha")
		}
	}
	if !filtered || strings.Contains(string(p.router.profile), "DIRECT") {
		t.Fatal("source switch did not apply the sole cached group filter safely")
	}
	raw, _ := json.Marshal(p.view("preview"))
	if bytes.Contains(raw, []byte("SENTINEL")) || bytes.Contains(raw, []byte("https://")) {
		t.Fatal("source switch echoed a URL")
	}
}

func TestRouterUseGroupFiltersOneSubscription(t *testing.T) {
	eng := &memEngine{}
	p := testPanel(t, eng, &memNet{})
	doc := manualRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE")
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	cache := []byte("proxies:\n  - {name: Node-A, type: ss, server: 192.0.2.1, port: 1, cipher: aes-128-gcm, password: x}\n  - {name: Node-B, type: ss, server: 192.0.2.2, port: 1, cipher: aes-128-gcm, password: x}\n  - {name: Node-C, type: ss, server: 192.0.2.3, port: 1, cipher: aes-128-gcm, password: x}\nproxy-groups:\n  - {name: All, type: select, proxies: [Node-A, Node-B, Node-C]}\n  - {name: Coast, type: url-test, proxies: [Node-A, Node-C]}\n")
	for _, stage := range []string{"even", "odd"} {
		dir := filepath.Join(p.files.Run, "engine", stage)
		if os.MkdirAll(filepath.Join(dir, "providers"), 0700) != nil || os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("secret: test\n"), 0600) != nil || os.WriteFile(filepath.Join(dir, "providers", "home.yaml"), cache, 0600) != nil {
			t.Fatal("cache")
		}
	}
	view := p.view("idle")
	raw, _ := json.Marshal(view)
	if bytes.Contains(raw, []byte("SENTINEL")) || bytes.Contains(raw, []byte("https://")) {
		t.Fatal("group view leaked a URL or token")
	}
	if view.Router == nil || len(view.Router.NodeGroups) != 2 || view.Router.NodeGroups[0].Label != "All" || view.Router.NodeGroups[0].Index != 0 || len(view.Router.NodeGroups[0].Members) != 3 || view.Router.NodeGroups[1].Label != "Coast" || view.Router.NodeGroups[1].Index != 1 || len(view.Router.NodeGroups[1].Members) != 2 || view.Router.NodeGroups[1].Members[0] != 0 || view.Router.NodeGroups[1].Members[1] != 2 {
		t.Fatalf("groups: %+v", view.Router)
	}
	if code := p.execute(panelCommand{Action: "router_use_group", SourceID: "home", SourcePools: []string{"1"}, Revision: 1}); code != "preview" || p.router == nil {
		t.Fatalf("use group: %s", code)
	}
	var prof struct {
		Pools []struct {
			ID, Type, Filter string
			Sources          []string
		} `json:"pools"`
		Fallback string `json:"fallback"`
	}
	if json.Unmarshal(p.router.profile, &prof) != nil || prof.Fallback != "entry" {
		t.Fatalf("profile %s", p.router.profile)
	}
	var auto *struct {
		ID, Type, Filter string
		Sources          []string
	}
	for i := range prof.Pools {
		if prof.Pools[i].Type == "url-test" {
			auto = &prof.Pools[i]
		}
	}
	if auto == nil || auto.Sources[0] != "home" || !strings.Contains(auto.Filter, "Node-A") || !strings.Contains(auto.Filter, "Node-C") || strings.Contains(auto.Filter, "Node-B") {
		t.Fatalf("filter %+v", auto)
	}
	shown, _ := json.Marshal(p.view("preview"))
	if bytes.Contains(shown, []byte("https://")) || bytes.Contains(shown, []byte("SENTINEL")) {
		t.Fatal("preview leaked a URL or token")
	}
}

func TestRouterRuleChainKeepsSubscriptions(t *testing.T) {
	eng := &memEngine{}
	p := testPanel(t, eng, &memNet{})
	doc := manualRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE")
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	if code := p.execute(panelCommand{Action: "router_rule_chain", Revision: 1}); code != "preview" || p.router == nil {
		t.Fatalf("rule chain: %s", code)
	}
	if len(p.router.summary.Sources) != 2 || len(p.router.summary.RuleSets) != 8 || p.router.summary.RuleSets[0].ID != "rk-private" || p.router.summary.RuleSets[1].Format != "text" || p.router.summary.RuleSets[4].Behavior != "ipcidr" || p.router.summary.RuleSets[3].Target != "pool" || p.router.summary.Fallback != "pool" {
		t.Fatalf("chain summary: %+v", p.router.summary)
	}
	raw, _ := json.Marshal(p.view("preview"))
	if bytes.Contains(raw, []byte("https://")) || bytes.Contains(raw, []byte("SENTINEL")) {
		t.Fatal("rule chain preview echoed a URL")
	}
	if !bytes.Contains(p.router.profile, []byte("releases/download/v2026.12.13.1/mihomo-private.mrs")) || bytes.Contains(p.router.profile, []byte("v2026.12.19")) {
		t.Fatal("rule chain is not pinned to the contract release")
	}
}

func TestRouterApplyWhenSourceMarkerMissing(t *testing.T) {
	eng := &memEngine{}
	p := testPanel(t, eng, &memNet{})
	doc := manualRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE")
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	saved, err := p.files.Source(eng.change)
	if err != nil {
		t.Fatal(err)
	}
	saved.Change = strings.Repeat("a", 64)
	if err := p.files.StageSource("", saved); err != nil {
		t.Fatal(err)
	}
	if _, err := p.files.Source(eng.change); err == nil {
		t.Fatal("fixture still has the live source marker")
	}
	if code := p.execute(panelCommand{Action: "router_auto_enable", SourceID: "home", Revision: 1}); code != "preview" || p.router == nil {
		t.Fatalf("auto enable: %s", code)
	}
	confirm = p.router.confirm
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 1}); code != "applied" {
		t.Fatalf("apply with a missing source marker: %s", code)
	}
	if _, err := p.files.Router(eng.change); err != nil {
		t.Fatal("applied router generation missing", err)
	}
	if _, err := p.files.Source(eng.change); err != nil {
		t.Fatal("applied source marker missing", err)
	}
}

// Removing the only remaining subscription must be possible: it stops the core,
// releases the network and clears the saved router profile so the panel returns
// to the empty "add subscription" state instead of trapping the user forever.
func TestRouterSourceRemoveLastClears(t *testing.T) {
	eng := &memEngine{}
	net := &memNet{}
	p := testPanel(t, eng, net)
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, false)
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	// Drop the inline source and its pool references first, leaving one HTTP subscription.
	if code := p.execute(panelCommand{Action: "router_source_remove", SourceID: "home", Revision: 1}); code != "preview" {
		t.Fatalf("remove inline source: %s", code)
	}
	confirm = p.router.confirm
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 1}); code != "applied" {
		t.Fatal(code)
	}
	before := len(net.calls)
	if code := p.execute(panelCommand{Action: "router_source_remove", SourceID: "feed", Revision: 2}); code != "cleared" {
		t.Fatalf("removing the last subscription must clear the profile, got %s", code)
	}
	if _, err := p.files.Router(eng.change); err == nil {
		t.Fatal("saved router profile was not cleared")
	}
	if eng.running {
		t.Fatal("core still running after clearing the last subscription")
	}
	for _, call := range net.calls[before:] {
		if call == "apply" {
			t.Fatal("network rules were not released")
		}
	}
}

func TestRouterStartMemoryGuide(t *testing.T) {
	eng := &memEngine{}
	net := &memNet{}
	p := testPanel(t, eng, net)
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, false)
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	if code := p.execute(panelCommand{Action: "router_stop", Revision: 1}); code != "stopped" {
		t.Fatal(code)
	}
	old := overcommitMemory
	overcommitMemory = func() string { return "2" }
	defer func() { overcommitMemory = old }()
	p.launchFn = func(bool, string) bool { return false }
	if code := p.execute(panelCommand{Action: "router_start", Revision: 1}); code != "engine_memory" {
		t.Fatalf("strict overcommit start = %s", code)
	}
	overcommitMemory = func() string { return "0" }
	if code := p.execute(panelCommand{Action: "router_start", Revision: 1}); code != "engine_failed" {
		t.Fatalf("non-strict start = %s", code)
	}
}

func TestRouterStartStrictMemorySkipsCoreLaunch(t *testing.T) {
	eng := &memEngine{}
	net := &memNet{}
	p := testPanel(t, eng, net)
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, false)
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	if code := p.execute(panelCommand{Action: "router_stop", Revision: 1}); code != "stopped" {
		t.Fatal(code)
	}
	old := overcommitMemory
	overcommitMemory = func() string { return "2" }
	defer func() { overcommitMemory = old }()
	called := false
	p.launchFn = func(bool, string) bool { called = true; return false }
	if code := p.execute(panelCommand{Action: "router_start", Revision: 1}); code != "engine_memory" {
		t.Fatalf("strict overcommit start = %s", code)
	}
	if called {
		t.Fatal("strict overcommit start entered core launch; on device the launch blocks until the RPC budget expires and the page only sees unknown")
	}
}

func TestRouterMemoryFixAction(t *testing.T) {
	eng := &memEngine{}
	net := &memNet{}
	p := testPanel(t, eng, net)
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, false)
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	if code := p.execute(panelCommand{Action: "router_stop", Revision: 1}); code != "stopped" {
		t.Fatal(code)
	}
	oldRead, oldWrite := overcommitMemory, writeOvercommit
	defer func() { overcommitMemory, writeOvercommit = oldRead, oldWrite }()
	val := "2"
	overcommitMemory = func() string { return val }
	writeOvercommit = func() error { val = "1"; return nil }
	if code := p.execute(panelCommand{Action: "router_memory_fix", Revision: 1}); code != "started" || val != "1" {
		t.Fatalf("memory fix start = %s, overcommit %s", code, val)
	}
	if code := p.execute(panelCommand{Action: "router_stop", Revision: 1}); code != "stopped" {
		t.Fatal(code)
	}
	val = "2"
	writeOvercommit = func() error { return fmt.Errorf("denied") }
	if code := p.execute(panelCommand{Action: "router_memory_fix", Revision: 1}); code != "precondition_failed" {
		t.Fatalf("write failure = %s", code)
	}
}

func TestRouterConflictFixAction(t *testing.T) {
	eng := &memEngine{}
	net := &memNet{}
	p := testPanel(t, eng, net)
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, false)
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	if code := p.execute(panelCommand{Action: "router_stop", Revision: 1}); code != "stopped" {
		t.Fatal(code)
	}
	old := nvramExec
	defer func() { nvramExec = old }()
	vals := map[string]string{"wrs_protect_enable": "0", "qos_enable": "0", "bwdpi_enable": "", "fc_disable": "0", "ctf_disable": ""}
	var calls []string
	nvramExec = func(args ...string) (string, error) {
		calls = append(calls, strings.Join(args, " "))
		switch args[0] {
		case "get":
			return vals[args[1]], nil
		case "set":
			kv := strings.SplitN(args[1], "=", 2)
			vals[kv[0]] = kv[1]
			return "", nil
		case "commit":
			return "", nil
		}
		return "", fmt.Errorf("unexpected")
	}
	if code := p.execute(panelCommand{Action: "router_conflict_fix", Revision: 1}); code != "started" {
		t.Fatalf("conflict fix start = %s", code)
	}
	if vals["bwdpi_enable"] != "0" || vals["fc_disable"] != "1" || vals["wrs_protect_enable"] != "0" || vals["qos_enable"] != "0" {
		t.Fatalf("nvram values %v", vals)
	}
	if !strings.Contains(strings.Join(calls, "|"), "commit") {
		t.Fatal("nvram commit not called")
	}
	if code := p.execute(panelCommand{Action: "router_stop", Revision: 1}); code != "stopped" {
		t.Fatal(code)
	}
	nvramExec = func(args ...string) (string, error) {
		if args[0] == "get" {
			return vals[args[1]], nil
		}
		return "", fmt.Errorf("denied")
	}
	if code := p.execute(panelCommand{Action: "router_conflict_fix", Revision: 1}); code != "precondition_failed" {
		t.Fatalf("conflict fix write failure = %s", code)
	}
}

func TestRouterStartRestoresSavedEngineCache(t *testing.T) {
	p := testPanel(t, nil, &memNet{})
	var saved, work string
	old := restoreEngineCache
	restoreEngineCache = func(from, to string) {
		saved, work = from, to
	}
	defer func() { restoreEngineCache = old }()
	p.launchFn = func(bool, string) bool { return false }
	if p.holdCore(false) {
		t.Fatal("launch stub must fail")
	}
	if saved != filepath.Join(p.files.Home, "engine") || work != p.work() {
		t.Fatalf("manual start did not restore the saved engine cache: %q %q", saved, work)
	}
}

func TestRouterPreviewKeepsSavedBootAndApplied(t *testing.T) {
	eng := &memEngine{}
	p := testPanel(t, eng, &memNet{})
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, true)
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	second := bytes.Replace(doc, []byte(`"tolerance":50`), []byte(`"tolerance":80`), 1)
	previewRouter(t, p, second, false, 1)
	raw, _ := json.Marshal(p.view("preview"))
	assertClean(t, "preview view", string(raw))
	var seen panelView
	if json.Unmarshal(raw, &seen) != nil || seen.Router == nil {
		t.Fatal("preview view")
	}
	if !seen.SavedBoot || !seen.SavedApplied || !seen.SavedWired {
		t.Fatalf("preview must keep saved boot/applied/wired: boot=%v applied=%v wired=%v", seen.SavedBoot, seen.SavedApplied, seen.SavedWired)
	}
	if seen.Router.Applied || seen.Router.Wired {
		t.Fatal("preview document must not claim to be applied")
	}
}

func TestAutoSourceNameDerivesStablePrivateID(t *testing.T) {
	const address = "https://worker.example.org/subscribe/secret?token=SENTINEL-DO-NOT-ECHO"
	id, label := autoSourceName(`attachment; filename*=UTF-8''%E6%97%A5%E6%9C%AC%E7%AB%9E%E9%80%9F.yaml`, address)
	if label != "日本竞速" || id == "" {
		t.Fatalf("auto name: id=%q label=%q", id, label)
	}
	if !sourceIDPattern.MatchString(id) {
		t.Fatal("generated id is not a valid source id", id)
	}
	again, same := autoSourceName(`attachment; filename*=UTF-8''%E6%97%A5%E6%9C%AC%E7%AB%9E%E9%80%9F.yaml`, address)
	if again != id || same != label {
		t.Fatal("auto name must be stable")
	}
	if strings.Contains(id, "worker") || strings.Contains(id, "SENTINEL") || strings.Contains(id, "日本") {
		t.Fatal("generated id leaked the subscription name or address", id)
	}
	fallbackID, fallbackLabel := autoSourceName("attachment", address)
	if fallbackLabel != "worker.example.org" || fallbackID == id {
		t.Fatalf("hostname fallback: id=%q label=%q", fallbackID, fallbackLabel)
	}
}

func TestRouterDefaultAutoAddsURLTestOnlyWhenMissing(t *testing.T) {
	doc := []byte(`{"sources":[{"id":"home","type":"http","url":"https://127.0.0.1/sub","interval":3600}],"pools":[{"id":"manual","type":"select","sources":["home"]}],"fallback":"manual"}`)
	var prof routerProfile
	if json.Unmarshal(doc, &prof) != nil {
		t.Fatal("unmarshal")
	}
	next, enabled := routerDefaultAuto(prof, "home")
	if !enabled {
		t.Fatal("a new subscription should get a default url-test pool")
	}
	var pools []map[string]any
	if json.Unmarshal(next.Pools, &pools) != nil || len(pools) != 2 || pools[1]["type"] != "url-test" {
		t.Fatalf("default auto pool: %s", next.Pools)
	}
	if pools[1]["tolerance"] != float64(50) {
		t.Fatalf("default AUTO tolerance = %v, want 50", pools[1]["tolerance"])
	}
	if _, again := routerDefaultAuto(next, "home"); again {
		t.Fatal("an existing url-test pool must not be replaced")
	}
}

func TestRouterDefaultAutoUsesTolerance50(t *testing.T) {
	doc := []byte(`{"sources":[{"id":"home","type":"http","url":"https://127.0.0.1/sub","interval":3600}],"pools":[{"id":"manual","type":"select","sources":["home"]}],"fallback":"manual"}`)
	var prof routerProfile
	if json.Unmarshal(doc, &prof) != nil {
		t.Fatal("unmarshal")
	}
	next, enabled := routerDefaultAuto(prof, "home")
	if !enabled {
		t.Fatal("default AUTO missing")
	}
	if !bytes.Contains(next.Pools, []byte(`"tolerance":50`)) || bytes.Contains(next.Pools, []byte(`"tolerance":0`)) {
		t.Fatalf("default AUTO pools = %s", next.Pools)
	}
	compiled, err := json.Marshal(struct {
		Sources  json.RawMessage `json:"sources"`
		Pools    json.RawMessage `json:"pools"`
		Groups   json.RawMessage `json:"groups"`
		Fallback string          `json:"fallback"`
	}{next.Sources, next.Pools, next.Groups, next.Fallback})
	if err != nil {
		t.Fatal(err)
	}
	profile, _, _, code := prepareRouter(compiled, false)
	if code != "" {
		t.Fatalf("default AUTO compile %s", code)
	}
	bundle, err := coreconfig.Compile(profile, strings.Repeat("ab", 32))
	if err != nil || !bytes.Contains(bundle.Config, []byte(`"tolerance":50`)) {
		t.Fatalf("compiler did not emit tolerance 50: %v %s", err, bundle.Config)
	}
	occupied := []byte(`{"sources":[{"id":"home","type":"http","url":"https://127.0.0.1/sub","interval":3600}],"pools":[{"id":"auto","type":"select","sources":["home"]}],"groups":[{"id":"entry","type":"select","proxies":["auto"]}],"fallback":"entry"}`)
	if json.Unmarshal(occupied, &prof) != nil {
		t.Fatal("occupied unmarshal")
	}
	next, enabled = routerDefaultAuto(prof, "home")
	if !enabled || !bytes.Contains(next.Pools, []byte(`"id":"auto-home"`)) || !bytes.Contains(next.Pools, []byte(`"tolerance":50`)) {
		t.Fatalf("source-specific AUTO pools = %s", next.Pools)
	}
}

func TestRouterRestoreFirewallHonorsBudget(t *testing.T) {
	prev := firewallRestoreBudget
	firewallRestoreBudget = 40 * time.Millisecond
	t.Cleanup(func() { firewallRestoreBudget = prev })
	eng := &memEngine{}
	net := &hangRestoreNet{memNet: memNet{}}
	p := testPanel(t, eng, net)
	confirm := previewRouter(t, p, richRouter("https://127.0.0.1/sub?token=SYNTHETIC-URL", false, false), false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	started := time.Now()
	code := p.restoreFirewall()
	elapsed := time.Since(started)
	if elapsed > 2*time.Second {
		t.Fatalf("restoreFirewall hung for %s", elapsed)
	}
	if code != "network_failed" && code != "network_unavailable" {
		t.Fatalf("timeout code %q, want fail-closed network error", code)
	}
	if code == "restored" || strings.Contains(strings.ToLower(code), "direct") {
		t.Fatalf("timeout fell through to %q", code)
	}
}

type hangRestoreNet struct {
	memNet
}

func (n *hangRestoreNet) Restore(ctx context.Context, _ networkPlan) error {
	n.calls = append(n.calls, "restore")
	<-ctx.Done()
	return ctx.Err()
}

func TestRouterShareParserProtocols(t *testing.T) {
	accepted := []string{
		"ss://YWVzLTI1Ni1nY206cGFzcw==@8.8.8.8:8388#synthetic",
		"trojan://pass@8.8.8.8:443?sni=edge.example",
		"hysteria2://pass@8.8.8.8:443?sni=edge.example",
		"hy2://pass@8.8.8.8:443?sni=edge.example",
		"tuic://11111111-2222-3333-4444-555555555555:pass@8.8.8.8:443?sni=edge.example",
		"vless://11111111-2222-3333-4444-555555555555@8.8.8.8:443?security=tls&type=tcp&sni=edge.example&encryption=none",
		"vmess://eyJ2IjoiMiIsInBzIjoic3ludGhldGljIiwiYWRkIjoiOC44LjguOCIsInBvcnQiOiI0NDMiLCJpZCI6IjExMTExMTExLTIyMjItMzMzMy00NDQ0LTU1NTU1NTU1NTU1NSIsImFpZCI6IjAiLCJzY3kiOiJhdXRvIiwibmV0Ijoid3MiLCJ0eXBlIjoibm9uZSIsImhvc3QiOiJlZGdlLmV4YW1wbGUiLCJwYXRoIjoiL3dzIiwidGxzIjoidGxzIiwic25pIjoiZWRnZS5leGFtcGxlIn0=",
		"vmess://11111111-2222-3333-4444-555555555555@8.8.8.8:443?security=tls&type=ws&path=%2Fws",
		"anytls://pass@8.8.8.8:443?sni=edge.example",
		"vless://11111111-2222-3333-4444-555555555555@8.8.8.8:443?security=tls&type=ws&path=%2Fws&sni=edge.example&encryption=none",
	}
	for i, link := range accepted {
		feed, err := provider.ImportFeed(application.SourceRevision{Source: "home", Revision: 1}, []byte(link))
		if err != nil || feed == nil || feed.Excluded() != 0 || len(feed.Protocol(0)) == 0 {
			t.Fatalf("accepted fixture %d rejected", i)
		}
		node, err := feed.PrivateNode(context.Background(), 0)
		if err != nil || !json.Valid(node) || bytes.Contains(node, []byte("rules")) || bytes.Contains(node, []byte("dns")) {
			t.Fatalf("fixture %d did not produce node-only JSON", i)
		}
		if _, err := makeProfile(node); err != nil {
			t.Fatalf("fixture %d failed compiler preflight", i)
		}
	}
	for i, link := range []string{
		"https://feed.example/sub?token=synthetic",
		"trojan://pass@8.8.8.8:443?insecure=1",
		"mieru://pass@8.8.8.8:443",
		"hysteria://pass@8.8.8.8:443",
		"ssr://synthetic",
		"http://user:pass@127.0.0.1:8080",
		"socks5://user:pass@127.0.0.1:1080",
		"vless://11111111-2222-3333-4444-555555555555@8.8.8.8:443?type=grpc&security=tls",
		"vless://11111111-2222-3333-4444-555555555555@8.8.8.8:443?type=h2&security=tls",
		"vless://11111111-2222-3333-4444-555555555555@8.8.8.8:443?type=httpupgrade&security=tls",
		"vless://11111111-2222-3333-4444-555555555555@8.8.8.8:443?type=xhttp&security=tls",
		"hysteria2://pass@8.8.8.8:443?ports=20000-30000",
		"hysteria2://pass@8.8.8.8:443?realm=synthetic",
		"ss://aes-256-gcm:pass@8.8.8.8:8388?plugin=obfs",
		"trojan://pass@8.8.8.8:443?unknown=synthetic",
	} {
		feed, err := provider.ImportFeed(application.SourceRevision{Source: "home", Revision: 1}, []byte(link))
		if err == nil && feed != nil {
			t.Fatalf("unsupported share fixture %d accepted", i)
		}
	}
}

func TestRouterShareAddProtocolMatrix(t *testing.T) {
	accepted := []string{
		"ss://YWVzLTI1Ni1nY206cGFzcw==@8.8.8.8:8388#synthetic",
		"trojan://pass@8.8.8.8:443?sni=edge.example",
		"hysteria2://pass@8.8.8.8:443?sni=edge.example",
		"hy2://pass@8.8.8.8:443?sni=edge.example",
		"tuic://11111111-2222-3333-4444-555555555555:pass@8.8.8.8:443?sni=edge.example",
		"vless://11111111-2222-3333-4444-555555555555@8.8.8.8:443?security=tls&type=tcp&sni=edge.example&encryption=none",
		"vmess://eyJ2IjoiMiIsInBzIjoic3ludGhldGljIiwiYWRkIjoiOC44LjguOCIsInBvcnQiOiI0NDMiLCJpZCI6IjExMTExMTExLTIyMjItMzMzMy00NDQ0LTU1NTU1NTU1NTU1NSIsImFpZCI6IjAiLCJzY3kiOiJhdXRvIiwibmV0Ijoid3MiLCJ0eXBlIjoibm9uZSIsImhvc3QiOiJlZGdlLmV4YW1wbGUiLCJwYXRoIjoiL3dzIiwidGxzIjoidGxzIiwic25pIjoiZWRnZS5leGFtcGxlIn0=",
		"vmess://11111111-2222-3333-4444-555555555555@8.8.8.8:443?security=tls&type=ws&path=%2Fws",
		"anytls://pass@8.8.8.8:443?sni=edge.example",
		"vless://11111111-2222-3333-4444-555555555555@8.8.8.8:443?security=tls&type=ws&path=%2Fws&sni=edge.example&encryption=none",
	}
	rejected := []string{
		"https://feed.example/sub?token=synthetic",
		"trojan://pass@8.8.8.8:443?insecure=1",
		"mieru://pass@8.8.8.8:443",
		"hysteria://pass@8.8.8.8:443",
		"ssr://synthetic",
		"http://user:pass@127.0.0.1:8080",
		"socks5://user:pass@127.0.0.1:1080",
		"vless://11111111-2222-3333-4444-555555555555@8.8.8.8:443?type=grpc&security=tls",
		"vless://11111111-2222-3333-4444-555555555555@8.8.8.8:443?type=h2&security=tls",
		"vless://11111111-2222-3333-4444-555555555555@8.8.8.8:443?type=httpupgrade&security=tls",
		"vless://11111111-2222-3333-4444-555555555555@8.8.8.8:443?type=xhttp&security=tls",
		"hysteria2://pass@8.8.8.8:443?ports=20000-30000",
		"hysteria2://pass@8.8.8.8:443?realm=synthetic",
		"ss://aes-256-gcm:pass@8.8.8.8:8388?plugin=obfs",
		"trojan://pass@8.8.8.8:443?unknown=synthetic",
		"vless://11111111-2222-3333-4444-555555555555@8.8.8.8:443?security=tls&type=ws&sni=edge.example&encryption=none",
		"vmess://11111111-2222-3333-4444-555555555555@8.8.8.8:443?security=tls&type=ws",
	}
	for i, link := range accepted {
		t.Run(fmt.Sprintf("accept-%d", i), func(t *testing.T) {
			eng := &memEngine{}
			p := testPanel(t, eng, &memNet{})
			confirm := previewRouter(t, p, richRouter("https://127.0.0.1/sub?token=SYNTHETIC-URL", false, false), false, 0)
			if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
				t.Fatal(code)
			}
			if code := p.execute(panelCommand{Action: "router_share_add", ShareLink: link, Revision: 1}); code != "preview" || p.router == nil {
				t.Fatalf("accepted share %d result %s", i, code)
			}
			if bytes.Contains(p.router.profile, []byte(link)) {
				t.Fatal("share link leaked into preview profile")
			}
		})
	}
	for i, link := range rejected {
		t.Run(fmt.Sprintf("reject-%d", i), func(t *testing.T) {
			eng := &memEngine{}
			p := testPanel(t, eng, &memNet{})
			confirm := previewRouter(t, p, richRouter("https://127.0.0.1/sub?token=SYNTHETIC-URL", false, false), false, 0)
			if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
				t.Fatal(code)
			}
			if got := p.execute(panelCommand{Action: "router_share_add", ShareLink: link, Revision: 1}); got != "share_invalid" {
				t.Fatalf("rejected share %d result %s", i, got)
			}
		})
	}
}

func TestRouterShareAddPreservesOnlyOneNodeAndPreviews(t *testing.T) {
	eng := &memEngine{}
	p := testPanel(t, eng, &memNet{})
	confirm := previewRouter(t, p, richRouter("https://127.0.0.1/sub?token=SYNTHETIC-URL", false, false), false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	link := "vless://11111111-2222-3333-4444-555555555555@8.8.8.8:443?security=tls&type=ws&path=%2Fws&sni=edge.example&encryption=none"
	if code := p.execute(panelCommand{Action: "router_share_add", ShareLink: link, Revision: 1}); code != "preview" || p.router == nil {
		t.Fatalf("share preview: %s", code)
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal(p.router.profile, &doc) != nil {
		t.Fatal("preview profile is not JSON")
	}
	var sources []struct {
		ID    string           `json:"id"`
		Type  string           `json:"type"`
		URL   string           `json:"url"`
		Nodes []map[string]any `json:"nodes"`
	}
	if json.Unmarshal(doc["sources"], &sources) != nil {
		t.Fatal("sources missing")
	}
	var found bool
	for _, src := range sources {
		if src.ID == "share" {
			found = true
			if src.Type != "inline" || src.URL != "" || len(src.Nodes) != 1 || src.Nodes[0]["name"] != "share-node" || src.Nodes[0]["type"] != "vless" {
				t.Fatalf("share source leaked non-node content: %#v", src)
			}
		}
	}
	if !found || !bytes.Contains(p.router.profile, []byte(`"rules"`)) || !bytes.Contains(p.router.profile, []byte(`"dns"`)) {
		t.Fatal("share was not added while preserving router profile")
	}
	for _, rejected := range []string{
		"https://feed.example/sub?token=synthetic",
		"ss://a@8.8.8.8:8388\ntrojan://b@8.8.8.8:443",
		"proxies:\n  - name: synthetic\n    type: trojan\nrules: []\ndns: {}",
		"trojan://pass@8.8.8.8:443?insecure=1",
		"mieru://pass@8.8.8.8:443",
	} {
		if got := p.execute(panelCommand{Action: "router_share_add", ShareLink: rejected, Revision: 1}); got != "share_invalid" {
			t.Fatalf("reject result %s", got)
		}
	}
}

func TestRouterSourceUpdateURLPreservesIdentityAndPreviews(t *testing.T) {
	eng := &memEngine{}
	net := &memNet{}
	p := testPanel(t, eng, net)
	const oldURL = "https://old.example/sub?token=SENTINEL-OLD-URL"
	doc := richRouter(oldURL, false, false)
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	if code := p.execute(panelCommand{Action: "router_source_rename", SourceID: "feed", SourceName: "Tokyo East", Revision: 1}); code != "preview" {
		t.Fatalf("rename before update: %s", code)
	}
	confirm = p.router.confirm
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 1}); code != "applied" {
		t.Fatal(code)
	}

	// Real validation via default routerSourceFetch: unknown/inline sources, SSRF, and unconsented HTTP fail closed.
	if code := p.execute(panelCommand{Action: "router_source_update_url", SourceID: "missing", SourceURL: "https://8.8.8.8/sub", Revision: 2}); code != "router_source" {
		t.Fatalf("unknown source: %s", code)
	}
	if code := p.execute(panelCommand{Action: "router_source_update_url", SourceID: "home", SourceURL: "https://8.8.8.8/sub", Revision: 2}); code != "router_source" {
		t.Fatalf("inline source must be rejected: %s", code)
	}
	if code := p.execute(panelCommand{Action: "router_source_update_url", SourceID: "feed", SourceURL: "http://8.8.8.8/sub?token=SENTINEL-PLAIN", Revision: 2}); code != "http_denied" {
		t.Fatalf("plain http without AllowHTTP: %s", code)
	}
	if code := p.execute(panelCommand{Action: "router_source_update_url", SourceID: "feed", SourceURL: "http://192.168.1.1/sub?token=SENTINEL-SSRF", AllowHTTP: true, Revision: 2}); code != "feed_address" {
		t.Fatalf("private IP SSRF check: %s", code)
	}
	if code := p.execute(panelCommand{Action: "router_source_update_url", SourceID: "feed", SourceURL: "https://127.0.0.1/sub?token=SENTINEL-LOOPBACK", Revision: 2}); code != "feed_address" {
		t.Fatalf("loopback SSRF check: %s", code)
	}
	if code := p.execute(panelCommand{Action: "router_source_update_url", SourceID: "feed", SourceURL: "ftp://8.8.8.8/sub", Revision: 2}); code != "feed_address" {
		t.Fatalf("non-http scheme: %s", code)
	}

	origFetch := routerSourceFetch
	t.Cleanup(func() { routerSourceFetch = origFetch })

	// Fetch failure returns specific feed_* error and leaves saved URL, active profile, and running core untouched.
	routerSourceFetch = func(p *panel, c panelCommand) error {
		p.problem = provider.FeedDenied
		return application.ErrUnavailableCatalog
	}
	if code := p.execute(panelCommand{Action: "router_source_update_url", SourceID: "feed", SourceURL: "https://denied.example/sub?token=SENTINEL-DENIED", Revision: 2}); code != "feed_denied" {
		t.Fatalf("fetch failure code = %s, want feed_denied", code)
	}
	if p.router != nil || !eng.running {
		t.Fatalf("fetch failure mutated draft or core: router=%v running=%v", p.router != nil, eng.running)
	}
	rec, err := p.files.Router(eng.change)
	if err != nil || !bytes.Contains(rec.Profile, []byte(oldURL)) || bytes.Contains(rec.Profile, []byte("SENTINEL-DENIED")) {
		t.Fatal("fetch failure altered saved source URL")
	}

	// Successful HTTPS update preserves id, label, userNamed, interval, pools, groups, and AUTO state, and requires router_apply.
	const newHTTPS = "https://new.example/sub?token=SENTINEL-NEW&flag=1"
	var gotFetch panelCommand
	routerSourceFetch = func(p *panel, c panelCommand) error {
		gotFetch = c
		return nil
	}
	if code := p.execute(panelCommand{Action: "router_source_update_url", SourceID: "feed", SourceURL: newHTTPS, Revision: 1}); code != "conflict" {
		t.Fatalf("stale revision must return conflict, got %s", code)
	}
	if code := p.execute(panelCommand{Action: "router_source_update_url", SourceID: "feed", SourceURL: newHTTPS, Revision: 2}); code != "preview" || p.router == nil {
		t.Fatalf("https url update preview: %s", code)
	}
	if gotFetch.Link != newHTTPS || gotFetch.AllowHTTP {
		t.Fatalf("fetch call mismatch: link=%q allowHTTP=%v", gotFetch.Link, gotFetch.AllowHTTP)
	}
	if len(p.router.summary.Sources) != 2 || p.router.summary.Sources[1].ID != "feed" || p.router.summary.Sources[1].Label != "Tokyo East" || !p.router.summary.Sources[1].UserNamed {
		t.Fatalf("preview did not preserve source identity/label: %+v", p.router.summary.Sources)
	}
	if len(p.router.summary.Pools) != 2 || len(p.router.summary.Pools[0].Sources) != 2 || p.router.summary.Pools[1].Type != "url-test" || len(p.router.summary.Pools[1].Sources) != 1 || p.router.summary.Pools[1].Sources[0] != "feed" {
		t.Fatalf("preview altered pools/AUTO membership: %+v", p.router.summary.Pools)
	}
	if len(p.router.summary.Groups) != 1 || p.router.summary.Groups[0] != "ENTRY" || p.router.summary.Fallback != "ENTRY" {
		t.Fatalf("preview altered groups/fallback: %+v", p.router.summary)
	}
	// Before router_apply, saved profile still holds old URL.
	rec, err = p.files.Router(eng.change)
	if err != nil || !bytes.Contains(rec.Profile, []byte(oldURL)) || bytes.Contains(rec.Profile, []byte("SENTINEL-NEW")) {
		t.Fatal("saved profile changed before router_apply confirmation")
	}
	// Stale/wrong confirm must be rejected without applying.
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: "wrong-confirm", Revision: 2}); code != "expired" {
		t.Fatalf("wrong confirm must return expired, got %s", code)
	}
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: p.router.confirm, Revision: 2}); code != "applied" {
		t.Fatalf("apply https url update: %s", code)
	}
	rec, err = p.files.Router(eng.change)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		AllowInsecureHTTP bool `json:"allowInsecureHTTP"`
		Sources           []struct {
			ID        string `json:"id"`
			Type      string `json:"type"`
			URL       string `json:"url"`
			Label     string `json:"label"`
			UserNamed bool   `json:"userNamed"`
			Interval  int    `json:"interval"`
		} `json:"sources"`
		Pools []struct {
			ID      string   `json:"id"`
			Type    string   `json:"type"`
			Sources []string `json:"sources"`
		} `json:"pools"`
		Groups []struct {
			ID string `json:"id"`
		} `json:"groups"`
		Fallback string `json:"fallback"`
	}
	if json.Unmarshal(rec.Profile, &saved) != nil {
		t.Fatal("saved profile unmarshal")
	}
	if saved.AllowInsecureHTTP || len(saved.Sources) != 2 || saved.Sources[1].ID != "feed" || saved.Sources[1].URL != newHTTPS || saved.Sources[1].Label != "Tokyo East" || !saved.Sources[1].UserNamed || saved.Sources[1].Interval != 3600 {
		t.Fatalf("saved source did not preserve fields or update url: %+v", saved)
	}
	if len(saved.Pools) != 2 || len(saved.Pools[0].Sources) != 2 || saved.Pools[1].Type != "url-test" || len(saved.Pools[1].Sources) != 1 || saved.Pools[1].Sources[0] != "feed" || len(saved.Groups) != 1 || saved.Groups[0].ID != "ENTRY" || saved.Fallback != "ENTRY" {
		t.Fatalf("saved pools/groups/fallback changed: %+v", saved)
	}

	// Plain HTTP update requires AllowHTTP: true, sets allowInsecureHTTP, and keeps identity.
	const newHTTP = "http://plain.example/sub?token=SENTINEL-HTTP"
	if code := p.execute(panelCommand{Action: "router_source_update_url", SourceID: "feed", SourceURL: newHTTP, Revision: 3}); code != "http_denied" {
		t.Fatalf("plain http without consent: %s", code)
	}
	if code := p.execute(panelCommand{Action: "router_source_update_url", SourceID: "feed", SourceURL: newHTTP, AllowHTTP: true, Revision: 3}); code != "preview" || p.router == nil {
		t.Fatalf("plain http with AllowHTTP=true: %s", code)
	}
	if !gotFetch.AllowHTTP || !p.router.summary.HTTP {
		t.Fatalf("plain http flags: fetchAllow=%v summaryHTTP=%v", gotFetch.AllowHTTP, p.router.summary.HTTP)
	}
	previewJSON, _ := json.Marshal(p.view("preview"))
	assertClean(t, "url update preview view", string(previewJSON))
	for _, secret := range []string{"SENTINEL", "old.example", "new.example", "plain.example", "denied.example", "token="} {
		if bytes.Contains(previewJSON, []byte(secret)) {
			t.Fatalf("preview view leaked %q", secret)
		}
	}
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: p.router.confirm, Revision: 3}); code != "applied" {
		t.Fatalf("apply plain http update: %s", code)
	}
	statusJSON, _ := json.Marshal(p.view("idle"))
	assertClean(t, "url update status view", string(statusJSON))
	for _, secret := range []string{"SENTINEL", "old.example", "new.example", "plain.example", "denied.example", "token="} {
		if bytes.Contains(statusJSON, []byte(secret)) {
			t.Fatalf("status/events leaked %q", secret)
		}
	}

	// Wire-level allowlist in center_linux.go rejects malformed/extra fields and accepts valid update command.
	svc := service{p: p, code: "idle"}
	op := strings.Repeat("a", 32)
	for i, bad := range []string{
		fmt.Sprintf(`{"Action":"router_source_update_url","Operation":%q,"SourceURL":"https://a.example/s"}`, op),
		fmt.Sprintf(`{"Action":"router_source_update_url","Operation":%q,"SourceID":"feed"}`, op),
		fmt.Sprintf(`{"Action":"router_source_update_url","Operation":%q,"SourceID":"feed","SourceURL":"https://a.example/s","SourceName":"bad"}`, op),
		fmt.Sprintf(`{"Action":"router_source_update_url","Operation":%q,"SourceID":"feed","SourceURL":"https://a.example/s","ShareLink":"ss://x"}`, op),
		fmt.Sprintf(`{"Action":"router_source_update_url","Operation":%q,"SourceID":"feed","SourceURL":"https://a.example/s","Link":"https://x.example/s"}`, op),
		fmt.Sprintf(`{"Action":"router_source_update_url","Operation":%q,"SourceID":"feed","SourceURL":"https://a.example/s","SourceInterval":3600}`, op),
		fmt.Sprintf(`{"Action":"router_source_update_url","Operation":%q,"SourceID":"feed","SourceURL":"https://a.example/s","SourcePools":["manual"]}`, op),
		fmt.Sprintf(`{"Action":"router_source_update_url","Operation":%q,"SourceID":"feed","SourceURL":"https://a.example/s","Confirm":"c"}`, op),
		fmt.Sprintf(`{"Action":"router_source_update_url","Operation":%q,"SourceID":"feed","SourceURL":"https://a.example/s","Index":1}`, op),
	} {
		if out, _ := svc.request([]byte(bad)); out != nil {
			t.Fatalf("wire allowlist case %d accepted: %s", i, out)
		}
	}
	validWire := fmt.Sprintf(`{"Action":"router_source_update_url","Operation":%q,"Revision":4,"SourceID":"feed","SourceURL":"https://wire.example/sub?token=SENTINEL-WIRE","AllowHTTP":true}`, op)
	out, _ := svc.request([]byte(validWire))
	if out == nil || !bytes.Contains(out, []byte(`"Code":"working"`)) {
		t.Fatalf("valid wire request rejected: %s", out)
	}
	if svc.job != nil {
		if code := <-svc.job; code != "preview" {
			t.Fatalf("wire job result = %s", code)
		}
		if p.router == nil || p.router.summary.HTTP {
			t.Fatalf("upgrading back to https must clear allowInsecureHTTP: %+v", p.router)
		}
	}
}

func TestRouterPrivacyHardenUpgradesDNSAndGuardPreservingSources(t *testing.T) {
	eng := &memEngine{}
	p := testPanel(t, eng, &memNet{})
	const feedURL = "https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE"
	doc := richRouter(feedURL, false, true)
	oldDNS := []byte(`"dns":{"enable":true,"listen":"127.0.0.1:23453","defaultNameserver":["203.0.113.50"],"nameserver":["203.0.113.50"]}`)
	newDNS := []byte(`"dns":{"enable":true,"listen":"192.168.50.1:23453","enhancedMode":"redir-host","respectRules":false,"defaultNameserver":["udp://1.1.1.1:53"],"nameserver":["udp://1.1.1.1:53"],"directNameserver":["udp://9.9.9.9:53"]}`)
	if !bytes.Contains(doc, oldDNS) {
		t.Fatal("richRouter dns fixture changed")
	}
	doc = bytes.Replace(doc, oldDNS, newDNS, 1)
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	saved, err := p.files.Router(eng.change)
	if err != nil {
		t.Fatal(err)
	}
	before, code := summarize(saved.Profile)
	if code != "" || before.DNSEnhancedMode != "redir-host" || before.DNSEncrypted || before.DNSRespectRules || before.PrivacyGuard {
		t.Fatalf("starting summary %+v %s", before, code)
	}

	for _, extra := range []panelCommand{
		{Action: "router_privacy_harden", SourceID: "feed", Revision: 1},
		{Action: "router_privacy_harden", SourceURL: "https://example.invalid/sub", Revision: 1},
		{Action: "router_privacy_harden", SourceName: "bad", Revision: 1},
		{Action: "router_privacy_harden", ShareLink: "ss://x", Revision: 1},
		{Action: "router_privacy_harden", Link: "https://example.invalid/sub", Revision: 1},
		{Action: "router_privacy_harden", AllowHTTP: true, Revision: 1},
		{Action: "router_privacy_harden", SourceInterval: 3600, Revision: 1},
		{Action: "router_privacy_harden", SourcePools: []string{"manual"}, Revision: 1},
		{Action: "router_privacy_harden", Confirm: "c", Revision: 1},
		{Action: "router_privacy_harden", Index: 1, Revision: 1},
		{Action: "router_privacy_harden", ObserveGroup: "ENTRY", Revision: 1},
		{Action: "router_privacy_harden", Data: []byte(`{}`), Revision: 1},
	} {
		if got := p.execute(extra); got != "router_rejected" {
			t.Fatalf("extra field accepted: %+v -> %s", extra, got)
		}
	}

	if code := p.execute(panelCommand{Action: "router_privacy_harden", Revision: 1}); code != "preview" || p.router == nil {
		t.Fatalf("harden preview: %s", code)
	}
	sum := p.router.summary
	if sum.DNSEnhancedMode != "fake-ip" || !sum.DNSEncrypted || !sum.DNSRespectRules || !sum.PrivacyGuard {
		t.Fatalf("harden summary %+v", sum)
	}
	if sum.DNSHost != "192.168.50.1" || sum.DNSPort != 23453 {
		t.Fatalf("listen not preserved: %s:%d", sum.DNSHost, sum.DNSPort)
	}
	previewJSON, _ := json.Marshal(p.view("preview"))
	assertClean(t, "harden preview", string(previewJSON))
	for _, secret := range []string{"tls://", "udp://", "1.1.1.1", "8.8.8.8", "9.9.9.9", "SENTINEL", feedURL} {
		if bytes.Contains(previewJSON, []byte(secret)) {
			t.Fatalf("preview leaked %q", secret)
		}
	}

	if code := p.execute(panelCommand{Action: "router_apply", Confirm: p.router.confirm, Revision: 1}); code != "applied" {
		t.Fatal(code)
	}
	rec, err := p.files.Router(eng.change)
	if err != nil {
		t.Fatal(err)
	}
	var savedProf routerProfile
	if json.Unmarshal(rec.Profile, &savedProf) != nil || !savedProf.PrivacyGuard {
		t.Fatal("saved profile dropped privacyGuard")
	}
	if !bytes.Contains(rec.Profile, []byte(`"id":"home"`)) || !bytes.Contains(rec.Profile, []byte(`"id":"feed"`)) || !bytes.Contains(rec.Profile, []byte(`"id":"manual"`)) || !bytes.Contains(rec.Profile, []byte(`"id":"ENTRY"`)) || !bytes.Contains(rec.Profile, []byte(`"fallback":"ENTRY"`)) || !bytes.Contains(rec.Profile, []byte(`"redirPort":17990`)) || !bytes.Contains(rec.Profile, []byte(`"listen":"192.168.50.1:23453"`)) || !bytes.Contains(rec.Profile, []byte(`"directNameserver":["udp://9.9.9.9:53"]`)) || !bytes.Contains(rec.Profile, []byte(`"enhancedMode":"fake-ip"`)) || !bytes.Contains(rec.Profile, []byte(`"tls://1.1.1.1:853"`)) {
		t.Fatalf("saved profile lost sources, pools, groups, rules, listen, or hardened dns: %s", rec.Profile)
	}
	statusJSON, _ := json.Marshal(p.view("idle"))
	assertClean(t, "harden status", string(statusJSON))
	for _, secret := range []string{"tls://", "udp://", "1.1.1.1", "8.8.8.8", "9.9.9.9", "SENTINEL", feedURL} {
		if bytes.Contains(statusJSON, []byte(secret)) {
			t.Fatalf("status/events leaked %q", secret)
		}
	}
	after, code := summarize(rec.Profile)
	if code != "" || after.DNSEnhancedMode != "fake-ip" || !after.DNSEncrypted || !after.DNSRespectRules || !after.PrivacyGuard {
		t.Fatalf("applied summary %+v %s", after, code)
	}

	if code := p.execute(panelCommand{Action: "router_source_rename", SourceID: "feed", SourceName: "Tokyo East", Revision: 2}); code != "preview" || p.router == nil || !p.router.summary.PrivacyGuard {
		t.Fatalf("rename dropped privacyGuard: %s %+v", code, p.router)
	}
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: p.router.confirm, Revision: 2}); code != "applied" {
		t.Fatal(code)
	}
	rec, err = p.files.Router(eng.change)
	if err != nil || !bytes.Contains(rec.Profile, []byte(`"privacyGuard":true`)) {
		t.Fatal("rename apply dropped privacyGuard")
	}

	if code := p.execute(panelCommand{Action: "router_use_source", SourceID: "home", SourcePools: []string{"feed"}, Revision: 3}); code != "preview" || p.router == nil || !p.router.summary.PrivacyGuard {
		t.Fatalf("use source dropped privacyGuard: %s %+v", code, p.router)
	}
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: p.router.confirm, Revision: 3}); code != "applied" {
		t.Fatal(code)
	}
	rec, err = p.files.Router(eng.change)
	if err != nil || !bytes.Contains(rec.Profile, []byte(`"privacyGuard":true`)) {
		t.Fatal("use source apply dropped privacyGuard")
	}

	var stripped map[string]json.RawMessage
	if json.Unmarshal(rec.Profile, &stripped) != nil {
		t.Fatal("saved profile")
	}
	delete(stripped, "privacyGuard")
	delete(stripped, "version")
	delete(stripped, "mode")
	delete(stripped, "mixedPort")
	delete(stripped, "controllerPort")
	form, err := json.Marshal(stripped)
	if err != nil {
		t.Fatal(err)
	}
	if code := p.execute(panelCommand{Action: "router_preview", Data: form, Revision: 4}); code == "unchanged" {
		rec, err = p.files.Router(eng.change)
		if err != nil || !bytes.Contains(rec.Profile, []byte(`"privacyGuard":true`)) {
			t.Fatal("form preview dropped privacyGuard")
		}
	} else if code != "preview" || p.router == nil || !p.router.summary.PrivacyGuard {
		t.Fatalf("form preview dropped privacyGuard: %s", code)
	}

	svc := service{p: p, code: "idle"}
	op := strings.Repeat("b", 32)
	for i, bad := range []string{
		fmt.Sprintf(`{"Action":"router_privacy_harden","Operation":%q,"SourceID":"feed"}`, op),
		fmt.Sprintf(`{"Action":"router_privacy_harden","Operation":%q,"SourceURL":"https://a.example/s"}`, op),
		fmt.Sprintf(`{"Action":"router_privacy_harden","Operation":%q,"AllowHTTP":true}`, op),
		fmt.Sprintf(`{"Action":"router_privacy_harden","Operation":%q,"Confirm":"c"}`, op),
		fmt.Sprintf(`{"Action":"router_privacy_harden","Operation":%q,"Index":1}`, op),
	} {
		if out, _ := svc.request([]byte(bad)); out != nil {
			t.Fatalf("wire allowlist case %d accepted: %s", i, out)
		}
	}
}

func TestRouterPreviewNullDataAfterPrivacyHardenRejected(t *testing.T) {
	eng := &memEngine{}
	p := testPanel(t, eng, &memNet{})
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, true)
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	if code := p.execute(panelCommand{Action: "router_privacy_harden", Revision: 1}); code != "preview" || p.router == nil {
		t.Fatalf("harden preview: %s", code)
	}
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: p.router.confirm, Revision: 1}); code != "applied" {
		t.Fatal(code)
	}
	if code := p.execute(panelCommand{Action: "router_preview", Data: []byte("null"), Revision: 2}); code != "router_rejected" {
		t.Fatalf("null preview after harden: %s", code)
	}
}

func TestRouterPrivacyHardenLoopbackDisabledDNSKeepsLoopbackListen(t *testing.T) {
	oldDNS := []byte(`"dns":{"enable":true,"listen":"127.0.0.1:23453","defaultNameserver":["203.0.113.50"],"nameserver":["203.0.113.50"]}`)
	for _, tc := range []struct {
		name string
		dns  []byte
	}{
		{name: "disabled", dns: []byte(`"dns":{"enable":false}`)},
		{name: "enabled-omitted-listen", dns: []byte(`"dns":{"enable":true,"defaultNameserver":["203.0.113.50"],"nameserver":["203.0.113.50"]}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := &memEngine{}
			p := testPanel(t, eng, &memNet{})
			doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, true)
			if !bytes.Contains(doc, oldDNS) {
				t.Fatal("richRouter dns fixture changed")
			}
			doc = bytes.Replace(doc, oldDNS, tc.dns, 1)
			confirm := previewRouter(t, p, doc, false, 0)
			if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
				t.Fatal(code)
			}
			if code := p.execute(panelCommand{Action: "router_privacy_harden", Revision: 1}); code != "preview" || p.router == nil {
				t.Fatalf("harden preview: %s", code)
			}
			if p.router.summary.DNSHost != "127.0.0.1" || p.router.summary.DNSPort != 23453 {
				t.Fatalf("loopback listen = %s:%d", p.router.summary.DNSHost, p.router.summary.DNSPort)
			}
		})
	}
}
