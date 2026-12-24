//go:build routepanel_center && routepanel_router && !routepanel_trial

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/center"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/routernet"
)

func TestRouterDNSListen(t *testing.T) {
	doc := richRouter("https://127.0.0.1/sub?token=TOPSECRET-URL", false, false)
	doc = bytes.Replace(doc, []byte(`"allowLan":false,"bindAddress":"127.0.0.1"`), []byte(`"allowLan":true,"bindAddress":"0.0.0.0"`), 1)
	doc = bytes.Replace(doc, []byte(`"listen":"127.0.0.1:23453"`), []byte(`"listen":"192.168.50.1:23453"`), 1)
	profile, pub, _, code := prepareRouter(doc, false)
	if code != "" || !pub.DNS || pub.DNSHost != "192.168.50.1" || pub.DNSPort != 23453 || pub.Listen == nil || !pub.Listen.AllowLan {
		t.Fatal(code, pub.DNSHost, pub.DNSPort)
	}
	view, err := json.Marshal(pub)
	if err != nil {
		t.Fatal(err)
	}
	assertClean(t, "lan dns", string(view))
	plan := planFrom(pub, 3, "confirm")
	if plan.DNSHost != "192.168.50.1" || plan.DNSPort != 23453 || !plan.AllowLan || plan.Redir != 17990 || plan.Tproxy != 17991 {
		t.Fatal(plan)
	}
	omitted := bytes.Replace(doc, []byte(`,"listen":"192.168.50.1:23453"`), nil, 1)
	if _, pub, _, code = prepareRouter(omitted, false); code != "" || pub.DNSHost != defaultDNSHost || pub.DNSPort != defaultDNSPort {
		t.Fatal("default listen", code, pub.DNSHost, pub.DNSPort)
	}
	bad := bytes.Replace(profile, []byte("192.168.50.1:23453"), []byte("8.8.8.8:53"), 1)
	if _, code := summarize(bad); code != "router_rejected" {
		t.Fatal(code)
	}
	if _, _, ok := parseDNSListen("127.0.0.1:02345"); ok {
		t.Fatal("leading zero")
	}
}

func TestRouterNetworkApply(t *testing.T) {
	run := newScript()
	net := testNet(t, run, lanStore())
	plan := fullPlan()
	if err := net.Apply(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	if !sawArgv(run.snapshot(), "ipset", "create") {
		t.Fatal("full takeover did not install")
	}
	if sawArgv(run.snapshot(), "nvram", "get") {
		t.Fatal("injected lan still read nvram")
	}
	marker := filepath.Join(net.dir, "routepanel.marker")
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("marker", err)
	}
	before := len(run.snapshot())
	if err := net.Cleanup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("cleanup left the marker")
	}
	if len(run.snapshot()) < before {
		t.Fatal("cleanup recorded no commands")
	}
	run.failAt = 0
	run.calls = nil
	if err := net.Apply(context.Background(), plan); err == nil || err.Error() != "network_unavailable" || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("failed probe left a marker")
	}
}

func TestRouterNetworkRejects(t *testing.T) {
	cases := []struct {
		name  string
		plan  networkPlan
		store routernet.Store
		want  string
	}{
		{name: "tun", plan: with(fullPlan(), func(p *networkPlan) { p.Tun = true }), want: "network_failed"},
		{name: "loopback", plan: with(fullPlan(), func(p *networkPlan) {
			p.AllowLan, p.Bind, p.DNSHost = false, "127.0.0.1", "127.0.0.1"
		})},
		{name: "ports off", plan: with(fullPlan(), func(p *networkPlan) { p.Redir, p.Tproxy = 0, 0 })},
		{name: "only redir", plan: with(fullPlan(), func(p *networkPlan) { p.Tproxy = 0 }), want: "network_failed"},
		{name: "only tproxy", plan: with(fullPlan(), func(p *networkPlan) { p.Redir = 0 }), want: "network_failed"},
		{name: "dns off", plan: with(fullPlan(), func(p *networkPlan) { p.DNS = false }), want: "network_failed"},
		{name: "dns loopback", plan: with(fullPlan(), func(p *networkPlan) { p.DNSHost = "127.0.0.1" }), want: "network_failed"},
		{name: "other private", plan: with(fullPlan(), func(p *networkPlan) { p.DNSHost = "10.1.1.1" }), want: "network_failed"},
		{name: "port clash", plan: with(fullPlan(), func(p *networkPlan) { p.Redir = p.Tproxy }), want: "network_failed"},
		{name: "controller clash", plan: with(fullPlan(), func(p *networkPlan) { p.DNSPort = routerController }), want: "network_failed"},
		{name: "high port", plan: with(fullPlan(), func(p *networkPlan) { p.Redir = 70000 }), want: "network_failed"},
		{name: "bind loopback", plan: with(fullPlan(), func(p *networkPlan) { p.Bind = "127.0.0.1" }), want: "network_failed"},
		{name: "nvram", plan: fullPlan(), store: fixedStore{fail: true}, want: "network_unavailable"},
		{name: "bad mask", plan: fullPlan(), store: fixedStore{values: map[string]string{
			"lan_ifname": "br0", "lan_ipaddr": "192.168.50.1", "lan_netmask": "255.255.255.255",
		}}, want: "network_failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := tc.store
			if store == nil {
				store = lanStore()
			}
			run := newScript()
			net := testNet(t, run, store)
			err := net.Apply(context.Background(), tc.plan)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || err.Error() != tc.want || strings.Contains(err.Error(), "SECRETTOKEN") {
				t.Fatal(err)
			}
			if sawArgv(run.snapshot(), "ipset", "create") {
				t.Fatal("rejection installed rules")
			}
			if _, err := os.Stat(filepath.Join(net.dir, "routepanel.marker")); !os.IsNotExist(err) {
				t.Fatal("rejection left a marker")
			}
		})
	}
}

func TestRouterNetworkBoot(t *testing.T) {
	run := newScript()
	net := testNet(t, run, lanStore())
	original := []byte("echo keep\n")
	path := filepath.Join(net.bootRoot, "jffs", "scripts", "services-start")
	helper := filepath.Join(net.bootRoot, "jffs", "scripts", "routepanel.boot")
	if err := net.SetBoot(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.HasPrefix(got, original) || bytes.Count(got, []byte("# RP-ROUTEPANEL-BEGIN\n")) != 1 {
		t.Fatalf("%s %v", got, err)
	}
	body, err := os.ReadFile(helper)
	info, serr := os.Stat(helper)
	if err != nil || serr != nil || !bytes.Equal(body, bootHelperBody) || info.Mode().Perm() != 0700 {
		t.Fatal(err, serr, body)
	}
	if strings.Contains(string(body), "iptables") || strings.Contains(string(body), "nvram") {
		t.Fatal("helper must not change firewall or nvram itself")
	}
	if bytes.Contains(body, []byte("exit 1")) || !bytes.Contains(body, []byte("/koolshare/scripts/routepanel_boot.sh")) || !bytes.Contains(body, []byte("trap '' HUP")) {
		t.Fatal("helper must start the packaged boot restore")
	}
	if err := net.SetBoot(context.Background(), true); err != nil {
		t.Fatal("repeat", err)
	}
	legacy := []byte("#!/bin/sh\n# Fail closed. Does not change firewall rules or start the core.\nexit 1\n")
	if err := os.WriteFile(helper, legacy, 0700); err != nil {
		t.Fatal(err)
	}
	if err := net.SetBoot(context.Background(), true); err != nil {
		t.Fatal("replace legacy helper", err)
	}
	if body, err = os.ReadFile(helper); err != nil || !bytes.Equal(body, bootHelperBody) {
		t.Fatal("legacy helper remained", err)
	}
	if err := os.WriteFile(helper, previousBootHelperBody, 0700); err != nil {
		t.Fatal(err)
	}
	if err := net.SetBoot(context.Background(), true); err != nil {
		t.Fatal("replace previous helper", err)
	}
	if body, err = os.ReadFile(helper); err != nil || !bytes.Equal(body, bootHelperBody) {
		t.Fatal("previous helper remained", err)
	}
	if again, _ := os.ReadFile(path); bytes.Count(again, []byte("# RP-ROUTEPANEL-BEGIN\n")) != 1 {
		t.Fatal("duplicate hook")
	}
	if len(run.snapshot()) != 0 {
		t.Fatal("boot ran a network command")
	}
	fw := filepath.Join(net.bootRoot, "jffs", "scripts", "firewall-start")
	fwHelper := filepath.Join(net.bootRoot, "jffs", "scripts", "routepanel.fw")
	if body, err := os.ReadFile(fw); err != nil || !bytes.Contains(body, []byte("/jffs/scripts/routepanel.fw")) || bytes.Contains(body, []byte("iptables")) {
		t.Fatal("firewall hook missing", err)
	}
	if body, err := os.ReadFile(fwHelper); err != nil || !bytes.Contains(body, []byte("/koolshare/scripts/routepanel_firewall.sh")) || bytes.Contains(body, []byte("iptables")) {
		t.Fatal("firewall helper", err)
	}
	if err := net.SetBoot(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if restored, err := os.ReadFile(path); err != nil || !bytes.Equal(restored, original) {
		t.Fatalf("restore %q %v", restored, err)
	}
	if _, err := os.Stat(helper); !os.IsNotExist(err) {
		t.Fatal("helper remained")
	}
	if _, err := os.Stat(fw); !os.IsNotExist(err) {
		t.Fatal("created firewall-start remained", err)
	}
	if _, err := os.Stat(fwHelper); !os.IsNotExist(err) {
		t.Fatal("firewall helper remained", err)
	}
	if err := net.SetBoot(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(helper, []byte("#!/bin/sh\necho FOREIGN\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := net.SetBoot(context.Background(), false); err == nil || err.Error() != "network_failed" {
		t.Fatal(err)
	}
	left, err := os.ReadFile(helper)
	if err != nil || !bytes.Contains(left, []byte("FOREIGN")) {
		t.Fatal("foreign helper deleted", err)
	}
	if restored, err := os.ReadFile(path); err != nil || !bytes.Equal(restored, original) {
		t.Fatal("hook remained after foreign helper", err)
	}
	if err := net.SetBoot(context.Background(), false); err == nil {
		t.Fatal("retry reported success while the foreign helper remains")
	}
	if _, err := openBoot("/", false); err == nil {
		t.Fatal("non-live boot root /")
	}
}

func TestRouterNetworkRemove(t *testing.T) {
	f := privateCenter(t)
	saved := center.Source{Change: "v1change", Link: "https://example.invalid/keep-me"}
	if f.StageSource("", saved) != nil {
		t.Fatal("stage v1")
	}
	before, err := os.ReadFile(filepath.Join(f.Home, "sources"))
	if err != nil {
		t.Fatal(err)
	}
	net := &memNet{}
	stopped := 0
	if !removeCenter(f, net, func() bool { stopped++; return true }) {
		t.Fatal("remove")
	}
	if stopped != 1 || strings.Join(net.calls, ",") != "cleanup,boot" {
		t.Fatal(stopped, net.calls)
	}
	after, err := os.ReadFile(filepath.Join(f.Home, "sources"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("version-1 source changed", err)
	}
	f = privateCenter(t)
	net = &memNet{fail: "cleanup"}
	if removeCenter(f, net, func() bool { return true }) {
		t.Fatal("cleanup failure reported success")
	}
	if strings.Join(net.calls, ",") != "cleanup" {
		t.Fatal(net.calls)
	}
	f = privateCenter(t)
	net = &memNet{fail: "boot"}
	if removeCenter(f, net, func() bool { return true }) {
		t.Fatal("boot revoke failure reported success")
	}
	if strings.Join(net.calls, ",") != "cleanup,boot" {
		t.Fatal(net.calls)
	}
	f = privateCenter(t)
	net = &memNet{}
	if removeCenter(f, net, func() bool { return false }) || len(net.calls) != 0 {
		t.Fatal("cleanup ran before stop", net.calls)
	}
	missing := center.Files{Home: filepath.Join(t.TempDir(), "absent"), Run: f.Run, Grant: f.Grant}
	if err := os.Chmod(missing.Run, 0700); err != nil {
		t.Fatal(err)
	}
	net = &memNet{}
	called := false
	if !removeCenter(missing, net, func() bool { called = true; return false }) || called || strings.Join(net.calls, ",") != "cleanup,boot" {
		t.Fatal(called, net.calls)
	}
	if removeCenter(f, nil, func() bool { return true }) {
		t.Fatal("nil network reported success")
	}
	home := realTempDir(t)
	if err := os.Chmod(home, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "net")
	if err := os.Symlink(realTempDir(t), link); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureNetDir(home); err == nil {
		t.Fatal("followed a net symlink")
	}
	dir, err := ensureNetDir(realTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(dir)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatal(info, err)
	}
}

func TestRouterNetworkCleanupKeepsCause(t *testing.T) {
	run := newScript()
	net := testNet(t, run, lanStore())
	if err := net.Apply(context.Background(), fullPlan()); err != nil {
		t.Fatal(err)
	}
	stuck := filepath.Join(net.dir, "routepanel.marker.new", "keep")
	if err := os.MkdirAll(stuck, 0700); err != nil {
		t.Fatal(err)
	}
	net.store = fixedStore{fail: true}
	err := net.Apply(context.Background(), fullPlan())
	if err == nil || err.Error() != "network_unavailable" || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatal(err)
	}
	if _, stat := os.Stat(filepath.Join(net.dir, "routepanel.marker")); !os.IsNotExist(stat) {
		t.Fatal("cleanup did not run", stat)
	}
	net = testNet(t, newScript(), fixedStore{values: map[string]string{
		"lan_ifname": "\n", "lan_ipaddr": "\n", "lan_netmask": "\n",
	}})
	if err := os.Chmod(net.dir, 0755); err != nil {
		t.Fatal(err)
	}
	err = net.Apply(context.Background(), fullPlan())
	if err == nil || err.Error() != "network_failed" || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatal(err)
	}
}

func TestRouterBootFailure(t *testing.T) {
	run := newScript()
	net := testNet(t, run, lanStore())
	script := filepath.Join(net.bootRoot, "jffs", "scripts", "services-start")
	helper := filepath.Join(net.bootRoot, "jffs", "scripts", "routepanel.boot")
	if err := os.Remove(script); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", script); err != nil {
		t.Fatal(err)
	}
	err := net.SetBoot(context.Background(), true)
	if err == nil || err.Error() != "network_unavailable" {
		t.Fatal(err)
	}
	if _, stat := os.Lstat(helper); !os.IsNotExist(stat) {
		t.Fatal("helper left after hook failure", stat)
	}
	beforeDropHelper = func(*os.Root) error { return errNetworkFailed }
	t.Cleanup(func() { beforeDropHelper = nil })
	err = net.SetBoot(context.Background(), true)
	if err == nil || err.Error() != "network_failed" {
		t.Fatal(err)
	}
	body, rerr := os.ReadFile(helper)
	if rerr != nil || !bytes.Equal(body, bootHelperBody) {
		t.Fatal("helper removed despite deletion failure", rerr)
	}
}

func TestRouterBootAndNetBoundaries(t *testing.T) {
	_, beforeErr := os.Lstat("/jffs")
	if _, err := ensureNetDir("/jffs/routepanel-center"); os.IsNotExist(beforeErr) && err == nil {
		t.Fatal("created live net without /jffs")
	}
	if _, err := openBoot("/", true); os.IsNotExist(beforeErr) && err == nil {
		t.Fatal("opened live boot without /jffs")
	}
	if _, afterErr := os.Lstat("/jffs"); os.IsNotExist(beforeErr) && afterErr == nil {
		t.Fatal("created /jffs")
	}
	base := realTempDir(t)
	realScripts := filepath.Join(base, "real", "scripts")
	if err := os.MkdirAll(realScripts, 0755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(realScripts, "services-start")
	if err := os.WriteFile(script, []byte("echo keep\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(base, "jffs")); err != nil {
		t.Fatal(err)
	}
	run := newScript()
	dir := realTempDir(t)
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	net, err := newCenterNet(dir, run, lanStore(), routernet.Conflicts{
		Set: true, AiProtection: "0", QoS: "0", Traffic: "0", FlowCache: "1", CTF: "1",
	}, base, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := net.SetBoot(context.Background(), true); err == nil {
		t.Fatal("followed boot ancestor symlink")
	}
	if _, stat := os.Lstat(filepath.Join(realScripts, "routepanel.boot")); !os.IsNotExist(stat) {
		t.Fatal("helper written through ancestor symlink", stat)
	}
	home := realTempDir(t)
	link := filepath.Join(realTempDir(t), "home")
	if err := os.Symlink(home, link); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureNetDir(link); err == nil {
		t.Fatal("followed home symlink")
	}
}

func TestEnsureNetDirAndBootRejectSymlinks(t *testing.T) {
	base := realTempDir(t)
	real := filepath.Join(base, "real")
	nested := filepath.Join(base, "mid", "deeper")
	if err := os.MkdirAll(filepath.Join(real, "jffs", "scripts"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(nested, 0755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(real, "jffs", "scripts", "services-start")
	if err := os.WriteFile(script, []byte("echo keep\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(base, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(nested, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "file"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "mid", "file"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, home := range []string{
		filepath.Join(base, "alias"),
		filepath.Join(nested, "alias"),
		filepath.Join(base, "file"),
		filepath.Join(base, "mid", "file"),
	} {
		if _, err := ensureNetDir(home); err == nil {
			t.Fatalf("opened %s", home)
		}
	}
	for _, root := range []string{filepath.Join(base, "alias"), filepath.Join(nested, "alias")} {
		if _, err := openBoot(root, false); err == nil {
			t.Fatalf("boot %s", root)
		}
	}
	helper := filepath.Join(real, "jffs", "scripts", "routepanel.boot")
	if _, stat := os.Lstat(helper); !os.IsNotExist(stat) {
		t.Fatal("helper written through a symlink", stat)
	}
	if err := os.Remove(script); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Dir(script)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Dir(script), []byte("nope"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := openBoot(real, false); err == nil {
		t.Fatal("opened a file as scripts")
	}
}

func fullPlan() networkPlan {
	return networkPlan{
		Revision: 1, Mixed: routerMixed, Controller: routerController,
		Bind: "0.0.0.0", AllowLan: true, Redir: 23457, Tproxy: 23458,
		DNS: true, DNSHost: "192.168.50.1", DNSPort: 23453,
	}
}

func with(plan networkPlan, edit func(*networkPlan)) networkPlan {
	edit(&plan)
	return plan
}

func lanStore() routernet.Store {
	return fixedStore{values: map[string]string{
		"lan_ifname": "br0\n", "lan_ipaddr": "192.168.50.1\n", "lan_netmask": "255.255.255.0\n",
	}}
}

type fixedStore struct {
	values map[string]string
	fail   bool
}

func (s fixedStore) Get(_ context.Context, key string) (string, error) {
	if s.fail {
		return "SECRETTOKEN\n", errors.New("nvram down")
	}
	v, ok := s.values[key]
	if !ok {
		return "", errors.New("absent")
	}
	return v, nil
}

func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func testNet(t *testing.T, run routernet.Runner, store routernet.Store) *centerNet {
	t.Helper()
	dir := realTempDir(t)
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	root := realTempDir(t)
	scripts := filepath.Join(root, "jffs", "scripts")
	if err := os.MkdirAll(scripts, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scripts, "services-start"), []byte("echo keep\n"), 0755); err != nil {
		t.Fatal(err)
	}
	net, err := newCenterNet(dir, run, store, routernet.Conflicts{
		Set: true, AiProtection: "0", QoS: "0", Traffic: "0", FlowCache: "1", CTF: "1",
	}, root, false)
	if err != nil {
		t.Fatal(err)
	}
	return net
}

func privateCenter(t *testing.T) center.Files {
	t.Helper()
	root := t.TempDir()
	f := center.Files{Home: filepath.Join(root, "home"), Run: filepath.Join(root, "run"), Grant: filepath.Join(root, "grant")}
	for _, dir := range []string{f.Home, f.Run, filepath.Join(f.Home, "state"), filepath.Join(f.Run, "broker"), filepath.Join(f.Run, "engine")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func newScript() *scripted { return &scripted{failAt: -1} }

type scripted struct {
	calls  [][]string
	failAt int
	module bool
}

func (s *scripted) Run(_ context.Context, argv []string) ([]byte, error) {
	cp := append([]string(nil), argv...)
	n := len(s.calls)
	s.calls = append(s.calls, cp)
	if n == s.failAt {
		return []byte("SECRETTOKEN"), errors.New("SECRETTOKEN")
	}
	if len(cp) > 0 && cp[0] == "lsmod" {
		b := "Module                  Size  Used by\n"
		if s.module {
			b += "xt_TPROXY              16384  0\n"
		}
		return []byte(b), nil
	}
	if len(cp) == 2 && cp[0] == "modprobe" && cp[1] == "xt_TPROXY" {
		s.module = true
	}
	if len(cp) == 3 && cp[0] == "modprobe" && cp[1] == "-r" {
		s.module = false
	}
	return benignArgv(cp), nil
}

func (s *scripted) snapshot() [][]string {
	out := make([][]string, len(s.calls))
	copy(out, s.calls)
	return out
}

func benignArgv(argv []string) []byte {
	switch {
	case len(argv) > 0 && argv[0] == "iptables":
		return []byte("-P PREROUTING ACCEPT\n-P INPUT ACCEPT\n-P OUTPUT ACCEPT\n-P POSTROUTING ACCEPT\n")
	case len(argv) > 1 && argv[0] == "ip" && argv[1] == "rule":
		return []byte("0:\tfrom all lookup local\n32766:\tfrom all lookup main\n32767:\tfrom all lookup default\n")
	case len(argv) > 1 && argv[0] == "ip" && argv[1] == "route":
		return []byte("local 127.0.0.1 dev lo table local proto kernel scope host src 127.0.0.1\n")
	case len(argv) > 1 && argv[0] == "ip" && argv[1] == "link":
		return []byte("2: br0: <BROADCAST,UP>\n")
	default:
		return []byte{}
	}
}

func sawArgv(calls [][]string, a, b string) bool {
	for _, c := range calls {
		if len(c) >= 2 && c[0] == a && c[1] == b {
			return true
		}
	}
	return false
}

func TestConflictSettingsGetActionableCode(t *testing.T) {
	for _, failure := range []*routernet.Failure{
		{Kind: routernet.ErrUnknown, Step: "conflict"},
		{Kind: routernet.ErrConflict, Step: "conflict"},
	} {
		if got := networkCode(mapNet(failure)); got != "network_conflict" {
			t.Fatalf("conflict settings mapped to %q, want network_conflict", got)
		}
	}
	if got := networkCode(mapNet(&routernet.Failure{Kind: routernet.ErrUnknown, Step: "iptables"})); got != "network_unavailable" {
		t.Fatalf("other unknown failure = %q", got)
	}
}

func TestRouterNetworkRemoveKeepsEngineCache(t *testing.T) {
	f := privateCenter(t)
	img := filepath.Join(f.Run, "engine", "mihomo-v1.19.35.gz")
	if err := os.WriteFile(img, []byte("cached"), 0400); err != nil {
		t.Fatal(err)
	}
	if !removeCenter(f, &memNet{}, func() bool { return true }) {
		t.Fatal("remove")
	}
	if _, err := os.Stat(img); err != nil {
		t.Fatal("engine cache dropped on uninstall:", err)
	}
}
