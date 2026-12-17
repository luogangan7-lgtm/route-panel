//go:build routepanel_center && routepanel_router && !routepanel_trial

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/center"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/coreconfig"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/standalone"
)

func assertClean(t *testing.T, label, text string) {
	t.Helper()
	for _, needle := range []string{"TOPSECRET", "hidden.example", "203.0.113.50", "iptables"} {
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
		flags, routerNode("n1", "TOPSECRET-NODE"), httpURL))
}

type memEngine struct {
	rev, n            uint64
	change, pending   string
	running, rollback bool
	conflict          bool
	current, previous []byte
	calls             []string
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
		if m.rev == 0 {
			return m.reply("conflict"), nil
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
	calls []string
	plans []networkPlan
	fail  string
}

func (n *memNet) Apply(_ context.Context, plan networkPlan) error {
	n.calls = append(n.calls, "apply")
	n.plans = append(n.plans, plan)
	if n.fail == "apply" {
		return fmt.Errorf("iptables: TOPSECRET")
	}
	return nil
}

func (n *memNet) Cleanup(context.Context) error {
	n.calls = append(n.calls, "cleanup")
	if n.fail == "cleanup" {
		return errNetworkUnavailable
	}
	return nil
}

func (n *memNet) SetBoot(context.Context, bool) error {
	n.calls = append(n.calls, "boot")
	if n.fail == "boot" {
		return fmt.Errorf("jffs write")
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
	doc := richRouter("https://127.0.0.1/sub?token=TOPSECRET-URL", false, false)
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
	raw, _ := json.Marshal(pub)
	assertClean(t, "summary", string(raw))
	bundle, err := coreconfig.Compile(profile, strings.Repeat("ab", 32))
	if err != nil || !bytes.Contains(bundle.Config, []byte("203.0.113.50")) || !bytes.Contains(bundle.Config, []byte("TOPSECRET-NODE")) {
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
	secret := "http://hidden.example/feed?token=TOPSECRET-HTTP"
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
	if !bytes.Contains(profile, []byte("TOPSECRET-HTTP")) {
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
	doc := richRouter("https://127.0.0.1/sub?token=TOPSECRET-URL", false, false)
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
	if eng.rev != 1 || eng.change != confirm || !eng.running || strings.Join(net.calls, ",") != "cleanup,apply" {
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
	if err != nil || rerr != nil || info.Mode().Perm() != 0600 || !bytes.Contains(body, []byte("TOPSECRET-NODE")) || !bytes.Contains(body, []byte("TOPSECRET-URL")) {
		t.Fatal("private router file")
	}
	second := richRouter("https://127.0.0.1/sub?token=TOPSECRET-URL", false, false)
	second = bytes.Replace(second, []byte(`"tolerance":50`), []byte(`"tolerance":80`), 1)
	confirm = previewRouter(t, p, second, false, 1)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 1}); code != "applied" || eng.rev != 2 {
		t.Fatal("switch", code, eng.rev)
	}
	if strings.Join(net.calls, ",") != "cleanup,apply,cleanup,apply" {
		t.Fatal("switch network", net.calls)
	}
	if code := p.execute(panelCommand{Action: "router_stop", Revision: 2}); code != "stopped" || eng.running {
		t.Fatal("stop", code)
	}
	if strings.Join(net.calls, ",") != "cleanup,apply,cleanup,apply,cleanup" {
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
	if net.calls[len(net.calls)-2] != "cleanup" || net.calls[len(net.calls)-1] != "apply" {
		t.Fatal("rollback network", net.calls)
	}
	plan := net.plans[len(net.plans)-1]
	if plan.Redir != 17990 || plan.Tproxy != 17991 || plan.Mixed != routerMixed || plan.Controller != routerController || plan.AllowLan || plan.Tun || !plan.DNS || plan.Bind != "127.0.0.1" {
		t.Fatal("network plan")
	}
}

func TestRouterNetworkFailure(t *testing.T) {
	eng := &memEngine{}
	net := &memNet{fail: "apply"}
	p := testPanel(t, eng, net)
	doc := richRouter("https://127.0.0.1/sub?token=TOPSECRET-URL", false, false)
	confirm := previewRouter(t, p, doc, false, 0)
	code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0})
	if code != "network_failed" || eng.running || eng.calls[len(eng.calls)-1] != "stop" {
		t.Fatal(code, eng.running, eng.calls)
	}
	assertClean(t, "network failure", code)
	if strings.Join(net.calls, ",") != "cleanup,apply,cleanup" {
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

func TestRouterBoot(t *testing.T) {
	eng := &memEngine{}
	net := &memNet{}
	p := testPanel(t, eng, net)
	doc := richRouter("https://127.0.0.1/sub?token=TOPSECRET-URL", false, true)
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" || strings.Join(net.calls, ",") != "cleanup,apply,boot" {
		t.Fatal(code, net.calls)
	}
	eng = &memEngine{}
	net = &memNet{fail: "boot"}
	p = testPanel(t, eng, net)
	confirm = previewRouter(t, p, doc, false, 0)
	code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0})
	if code != "network_failed" || eng.running || !strings.Contains(strings.Join(net.calls, ","), "boot") {
		t.Fatal(code, net.calls, eng.running)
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
	if net.calls[len(net.calls)-1] != "cleanup" {
		t.Fatal("rollback to loopback left router rules")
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

func sha256Of(doc []byte) string {
	sum := sha256.Sum256(doc)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
