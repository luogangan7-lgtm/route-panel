//go:build linux || darwin

// Package routernet owns one LAN forwarder: private bypass set, DNS DNAT, TCP redirect, and UDP TPROXY.
// Callers pass a private state directory and a Runner. Apply does not edit dnsmasq or boot scripts.
package routernet

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

const (
	// RouteTable and RulePriority are fixed. Apply refuses if either is already used
	// by a rule that is not exactly fwmark 0x1/0x1 lookup 159 at priority 15900,
	// or if table 159 contains anything other than local 0.0.0.0/0 dev lo.
	RouteTable   = "159"
	RulePriority = "15900"
	FWMark       = "0x1/0x1"
	SetBypass    = "routepanel_bypass"
	ChainNAT     = "routepanel_nat"
	ChainMangle  = "routepanel_mangle"
	ownComment   = "routepanel"
	lockFile     = "routepanel.lock"
	markerFile   = "routepanel.marker"
	markerNew    = "routepanel.marker.new"
	maxProbe     = 256 << 10
	maxMarker    = 4096
	StateAbsent  = "absent"
	StateApplied = "applied"
	StateBusy    = "busy"
	StateForeign = "foreign"
	StateUnknown = "unknown"
)

var (
	ErrBusy        = errors.New("forwarder busy")
	ErrInvalidLAN  = errors.New("invalid lan")
	ErrInvalidPort = errors.New("invalid port")
	ErrTool        = errors.New("tool unavailable")
	ErrConflict    = errors.New("forwarder conflict")
	ErrForeign     = errors.New("foreign network resource")
	ErrUnknown     = errors.New("forwarder state unknown")
	ErrFailed      = errors.New("forwarder change failed")
	errNoMarker    = errors.New("no marker")
	ifaceName      = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{0,14}$`)
	nvramKey       = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)
)

// Failure is a classified error. Step is a fixed token, never command output.
type Failure struct {
	Kind error
	Step string
}

func (f *Failure) Error() string {
	if f == nil || f.Kind == nil {
		return ""
	}
	if f.Step == "" {
		return f.Kind.Error()
	}
	return f.Kind.Error() + ": " + f.Step
}

func (f *Failure) Unwrap() error {
	if f == nil {
		return nil
	}
	return f.Kind
}

func fail(kind error, step string) error { return &Failure{Kind: kind, Step: step} }

// Runner executes one argv. Implementations must not join a shell command.
type Runner interface {
	Run(ctx context.Context, argv []string) ([]byte, error)
}

// Store reads one injected setting. Empty value means the key is absent.
// Errors become ErrUnknown and are not returned to the caller.
type Store interface {
	Get(ctx context.Context, key string) (string, error)
}

// Spec is the LAN forwarder requested by a future panel. Mask is a prefix length or a dotted mask.
type Spec struct {
	Iface      string
	IP         string
	Mask       string
	RedirPort  int
	TProxyPort int
	DNSPort    int
}

// Conflicts is an injected view of AiProtection, QoS, traffic analysis, and flow cache.
// Set must be true to use the fields. Empty or non 0/1 values are unknown.
// FlowCache is fc_disable and CTF is ctf_disable: 1 means acceleration is off.
type Conflicts struct {
	Set          bool
	AiProtection string
	QoS          string
	Traffic      string
	FlowCache    string
	CTF          string
}

// CleanupOption removes this adapter's rules.
// Without a marker, rules are removed only when AllowWithoutMarker is set and every rule carries the routepanel comment.
type CleanupOption struct {
	AllowWithoutMarker bool
	Spec               Spec
}

// Status is the locked observation of the marker and owned names.
type Status struct {
	State  string
	Marker bool
}

type plan struct {
	iface  string
	ip     string
	bits   int
	cidr   string
	redir  int
	tproxy int
	dns    int
}

type action struct {
	step string
	argv []string
	undo [][]string
}

type ownership int

const (
	ownAbsent ownership = iota
	ownYes
	ownEmpty
	ownForeign
)

type seen struct {
	mangleChain ownership
	mangleJump  ownership
	natChain    ownership
	natJump     ownership
	rule        ownership
	route       ownership
	set         ownership
}

// Adapter is safe for one Apply or Cleanup at a time. The lock file is the forwarder lock.
type Adapter struct {
	Dir       string
	Run       Runner
	Store     Store
	Conflicts Conflicts
}

// New requires an absolute-or-cleanable private directory and a Runner.
// A nil Runner is refused so tests cannot fall through to the host network tools.
func New(dir string, run Runner) (*Adapter, error) {
	if run == nil || strings.TrimSpace(dir) == "" {
		return nil, fail(ErrUnknown, "lock")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fail(ErrUnknown, "lock")
	}
	abs = filepath.Clean(abs)
	if abs == string(filepath.Separator) || abs == "/jffs" || strings.HasPrefix(abs, "/jffs/") {
		return nil, fail(ErrUnknown, "lock")
	}
	return &Adapter{Dir: abs, Run: run}, nil
}

// Apply installs owned rules or returns ErrBusy when the lock or marker is already held.
// A failed step rolls back only the steps this call completed.
func (a *Adapter) Apply(ctx context.Context, spec Spec) error {
	return a.withLock(func(root *os.Root) error {
		if _, err := readMarker(root); err == nil {
			return fail(ErrBusy, "marker")
		} else if !errors.Is(err, errNoMarker) {
			return err
		}
		p, err := a.resolve(ctx, spec)
		if err != nil {
			return err
		}
		if err := a.conflicts(ctx); err != nil {
			return err
		}
		if err := a.probeApply(ctx, p); err != nil {
			return err
		}
		if err := publishMarker(root, p); err != nil {
			return err
		}
		var done []action
		for _, act := range actions(p) {
			if _, err := a.run(ctx, act.argv); err != nil {
				if rollback(ctx, a, done) != nil {
					return fail(ErrFailed, "rollback")
				}
				if removeMarker(root) != nil {
					return fail(ErrFailed, "marker")
				}
				return fail(ErrFailed, act.step)
			}
			done = append(done, act)
		}
		return nil
	})
}

// Cleanup deletes owned jumps, chains, policy routing, the bypass set, and the marker.
// It is safe to retry. Foreign names with the same identifier are left in place.
func (a *Adapter) Cleanup(ctx context.Context, opt CleanupOption) error {
	return a.withLock(func(root *os.Root) error {
		p, err := readMarker(root)
		have := err == nil
		if err != nil && !errors.Is(err, errNoMarker) {
			return err
		}
		if !have && !opt.AllowWithoutMarker {
			return nil
		}
		if !have {
			p, err = validate(opt.Spec)
			if err != nil {
				return err
			}
		}
		view, err := a.probeOwned(ctx, p)
		if err != nil {
			return err
		}
		if view.blocked(have) {
			return fail(ErrForeign, "present")
		}
		for _, argv := range deletes(p, view, have) {
			if _, err := a.run(ctx, argv); err != nil {
				return fail(ErrFailed, "cleanup")
			}
		}
		if have && removeMarker(root) != nil {
			return fail(ErrFailed, "marker")
		}
		return nil
	})
}

// Status does not load kernel modules and does not change rules.
func (a *Adapter) Status(ctx context.Context) (Status, error) {
	var st Status
	err := a.withLock(func(root *os.Root) error {
		p, err := readMarker(root)
		switch {
		case err == nil:
			st.Marker = true
		case errors.Is(err, errNoMarker):
		default:
			st.State = StateUnknown
			return err
		}
		view, err := a.probeOwned(ctx, p)
		if err != nil {
			st.State = StateUnknown
			return err
		}
		if view.blocked(st.Marker) {
			st.State = StateForeign
			return fail(ErrForeign, "present")
		}
		if st.Marker {
			st.State = StateApplied
			return nil
		}
		if view.present() {
			st.State = StateForeign
			return fail(ErrForeign, "present")
		}
		st.State = StateAbsent
		return nil
	})
	if errors.Is(err, ErrBusy) {
		return Status{State: StateBusy}, err
	}
	if err != nil && st.State == "" {
		st.State = StateUnknown
	}
	return st, err
}

func (a *Adapter) withLock(fn func(*os.Root) error) error {
	if a == nil || a.Run == nil {
		return fail(ErrUnknown, "lock")
	}
	info, err := os.Lstat(a.Dir)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || info.Mode() != os.ModeDir|0700 {
		return fail(ErrUnknown, "lock")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Geteuid()) {
		return fail(ErrUnknown, "lock")
	}
	root, err := os.OpenRoot(a.Dir)
	if err != nil {
		return fail(ErrUnknown, "lock")
	}
	defer root.Close()
	if err := rejectSymlink(root, lockFile); err != nil {
		return err
	}
	f, err := root.OpenFile(lockFile, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return fail(ErrUnknown, "lock")
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK) {
			return fail(ErrBusy, "lock")
		}
		return fail(ErrUnknown, "lock")
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	if info, err := f.Stat(); err != nil || info.Mode().Perm() != 0600 {
		if err := f.Chmod(0600); err != nil {
			return fail(ErrUnknown, "lock")
		}
	}
	return fn(root)
}

func (a *Adapter) resolve(ctx context.Context, spec Spec) (plan, error) {
	if spec.Iface == "" && spec.IP == "" && spec.Mask == "" {
		st := a.store()
		iface, err1 := st.Get(ctx, "lan_ifname")
		ip, err2 := st.Get(ctx, "lan_ipaddr")
		mask, err3 := st.Get(ctx, "lan_netmask")
		if err1 != nil || err2 != nil || err3 != nil {
			return plan{}, fail(ErrUnknown, "lan")
		}
		spec.Iface, spec.IP, spec.Mask = cleanSetting(iface), cleanSetting(ip), cleanSetting(mask)
	} else if spec.Iface == "" || spec.IP == "" || spec.Mask == "" {
		return plan{}, fail(ErrInvalidLAN, "lan")
	}
	return validate(spec)
}

func (a *Adapter) store() Store {
	if a.Store != nil {
		return a.Store
	}
	return nvramStore{run: a.Run}
}

func (a *Adapter) conflicts(ctx context.Context) error {
	c := a.Conflicts
	if !c.Set {
		st := a.store()
		keys := []string{"wrs_protect_enable", "qos_enable", "bwdpi_enable", "fc_disable", "ctf_disable"}
		vals := make([]string, len(keys))
		for i, key := range keys {
			v, err := st.Get(ctx, key)
			if err != nil {
				return fail(ErrUnknown, "conflict")
			}
			vals[i] = cleanSetting(v)
			if vals[i] == "" && strings.TrimSpace(v) != "" {
				return fail(ErrUnknown, "conflict")
			}
		}
		c = Conflicts{Set: true, AiProtection: vals[0], QoS: vals[1], Traffic: vals[2], FlowCache: vals[3], CTF: vals[4]}
	}
	return evalConflicts(c)
}

func evalConflicts(c Conflicts) error {
	if !c.Set {
		return fail(ErrUnknown, "conflict")
	}
	for _, v := range []string{c.AiProtection, c.QoS, c.Traffic} {
		switch v {
		case "0":
		case "1":
			return fail(ErrConflict, "conflict")
		default:
			return fail(ErrUnknown, "conflict")
		}
	}
	off := false
	seenAccel := false
	for _, v := range []string{c.FlowCache, c.CTF} {
		if v == "" {
			continue
		}
		seenAccel = true
		switch v {
		case "1":
			off = true
		case "0":
			return fail(ErrConflict, "conflict")
		default:
			return fail(ErrUnknown, "conflict")
		}
	}
	if !seenAccel || !off {
		return fail(ErrUnknown, "conflict")
	}
	return nil
}

func cleanSetting(v string) string {
	s := strings.TrimSpace(v)
	if strings.ContainsAny(s, "\r\n \t") {
		return ""
	}
	return s
}

func (a *Adapter) probeApply(ctx context.Context, p plan) error {
	nat, err := a.tool(ctx, ipt("nat", "-S"), "iptables")
	if err != nil {
		return err
	}
	mangle, err := a.tool(ctx, ipt("mangle", "-S"), "iptables")
	if err != nil {
		return err
	}
	names, err := a.tool(ctx, []string{"ipset", "list", "-n"}, "ipset")
	if err != nil {
		return err
	}
	rules, err := a.tool(ctx, []string{"ip", "rule", "show"}, "rule")
	if err != nil {
		return err
	}
	routes, err := a.tool(ctx, []string{"ip", "route", "show", "table", "all"}, "route")
	if err != nil {
		return err
	}
	link, err := a.tool(ctx, []string{"ip", "link", "show", "dev", p.iface}, "link")
	if err != nil || !linkOK(string(link), p.iface) {
		return fail(ErrInvalidLAN, "lan")
	}
	view, ok := classify(string(nat), string(mangle), string(names), "", string(rules), string(routes), p.iface)
	if !ok {
		return fail(ErrUnknown, "probe")
	}
	if view.present() {
		return fail(ErrForeign, "present")
	}
	if _, err := a.tool(ctx, []string{"modprobe", "xt_TPROXY"}, "modprobe"); err != nil {
		return err
	}
	return nil
}

func (a *Adapter) probeOwned(ctx context.Context, p plan) (seen, error) {
	mangle, err := a.tool(ctx, ipt("mangle", "-S"), "iptables")
	if err != nil {
		return seen{}, err
	}
	nat, err := a.tool(ctx, ipt("nat", "-S"), "iptables")
	if err != nil {
		return seen{}, err
	}
	rules, err := a.tool(ctx, []string{"ip", "rule", "show"}, "rule")
	if err != nil {
		return seen{}, err
	}
	routes, err := a.tool(ctx, []string{"ip", "route", "show", "table", "all"}, "route")
	if err != nil {
		return seen{}, err
	}
	names, err := a.tool(ctx, []string{"ipset", "list", "-n"}, "ipset")
	if err != nil {
		return seen{}, err
	}
	body := ""
	if setNamed(string(names)) {
		raw, err := a.tool(ctx, []string{"ipset", "list", SetBypass}, "ipset")
		if err != nil {
			return seen{}, err
		}
		body = string(raw)
	}
	view, ok := classify(string(nat), string(mangle), string(names), body, string(rules), string(routes), p.iface)
	if !ok {
		return seen{}, fail(ErrUnknown, "probe")
	}
	return view, nil
}

func (a *Adapter) tool(ctx context.Context, argv []string, step string) ([]byte, error) {
	out, err := a.run(ctx, argv)
	if err != nil {
		return nil, fail(ErrTool, step)
	}
	return out, nil
}

func (a *Adapter) run(ctx context.Context, argv []string) ([]byte, error) {
	if len(argv) == 0 || len(argv) > 32 {
		return nil, fail(ErrUnknown, "argv")
	}
	out, err := a.Run.Run(ctx, append([]string(nil), argv...))
	if len(out) > maxProbe {
		return nil, fail(ErrUnknown, "output")
	}
	return out, err
}

func rollback(ctx context.Context, a *Adapter, done []action) error {
	for i := len(done) - 1; i >= 0; i-- {
		for _, argv := range done[i].undo {
			if _, err := a.run(ctx, argv); err != nil {
				return err
			}
		}
	}
	return nil
}

type nvramStore struct{ run Runner }

func (n nvramStore) Get(ctx context.Context, key string) (string, error) {
	if !nvramKey.MatchString(key) {
		return "", fail(ErrUnknown, "conflict")
	}
	out, err := n.run.Run(ctx, []string{"nvram", "get", key})
	if err != nil || len(out) > 256 {
		return "", fail(ErrUnknown, "conflict")
	}
	return string(out), nil
}

func validate(spec Spec) (plan, error) {
	if !ifaceName.MatchString(spec.Iface) {
		return plan{}, fail(ErrInvalidLAN, "lan")
	}
	addr, err := netip.ParseAddr(spec.IP)
	if err != nil || !addr.Is4() || !addr.IsPrivate() {
		return plan{}, fail(ErrInvalidLAN, "lan")
	}
	bits, err := parseBits(spec.Mask)
	if err != nil {
		return plan{}, fail(ErrInvalidLAN, "lan")
	}
	prefix, err := addr.Prefix(bits)
	if err != nil || !prefix.IsValid() {
		return plan{}, fail(ErrInvalidLAN, "lan")
	}
	if err := checkPorts(spec.RedirPort, spec.TProxyPort, spec.DNSPort); err != nil {
		return plan{}, err
	}
	return plan{
		iface: spec.Iface, ip: addr.String(), bits: bits, cidr: prefix.Masked().String(),
		redir: spec.RedirPort, tproxy: spec.TProxyPort, dns: spec.DNSPort,
	}, nil
}

func parseBits(mask string) (int, error) {
	if mask == "" || strings.ContainsAny(mask, " \t\r\n/") {
		return 0, ErrInvalidLAN
	}
	if !strings.Contains(mask, ".") {
		n, err := strconv.Atoi(mask)
		if err != nil || n < 8 || n > 30 {
			return 0, ErrInvalidLAN
		}
		return n, nil
	}
	ip := net.ParseIP(mask)
	if ip == nil || ip.To4() == nil {
		return 0, ErrInvalidLAN
	}
	ones, bits := net.IPMask(ip.To4()).Size()
	if bits != 32 || ones < 8 || ones > 30 {
		return 0, ErrInvalidLAN
	}
	return ones, nil
}

func checkPorts(ports ...int) error {
	seenPort := make(map[int]struct{}, len(ports))
	for _, p := range ports {
		if p < 1 || p > 65535 {
			return fail(ErrInvalidPort, "port")
		}
		if _, ok := seenPort[p]; ok {
			return fail(ErrInvalidPort, "port")
		}
		seenPort[p] = struct{}{}
	}
	return nil
}

// bypassNets is the direct-connect whitelist. 198.18.0.0/15 is omitted because
// version 2 pins fake-ip to 198.18.0.1/16; bypassing that range would drop it.
var bypassNets = []string{
	"0.0.0.0/8",
	"10.0.0.0/8",
	"100.64.0.0/10",
	"127.0.0.0/8",
	"169.254.0.0/16",
	"172.16.0.0/12",
	"192.0.0.0/24",
	"192.0.2.0/24",
	"192.168.0.0/16",
	"198.51.100.0/24",
	"203.0.113.0/24",
	"224.0.0.0/4",
	"240.0.0.0/4",
	"255.255.255.255/32",
}

func bypassCIDRs(lan string) []string {
	out := append([]string(nil), bypassNets...)
	for _, cidr := range out {
		if cidr == lan {
			return out
		}
	}
	return append(out, lan)
}

func actions(p plan) []action {
	acts := []action{{
		step: "ipset-create",
		argv: []string{"ipset", "create", SetBypass, "hash:net", "family", "inet", "comment"},
		undo: [][]string{{"ipset", "destroy", SetBypass}},
	}}
	for _, cidr := range bypassCIDRs(p.cidr) {
		acts = append(acts, action{
			step: "ipset-add",
			argv: []string{"ipset", "add", SetBypass, cidr, "comment", ownComment, "-exist"},
		})
	}
	dst := p.ip + ":" + strconv.Itoa(p.dns)
	acts = append(acts,
		action{step: "nat-chain", argv: ipt("nat", "-N", ChainNAT), undo: [][]string{ipt("nat", "-F", ChainNAT), ipt("nat", "-X", ChainNAT)}},
		action{step: "nat-dns", argv: ipt("nat", "-A", ChainNAT, "-p", "udp", "--dport", "53", "-m", "comment", "--comment", ownComment, "-j", "DNAT", "--to-destination", dst)},
		action{step: "nat-dns", argv: ipt("nat", "-A", ChainNAT, "-p", "tcp", "--dport", "53", "-m", "comment", "--comment", ownComment, "-j", "DNAT", "--to-destination", dst)},
		action{step: "nat-bypass", argv: ipt("nat", "-A", ChainNAT, "-p", "tcp", "-m", "set", "--match-set", SetBypass, "dst", "-m", "comment", "--comment", ownComment, "-j", "RETURN")},
		action{step: "nat-redirect", argv: ipt("nat", "-A", ChainNAT, "-p", "tcp", "-m", "comment", "--comment", ownComment, "-j", "REDIRECT", "--to-ports", strconv.Itoa(p.redir))},
		action{step: "mangle-chain", argv: ipt("mangle", "-N", ChainMangle), undo: [][]string{ipt("mangle", "-F", ChainMangle), ipt("mangle", "-X", ChainMangle)}},
		action{step: "mangle-bypass", argv: ipt("mangle", "-A", ChainMangle, "-m", "set", "--match-set", SetBypass, "dst", "-m", "comment", "--comment", ownComment, "-j", "RETURN")},
		// mangle PREROUTING runs before nat PREROUTING, so UDP 53 must return before TPROXY.
		action{step: "mangle-dns", argv: ipt("mangle", "-A", ChainMangle, "-p", "udp", "--dport", "53", "-m", "comment", "--comment", ownComment, "-j", "RETURN")},
		action{step: "mangle-tproxy", argv: ipt("mangle", "-A", ChainMangle, "-p", "udp", "-m", "comment", "--comment", ownComment, "-j", "TPROXY", "--on-port", strconv.Itoa(p.tproxy), "--tproxy-mark", FWMark)},
		action{step: "route", argv: []string{"ip", "route", "add", "local", "0.0.0.0/0", "dev", "lo", "table", RouteTable}, undo: [][]string{{"ip", "route", "del", "local", "0.0.0.0/0", "dev", "lo", "table", RouteTable}}},
		action{step: "rule", argv: []string{"ip", "rule", "add", "fwmark", FWMark, "lookup", RouteTable, "priority", RulePriority}, undo: [][]string{{"ip", "rule", "del", "fwmark", FWMark, "lookup", RouteTable, "priority", RulePriority}}},
		action{step: "nat-jump", argv: jumpArgv("nat", p.iface, ChainNAT, "-A"), undo: [][]string{jumpArgv("nat", p.iface, ChainNAT, "-D")}},
		action{step: "mangle-jump", argv: jumpArgv("mangle", p.iface, ChainMangle, "-A"), undo: [][]string{jumpArgv("mangle", p.iface, ChainMangle, "-D")}},
	)
	return acts
}

func deletes(p plan, view seen, marker bool) [][]string {
	var out [][]string
	if view.mangleJump == ownYes {
		out = append(out, jumpArgv("mangle", p.iface, ChainMangle, "-D"))
	}
	if view.natJump == ownYes {
		out = append(out, jumpArgv("nat", p.iface, ChainNAT, "-D"))
	}
	if view.rule == ownYes {
		out = append(out, []string{"ip", "rule", "del", "fwmark", FWMark, "lookup", RouteTable, "priority", RulePriority})
	}
	if view.route == ownYes {
		out = append(out, []string{"ip", "route", "del", "local", "0.0.0.0/0", "dev", "lo", "table", RouteTable})
	}
	if view.mangleChain == ownYes || (view.mangleChain == ownEmpty && marker) {
		out = append(out, ipt("mangle", "-F", ChainMangle), ipt("mangle", "-X", ChainMangle))
	}
	if view.natChain == ownYes || (view.natChain == ownEmpty && marker) {
		out = append(out, ipt("nat", "-F", ChainNAT), ipt("nat", "-X", ChainNAT))
	}
	if view.set == ownYes || (view.set == ownEmpty && marker) {
		out = append(out, []string{"ipset", "destroy", SetBypass})
	}
	return out
}

func ipt(table string, args ...string) []string {
	return append([]string{"iptables", "-w", "-t", table}, args...)
}

func jumpArgv(table, iface, chain, op string) []string {
	return ipt(table, op, "PREROUTING", "-i", iface, "-m", "comment", "--comment", ownComment, "-j", chain)
}

func (s seen) present() bool {
	for _, o := range []ownership{s.mangleChain, s.mangleJump, s.natChain, s.natJump, s.rule, s.route, s.set} {
		if o != ownAbsent {
			return true
		}
	}
	return false
}

func (s seen) blocked(marker bool) bool {
	for _, o := range []ownership{s.mangleChain, s.mangleJump, s.natChain, s.natJump, s.rule, s.route, s.set} {
		if o == ownForeign {
			return true
		}
		if !marker && o == ownEmpty {
			return true
		}
	}
	return false
}

func classify(nat, mangle, names, body, rules, routes, iface string) (seen, bool) {
	var view seen
	var ok bool
	view.natChain, view.natJump, ok = classifyTable(nat, ChainNAT, iface)
	if !ok {
		return seen{}, false
	}
	view.mangleChain, view.mangleJump, ok = classifyTable(mangle, ChainMangle, iface)
	if !ok {
		return seen{}, false
	}
	view.rule, ok = classifyRule(rules)
	if !ok {
		return seen{}, false
	}
	view.route, ok = classifyRoute(routes)
	if !ok {
		return seen{}, false
	}
	if !namesOK(names) {
		return seen{}, false
	}
	if !setNamed(names) {
		view.set = ownAbsent
		return view, true
	}
	if body == "" {
		view.set = ownForeign
		return view, true
	}
	view.set, ok = classifySet(body)
	if !ok {
		return seen{}, false
	}
	return view, true
}

func classifyTable(out, chain, iface string) (ownership, ownership, bool) {
	if !strings.Contains(out, "-P PREROUTING ") {
		return 0, 0, false
	}
	sawN := false
	rules := 0
	foreignRule := false
	jumps := 0
	jumpOwn := ownAbsent
	for _, raw := range strings.Split(out, "\n") {
		fields := strings.Fields(strings.TrimSpace(raw))
		if len(fields) < 2 {
			continue
		}
		if fields[0] == "-N" && fields[1] == chain {
			sawN = true
			continue
		}
		if fields[0] == "-A" && fields[1] == chain {
			rules++
			if !hasPair(fields, "--comment", ownComment) {
				foreignRule = true
			}
			continue
		}
		if hasPair(fields, "-j", chain) {
			jumps++
			if ourJump(fields, iface, chain) && jumpOwn != ownForeign {
				jumpOwn = ownYes
			} else {
				jumpOwn = ownForeign
			}
		}
	}
	chainOwn := ownAbsent
	switch {
	case foreignRule || (rules > 0 && !sawN):
		chainOwn = ownForeign
	case sawN && rules == 0:
		chainOwn = ownEmpty
	case sawN:
		chainOwn = ownYes
	}
	if jumps == 0 {
		jumpOwn = ownAbsent
	} else if jumps > 1 {
		jumpOwn = ownForeign
	}
	return chainOwn, jumpOwn, true
}

func ourJump(fields []string, iface, chain string) bool {
	return len(fields) >= 2 && fields[0] == "-A" && fields[1] == "PREROUTING" &&
		hasPair(fields, "-i", iface) && hasPair(fields, "--comment", ownComment) && hasPair(fields, "-j", chain)
}

func classifyRule(out string) (ownership, bool) {
	if !strings.Contains(out, "lookup") {
		return 0, false
	}
	n := 0
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		pri, rest, ok := strings.Cut(line, ":")
		if !ok {
			return 0, false
		}
		fields := strings.Fields(rest)
		lookup := pair(fields, "lookup")
		if strings.TrimSpace(pri) != RulePriority && lookup != RouteTable {
			continue
		}
		n++
		if !ruleOwned(strings.TrimSpace(pri), fields) {
			return ownForeign, true
		}
	}
	switch n {
	case 0:
		return ownAbsent, true
	case 1:
		return ownYes, true
	default:
		return ownForeign, true
	}
}

func ruleOwned(pri string, fields []string) bool {
	return pri == RulePriority && slices.Equal(fields, []string{"from", "all", "fwmark", FWMark, "lookup", RouteTable})
}

func classifyRoute(out string) (ownership, bool) {
	if strings.TrimSpace(out) == "" {
		return 0, false
	}
	var hits []string
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if hasPair(fields, "table", RouteTable) {
			hits = append(hits, strings.TrimSpace(line))
		}
	}
	switch len(hits) {
	case 0:
		return ownAbsent, true
	case 1:
		if routeOwned(hits[0]) {
			return ownYes, true
		}
		return ownForeign, true
	default:
		return ownForeign, true
	}
}

func routeOwned(line string) bool {
	fields := strings.Fields(line)
	if len(fields) < 4 || fields[0] != "local" || (fields[1] != "default" && fields[1] != "0.0.0.0/0") {
		return false
	}
	if !hasPair(fields, "dev", "lo") || !hasPair(fields, "table", RouteTable) {
		return false
	}
	for _, tok := range fields {
		if tok == "via" {
			return false
		}
	}
	return true
}

func namesOK(out string) bool {
	if len(out) > 0 && out[len(out)-1] != '\n' && strings.Contains(out, " ") {
		return false
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.ContainsAny(line, " \t") {
			return false
		}
	}
	return true
}

func setNamed(out string) bool {
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == SetBypass {
			return true
		}
	}
	return false
}

func classifySet(out string) (ownership, bool) {
	if strings.TrimSpace(out) == "" {
		return 0, false
	}
	header := false
	kind := false
	name := false
	members := false
	count := 0
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case line == "":
			continue
		case line == "Name: "+SetBypass:
			name = true
		case strings.HasPrefix(line, "Type:"):
			if strings.TrimSpace(strings.TrimPrefix(line, "Type:")) != "hash:net" {
				return ownForeign, true
			}
			kind = true
		case strings.HasPrefix(line, "Header:"):
			if !strings.Contains(line, "comment") {
				return ownForeign, true
			}
			header = true
		case line == "Members:":
			members = true
		case members:
			if !memberOwned(line) {
				return ownForeign, true
			}
			count++
		}
	}
	if !name || !kind || !header || !members {
		return 0, false
	}
	if count == 0 {
		return ownEmpty, true
	}
	return ownYes, true
}

func memberOwned(line string) bool {
	fields := strings.Fields(line)
	if len(fields) != 3 || fields[1] != "comment" {
		return false
	}
	if strings.Trim(fields[2], `"`) != ownComment {
		return false
	}
	p, err := netip.ParsePrefix(fields[0])
	return err == nil && p.IsValid() && p.Addr().Is4()
}

func linkOK(out, iface string) bool {
	for _, field := range strings.Fields(out) {
		if field == iface || field == iface+":" {
			return true
		}
	}
	return false
}

func hasPair(fields []string, key, val string) bool {
	for i := 0; i+1 < len(fields); i++ {
		if fields[i] == key && fields[i+1] == val {
			return true
		}
	}
	return false
}

func pair(fields []string, key string) string {
	for i := 0; i+1 < len(fields); i++ {
		if fields[i] == key {
			return fields[i+1]
		}
	}
	return ""
}

func publishMarker(root *os.Root, p plan) error {
	if err := rejectSymlink(root, markerFile); err != nil {
		return err
	}
	if err := rejectSymlink(root, markerNew); err != nil {
		return err
	}
	_ = root.Remove(markerNew)
	body := markerBody(p)
	f, err := root.OpenFile(markerNew, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fail(ErrFailed, "marker")
	}
	_, werr := f.Write(body)
	serr := f.Sync()
	cerr := f.Close()
	if werr != nil || serr != nil || cerr != nil {
		_ = root.Remove(markerNew)
		return fail(ErrFailed, "marker")
	}
	if err := root.Rename(markerNew, markerFile); err != nil {
		_ = root.Remove(markerNew)
		return fail(ErrFailed, "marker")
	}
	if err := syncRoot(root); err != nil {
		_ = removeMarker(root)
		return fail(ErrFailed, "marker")
	}
	return nil
}

func markerBody(p plan) []byte {
	var b bytes.Buffer
	b.WriteString("RPNET1\n")
	b.WriteString("iface=" + p.iface + "\n")
	b.WriteString("ip=" + p.ip + "\n")
	b.WriteString("mask=" + strconv.Itoa(p.bits) + "\n")
	b.WriteString("redir=" + strconv.Itoa(p.redir) + "\n")
	b.WriteString("tproxy=" + strconv.Itoa(p.tproxy) + "\n")
	b.WriteString("dns=" + strconv.Itoa(p.dns) + "\n")
	return b.Bytes()
}

func readMarker(root *os.Root) (plan, error) {
	if err := rejectSymlink(root, markerFile); err != nil {
		return plan{}, err
	}
	f, err := root.Open(markerFile)
	if errors.Is(err, os.ErrNotExist) {
		return plan{}, errNoMarker
	}
	if err != nil {
		return plan{}, fail(ErrUnknown, "marker")
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, maxMarker+1))
	if err != nil || len(body) > maxMarker {
		return plan{}, fail(ErrUnknown, "marker")
	}
	return parseMarker(body)
}

func parseMarker(body []byte) (plan, error) {
	lines := strings.Split(string(body), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) != 7 || lines[0] != "RPNET1" {
		return plan{}, fail(ErrUnknown, "marker")
	}
	want := []string{"iface", "ip", "mask", "redir", "tproxy", "dns"}
	vals := map[string]string{}
	for i, key := range want {
		k, v, ok := strings.Cut(lines[i+1], "=")
		if !ok || k != key || v == "" {
			return plan{}, fail(ErrUnknown, "marker")
		}
		vals[key] = v
	}
	redir, err1 := strconv.Atoi(vals["redir"])
	tproxy, err2 := strconv.Atoi(vals["tproxy"])
	dns, err3 := strconv.Atoi(vals["dns"])
	if err1 != nil || err2 != nil || err3 != nil {
		return plan{}, fail(ErrUnknown, "marker")
	}
	p, err := validate(Spec{Iface: vals["iface"], IP: vals["ip"], Mask: vals["mask"], RedirPort: redir, TProxyPort: tproxy, DNSPort: dns})
	if err != nil {
		return plan{}, fail(ErrUnknown, "marker")
	}
	return p, nil
}

func removeMarker(root *os.Root) error {
	if err := root.Remove(markerFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := root.Remove(markerNew); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return syncRoot(root)
}

func rejectSymlink(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		return fail(ErrUnknown, "marker")
	}
	return nil
}

func syncRoot(root *os.Root) error {
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
