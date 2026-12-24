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
	// RouteTable and RulePriority are fixed. Apply refuses if table 159 or priority
	// 15900 is already used, if any ip rule already matches fwmark 0x1/0x1, or if an
	// owned name is present. Cleanup deletes only a resource whose saved spec matches
	// in full.
	RouteTable      = "159"
	RulePriority    = "15900"
	FWMark          = "0x1/0x1"
	SetBypass       = "routepanel_bypass"
	ChainNAT        = "routepanel_nat"
	ChainMangle     = "routepanel_mangle"
	ownComment      = "routepanel"
	lockFile        = "routepanel.lock"
	markerFile      = "routepanel.marker"
	markerNew       = "routepanel.marker.new"
	liveNetDir      = "/jffs/routepanel-center/net"
	maxProbe        = 256 << 10
	maxMarker       = 4096
	StateAbsent     = "absent"
	StateApplied    = "applied"
	StateBusy       = "busy"
	StateForeign    = "foreign"
	StateIncomplete = "incomplete"
	StateUnknown    = "unknown"
)

var (
	ErrBusy        = errors.New("forwarder busy")
	ErrInvalidLAN  = errors.New("invalid lan")
	ErrInvalidPort = errors.New("invalid port")
	ErrTool        = errors.New("tool unavailable")
	ErrConflict    = errors.New("forwarder conflict")
	ErrForeign     = errors.New("foreign network resource")
	ErrIncomplete  = errors.New("forwarder incomplete")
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
// Without a marker, rules are removed only when AllowWithoutMarker is set and every
// chain rule, set member, and route matches the saved spec with nothing extra.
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
	ownPartial
	ownForeign
)

type seen struct {
	mangleChain  ownership
	mangleJump   ownership
	natChain     ownership
	natJump      ownership
	rule         ownership
	route        ownership
	set          ownership
	markConflict bool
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
// Paths under /jffs are refused. The center state directory uses NewLive.
func New(dir string, run Runner) (*Adapter, error) {
	return newAdapter(dir, run, false)
}

// NewLive allows only /jffs/routepanel-center/net, and only after each component
// from / is a real directory. Tests keep using New, which still refuses every
// /jffs path, so a unit test cannot open router storage.
func NewLive(dir string, run Runner) (*Adapter, error) {
	return newAdapter(dir, run, true)
}

func newAdapter(dir string, run Runner, live bool) (*Adapter, error) {
	if run == nil || strings.TrimSpace(dir) == "" {
		return nil, fail(ErrUnknown, "lock")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fail(ErrUnknown, "lock")
	}
	abs = filepath.Clean(abs)
	if !allowStateDir(abs, live) {
		return nil, fail(ErrUnknown, "lock")
	}
	if live {
		root, err := openAdapterDir(abs)
		if err != nil {
			return nil, fail(ErrUnknown, "lock")
		}
		info, serr := root.Lstat(".")
		cerr := root.Close()
		if serr != nil || cerr != nil || !privateDir(info) {
			return nil, fail(ErrUnknown, "lock")
		}
	}
	return &Adapter{Dir: abs, Run: run}, nil
}

func allowStateDir(abs string, live bool) bool {
	if abs == string(filepath.Separator) {
		return false
	}
	if abs == "/jffs" || strings.HasPrefix(abs, "/jffs/") {
		return live && abs == liveNetDir
	}
	return true
}

func openAdapterDir(abs string) (*os.Root, error) {
	if abs == liveNetDir {
		return OpenTree(string(filepath.Separator), "jffs", "routepanel-center", "net")
	}
	return OpenTree(abs)
}

func privateDir(info os.FileInfo) bool {
	if info == nil || info.Mode()&os.ModeSymlink != 0 || info.Mode() != os.ModeDir|0700 {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid())
}

// Restore puts owned rules back after a firewall reload removed them.
// A complete installation is left unchanged. Missing rules are cleaned and installed again.
func (a *Adapter) Restore(ctx context.Context, spec Spec) error {
	return a.withLock(func(root *os.Root) error {
		saved, err := readMarker(root)
		have := err == nil
		if err != nil && !errors.Is(err, errNoMarker) {
			return err
		}
		want, err := a.resolve(ctx, spec)
		if err != nil {
			return err
		}
		if have {
			view, err := a.probeOwned(ctx, saved)
			if err != nil {
				return err
			}
			if view.blocked(true) {
				return fail(ErrForeign, "present")
			}
			if saved == want && view.complete() {
				return nil
			}
			for _, argv := range deletes(saved, view, true) {
				if _, err := a.run(ctx, argv); err != nil {
					return fail(ErrFailed, "cleanup")
				}
			}
			if removeMarker(root) != nil {
				return fail(ErrFailed, "marker")
			}
		}
		if err := a.conflicts(ctx); err != nil {
			return err
		}
		weLoaded, err := a.probeApply(ctx, want)
		if err != nil {
			return err
		}
		if err := publishMarker(root, want); err != nil {
			if weLoaded {
				if uerr := a.unloadNewModule(ctx); uerr != nil {
					return uerr
				}
			}
			return err
		}
		var done []action
		for _, act := range actions(want) {
			if _, err := a.run(ctx, act.argv); err != nil {
				if rollback(ctx, a, done) != nil {
					return fail(ErrFailed, "rollback")
				}
				if weLoaded {
					if uerr := a.unloadNewModule(ctx); uerr != nil {
						return uerr
					}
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
		weLoaded, err := a.probeApply(ctx, p)
		if err != nil {
			return err
		}
		if err := publishMarker(root, p); err != nil {
			if weLoaded {
				if uerr := a.unloadNewModule(ctx); uerr != nil {
					return uerr
				}
			}
			return err
		}
		var done []action
		for _, act := range actions(p) {
			if _, err := a.run(ctx, act.argv); err != nil {
				if rollback(ctx, a, done) != nil {
					return fail(ErrFailed, "rollback")
				}
				if weLoaded {
					if uerr := a.unloadNewModule(ctx); uerr != nil {
						return uerr
					}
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
			if view.complete() {
				st.State = StateApplied
				return nil
			}
			st.State = StateIncomplete
			return fail(ErrIncomplete, "status")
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
	root, err := openAdapterDir(a.Dir)
	if err != nil {
		return fail(ErrUnknown, "lock")
	}
	defer root.Close()
	info, err := root.Lstat(".")
	if err != nil || !privateDir(info) {
		return fail(ErrUnknown, "lock")
	}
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

func (a *Adapter) probeApply(ctx context.Context, p plan) (bool, error) {
	nat, err := a.tool(ctx, ipt("nat", "-S"), "iptables")
	if err != nil {
		return false, err
	}
	mangle, err := a.tool(ctx, ipt("mangle", "-S"), "iptables")
	if err != nil {
		return false, err
	}
	names, err := a.tool(ctx, []string{"ipset", "list", "-n"}, "ipset")
	if err != nil {
		return false, err
	}
	rules, err := a.tool(ctx, []string{"ip", "rule", "show"}, "rule")
	if err != nil {
		return false, err
	}
	routes, err := a.tool(ctx, []string{"ip", "route", "show", "table", "all"}, "route")
	if err != nil {
		return false, err
	}
	link, err := a.tool(ctx, []string{"ip", "link", "show", "dev", p.iface}, "link")
	if err != nil || !linkOK(string(link), p.iface) {
		return false, fail(ErrInvalidLAN, "lan")
	}
	view, ok := classify(string(nat), string(mangle), string(names), "", string(rules), string(routes), p)
	if !ok {
		return false, fail(ErrUnknown, "probe")
	}
	if view.present() {
		return false, fail(ErrForeign, "present")
	}
	if view.markConflict {
		return false, fail(ErrConflict, "rule")
	}
	return a.ensureModule(ctx)
}

func (a *Adapter) ensureModule(ctx context.Context) (bool, error) {
	loaded, err := a.tproxyState(ctx)
	if err != nil {
		return false, err
	}
	if _, err := a.tool(ctx, []string{"modprobe", "xt_TPROXY"}, "modprobe"); err != nil {
		return false, err
	}
	if loaded {
		return false, nil
	}
	now, err := a.tproxyState(ctx)
	if err != nil || !now {
		if _, rerr := a.run(ctx, []string{"modprobe", "-r", "xt_TPROXY"}); rerr != nil {
			return false, fail(ErrFailed, "modprobe")
		}
		if err != nil {
			return false, err
		}
		return false, fail(ErrUnknown, "modprobe")
	}
	return true, nil
}

func (a *Adapter) unloadNewModule(ctx context.Context) error {
	if _, err := a.run(ctx, []string{"modprobe", "-r", "xt_TPROXY"}); err != nil {
		return fail(ErrFailed, "modprobe")
	}
	loaded, err := a.tproxyState(ctx)
	if err != nil {
		return err
	}
	if loaded {
		return fail(ErrUnknown, "modprobe")
	}
	return nil
}

func (a *Adapter) tproxyState(ctx context.Context) (bool, error) {
	out, err := a.tool(ctx, []string{"lsmod"}, "modprobe")
	if err != nil {
		return false, err
	}
	loaded, ok := parseLsmod(string(out))
	if !ok {
		return false, fail(ErrUnknown, "modprobe")
	}
	return loaded, nil
}

func parseLsmod(out string) (bool, bool) {
	lines := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	header := strings.Fields(lines[0])
	if len(header) < 3 || header[0] != "Module" {
		return false, false
	}
	loaded := false
	for _, line := range lines[1:] {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			return false, false
		}
		if _, err := strconv.Atoi(fields[1]); err != nil {
			return false, false
		}
		if _, err := strconv.Atoi(fields[2]); err != nil {
			return false, false
		}
		if fields[0] == "xt_TPROXY" {
			loaded = true
		}
	}
	return loaded, true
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
	view, ok := classify(string(nat), string(mangle), string(names), body, string(rules), string(routes), p)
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
	acts = append(acts, action{step: "nat-chain", argv: ipt("nat", "-N", ChainNAT), undo: [][]string{ipt("nat", "-F", ChainNAT), ipt("nat", "-X", ChainNAT)}})
	natSteps := []string{"nat-dns", "nat-dns", "nat-bypass", "nat-redirect"}
	for i, rule := range natRules(p) {
		acts = append(acts, action{step: natSteps[i], argv: ipt("nat", rule...)})
	}
	acts = append(acts, action{step: "mangle-chain", argv: ipt("mangle", "-N", ChainMangle), undo: [][]string{ipt("mangle", "-F", ChainMangle), ipt("mangle", "-X", ChainMangle)}})
	// mangle PREROUTING runs before nat PREROUTING, so UDP 53 must return before TPROXY.
	mangleSteps := []string{"mangle-bypass", "mangle-dns", "mangle-tproxy"}
	for i, rule := range mangleRules(p) {
		acts = append(acts, action{step: mangleSteps[i], argv: ipt("mangle", rule...)})
	}
	acts = append(acts,
		action{step: "route", argv: []string{"ip", "route", "add", "local", "0.0.0.0/0", "dev", "lo", "table", RouteTable}, undo: [][]string{{"ip", "route", "del", "local", "0.0.0.0/0", "dev", "lo", "table", RouteTable}}},
		action{step: "rule", argv: []string{"ip", "rule", "add", "fwmark", FWMark, "lookup", RouteTable, "priority", RulePriority}, undo: [][]string{{"ip", "rule", "del", "fwmark", FWMark, "lookup", RouteTable, "priority", RulePriority}}},
		action{step: "nat-jump", argv: jumpArgv("nat", p.iface, ChainNAT, "-A"), undo: [][]string{jumpArgv("nat", p.iface, ChainNAT, "-D")}},
		action{step: "mangle-jump", argv: jumpArgv("mangle", p.iface, ChainMangle, "-A"), undo: [][]string{jumpArgv("mangle", p.iface, ChainMangle, "-D")}},
	)
	return acts
}

func natRules(p plan) [][]string {
	dst := p.ip + ":" + strconv.Itoa(p.dns)
	return [][]string{
		{"-A", ChainNAT, "-p", "udp", "--dport", "53", "-m", "comment", "--comment", ownComment, "-j", "DNAT", "--to-destination", dst},
		{"-A", ChainNAT, "-p", "tcp", "--dport", "53", "-m", "comment", "--comment", ownComment, "-j", "DNAT", "--to-destination", dst},
		{"-A", ChainNAT, "-p", "tcp", "-m", "set", "--match-set", SetBypass, "dst", "-m", "comment", "--comment", ownComment, "-j", "RETURN"},
		{"-A", ChainNAT, "-p", "tcp", "-m", "comment", "--comment", ownComment, "-j", "REDIRECT", "--to-ports", strconv.Itoa(p.redir)},
	}
}

func mangleRules(p plan) [][]string {
	return [][]string{
		{"-A", ChainMangle, "-m", "set", "--match-set", SetBypass, "dst", "-m", "comment", "--comment", ownComment, "-j", "RETURN"},
		{"-A", ChainMangle, "-p", "udp", "--dport", "53", "-m", "comment", "--comment", ownComment, "-j", "RETURN"},
		{"-A", ChainMangle, "-p", "udp", "-m", "comment", "--comment", ownComment, "-j", "TPROXY", "--on-port", strconv.Itoa(p.tproxy), "--tproxy-mark", FWMark},
	}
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
	if removable(view.mangleChain, marker) {
		out = append(out, ipt("mangle", "-F", ChainMangle), ipt("mangle", "-X", ChainMangle))
	}
	if removable(view.natChain, marker) {
		out = append(out, ipt("nat", "-F", ChainNAT), ipt("nat", "-X", ChainNAT))
	}
	if removable(view.set, marker) {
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

func (s seen) resources() []ownership {
	return []ownership{s.mangleChain, s.mangleJump, s.natChain, s.natJump, s.rule, s.route, s.set}
}

func (s seen) present() bool {
	for _, o := range s.resources() {
		if o != ownAbsent {
			return true
		}
	}
	return false
}

func (s seen) complete() bool {
	for _, o := range s.resources() {
		if o != ownYes {
			return false
		}
	}
	return true
}

func (s seen) blocked(marker bool) bool {
	for _, o := range s.resources() {
		if o == ownForeign {
			return true
		}
		if !marker && (o == ownEmpty || o == ownPartial) {
			return true
		}
	}
	return false
}

func removable(o ownership, marker bool) bool {
	return o == ownYes || (marker && (o == ownEmpty || o == ownPartial))
}

func classify(nat, mangle, names, body, rules, routes string, p plan) (seen, bool) {
	var view seen
	var ok bool
	view.natChain, view.natJump, ok = classifyTable(nat, ChainNAT, p.iface, natRules(p))
	if !ok {
		return seen{}, false
	}
	view.mangleChain, view.mangleJump, ok = classifyTable(mangle, ChainMangle, p.iface, mangleRules(p))
	if !ok {
		return seen{}, false
	}
	view.rule, view.markConflict, ok = classifyRule(rules)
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
	view.set, ok = classifySet(body, bypassCIDRs(p.cidr))
	if !ok {
		return seen{}, false
	}
	return view, true
}

func classifyTable(out, chain, iface string, want [][]string) (ownership, ownership, bool) {
	if !strings.Contains(out, "-P PREROUTING ") {
		return 0, 0, false
	}
	sawN := false
	var got [][]string
	var jumps [][]string
	wantJump := []string{"-A", "PREROUTING", "-i", iface, "-m", "comment", "--comment", ownComment, "-j", chain}
	for _, raw := range strings.Split(out, "\n") {
		fields := strings.Fields(strings.TrimSpace(raw))
		if len(fields) < 2 {
			continue
		}
		if fields[0] == "-N" && fields[1] == chain {
			if sawN || len(fields) != 2 {
				return ownForeign, ownForeign, true
			}
			sawN = true
			continue
		}
		if fields[0] == "-A" && fields[1] == chain {
			got = append(got, fields)
			continue
		}
		if hasPair(fields, "-j", chain) {
			jumps = append(jumps, fields)
		}
	}
	chainOwn := ownAbsent
	switch {
	case !sawN && len(got) == 0:
		chainOwn = ownAbsent
	case !sawN || !rulesKnown(got, want):
		chainOwn = ownForeign
	case len(got) == 0:
		chainOwn = ownEmpty
	case rulesEqual(got, want):
		chainOwn = ownYes
	default:
		chainOwn = ownPartial
	}
	jumpOwn := ownAbsent
	switch len(jumps) {
	case 0:
		jumpOwn = ownAbsent
	case 1:
		if slices.Equal(jumps[0], wantJump) {
			jumpOwn = ownYes
		} else {
			jumpOwn = ownForeign
		}
	default:
		jumpOwn = ownForeign
	}
	return chainOwn, jumpOwn, true
}

func rulesKnown(got, want [][]string) bool {
	if len(got) > len(want) {
		return false
	}
	for i := range got {
		if !slices.Equal(canonicalRule(got[i]), canonicalRule(want[i])) {
			return false
		}
	}
	return true
}

// iptables -S prints an implicit "-m tcp"/"-m udp" match immediately after
// "-p tcp"/"-p udp" when the rule uses a protocol option such as --dport.
// The kernel expression is the same as omitting that redundant match; keep
// every other token, including extra matches and ordering, exact.
func canonicalRule(fields []string) []string {
	out := make([]string, 0, len(fields))
	for i := 0; i < len(fields); i++ {
		if i >= 2 && i+1 < len(fields) && fields[i] == "-m" &&
			fields[i-2] == "-p" && fields[i-1] == fields[i+1] &&
			(fields[i+1] == "tcp" || fields[i+1] == "udp") {
			i++
			continue
		}
		// iptables -S prints the default TPROXY --on-ip 0.0.0.0 explicitly.
		if i+1 < len(fields) && fields[i] == "--on-ip" && fields[i+1] == "0.0.0.0" {
			i++
			continue
		}
		out = append(out, fields[i])
	}
	return out
}

func rulesEqual(got, want [][]string) bool {
	return len(got) == len(want) && rulesKnown(got, want)
}

func classifyRule(out string) (ownership, bool, bool) {
	if !strings.Contains(out, "lookup") {
		return 0, false, false
	}
	n := 0
	conflict := false
	foreign := false
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		pri, rest, found := strings.Cut(line, ":")
		if !found {
			return 0, false, false
		}
		pri = strings.TrimSpace(pri)
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			return 0, false, false
		}
		if ruleOwned(pri, fields) {
			n++
			continue
		}
		if pri == RulePriority || pair(fields, "lookup") == RouteTable {
			foreign = true
		}
		if hasPair(fields, "fwmark", FWMark) {
			conflict = true
		}
	}
	if foreign {
		return ownForeign, conflict, true
	}
	switch n {
	case 0:
		return ownAbsent, conflict, true
	case 1:
		return ownYes, conflict, true
	default:
		return ownForeign, conflict, true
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
	for _, dst := range []string{"default", "0.0.0.0/0"} {
		for _, seq := range [][]string{
			{"local", dst, "dev", "lo", "table", RouteTable, "scope", "host"},
			{"local", dst, "dev", "lo", "scope", "host", "table", RouteTable},
		} {
			if slices.Equal(fields, seq) {
				return true
			}
		}
	}
	return false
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

func classifySet(out string, want []string) (ownership, bool) {
	if strings.TrimSpace(out) == "" {
		return 0, false
	}
	name, kind, header, members := false, false, false, false
	got := map[string]int{}
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case line == "":
			continue
		case line == "Name: "+SetBypass:
			if name {
				return 0, false
			}
			name = true
		case line == "Type: hash:net":
			if kind {
				return 0, false
			}
			kind = true
		case strings.HasPrefix(line, "Type:"):
			return ownForeign, true
		case strings.HasPrefix(line, "Header:"):
			if header || !headerOK(line) {
				return ownForeign, true
			}
			header = true
		case strings.HasPrefix(line, "Revision:"), strings.HasPrefix(line, "Size in memory:"), strings.HasPrefix(line, "References:"), strings.HasPrefix(line, "Number of entries:"):
		case line == "Members:":
			if members {
				return 0, false
			}
			members = true
		case members:
			got[line]++
		default:
			return 0, false
		}
	}
	if !name || !kind || !header || !members {
		return 0, false
	}
	expect := map[string]struct{}{}
	for _, cidr := range want {
		expect[canonicalMemberFields(memberFields(cidr))] = struct{}{}
	}
	for line, n := range got {
		if n != 1 {
			return ownForeign, true
		}
		if _, ok := expect[canonicalMemberFields(strings.Fields(line))]; !ok {
			return ownForeign, true
		}
	}
	switch {
	case len(got) == 0:
		return ownEmpty, true
	case len(got) == len(expect):
		return ownYes, true
	default:
		return ownPartial, true
	}
}

func memberFields(cidr string) []string {
	return []string{cidr, "comment", `"` + ownComment + `"`}
}

// canonicalMemberFields folds host prefixes to the form ipset prints
// (255.255.255.255/32 is listed as 255.255.255.255) without changing other
// members or the trailing comment tokens.
func canonicalMemberFields(fields []string) string {
	if len(fields) > 0 && strings.Contains(fields[0], "/") {
		if p, err := netip.ParsePrefix(fields[0]); err == nil && p.Addr().Is4() && p.Bits() == 32 {
			fields = append([]string(nil), fields...)
			fields[0] = p.Addr().String()
		}
	}
	return strings.Join(fields, " ")
}

func headerOK(line string) bool {
	fields := strings.Fields(strings.TrimPrefix(line, "Header:"))
	sawFamily, sawInet, sawComment := false, false, false
	for i := 0; i < len(fields); i++ {
		switch fields[i] {
		case "family":
			if i+1 >= len(fields) || fields[i+1] != "inet" {
				return false
			}
			sawFamily, sawInet = true, true
			i++
		case "comment":
			sawComment = true
		case "hashsize", "maxelem", "bucketsize", "netmask":
			if i+1 >= len(fields) {
				return false
			}
			if _, err := strconv.Atoi(fields[i+1]); err != nil {
				return false
			}
			i++
		case "initval":
			if i+1 >= len(fields) {
				return false
			}
			if _, err := strconv.ParseUint(fields[i+1], 0, 64); err != nil {
				return false
			}
			i++
		default:
			return false
		}
	}
	return sawFamily && sawInet && sawComment
}

func linkOK(out, iface string) bool {
	for _, field := range strings.Fields(out) {
		if field == iface || field == iface+":" {
			return true
		}
		// Peer-backed links (veth, vlan) print "name@ifN:" in ip link show.
		if strings.HasPrefix(field, iface+"@") && strings.HasSuffix(field, ":") {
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
