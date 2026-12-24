//go:build linux || darwin

package routernet

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func specOK() Spec {
	return Spec{Iface: "br0", IP: "192.168.50.1", Mask: "255.255.255.0", RedirPort: 23457, TProxyPort: 23458, DNSPort: 23453}
}

func quietConflicts() Conflicts {
	return Conflicts{Set: true, AiProtection: "0", QoS: "0", Traffic: "0", FlowCache: "1", CTF: "1"}
}

func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func ready(t *testing.T, run Runner) *Adapter {
	t.Helper()
	dir := realTempDir(t)
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	a, err := New(dir, run)
	if err != nil {
		t.Fatal(err)
	}
	a.Conflicts = quietConflicts()
	return a
}

type fake struct {
	mu     sync.Mutex
	calls  [][]string
	fail   map[int]bool
	out    func([]string) ([]byte, error)
	park   func(int, []string)
	module bool
	lsmod  string
}

func (f *fake) Run(_ context.Context, argv []string) ([]byte, error) {
	f.mu.Lock()
	n := len(f.calls)
	cp := append([]string(nil), argv...)
	f.calls = append(f.calls, cp)
	fail := f.fail[n]
	out := f.out
	park := f.park
	f.mu.Unlock()
	if park != nil {
		park(n, cp)
	}
	if len(cp) > 0 && cp[0] == "lsmod" {
		if fail {
			return []byte("SECRETTOKEN"), errors.New("SECRETTOKEN")
		}
		return f.lsmodOut(), nil
	}
	if fail {
		return []byte("SECRETTOKEN"), errors.New("SECRETTOKEN")
	}
	var b []byte
	var err error
	if out != nil {
		b, err = out(cp)
	} else {
		b, err = benign(cp)
	}
	if err != nil {
		return []byte("SECRETTOKEN"), err
	}
	f.noteModprobe(cp)
	return b, nil
}

func (f *fake) lsmodOut() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lsmod != "" {
		return []byte(f.lsmod)
	}
	b := "Module                  Size  Used by\n"
	if f.module {
		b += "xt_TPROXY              16384  0\n"
	}
	return []byte(b)
}

func (f *fake) noteModprobe(argv []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case len(argv) == 2 && argv[0] == "modprobe" && argv[1] == "xt_TPROXY":
		f.module = true
	case len(argv) == 3 && argv[0] == "modprobe" && argv[1] == "-r" && argv[2] == "xt_TPROXY":
		f.module = false
	}
}

func (f *fake) snapshot() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([][]string, len(f.calls))
	for i, c := range f.calls {
		out[i] = append([]string(nil), c...)
	}
	return out
}

func benign(argv []string) ([]byte, error) {
	switch {
	case argv[0] == "iptables":
		return []byte("-P PREROUTING ACCEPT\n-P INPUT ACCEPT\n-P OUTPUT ACCEPT\n-P POSTROUTING ACCEPT\n"), nil
	case argv[0] == "ipset":
		return []byte{}, nil
	case len(argv) > 1 && argv[0] == "ip" && argv[1] == "rule":
		return []byte("0:\tfrom all lookup local\n32766:\tfrom all lookup main\n32767:\tfrom all lookup default\n"), nil
	case len(argv) > 1 && argv[0] == "ip" && argv[1] == "route":
		return []byte("local 127.0.0.1 dev lo table local proto kernel scope host src 127.0.0.1\n"), nil
	case len(argv) > 1 && argv[0] == "ip" && argv[1] == "link":
		return []byte("2: br0: <BROADCAST,UP>\n"), nil
	default:
		return []byte{}, nil
	}
}

func sameArgv(t *testing.T, got, want [][]string) {
	t.Helper()
	n := max(len(got), len(want))
	for i := 0; i < n; i++ {
		var g, w []string
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if !slices.Equal(g, w) {
			t.Fatalf("argv %d\ngot  %q\nwant %q\nlen got %d want %d", i, g, w, len(got), len(want))
		}
	}
}

func assertDirect(t *testing.T, calls [][]string) {
	t.Helper()
	allow := map[string]bool{"iptables": true, "ipset": true, "ip": true, "modprobe": true, "lsmod": true, "nvram": true}
	for _, c := range calls {
		if len(c) == 0 || !allow[c[0]] {
			t.Fatalf("argv0 %q", c)
		}
		for _, arg := range c {
			if arg == "-c" || strings.ContainsAny(arg, "\n\r;|&$`") {
				t.Fatalf("unsafe arg %q in %q", arg, c)
			}
		}
	}
}

func wantProbes(iface string) [][]string {
	return [][]string{
		{"iptables", "-w", "-t", "nat", "-S"},
		{"iptables", "-w", "-t", "mangle", "-S"},
		{"ipset", "list", "-n"},
		{"ip", "rule", "show"},
		{"ip", "route", "show", "table", "all"},
		{"ip", "link", "show", "dev", iface},
		{"lsmod"},
		{"modprobe", "xt_TPROXY"},
		{"lsmod"},
	}
}

func wantBypass() []string {
	return []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
		"172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.168.0.0/16", "198.51.100.0/24",
		"203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4", "255.255.255.255/32", "192.168.50.0/24",
	}
}

func wantMutations() [][]string {
	var cmds [][]string
	cmds = append(cmds, []string{"ipset", "create", "routepanel_bypass", "hash:net", "family", "inet", "comment"})
	for _, cidr := range wantBypass() {
		cmds = append(cmds, []string{"ipset", "add", "routepanel_bypass", cidr, "comment", "routepanel", "-exist"})
	}
	dst := "192.168.50.1:23453"
	cmds = append(cmds,
		[]string{"iptables", "-w", "-t", "nat", "-N", "routepanel_nat"},
		[]string{"iptables", "-w", "-t", "nat", "-A", "routepanel_nat", "-p", "udp", "--dport", "53", "-m", "comment", "--comment", "routepanel", "-j", "DNAT", "--to-destination", dst},
		[]string{"iptables", "-w", "-t", "nat", "-A", "routepanel_nat", "-p", "tcp", "--dport", "53", "-m", "comment", "--comment", "routepanel", "-j", "DNAT", "--to-destination", dst},
		[]string{"iptables", "-w", "-t", "nat", "-A", "routepanel_nat", "-p", "tcp", "-m", "set", "--match-set", "routepanel_bypass", "dst", "-m", "comment", "--comment", "routepanel", "-j", "RETURN"},
		[]string{"iptables", "-w", "-t", "nat", "-A", "routepanel_nat", "-p", "tcp", "-m", "comment", "--comment", "routepanel", "-j", "REDIRECT", "--to-ports", "23457"},
		[]string{"iptables", "-w", "-t", "mangle", "-N", "routepanel_mangle"},
		[]string{"iptables", "-w", "-t", "mangle", "-A", "routepanel_mangle", "-m", "set", "--match-set", "routepanel_bypass", "dst", "-m", "comment", "--comment", "routepanel", "-j", "RETURN"},
		[]string{"iptables", "-w", "-t", "mangle", "-A", "routepanel_mangle", "-p", "udp", "--dport", "53", "-m", "comment", "--comment", "routepanel", "-j", "RETURN"},
		[]string{"iptables", "-w", "-t", "mangle", "-A", "routepanel_mangle", "-p", "udp", "-m", "comment", "--comment", "routepanel", "-j", "TPROXY", "--on-port", "23458", "--tproxy-mark", "0x1/0x1"},
		[]string{"ip", "route", "add", "local", "0.0.0.0/0", "dev", "lo", "table", "159"},
		[]string{"ip", "rule", "add", "fwmark", "0x1/0x1", "lookup", "159", "priority", "15900"},
		[]string{"iptables", "-w", "-t", "nat", "-A", "PREROUTING", "-i", "br0", "-m", "comment", "--comment", "routepanel", "-j", "routepanel_nat"},
		[]string{"iptables", "-w", "-t", "mangle", "-A", "PREROUTING", "-i", "br0", "-m", "comment", "--comment", "routepanel", "-j", "routepanel_mangle"},
	)
	return cmds
}

func undoOf(argv []string) [][]string {
	switch {
	case argv[0] == "ipset" && argv[1] == "create":
		return [][]string{{"ipset", "destroy", "routepanel_bypass"}}
	case argv[0] == "iptables" && slices.Contains(argv, "-N"):
		table := "nat"
		if slices.Contains(argv, "mangle") {
			table = "mangle"
		}
		chain := argv[len(argv)-1]
		return [][]string{
			{"iptables", "-w", "-t", table, "-F", chain},
			{"iptables", "-w", "-t", table, "-X", chain},
		}
	case argv[0] == "iptables" && slices.Contains(argv, "PREROUTING"):
		out := append([]string(nil), argv...)
		for i, arg := range out {
			if arg == "-A" {
				out[i] = "-D"
			}
		}
		return [][]string{out}
	case argv[0] == "ip" && argv[1] == "route" && argv[2] == "add":
		out := append([]string(nil), argv...)
		out[2] = "del"
		return [][]string{out}
	case argv[0] == "ip" && argv[1] == "rule" && argv[2] == "add":
		out := append([]string(nil), argv...)
		out[2] = "del"
		return [][]string{out}
	default:
		return nil
	}
}

func TestApplyArgvOrderAndRepeat(t *testing.T) {
	f := &fake{}
	a := ready(t, f)
	if err := a.Apply(context.Background(), specOK()); err != nil {
		t.Fatal(err)
	}
	calls := f.snapshot()
	want := append(wantProbes("br0"), wantMutations()...)
	sameArgv(t, calls, want)
	assertDirect(t, calls)
	for _, c := range calls {
		for _, arg := range c {
			if strings.Contains(arg, "198.18.") {
				t.Fatalf("fake-ip range was bypassed: %q", c)
			}
		}
	}
	dns, tproxy, dnat, redirect, natJump, mangleJump := -1, -1, -1, -1, -1, -1
	for i, c := range calls {
		s := strings.Join(c, " ")
		if strings.Contains(s, "routepanel_mangle") && strings.Contains(s, "--dport 53") && strings.Contains(s, "RETURN") {
			dns = i
		}
		if slices.Contains(c, "TPROXY") {
			tproxy = i
		}
		if slices.Contains(c, "DNAT") && dnat < 0 {
			dnat = i
		}
		if slices.Contains(c, "REDIRECT") {
			redirect = i
		}
		if slices.Contains(c, "PREROUTING") && slices.Contains(c, "routepanel_nat") && slices.Contains(c, "-A") {
			natJump = i
		}
		if slices.Contains(c, "PREROUTING") && slices.Contains(c, "routepanel_mangle") && slices.Contains(c, "-A") {
			mangleJump = i
		}
	}
	if !(dns >= 0 && dns < tproxy && dnat >= 0 && dnat < redirect && natJump >= 0 && natJump < mangleJump) {
		t.Fatalf("order dns %d tproxy %d dnat %d redirect %d nat %d mangle %d", dns, tproxy, dnat, redirect, natJump, mangleJump)
	}
	body, err := os.ReadFile(filepath.Join(a.Dir, markerFile))
	if err != nil {
		t.Fatal(err)
	}
	const marker = "RPNET1\niface=br0\nip=192.168.50.1\nmask=24\nredir=23457\ntproxy=23458\ndns=23453\n"
	if string(body) != marker {
		t.Fatalf("marker %q", body)
	}
	entries, err := os.ReadDir(a.Dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != lockFile && e.Name() != markerFile {
			t.Fatalf("unexpected state file %s", e.Name())
		}
	}
	before := len(f.snapshot())
	err = a.Apply(context.Background(), specOK())
	if !errors.Is(err, ErrBusy) || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatal(err)
	}
	if len(f.snapshot()) != before {
		t.Fatal("repeat apply issued commands")
	}
}

func TestRollbackEachStep(t *testing.T) {
	mut := wantMutations()
	probes := wantProbes("br0")
	for i := range mut {
		t.Run(mut[i][0]+"/"+string(rune('a'+i%26)), func(t *testing.T) {
			f := &fake{fail: map[int]bool{len(probes) + i: true}}
			a := ready(t, f)
			err := a.Apply(context.Background(), specOK())
			if !errors.Is(err, ErrFailed) || strings.Contains(err.Error(), "SECRETTOKEN") {
				t.Fatal(err)
			}
			var want [][]string
			want = append(want, probes...)
			want = append(want, mut[:i+1]...)
			for j := i - 1; j >= 0; j-- {
				want = append(want, undoOf(mut[j])...)
			}
			want = append(want, []string{"modprobe", "-r", "xt_TPROXY"}, []string{"lsmod"})
			sameArgv(t, f.snapshot(), want)
			if _, err := os.Stat(filepath.Join(a.Dir, markerFile)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("marker left after rollback")
			}
		})
	}
}

func TestRollbackFailureKeepsMarker(t *testing.T) {
	f := &fake{}
	f.out = func(argv []string) ([]byte, error) {
		if argv[0] == "iptables" && slices.Contains(argv, "-D") {
			return nil, errors.New("SECRETTOKEN")
		}
		if slices.Contains(argv, "routepanel_mangle") && slices.Contains(argv, "PREROUTING") {
			return nil, errors.New("SECRETTOKEN")
		}
		return benign(argv)
	}
	a := ready(t, f)
	err := a.Apply(context.Background(), specOK())
	if !errors.Is(err, ErrFailed) || !strings.Contains(err.Error(), "rollback") || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(a.Dir, markerFile)); err != nil {
		t.Fatal(err)
	}
}

func TestLockBusy(t *testing.T) {
	f := &fake{}
	a := ready(t, f)
	lf, err := os.OpenFile(filepath.Join(a.Dir, lockFile), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lf.Close()
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)
	if err := a.Apply(context.Background(), specOK()); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	if len(f.snapshot()) != 0 {
		t.Fatal("locked apply ran commands")
	}
	if st, err := a.Status(context.Background()); !errors.Is(err, ErrBusy) || st.State != StateBusy {
		t.Fatalf("%s %v", st.State, err)
	}
}

func TestApplyOverlapBusy(t *testing.T) {
	f := &fake{}
	entered := make(chan struct{})
	release := make(chan struct{})
	f.park = func(n int, _ []string) {
		if n == 0 {
			close(entered)
			<-release
		}
	}
	a := ready(t, f)
	errc := make(chan error, 1)
	go func() { errc <- a.Apply(context.Background(), specOK()) }()
	<-entered
	if err := a.Apply(context.Background(), specOK()); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	close(release)
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	sameArgv(t, f.snapshot(), append(wantProbes("br0"), wantMutations()...))
}

func TestForeignApply(t *testing.T) {
	f := &fake{out: func(argv []string) ([]byte, error) {
		if argv[0] == "ipset" && slices.Contains(argv, "-n") {
			return []byte("routepanel_bypass\n"), nil
		}
		if argv[0] == "iptables" && slices.Contains(argv, "nat") {
			return []byte("-P PREROUTING ACCEPT\n-N routepanel_nat\n-A routepanel_nat -j ACCEPT SECRETTOKEN\n"), nil
		}
		return benign(argv)
	}}
	a := ready(t, f)
	err := a.Apply(context.Background(), specOK())
	if !errors.Is(err, ErrForeign) || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatal(err)
	}
	for _, c := range f.snapshot() {
		if c[0] == "modprobe" || (c[0] == "ipset" && (c[1] == "create" || c[1] == "destroy")) || slices.Contains(c, "-F") || slices.Contains(c, "-X") || slices.Contains(c, "-D") {
			t.Fatalf("mutated %q", c)
		}
	}
	if _, err := os.Stat(filepath.Join(a.Dir, markerFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("marker written for foreign names")
	}
}

func TestLANAndPorts(t *testing.T) {
	ports := specOK()
	badLAN := []Spec{
		{Iface: "br0;rm", IP: "192.168.50.1", Mask: "24", RedirPort: 1, TProxyPort: 2, DNSPort: 3},
		{Iface: "br0", IP: "8.8.8.8", Mask: "24", RedirPort: 1, TProxyPort: 2, DNSPort: 3},
		{Iface: "br0", IP: "127.0.0.1", Mask: "24", RedirPort: 1, TProxyPort: 2, DNSPort: 3},
		{Iface: "br0", IP: "169.254.1.1", Mask: "24", RedirPort: 1, TProxyPort: 2, DNSPort: 3},
		{Iface: "br0", IP: "192.168.50.1", Mask: "255.255.0.255", RedirPort: 1, TProxyPort: 2, DNSPort: 3},
		{Iface: "br0", IP: "192.168.50.1", Mask: "33", RedirPort: 1, TProxyPort: 2, DNSPort: 3},
		{Iface: "", IP: "192.168.50.1", Mask: "24", RedirPort: 1, TProxyPort: 2, DNSPort: 3},
	}
	for _, s := range badLAN {
		f := &fake{}
		a := ready(t, f)
		if err := a.Apply(context.Background(), s); !errors.Is(err, ErrInvalidLAN) || len(f.snapshot()) != 0 {
			t.Fatal(s, err)
		}
	}
	badPort := []Spec{ports, ports, ports}
	badPort[0].RedirPort = 0
	badPort[1].TProxyPort = badPort[1].RedirPort
	badPort[2].DNSPort = 65536
	for _, s := range badPort {
		f := &fake{}
		a := ready(t, f)
		if err := a.Apply(context.Background(), s); !errors.Is(err, ErrInvalidPort) || len(f.snapshot()) != 0 {
			t.Fatal(s, err)
		}
	}
}

func TestConflicts(t *testing.T) {
	base := quietConflicts()
	for _, mutate := range []func(*Conflicts){
		func(c *Conflicts) { c.AiProtection = "1" },
		func(c *Conflicts) { c.QoS = "1" },
		func(c *Conflicts) { c.Traffic = "1" },
		func(c *Conflicts) { c.FlowCache = "0" },
		func(c *Conflicts) { c.CTF = "0" },
	} {
		f := &fake{}
		a := ready(t, f)
		c := base
		mutate(&c)
		a.Conflicts = c
		if err := a.Apply(context.Background(), specOK()); !errors.Is(err, ErrConflict) || len(f.snapshot()) != 0 {
			t.Fatal(err)
		}
	}
	unknowns := []Conflicts{
		{Set: true, AiProtection: "0", QoS: "0", Traffic: "0"},
		{Set: true, AiProtection: "", QoS: "0", Traffic: "0", FlowCache: "1"},
		{Set: true, AiProtection: "yes", QoS: "0", Traffic: "0", FlowCache: "1"},
	}
	for _, c := range unknowns {
		f := &fake{}
		a := ready(t, f)
		a.Conflicts = c
		err := a.Apply(context.Background(), specOK())
		if !errors.Is(err, ErrUnknown) || len(f.snapshot()) != 0 || strings.Contains(err.Error(), "yes") {
			t.Fatal(err)
		}
	}
	f := &fake{}
	a := ready(t, f)
	a.Conflicts = Conflicts{Set: true, AiProtection: "0", QoS: "0", Traffic: "0", FlowCache: "1"}
	s := specOK()
	s.Mask = "24"
	if err := a.Apply(context.Background(), s); err != nil {
		t.Fatal(err)
	}
}

func TestToolFailures(t *testing.T) {
	f := &fake{fail: map[int]bool{0: true}}
	a := ready(t, f)
	err := a.Apply(context.Background(), specOK())
	if !errors.Is(err, ErrTool) || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatal(err)
	}
	if _, stat := os.Stat(filepath.Join(a.Dir, markerFile)); !errors.Is(stat, os.ErrNotExist) {
		t.Fatal("marker after tool failure")
	}
	f = &fake{out: func(argv []string) ([]byte, error) {
		if argv[0] == "modprobe" {
			return nil, errors.New("SECRETTOKEN")
		}
		return benign(argv)
	}}
	a = ready(t, f)
	err = a.Apply(context.Background(), specOK())
	if !errors.Is(err, ErrTool) || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatal(err)
	}
	sawCreate := false
	for _, c := range f.snapshot() {
		if c[0] == "ipset" && c[1] == "create" {
			sawCreate = true
		}
	}
	if sawCreate {
		t.Fatal("created set after modprobe failure")
	}
	if _, stat := os.Stat(filepath.Join(a.Dir, markerFile)); !errors.Is(stat, os.ErrNotExist) {
		t.Fatal("marker after modprobe failure")
	}
}

func TestStoreLAN(t *testing.T) {
	f := &fake{}
	a := ready(t, f)
	var keys []string
	a.Store = mapStore{get: func(key string) (string, error) {
		keys = append(keys, key)
		switch key {
		case "lan_ifname":
			return "br0\n", nil
		case "lan_ipaddr":
			return "192.168.50.1", nil
		case "lan_netmask":
			return "255.255.255.0", nil
		default:
			return "", errors.New("SECRETTOKEN")
		}
	}}
	s := Spec{RedirPort: 23457, TProxyPort: 23458, DNSPort: 23453}
	if err := a.Apply(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(keys, []string{"lan_ifname", "lan_ipaddr", "lan_netmask"}) {
		t.Fatal(keys)
	}
	f = &fake{}
	a = ready(t, f)
	a.Store = mapStore{get: func(string) (string, error) { return "", errors.New("SECRETTOKEN") }}
	err := a.Apply(context.Background(), s)
	if !errors.Is(err, ErrUnknown) || strings.Contains(err.Error(), "SECRETTOKEN") || len(f.snapshot()) != 0 {
		t.Fatal(err)
	}
	f = &fake{}
	a = ready(t, f)
	a.Store = mapStore{get: func(key string) (string, error) {
		if key == "lan_ipaddr" {
			return "8.8.8.8", nil
		}
		if key == "lan_ifname" {
			return "br0", nil
		}
		return "255.255.255.0", nil
	}}
	if err := a.Apply(context.Background(), s); !errors.Is(err, ErrInvalidLAN) || len(f.snapshot()) != 0 {
		t.Fatal(err)
	}
}

type mapStore struct {
	get func(string) (string, error)
}

func (m mapStore) Get(_ context.Context, key string) (string, error) { return m.get(key) }

func TestCleanupOwnedAndCrash(t *testing.T) {
	f := &fake{}
	a := ready(t, f)
	if err := a.Apply(context.Background(), specOK()); err != nil {
		t.Fatal(err)
	}
	w := fullWorld()
	f.out = w.reply
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
	if err := a.Cleanup(context.Background(), CleanupOption{Spec: Spec{Iface: "eth0"}}); err != nil {
		t.Fatal(err)
	}
	want := append(wantCleanupProbes(true), wantDeletes("br0")...)
	sameArgv(t, f.snapshot(), want)
	if _, err := os.Stat(filepath.Join(a.Dir, markerFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("marker remained")
	}
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
	if err := a.Cleanup(context.Background(), CleanupOption{}); err != nil {
		t.Fatal(err)
	}
	if len(f.snapshot()) != 0 {
		t.Fatal("second cleanup touched the network")
	}
}

func TestCleanupRetry(t *testing.T) {
	f := &fake{}
	a := ready(t, f)
	if err := a.Apply(context.Background(), specOK()); err != nil {
		t.Fatal(err)
	}
	w := fullWorld()
	ruleFails := 0
	f.out = func(argv []string) ([]byte, error) {
		if argv[0] == "ip" && len(argv) > 2 && argv[1] == "rule" && argv[2] == "del" && ruleFails == 0 {
			ruleFails++
			return nil, errors.New("SECRETTOKEN")
		}
		return w.reply(argv)
	}
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
	err := a.Cleanup(context.Background(), CleanupOption{})
	if !errors.Is(err, ErrFailed) || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatal(err)
	}
	if _, stat := os.Stat(filepath.Join(a.Dir, markerFile)); stat != nil {
		t.Fatal(stat)
	}
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
	if err := a.Cleanup(context.Background(), CleanupOption{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.snapshot() {
		if slices.Contains(c, "-D") {
			t.Fatalf("deleted jump twice %q", c)
		}
	}
	if w.rule {
		t.Fatal("rule was not removed on retry")
	}
	if _, stat := os.Stat(filepath.Join(a.Dir, markerFile)); !errors.Is(stat, os.ErrNotExist) {
		t.Fatal("marker after retry")
	}
}

func TestForeignCleanup(t *testing.T) {
	f := &fake{}
	a := ready(t, f)
	if err := a.Apply(context.Background(), specOK()); err != nil {
		t.Fatal(err)
	}
	f.out = func(argv []string) ([]byte, error) {
		if argv[0] == "iptables" && slices.Contains(argv, "mangle") {
			return []byte("-P PREROUTING ACCEPT\n-N routepanel_mangle\n-A routepanel_mangle -j ACCEPT\n"), nil
		}
		return fullWorld().reply(argv)
	}
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
	err := a.Cleanup(context.Background(), CleanupOption{AllowWithoutMarker: true})
	if !errors.Is(err, ErrForeign) {
		t.Fatal(err)
	}
	for _, c := range f.snapshot() {
		if c[0] != "iptables" && c[0] != "ip" && c[0] != "ipset" {
			t.Fatal(c)
		}
		if slices.Contains(c, "-F") || slices.Contains(c, "-D") || slices.Contains(c, "-X") {
			t.Fatalf("deleted foreign %q", c)
		}
		if c[0] == "ipset" && len(c) > 1 && c[1] == "destroy" {
			t.Fatal("destroyed set")
		}
		if c[0] == "ip" && len(c) > 2 && c[2] == "del" {
			t.Fatal("deleted route")
		}
	}
	if _, stat := os.Stat(filepath.Join(a.Dir, markerFile)); stat != nil {
		t.Fatal(stat)
	}
}

func TestAllowWithoutMarker(t *testing.T) {
	w := fullWorld()
	f := &fake{out: w.reply}
	a := ready(t, f)
	if err := a.Cleanup(context.Background(), CleanupOption{}); err != nil || len(f.snapshot()) != 0 {
		t.Fatal(err)
	}
	if err := a.Cleanup(context.Background(), CleanupOption{AllowWithoutMarker: true, Spec: specOK()}); err != nil {
		t.Fatal(err)
	}
	sameArgv(t, f.snapshot(), append(wantCleanupProbes(true), wantDeletes("br0")...))
	f = &fake{out: func(argv []string) ([]byte, error) {
		if argv[0] == "ipset" && slices.Contains(argv, "-n") {
			return []byte("routepanel_bypass\n"), nil
		}
		if argv[0] == "ipset" {
			return []byte("Name: routepanel_bypass\nType: hash:net\nHeader: family inet comment\nMembers:\n"), nil
		}
		return benign(argv)
	}}
	a = ready(t, f)
	err := a.Cleanup(context.Background(), CleanupOption{AllowWithoutMarker: true, Spec: specOK()})
	if !errors.Is(err, ErrForeign) {
		t.Fatal(err)
	}
	for _, c := range f.snapshot() {
		if c[0] == "ipset" && len(c) > 1 && c[1] == "destroy" {
			t.Fatal("destroyed empty foreign set")
		}
	}
}

func TestRestoreReinstallsFlushedRules(t *testing.T) {
	f := &fake{}
	a := ready(t, f)
	if err := a.Apply(context.Background(), specOK()); err != nil {
		t.Fatal(err)
	}
	w := fullWorld()
	w.natJump, w.natChain, w.mangleJump = false, false, false
	f.out = w.reply
	before := len(f.snapshot())
	if err := a.Restore(context.Background(), specOK()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(a.Dir, markerFile)); err != nil {
		t.Fatal("restore left no marker", err)
	}
	calls := f.snapshot()[before:]
	var redirected, jumped bool
	for _, c := range calls {
		if slices.Contains(c, "REDIRECT") {
			redirected = true
		}
		if slices.Contains(c, "PREROUTING") && slices.Contains(c, "routepanel_nat") && slices.Contains(c, "-A") {
			jumped = true
		}
	}
	if !redirected || !jumped {
		t.Fatal("restore did not reinstall takeover")
	}
	f.out = fullWorld().reply
	st, err := a.Status(context.Background())
	if err != nil || st.State != StateApplied || !st.Marker {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestStatus(t *testing.T) {
	f := &fake{}
	a := ready(t, f)
	st, err := a.Status(context.Background())
	if err != nil || st.State != StateAbsent || st.Marker {
		t.Fatalf("%+v %v", st, err)
	}
	for _, c := range f.snapshot() {
		if c[0] == "modprobe" {
			t.Fatal("status loaded a module")
		}
	}
	if err := a.Apply(context.Background(), specOK()); err != nil {
		t.Fatal(err)
	}
	w := fullWorld()
	f.out = w.reply
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
	st, err = a.Status(context.Background())
	if err != nil || st.State != StateApplied || !st.Marker {
		t.Fatalf("%+v %v", st, err)
	}
	f.out = func(argv []string) ([]byte, error) {
		if argv[0] == "iptables" && slices.Contains(argv, "nat") {
			return []byte("-P PREROUTING ACCEPT\n-N routepanel_nat\n-A routepanel_nat SECRETTOKEN\n"), nil
		}
		return benign(argv)
	}
	st, err = a.Status(context.Background())
	if !errors.Is(err, ErrForeign) || st.State != StateForeign || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatalf("%+v %v", st, err)
	}
}

type blockingRunner struct {
	delay time.Duration
}

func (r blockingRunner) Run(ctx context.Context, _ []string) ([]byte, error) {
	timer := time.NewTimer(r.delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, errors.New("probe still running")
	}
}

func TestProbeStatusHonorsDeadline(t *testing.T) {
	a := ready(t, blockingRunner{delay: 5 * time.Second})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := a.Status(ctx)
	elapsed := time.Since(start)
	if elapsed > time.Second {
		t.Fatalf("status probe waited %s after the deadline", elapsed)
	}
	if err == nil {
		t.Fatal("blocked probe reported success")
	}
}

func TestClassifyOwnership(t *testing.T) {
	p, err := validate(specOK())
	if err != nil {
		t.Fatal(err)
	}
	if own, conflict, ok := classifyRule("0:\tfrom all lookup local\n15900:\tfrom all fwmark 0x1/0x1 lookup 159\n"); own != ownYes || conflict || !ok {
		t.Fatal(own, conflict, ok)
	}
	if own, conflict, ok := classifyRule("0:\tfrom all lookup local\n15900:\tfrom all fwmark 0x1/0x1 lookup 159\n20000:\tfrom all fwmark 0x1/0x1 lookup 100\n"); own != ownYes || !conflict || !ok {
		t.Fatal(own, conflict, ok)
	}
	if own, _, ok := classifyRule("0:\tfrom all lookup local\n20000:\tfrom all fwmark 0x1/0x1 lookup 100\n"); own != ownAbsent || !ok {
		t.Fatal(own, ok)
	}
	if own, conflict, ok := classifyRule("0:\tfrom all lookup local\n20000:\tfrom all fwmark 0x1/0x1 lookup 100\n"); !conflict || !ok || own != ownAbsent {
		t.Fatal(own, conflict, ok)
	}
	if own, _, ok := classifyRule("0:\tfrom all lookup local\n15900:\tfrom all fwmark 0x1 lookup 159\n"); own != ownForeign || !ok {
		t.Fatal(own, ok)
	}
	if own, _, ok := classifyRule("0:\tfrom all lookup local\n15900:\tfrom all fwmark 0x1/0xff lookup 159\n"); own != ownForeign || !ok {
		t.Fatal(own, ok)
	}
	if own, ok := classifyRoute("local default dev lo table 159 scope host\nlocal 127.0.0.1 dev lo table local\n"); own != ownYes || !ok {
		t.Fatal(own, ok)
	}
	if own, ok := classifyRoute("local 0.0.0.0/0 dev lo scope host table 159\nlocal 127.0.0.1 dev lo table local\n"); own != ownYes || !ok {
		t.Fatal(own, ok)
	}
	if own, ok := classifyRoute("local default dev lo table 159 scope host proto static\n"); own != ownForeign || !ok {
		t.Fatal(own, ok)
	}
	if own, ok := classifyRoute("local default dev lo table 159 scope host\ndefault via 1.2.3.4 dev lo table 159\n"); own != ownForeign || !ok {
		t.Fatal(own, ok)
	}
	chain, jump, ok := classifyTable("-P PREROUTING ACCEPT\n-N routepanel_nat\n-A routepanel_nat -m comment --comment routepanel-other -j RETURN\n", ChainNAT, "br0", natRules(p))
	if chain != ownForeign || !ok || jump != ownAbsent {
		t.Fatal(chain, jump, ok)
	}
	own, ok := classifySet("Name: routepanel_bypass\nType: hash:ip\nHeader: family inet comment\nMembers:\n", bypassCIDRs(p.cidr))
	if own != ownForeign || !ok {
		t.Fatal(own, ok)
	}
	own, ok = classifySet("Name: routepanel_bypass\nType: hash:net\nHeader: family inet comment\nMembers:\n1.2.3.0/24 comment \"routepanel\"\n", bypassCIDRs(p.cidr))
	if own != ownForeign || !ok {
		t.Fatal(own, ok)
	}
}

func TestNewRefusesLiveAndNil(t *testing.T) {
	if _, err := New("", &fake{}); err == nil {
		t.Fatal("empty dir")
	}
	if _, err := New("/", &fake{}); err == nil {
		t.Fatal("root dir")
	}
	if _, err := New("/jffs", &fake{}); err == nil {
		t.Fatal("jffs dir")
	}
	if _, err := New("/jffs/routepanel-center/net", &fake{}); err == nil {
		t.Fatal("center dir without live")
	}
	if _, err := New(t.TempDir(), nil); err == nil {
		t.Fatal("nil runner")
	}
	run := &fake{}
	before, beforeErr := os.Lstat("/jffs")
	if _, err := NewLive("/jffs/routepanel-center/net", run); os.IsNotExist(beforeErr) && err == nil {
		t.Fatal("NewLive accepted a missing live directory")
	}
	if _, afterErr := os.Lstat("/jffs"); os.IsNotExist(beforeErr) && afterErr == nil {
		t.Fatal("created /jffs")
	}
	if beforeErr == nil {
		after, afterErr := os.Lstat("/jffs")
		if afterErr != nil || !os.SameFile(before, after) {
			t.Fatal("live check changed /jffs", afterErr)
		}
	}
	for _, path := range []string{"/", "/jffs", "/jffs/scripts", "/jffs/routepanel-center", "/jffs/routepanel-center/net/extra"} {
		if _, err := NewLive(path, run); err == nil {
			t.Fatalf("live accepted %s", path)
		}
	}
	if len(run.snapshot()) != 0 {
		t.Fatal("constructor ran a command")
	}
}

func TestLooseAndLinkedStateDir(t *testing.T) {
	dir := realTempDir(t)
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	a, err := New(dir, &fake{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Status(context.Background()); err == nil {
		t.Fatal("0755 state directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(realTempDir(t), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	linked, err := New(link, &fake{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := linked.Status(context.Background()); err == nil {
		t.Fatal("followed state directory symlink")
	}
	if _, err := a.Status(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestOpenTree(t *testing.T) {
	base := realTempDir(t)
	netDir := filepath.Join(base, "jffs", "routepanel-center", "net")
	if err := os.MkdirAll(netDir, 0755); err != nil {
		t.Fatal(err)
	}
	root, err := OpenTree(base, "jffs", "routepanel-center", "net")
	if err != nil {
		t.Fatal(err)
	}
	opened, err := root.Lstat(".")
	root.Close()
	info, lerr := os.Lstat(netDir)
	if err != nil || lerr != nil || !os.SameFile(info, opened) {
		t.Fatal(err, lerr)
	}
	parent, err := OpenTree(base, "jffs", "routepanel-center")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(netDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := EnsureDir(parent, "net", 0700); err != nil {
		t.Fatal(err)
	}
	parent.Close()
	info, err = os.Lstat(netDir)
	if err != nil || info.Mode() != os.ModeDir|0700 {
		t.Fatalf("mode %v %v", info, err)
	}
	linkBase := realTempDir(t)
	real := filepath.Join(linkBase, "real")
	if err := os.MkdirAll(filepath.Join(real, "routepanel-center", "net"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(linkBase, "jffs")); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenTree(linkBase, "jffs", "routepanel-center", "net"); err == nil {
		t.Fatal("ancestor symlink")
	}
	leaf := realTempDir(t)
	if err := os.MkdirAll(filepath.Join(leaf, "jffs", "routepanel-center"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(leaf, "jffs", "routepanel-center", "net")); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenTree(leaf, "jffs", "routepanel-center", "net"); err == nil {
		t.Fatal("leaf symlink")
	}
	fileBase := realTempDir(t)
	if err := os.WriteFile(filepath.Join(fileBase, "jffs"), []byte("nope"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenTree(fileBase, "jffs"); err == nil {
		t.Fatal("file component")
	}
	if _, err := OpenTree(filepath.Join(fileBase, "jffs")); err == nil {
		t.Fatal("opened a file")
	}
	before, beforeErr := os.Lstat("/jffs")
	if _, err := OpenTree("/", "jffs", "routepanel-center", "net"); os.IsNotExist(beforeErr) && err == nil {
		t.Fatal("opened missing live tree")
	}
	after, afterErr := os.Lstat("/jffs")
	if os.IsNotExist(beforeErr) && afterErr == nil {
		t.Fatal("created /jffs")
	}
	if beforeErr == nil && (afterErr != nil || !os.SameFile(before, after)) {
		t.Fatal("live walk changed /jffs", afterErr)
	}
}

func TestOpenTreeFromFilesystemRoot(t *testing.T) {
	base := realTempDir(t)
	leaf := filepath.Join(base, "a", "b", "c")
	if err := os.MkdirAll(leaf, 0755); err != nil {
		t.Fatal(err)
	}
	opened, err := OpenTree(leaf)
	if err != nil {
		t.Fatal(err)
	}
	got, gerr := opened.Lstat(".")
	opened.Close()
	info, lerr := os.Lstat(leaf)
	if gerr != nil || lerr != nil || !os.SameFile(info, got) {
		t.Fatal(gerr, lerr)
	}
	byParts, err := OpenTree(base, "a", "b", "c")
	if err != nil {
		t.Fatal(err)
	}
	got, gerr = byParts.Lstat(".")
	byParts.Close()
	if gerr != nil || !os.SameFile(info, got) {
		t.Fatal(gerr)
	}
	for _, path := range []string{base + "//a/b/c", base + "/./a/b/c", base + "/a/../a/b/c"} {
		cleaned, err := OpenTree(path)
		if err != nil {
			t.Fatal(path, err)
		}
		got, gerr = cleaned.Lstat(".")
		cleaned.Close()
		if gerr != nil || !os.SameFile(info, got) {
			t.Fatalf("%s %v", path, gerr)
		}
	}
	slash, err := OpenTree("/")
	if err != nil {
		t.Fatal(err)
	}
	got, gerr = slash.Lstat(".")
	slash.Close()
	rootInfo, rerr := os.Lstat("/")
	if gerr != nil || rerr != nil || !os.SameFile(rootInfo, got) {
		t.Fatal(gerr, rerr)
	}
	if _, err := OpenTree(""); !errors.Is(err, errTree) {
		t.Fatal(err)
	}
	for _, part := range []string{".", "..", "", "a/b"} {
		if _, err := OpenTree(base, part); !errors.Is(err, errTree) {
			t.Fatalf("part %q: %v", part, err)
		}
	}
	real := filepath.Join(base, "real")
	if err := os.MkdirAll(filepath.Join(real, "child"), 0755); err != nil {
		t.Fatal(err)
	}
	links := [][]string{
		{"s1"},
		{"a", "s2"},
		{"a", "b", "s3"},
	}
	for _, elems := range links {
		path := filepath.Join(append([]string{base}, elems...)...)
		if err := os.Symlink(real, path); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenTree(path); !errors.Is(err, errTree) {
			t.Fatalf("absolute %s: %v", path, err)
		}
		if _, err := OpenTree(filepath.Join(path, "child")); !errors.Is(err, errTree) {
			t.Fatalf("through %s: %v", path, err)
		}
		if _, err := OpenTree(base, elems...); !errors.Is(err, errTree) {
			t.Fatalf("parts %v: %v", elems, err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "file"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "a", "file2"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(base, "file"), filepath.Join(base, "a", "file2")} {
		if _, err := OpenTree(path); !errors.Is(err, errTree) {
			t.Fatalf("file %s: %v", path, err)
		}
	}
	if _, err := OpenTree(base, "file"); !errors.Is(err, errTree) {
		t.Fatal(err)
	}
	if _, err := OpenTree(base, "a", "file2"); !errors.Is(err, errTree) {
		t.Fatal(err)
	}
	before, beforeErr := os.Lstat("/jffs")
	if _, err := OpenTree("/", "jffs", "routepanel-center", "net"); os.IsNotExist(beforeErr) && !errors.Is(err, errTree) {
		t.Fatal(err)
	}
	after, afterErr := os.Lstat("/jffs")
	if os.IsNotExist(beforeErr) && afterErr == nil {
		t.Fatal("created /jffs")
	}
	if beforeErr == nil && (afterErr != nil || !os.SameFile(before, after)) {
		t.Fatal("live walk changed /jffs", afterErr)
	}
	if st, err := os.Lstat("/var"); err == nil && st.Mode()&os.ModeSymlink != 0 {
		if _, err := OpenTree("/var"); !errors.Is(err, errTree) {
			t.Fatal("followed /var", err)
		}
	}
}

func TestWithoutWaitFlag(t *testing.T) {
	orig := []string{"iptables", "-w", "-t", "nat", "-S"}
	got := withoutWaitFlag(orig)
	if !slices.Equal(got, []string{"iptables", "-t", "nat", "-S"}) {
		t.Fatalf("unexpected rewritten argv %q", got)
	}
	if !slices.Equal(orig, []string{"iptables", "-w", "-t", "nat", "-S"}) {
		t.Fatal("input argv was mutated")
	}
	for _, keep := range [][]string{
		{"iptables", "-t", "nat", "-S"},
		{"ipset", "list", "-n"},
		{"ip", "rule", "show"},
	} {
		if out := withoutWaitFlag(keep); !slices.Equal(out, keep) {
			t.Fatalf("argv changed unexpectedly: %q -> %q", keep, out)
		}
	}
}

func TestExecArgv(t *testing.T) {
	cmd, err := newCommand(context.Background(), []string{"iptables", "-w", "-t", "nat", "-S"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cmd.Args, []string{"iptables", "-w", "-t", "nat", "-S"}) || cmd.Stderr == nil {
		t.Fatalf("%q", cmd.Args)
	}
	if len(cmd.Env) != 3 || !strings.HasPrefix(cmd.Env[0], "PATH=/opt/sbin:") {
		t.Fatal(cmd.Env)
	}
	_, err = Exec().Run(context.Background(), []string{"sh", "-c", "echo SECRETTOKEN"})
	if !errors.Is(err, ErrUnknown) || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Fatal(err)
	}
}

type world struct {
	mu                        sync.Mutex
	mangleJump, natJump       bool
	mangleChain, natChain     bool
	rule, route, set          bool
	mangleForeign, natForeign bool
}

func fullWorld() *world {
	return &world{mangleJump: true, natJump: true, mangleChain: true, natChain: true, rule: true, route: true, set: true}
}

func (w *world) reply(argv []string) ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case argv[0] == "iptables" && slices.Contains(argv, "-S") && slices.Contains(argv, "mangle"):
		return []byte(w.table(w.mangleChain, w.mangleJump, w.mangleForeign, "routepanel_mangle", mangleRules(mustPlan()))), nil
	case argv[0] == "iptables" && slices.Contains(argv, "-S") && slices.Contains(argv, "nat"):
		return []byte(w.table(w.natChain, w.natJump, w.natForeign, "routepanel_nat", natRules(mustPlan()))), nil
	case argv[0] == "ip" && argv[1] == "rule" && argv[2] == "show":
		b := "0:\tfrom all lookup local\n32766:\tfrom all lookup main\n"
		if w.rule {
			b = "0:\tfrom all lookup local\n15900:\tfrom all fwmark 0x1/0x1 lookup 159\n32766:\tfrom all lookup main\n"
		}
		return []byte(b), nil
	case argv[0] == "ip" && len(argv) > 2 && argv[1] == "route" && argv[2] == "del":
		w.route = false
		return []byte{}, nil
	case argv[0] == "ip" && argv[1] == "route":
		b := "local 127.0.0.1 dev lo table local proto kernel scope host src 127.0.0.1\n"
		if w.route {
			b += "local default dev lo table 159 scope host\n"
		}
		return []byte(b), nil
	case len(argv) > 1 && argv[0] == "ip" && argv[1] == "link":
		return []byte("2: br0: <BROADCAST,UP>\n"), nil
	case argv[0] == "ipset" && slices.Contains(argv, "-n"):
		if w.set {
			return []byte("routepanel_bypass\n"), nil
		}
		return []byte{}, nil
	case argv[0] == "ipset" && len(argv) > 1 && argv[1] == "list":
		return []byte(ownedSet(bypassCIDRs(mustPlan().cidr))), nil
	case argv[0] == "iptables" && slices.Contains(argv, "-D") && slices.Contains(argv, "mangle"):
		w.mangleJump = false
		return []byte{}, nil
	case argv[0] == "iptables" && slices.Contains(argv, "-D") && slices.Contains(argv, "nat"):
		w.natJump = false
		return []byte{}, nil
	case argv[0] == "iptables" && slices.Contains(argv, "-X") && slices.Contains(argv, "mangle"):
		w.mangleChain = false
		return []byte{}, nil
	case argv[0] == "iptables" && slices.Contains(argv, "-X") && slices.Contains(argv, "nat"):
		w.natChain = false
		return []byte{}, nil
	case argv[0] == "ip" && argv[1] == "rule" && argv[2] == "del":
		w.rule = false
		return []byte{}, nil
	case argv[0] == "ipset" && argv[1] == "destroy":
		w.set = false
		return []byte{}, nil
	default:
		return []byte{}, nil
	}
}

func mustPlan() plan {
	p, err := validate(specOK())
	if err != nil {
		panic(err)
	}
	return p
}

func ownedSet(members []string) string {
	b := "Name: routepanel_bypass\nType: hash:net\nHeader: family inet hashsize 1024 maxelem 65536 comment\nMembers:\n"
	for _, cidr := range members {
		b += cidr + " comment \"routepanel\"\n"
	}
	return b
}

func (w *world) table(chain, jump, foreign bool, name string, rules [][]string) string {
	b := "-P PREROUTING ACCEPT\n-P INPUT ACCEPT\n-P OUTPUT ACCEPT\n-P POSTROUTING ACCEPT\n"
	if !chain && !jump {
		return b
	}
	if chain {
		b += "-N " + name + "\n"
		if foreign {
			b += "-A " + name + " -j ACCEPT\n"
		} else {
			for _, rule := range rules {
				b += strings.Join(rule, " ") + "\n"
			}
		}
	}
	if jump {
		b += "-A PREROUTING -i br0 -m comment --comment routepanel -j " + name + "\n"
	}
	return b
}

func wantCleanupProbes(set bool) [][]string {
	p := [][]string{
		{"iptables", "-w", "-t", "mangle", "-S"},
		{"iptables", "-w", "-t", "nat", "-S"},
		{"ip", "rule", "show"},
		{"ip", "route", "show", "table", "all"},
		{"ipset", "list", "-n"},
	}
	if set {
		p = append(p, []string{"ipset", "list", "routepanel_bypass"})
	}
	return p
}

func wantDeletes(iface string) [][]string {
	return [][]string{
		{"iptables", "-w", "-t", "mangle", "-D", "PREROUTING", "-i", iface, "-m", "comment", "--comment", "routepanel", "-j", "routepanel_mangle"},
		{"iptables", "-w", "-t", "nat", "-D", "PREROUTING", "-i", iface, "-m", "comment", "--comment", "routepanel", "-j", "routepanel_nat"},
		{"ip", "rule", "del", "fwmark", "0x1/0x1", "lookup", "159", "priority", "15900"},
		{"ip", "route", "del", "local", "0.0.0.0/0", "dev", "lo", "table", "159"},
		{"iptables", "-w", "-t", "mangle", "-F", "routepanel_mangle"},
		{"iptables", "-w", "-t", "mangle", "-X", "routepanel_mangle"},
		{"iptables", "-w", "-t", "nat", "-F", "routepanel_nat"},
		{"iptables", "-w", "-t", "nat", "-X", "routepanel_nat"},
		{"ipset", "destroy", "routepanel_bypass"},
	}
}
