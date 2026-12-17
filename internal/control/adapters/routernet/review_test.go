//go:build linux || darwin

package routernet

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func assertNoDelete(t *testing.T, calls [][]string) {
	t.Helper()
	for _, c := range calls {
		if slices.Contains(c, "-F") || slices.Contains(c, "-X") || slices.Contains(c, "-D") {
			t.Fatalf("deleted %q", c)
		}
		if len(c) >= 2 && c[0] == "ipset" && c[1] == "destroy" {
			t.Fatalf("destroyed set %q", c)
		}
		if len(c) >= 3 && c[0] == "ip" && c[2] == "del" {
			t.Fatalf("deleted route or rule %q", c)
		}
	}
}

func reviewProbe(nat, mangle, rules, routes, names, body string) func([]string) ([]byte, error) {
	return func(argv []string) ([]byte, error) {
		switch {
		case argv[0] == "iptables" && slices.Contains(argv, "nat"):
			return []byte(nat), nil
		case argv[0] == "iptables" && slices.Contains(argv, "mangle"):
			return []byte(mangle), nil
		case argv[0] == "ip" && len(argv) > 2 && argv[1] == "rule":
			return []byte(rules), nil
		case argv[0] == "ip" && len(argv) > 1 && argv[1] == "route":
			return []byte(routes), nil
		case argv[0] == "ipset" && slices.Contains(argv, "-n"):
			return []byte(names), nil
		case argv[0] == "ipset":
			return []byte(body), nil
		default:
			return benign(argv)
		}
	}
}

func TestReviewCleanupRejectsForgedAndMixed(t *testing.T) {
	const policies = "-P PREROUTING ACCEPT\n-P INPUT ACCEPT\n-P OUTPUT ACCEPT\n-P POSTROUTING ACCEPT\n"
	const baseRules = "0:\tfrom all lookup local\n32766:\tfrom all lookup main\n"
	const baseRoute = "local 127.0.0.1 dev lo table local proto kernel scope host src 127.0.0.1\n"
	exact := "-A routepanel_nat -p udp --dport 53 -m comment --comment routepanel -j DNAT --to-destination 192.168.50.1:23453\n"
	cases := []struct {
		name string
		nat  string
	}{
		{"forged-target", policies + "-N routepanel_nat\n-A routepanel_nat -p tcp -m comment --comment routepanel -j ACCEPT\n"},
		{"extra-match", policies + "-N routepanel_nat\n" + exact + "-A routepanel_nat -p udp --dport 53 -m comment --comment routepanel -m conntrack --ctstate NEW -j DNAT --to-destination 192.168.50.1:23453\n"},
		{"mixed", policies + "-N routepanel_nat\n" + exact + "-A routepanel_nat -m comment --comment routepanel -j ACCEPT\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fake{}
			a := ready(t, f)
			if err := a.Apply(context.Background(), specOK()); err != nil {
				t.Fatal(err)
			}
			f.out = reviewProbe(tc.nat, policies, baseRules, baseRoute, "", "")
			f.mu.Lock()
			f.calls = nil
			f.mu.Unlock()
			err := a.Cleanup(context.Background(), CleanupOption{})
			if !errors.Is(err, ErrForeign) {
				t.Fatal(err)
			}
			assertNoDelete(t, f.snapshot())
			if _, stat := os.Stat(filepath.Join(a.Dir, markerFile)); stat != nil {
				t.Fatal(stat)
			}
		})
	}
}

func TestReviewCleanupRejectsExtraMemberAndRoute(t *testing.T) {
	const policies = "-P PREROUTING ACCEPT\n-P INPUT ACCEPT\n-P OUTPUT ACCEPT\n-P POSTROUTING ACCEPT\n"
	const baseRules = "0:\tfrom all lookup local\n32766:\tfrom all lookup main\n"
	const baseRoute = "local 127.0.0.1 dev lo table local proto kernel scope host src 127.0.0.1\n"
	t.Run("extra-member", func(t *testing.T) {
		f := &fake{}
		a := ready(t, f)
		if err := a.Apply(context.Background(), specOK()); err != nil {
			t.Fatal(err)
		}
		body := "Name: routepanel_bypass\nType: hash:net\nHeader: family inet hashsize 1024 maxelem 65536 comment\nMembers:\n198.18.0.0/15 comment \"routepanel\"\n10.0.0.0/8 comment \"routepanel\"\n"
		f.out = reviewProbe(policies, policies, baseRules, baseRoute, "routepanel_bypass\n", body)
		f.mu.Lock()
		f.calls = nil
		f.mu.Unlock()
		if err := a.Cleanup(context.Background(), CleanupOption{}); !errors.Is(err, ErrForeign) {
			t.Fatal(err)
		}
		assertNoDelete(t, f.snapshot())
	})
	t.Run("extra-route", func(t *testing.T) {
		f := &fake{}
		a := ready(t, f)
		if err := a.Apply(context.Background(), specOK()); err != nil {
			t.Fatal(err)
		}
		route := baseRoute + "local default dev lo table 159 scope host proto static\n"
		f.out = reviewProbe(policies, policies, baseRules, route, "", "")
		f.mu.Lock()
		f.calls = nil
		f.mu.Unlock()
		if err := a.Cleanup(context.Background(), CleanupOption{}); !errors.Is(err, ErrForeign) {
			t.Fatal(err)
		}
		assertNoDelete(t, f.snapshot())
		if _, stat := os.Stat(filepath.Join(a.Dir, markerFile)); stat != nil {
			t.Fatal(stat)
		}
	})
}

func TestReviewStatusEmptyAndPartialAreNotApplied(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		f := &fake{}
		a := ready(t, f)
		if err := a.Apply(context.Background(), specOK()); err != nil {
			t.Fatal(err)
		}
		st, err := a.Status(context.Background())
		if st.State == StateApplied || err == nil {
			t.Fatalf("empty resources reported applied: %+v %v", st, err)
		}
		if st.State != "incomplete" {
			t.Fatalf("empty state %s %v", st.State, err)
		}
	})
	t.Run("partial", func(t *testing.T) {
		f := &fake{}
		a := ready(t, f)
		if err := a.Apply(context.Background(), specOK()); err != nil {
			t.Fatal(err)
		}
		const policies = "-P PREROUTING ACCEPT\n-P INPUT ACCEPT\n-P OUTPUT ACCEPT\n-P POSTROUTING ACCEPT\n"
		const one = "-A routepanel_nat -p udp --dport 53 -m comment --comment routepanel -j DNAT --to-destination 192.168.50.1:23453\n"
		f.out = reviewProbe(policies+"-N routepanel_nat\n"+one, policies, "0:\tfrom all lookup local\n32766:\tfrom all lookup main\n", "local 127.0.0.1 dev lo table local proto kernel scope host src 127.0.0.1\n", "", "")
		st, err := a.Status(context.Background())
		if st.State == StateApplied || err == nil {
			t.Fatalf("partial resources reported applied: %+v %v", st, err)
		}
		if st.State != "incomplete" {
			t.Fatalf("partial state %s %v", st.State, err)
		}
	})
}

func TestReviewLaterFwmarkBlocksApply(t *testing.T) {
	for _, line := range []string{
		"20000:\tfrom all fwmark 0x1/0x1 lookup 100",
		"100:\tfrom all fwmark 0x1/0x1 lookup 200",
		"16000:\tfrom 10.0.0.0/8 fwmark 0x1/0x1 lookup 100",
	} {
		t.Run(line, func(t *testing.T) {
			f := &fake{out: func(argv []string) ([]byte, error) {
				if argv[0] == "ip" && len(argv) > 1 && argv[1] == "rule" {
					return []byte("0:\tfrom all lookup local\n" + line + "\n32766:\tfrom all lookup main\n"), nil
				}
				return benign(argv)
			}}
			a := ready(t, f)
			err := a.Apply(context.Background(), specOK())
			if !errors.Is(err, ErrConflict) {
				t.Fatal(err)
			}
			for _, c := range f.snapshot() {
				if c[0] == "modprobe" || (len(c) > 1 && c[0] == "ipset" && c[1] == "create") {
					t.Fatalf("continued after fwmark conflict %q", c)
				}
			}
			if _, stat := os.Stat(filepath.Join(a.Dir, markerFile)); !errors.Is(stat, os.ErrNotExist) {
				t.Fatal("marker after fwmark conflict")
			}
		})
	}
}

func TestReviewBootHardLink(t *testing.T) {
	root, path := bootTree(t)
	original := []byte("echo keep\n")
	if err := os.WriteFile(path, original, 0755); err != nil {
		t.Fatal(err)
	}
	alias := path + ".alias"
	if err := os.Link(path, alias); err != nil {
		t.Fatal(err)
	}
	if err := InstallBootHook(root, false); err == nil {
		t.Fatal("rewrote a hard-linked script")
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(original) {
		t.Fatalf("script %q %v", got, err)
	}
	got, err = os.ReadFile(alias)
	if err != nil || string(got) != string(original) {
		t.Fatalf("alias %q %v", got, err)
	}
}

func TestReviewBootNewHardLink(t *testing.T) {
	root, path := bootTree(t)
	original := []byte("echo keep\n")
	if err := os.WriteFile(path, original, 0755); err != nil {
		t.Fatal(err)
	}
	important := filepath.Join(filepath.Dir(path), "important")
	secret := []byte("SECRET-KEEP\n")
	if err := os.WriteFile(important, secret, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(important, path+".new"); err != nil {
		t.Fatal(err)
	}
	if err := InstallBootHook(root, false); err == nil {
		t.Fatal("followed services-start.new hard link")
	}
	got, err := os.ReadFile(important)
	if err != nil || string(got) != string(secret) {
		t.Fatalf("important %q %v", got, err)
	}
	got, err = os.ReadFile(path)
	if err != nil || string(got) != string(original) {
		t.Fatalf("script %q %v", got, err)
	}
}

func TestReviewBootConcurrentEdit(t *testing.T) {
	root, path := bootTree(t)
	original := []byte("echo keep\n")
	if err := os.WriteFile(path, original, 0644); err != nil {
		t.Fatal(err)
	}
	changed := []byte("echo changed-by-other\n")
	beforeScriptCommit = func(*os.Root) error {
		return os.WriteFile(path, changed, 0644)
	}
	t.Cleanup(func() { beforeScriptCommit = nil })
	err := InstallBootHook(root, false)
	if err == nil {
		t.Fatal("overwrote a concurrent edit")
	}
	got, rerr := os.ReadFile(path)
	if rerr != nil || string(got) != string(changed) {
		t.Fatalf("file %q %v", got, rerr)
	}
}

func TestReviewModuleRollback(t *testing.T) {
	t.Run("unload-new", func(t *testing.T) {
		f := &fake{out: func(argv []string) ([]byte, error) {
			if len(argv) >= 2 && argv[0] == "ipset" && argv[1] == "create" {
				return nil, errors.New("boom")
			}
			return benign(argv)
		}}
		a := ready(t, f)
		err := a.Apply(context.Background(), specOK())
		if !errors.Is(err, ErrFailed) {
			t.Fatal(err)
		}
		sawCreate := false
		sawUnload := false
		for _, c := range f.snapshot() {
			if len(c) >= 2 && c[0] == "ipset" && c[1] == "create" {
				sawCreate = true
			}
			if slices.Equal(c, []string{"modprobe", "-r", "xt_TPROXY"}) {
				sawUnload = true
			}
		}
		if !sawCreate || !sawUnload {
			t.Fatalf("create %v unload %v", sawCreate, sawUnload)
		}
		if _, stat := os.Stat(filepath.Join(a.Dir, markerFile)); !errors.Is(stat, os.ErrNotExist) {
			t.Fatal("marker left after module rollback")
		}
	})
	t.Run("keep-existing", func(t *testing.T) {
		f := &fake{module: true, out: func(argv []string) ([]byte, error) {
			if len(argv) >= 2 && argv[0] == "ipset" && argv[1] == "create" {
				return nil, errors.New("boom")
			}
			return benign(argv)
		}}
		a := ready(t, f)
		if err := a.Apply(context.Background(), specOK()); !errors.Is(err, ErrFailed) {
			t.Fatal(err)
		}
		sawLsmod := false
		for _, c := range f.snapshot() {
			if c[0] == "lsmod" {
				sawLsmod = true
			}
			if slices.Equal(c, []string{"modprobe", "-r", "xt_TPROXY"}) {
				t.Fatal("unloaded a module that was already loaded")
			}
		}
		if !sawLsmod {
			t.Fatal("did not read lsmod before modprobe")
		}
	})
	t.Run("unconfirmed", func(t *testing.T) {
		f := &fake{lsmod: "not a module table\n"}
		a := ready(t, f)
		err := a.Apply(context.Background(), specOK())
		if err == nil || !errors.Is(err, ErrUnknown) {
			t.Fatal(err)
		}
		for _, c := range f.snapshot() {
			if c[0] == "modprobe" || (len(c) > 1 && c[0] == "ipset" && c[1] == "create") {
				t.Fatalf("continued without a module baseline %q", c)
			}
		}
		if _, stat := os.Stat(filepath.Join(a.Dir, markerFile)); !errors.Is(stat, os.ErrNotExist) {
			t.Fatal(stat)
		}
	})
}

func TestReviewStatusAfterEachStepAndDeletion(t *testing.T) {
	mut := wantMutations()
	for done := 0; done <= len(mut); done++ {
		t.Run("step", func(t *testing.T) {
			f := &fake{}
			a := ready(t, f)
			if err := a.Apply(context.Background(), specOK()); err != nil {
				t.Fatal(err)
			}
			f.out = installedFrom(mut[:done]).reply()
			st, err := a.Status(context.Background())
			if done == len(mut) {
				if err != nil || st.State != StateApplied || !st.Marker {
					t.Fatalf("done %d %+v %v", done, st, err)
				}
				return
			}
			if st.State != StateIncomplete || !errors.Is(err, ErrIncomplete) || !st.Marker {
				t.Fatalf("done %d %+v %v", done, st, err)
			}
		})
	}
	full := installedFrom(mut)
	for _, knock := range []struct {
		name string
		fn   func(*installed)
	}{
		{"nat-chain", func(s *installed) { s.natChain = false; s.natRules = nil; s.natJump = false }},
		{"mangle-chain", func(s *installed) { s.mangleChain = false; s.mangleRules = nil; s.mangleJump = false }},
		{"nat-jump", func(s *installed) { s.natJump = false }},
		{"mangle-jump", func(s *installed) { s.mangleJump = false }},
		{"rule", func(s *installed) { s.rule = false }},
		{"route", func(s *installed) { s.route = false }},
		{"set", func(s *installed) { s.set = false; s.members = nil }},
		{"member", func(s *installed) { s.members = append([]string(nil), s.members[:len(s.members)-1]...) }},
		{"nat-rule", func(s *installed) { s.natRules = append([][]string(nil), s.natRules[:len(s.natRules)-1]...) }},
		{"mangle-rule", func(s *installed) { s.mangleRules = append([][]string(nil), s.mangleRules[:len(s.mangleRules)-1]...) }},
	} {
		t.Run("drop-"+knock.name, func(t *testing.T) {
			s := full
			s.natRules = append([][]string(nil), full.natRules...)
			s.mangleRules = append([][]string(nil), full.mangleRules...)
			s.members = append([]string(nil), full.members...)
			knock.fn(&s)
			f := &fake{}
			a := ready(t, f)
			if err := a.Apply(context.Background(), specOK()); err != nil {
				t.Fatal(err)
			}
			f.out = s.reply()
			st, err := a.Status(context.Background())
			if st.State == StateApplied || !errors.Is(err, ErrIncomplete) {
				t.Fatalf("%s %+v %v", knock.name, st, err)
			}
		})
	}
}

func TestReviewCleanupKeepsOtherFwmark(t *testing.T) {
	f := &fake{}
	a := ready(t, f)
	if err := a.Apply(context.Background(), specOK()); err != nil {
		t.Fatal(err)
	}
	base := installedFrom(wantMutations()).reply()
	f.out = func(argv []string) ([]byte, error) {
		if argv[0] == "ip" && len(argv) > 2 && argv[1] == "rule" && argv[2] == "show" {
			return []byte("0:\tfrom all lookup local\n15900:\tfrom all fwmark 0x1/0x1 lookup 159\n20000:\tfrom all fwmark 0x1/0x1 lookup 100\n32766:\tfrom all lookup main\n"), nil
		}
		return base(argv)
	}
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
	if err := a.Cleanup(context.Background(), CleanupOption{}); err != nil {
		t.Fatal(err)
	}
	sawOwn := false
	for _, c := range f.snapshot() {
		if slices.Contains(c, "20000") || slices.Contains(c, "100") {
			t.Fatalf("touched other fwmark rule %q", c)
		}
		if slices.Equal(c, []string{"ip", "rule", "del", "fwmark", "0x1/0x1", "lookup", "159", "priority", "15900"}) {
			sawOwn = true
		}
	}
	if !sawOwn {
		t.Fatal("owned rule was not deleted")
	}
}

func TestReviewCleanupRecoversExactPrefix(t *testing.T) {
	f := &fake{}
	a := ready(t, f)
	if err := a.Apply(context.Background(), specOK()); err != nil {
		t.Fatal(err)
	}
	f.out = installedFrom(wantMutations()[:1]).reply()
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
	if err := a.Cleanup(context.Background(), CleanupOption{}); err != nil {
		t.Fatal(err)
	}
	sawDestroy := false
	for _, c := range f.snapshot() {
		if slices.Contains(c, "-F") || slices.Contains(c, "-X") || slices.Contains(c, "-D") {
			t.Fatalf("removed a chain that was not installed %q", c)
		}
		if len(c) >= 2 && c[0] == "ipset" && c[1] == "destroy" {
			sawDestroy = true
		}
	}
	if !sawDestroy {
		t.Fatal("empty owned set was left behind")
	}
	if _, stat := os.Stat(filepath.Join(a.Dir, markerFile)); !errors.Is(stat, os.ErrNotExist) {
		t.Fatal(stat)
	}
}

func TestReviewIPTablesSProtocolModules(t *testing.T) {
	f := &fake{}
	a := ready(t, f)
	if err := a.Apply(context.Background(), specOK()); err != nil {
		t.Fatal(err)
	}
	s := installedFrom(wantMutations())
	addModules := func(rules [][]string) {
		for i, fields := range rules {
			for j := 0; j+1 < len(fields); j++ {
				if fields[j] == "-p" && (fields[j+1] == "tcp" || fields[j+1] == "udp") {
					next := append([]string(nil), fields[:j+2]...)
					next = append(next, "-m", fields[j+1])
					next = append(next, fields[j+2:]...)
					rules[i] = next
					break
				}
			}
		}
	}
	addModules(s.natRules)
	addModules(s.mangleRules)
	f.out = s.reply()
	st, err := a.Status(context.Background())
	if err != nil || st.State != StateApplied {
		t.Fatalf("real iptables -S form rejected: %+v %v", st, err)
	}
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
	if err := a.Cleanup(context.Background(), CleanupOption{}); err != nil {
		t.Fatal(err)
	}
}

type installed struct {
	natChain, mangleChain bool
	natRules, mangleRules [][]string
	natJump, mangleJump   bool
	route, rule, set      bool
	members               []string
}

func installedFrom(applied [][]string) installed {
	var s installed
	for _, c := range applied {
		switch {
		case c[0] == "ipset" && c[1] == "create":
			s.set = true
		case c[0] == "ipset" && c[1] == "add":
			s.members = append(s.members, c[3])
		case c[0] == "iptables" && slices.Contains(c, "-N") && slices.Contains(c, ChainNAT):
			s.natChain = true
		case c[0] == "iptables" && slices.Contains(c, "-N") && slices.Contains(c, ChainMangle):
			s.mangleChain = true
		case c[0] == "iptables" && slices.Contains(c, "PREROUTING") && slices.Contains(c, ChainNAT):
			s.natJump = true
		case c[0] == "iptables" && slices.Contains(c, "PREROUTING") && slices.Contains(c, ChainMangle):
			s.mangleJump = true
		case c[0] == "iptables" && slices.Contains(c, ChainNAT):
			s.natRules = append(s.natRules, ruleFields(c))
		case c[0] == "iptables" && slices.Contains(c, ChainMangle):
			s.mangleRules = append(s.mangleRules, ruleFields(c))
		case len(c) > 2 && c[0] == "ip" && c[1] == "route" && c[2] == "add":
			s.route = true
		case len(c) > 2 && c[0] == "ip" && c[1] == "rule" && c[2] == "add":
			s.rule = true
		}
	}
	return s
}

func ruleFields(argv []string) []string {
	for i, arg := range argv {
		if arg == "-A" {
			return append([]string(nil), argv[i:]...)
		}
	}
	return nil
}

func (s installed) reply() func([]string) ([]byte, error) {
	return func(argv []string) ([]byte, error) {
		switch {
		case argv[0] == "iptables" && slices.Contains(argv, "-S") && slices.Contains(argv, "nat"):
			return []byte(renderTable(s.natChain, s.natJump, ChainNAT, s.natRules)), nil
		case argv[0] == "iptables" && slices.Contains(argv, "-S") && slices.Contains(argv, "mangle"):
			return []byte(renderTable(s.mangleChain, s.mangleJump, ChainMangle, s.mangleRules)), nil
		case argv[0] == "ip" && len(argv) > 2 && argv[1] == "rule" && argv[2] == "show":
			b := "0:\tfrom all lookup local\n"
			if s.rule {
				b += "15900:\tfrom all fwmark 0x1/0x1 lookup 159\n"
			}
			b += "32766:\tfrom all lookup main\n"
			return []byte(b), nil
		case argv[0] == "ip" && len(argv) > 1 && argv[1] == "route":
			b := "local 127.0.0.1 dev lo table local proto kernel scope host src 127.0.0.1\n"
			if s.route {
				b += "local default dev lo table 159 scope host\n"
			}
			return []byte(b), nil
		case argv[0] == "ipset" && slices.Contains(argv, "-n"):
			if s.set {
				return []byte("routepanel_bypass\n"), nil
			}
			return []byte{}, nil
		case argv[0] == "ipset" && len(argv) > 1 && argv[1] == "list":
			return []byte(ownedSet(s.members)), nil
		default:
			return []byte{}, nil
		}
	}
}

func renderTable(chain, jump bool, name string, rules [][]string) string {
	b := "-P PREROUTING ACCEPT\n-P INPUT ACCEPT\n-P OUTPUT ACCEPT\n-P POSTROUTING ACCEPT\n"
	if chain {
		b += "-N " + name + "\n"
		for _, rule := range rules {
			b += strings.Join(rule, " ") + "\n"
		}
	}
	if jump {
		b += "-A PREROUTING -i br0 -m comment --comment routepanel -j " + name + "\n"
	}
	return b
}
