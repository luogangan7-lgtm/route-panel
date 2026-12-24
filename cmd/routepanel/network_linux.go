//go:build routepanel_center && !routepanel_trial

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/center"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/routernet"
)

// errNetworkFailed is the only failure text a network call returns for a
// rejected or incomplete change. Tool and state failures use errNetworkUnavailable.
var errNetworkFailed = errors.New("network_failed")

// Compiler default when version 2 enables DNS and omits dns.listen.
const (
	defaultDNSHost = "127.0.0.1"
	defaultDNSPort = 23453
)

const (
	helperRel   = "routepanel.boot"
	helperNew   = "routepanel.boot.new"
	fwHelperRel = "routepanel.fw"
	fwHelperNew = "routepanel.fw.new"
	helperMode  = os.FileMode(0700)
)

// beforeDropHelper, when set, runs before an owned helper is removed.
// Tests use it to fail that removal. Production leaves it nil.
var beforeDropHelper func(*os.Root) error

// legacyBootHelperBody is the previous fail-closed helper. SetBoot replaces it
// so an upgraded install can resume after reboot.
var legacyBootHelperBody = []byte("#!/bin/sh\n# Fail closed. Does not change firewall rules or start the core.\nexit 1\n")

// previousBootHelperBody is the helper installed before hangup was ignored.
// Firmware services-start is a session leader; its exit hangs up children.
var previousBootHelperBody = []byte("#!/bin/sh\n# Resume a saved router service after reboot.\n[ -f /koolshare/scripts/routepanel_boot.sh ] && [ ! -L /koolshare/scripts/routepanel_boot.sh ] && /bin/sh /koolshare/scripts/routepanel_boot.sh\nexit 0\n")

// bootHelperBody starts the packaged restore script. The helper itself does
// not call iptables, nvram, or the core. The restore script verifies the
// manager digest, then resumes only a saved generation that was left applied.
var bootHelperBody = []byte("#!/bin/sh\n# Resume a saved router service after reboot.\ntrap '' HUP\n[ -f /koolshare/scripts/routepanel_boot.sh ] && [ ! -L /koolshare/scripts/routepanel_boot.sh ] && /bin/sh /koolshare/scripts/routepanel_boot.sh\nexit 0\n")

// firewallHelperBody asks the packaged script to put takeover rules back.
// The helper itself does not call iptables or nvram.
var firewallHelperBody = []byte("#!/bin/sh\n# Restore takeover rules after the firewall is rebuilt.\ntrap '' HUP\n[ -f /koolshare/scripts/routepanel_firewall.sh ] && [ ! -L /koolshare/scripts/routepanel_firewall.sh ] && /bin/sh /koolshare/scripts/routepanel_firewall.sh\nexit 0\n")

func ownedHelper(body []byte) bool {
	return bytes.Equal(body, bootHelperBody) || bytes.Equal(body, previousBootHelperBody) || bytes.Equal(body, legacyBootHelperBody)
}

// centerNet is the production networkLifecycle. Tests pass a fake Runner,
// Store, and boot root; live is set only for /jffs/routepanel-center/net.
type centerNet struct {
	dir       string
	run       routernet.Runner
	store     routernet.Store
	conflicts routernet.Conflicts
	bootRoot  string
	live      bool
}

func newCenterNet(dir string, run routernet.Runner, store routernet.Store, conflicts routernet.Conflicts, bootRoot string, live bool) (*centerNet, error) {
	if run == nil || strings.TrimSpace(dir) == "" || bootRoot == "" {
		return nil, errNetworkUnavailable
	}
	n := &centerNet{dir: dir, run: run, store: store, conflicts: conflicts, bootRoot: bootRoot, live: live}
	if _, err := n.adapter(); err != nil {
		return nil, err
	}
	return n, nil
}

func openCenterNetwork(home string) (networkLifecycle, error) {
	dir, err := ensureNetDir(home)
	if err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, errNetworkUnavailable
	}
	abs = filepath.Clean(abs)
	live := abs == "/jffs/routepanel-center/net"
	boot := home
	if live {
		boot = "/"
	}
	return newCenterNet(dir, routernet.Exec(), nil, routernet.Conflicts{}, boot, live)
}

func ensureNetDir(home string) (string, error) {
	abs, err := filepath.Abs(home)
	if err != nil {
		return "", errNetworkUnavailable
	}
	abs = filepath.Clean(abs)
	var parent *os.Root
	switch {
	case abs == "/jffs/routepanel-center":
		parent, err = routernet.OpenTree("/", "jffs", "routepanel-center")
	case abs == "/jffs" || strings.HasPrefix(abs, "/jffs/"):
		return "", errNetworkUnavailable
	default:
		parent, err = routernet.OpenTree(abs)
	}
	if err != nil {
		return "", errNetworkUnavailable
	}
	defer parent.Close()
	if err := routernet.EnsureDir(parent, "net", 0700); err != nil {
		return "", errNetworkUnavailable
	}
	return filepath.Join(abs, "net"), nil
}

func installedNetwork(f center.Files) (networkLifecycle, error) {
	_, err := os.Lstat(f.Home)
	if os.IsNotExist(err) {
		return bootOnly{root: "/", live: true}, nil
	}
	if err != nil {
		return nil, err
	}
	return openCenterNetwork(f.Home)
}

// bootOnly revokes the boot hook when the center home, and therefore the
// marker directory, is already gone. It does not invent firewall deletions.
type bootOnly struct {
	root string
	live bool
}

func (b bootOnly) Apply(context.Context, networkPlan) error { return errNetworkUnavailable }

func (b bootOnly) Cleanup(context.Context) error { return nil }

func (b bootOnly) SetBoot(_ context.Context, on bool) error {
	if on {
		return errNetworkFailed
	}
	if err := routernet.UninstallFirewallHook(b.root, b.live); err != nil {
		return mapNet(err)
	}
	if err := removeFirewallHelper(b.root, b.live); err != nil {
		return err
	}
	if err := routernet.UninstallBootHook(b.root, b.live); err != nil {
		return mapNet(err)
	}
	return removeBootHelper(b.root, b.live)
}

func (b bootOnly) Restore(context.Context, networkPlan) error { return errNetworkUnavailable }

func (b bootOnly) Wired(context.Context) bool { return false }

func (n *centerNet) adapter() (*routernet.Adapter, error) {
	var (
		a   *routernet.Adapter
		err error
	)
	if n.live {
		a, err = routernet.NewLive(n.dir, n.run)
	} else {
		a, err = routernet.New(n.dir, n.run)
	}
	if err != nil {
		return nil, errNetworkUnavailable
	}
	a.Store = n.store
	a.Conflicts = n.conflicts
	return a, nil
}

func (n *centerNet) Apply(ctx context.Context, plan networkPlan) error {
	if plan.Tun {
		return n.reject(ctx)
	}
	if !wantsTakeover(plan) {
		return n.Cleanup(ctx)
	}
	if !takeoverOK(plan) {
		return n.reject(ctx)
	}
	iface, ip, mask, err := n.lan(ctx)
	if err != nil {
		_ = n.Cleanup(ctx)
		return err
	}
	if !sameLAN(plan.DNSHost, ip) {
		return n.reject(ctx)
	}
	a, err := n.adapter()
	if err != nil {
		_ = n.Cleanup(ctx)
		return errNetworkUnavailable
	}
	if err := a.Apply(ctx, routernet.Spec{
		Iface: iface, IP: ip, Mask: mask,
		RedirPort: plan.Redir, TProxyPort: plan.Tproxy, DNSPort: plan.DNSPort,
	}); err != nil {
		_ = n.Cleanup(ctx)
		return mapNet(err)
	}
	return nil
}

func (n *centerNet) Cleanup(ctx context.Context) error {
	a, err := n.adapter()
	if err != nil {
		return errNetworkUnavailable
	}
	return mapNet(a.Cleanup(ctx, routernet.CleanupOption{}))
}

func (n *centerNet) Restore(ctx context.Context, plan networkPlan) error {
	if plan.Tun || !wantsTakeover(plan) || !takeoverOK(plan) {
		return errNetworkFailed
	}
	iface, ip, mask, err := n.lan(ctx)
	if err != nil {
		return err
	}
	if !sameLAN(plan.DNSHost, ip) {
		return errNetworkFailed
	}
	a, err := n.adapter()
	if err != nil {
		return errNetworkUnavailable
	}
	return mapNet(a.Restore(ctx, routernet.Spec{
		Iface: iface, IP: ip, Mask: mask,
		RedirPort: plan.Redir, TProxyPort: plan.Tproxy, DNSPort: plan.DNSPort,
	}))
}

func (n *centerNet) Wired(ctx context.Context) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > wiredProbeBudget {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, wiredProbeBudget)
		defer cancel()
	}
	a, err := n.adapter()
	if err != nil {
		return false
	}
	st, err := a.Status(ctx)
	return err == nil && st.State == routernet.StateApplied
}

func (n *centerNet) SetBoot(_ context.Context, on bool) error {
	if on {
		if err := installBootHelper(n.bootRoot, n.live); err != nil {
			return err
		}
		if err := routernet.InstallBootHook(n.bootRoot, n.live); err != nil {
			if rerr := removeBootHelper(n.bootRoot, n.live); rerr != nil {
				return rerr
			}
			return mapNet(err)
		}
		if err := installFirewallHelper(n.bootRoot, n.live); err != nil {
			_ = routernet.UninstallBootHook(n.bootRoot, n.live)
			_ = removeBootHelper(n.bootRoot, n.live)
			return err
		}
		if err := routernet.InstallFirewallHook(n.bootRoot, n.live); err != nil {
			_ = removeFirewallHelper(n.bootRoot, n.live)
			_ = routernet.UninstallBootHook(n.bootRoot, n.live)
			_ = removeBootHelper(n.bootRoot, n.live)
			return mapNet(err)
		}
		return nil
	}
	if err := routernet.UninstallFirewallHook(n.bootRoot, n.live); err != nil {
		return mapNet(err)
	}
	if err := removeFirewallHelper(n.bootRoot, n.live); err != nil {
		return err
	}
	if err := routernet.UninstallBootHook(n.bootRoot, n.live); err != nil {
		return mapNet(err)
	}
	return removeBootHelper(n.bootRoot, n.live)
}

func (n *centerNet) reject(ctx context.Context) error {
	if err := n.Cleanup(ctx); err != nil {
		return err
	}
	return errNetworkFailed
}

func wantsTakeover(plan networkPlan) bool {
	return plan.AllowLan && (plan.Redir != 0 || plan.Tproxy != 0)
}

func takeoverOK(plan networkPlan) bool {
	if plan.Bind != "*" && plan.Bind != "0.0.0.0" {
		return false
	}
	if plan.Redir == 0 || plan.Tproxy == 0 || !plan.DNS || plan.DNSPort == 0 || plan.DNSHost == "" {
		return false
	}
	host, err := netip.ParseAddr(plan.DNSHost)
	if err != nil {
		return false
	}
	host = host.Unmap()
	if !host.Is4() || !host.IsPrivate() || host.IsLoopback() {
		return false
	}
	return portsOK(plan.Redir, plan.Tproxy, plan.DNSPort, plan.Mixed, plan.Controller)
}

func portsOK(ports ...int) bool {
	seen := make(map[int]bool, len(ports))
	for _, port := range ports {
		if port < 1 || port > 65535 || seen[port] {
			return false
		}
		seen[port] = true
	}
	return true
}

func sameLAN(host, lan string) bool {
	ip, err := netip.ParseAddr(host)
	lanIP, err2 := netip.ParseAddr(lan)
	if err != nil || err2 != nil {
		return false
	}
	ip, lanIP = ip.Unmap(), lanIP.Unmap()
	return ip.Is4() && ip.IsPrivate() && !ip.IsLoopback() && ip == lanIP
}

func (n *centerNet) lan(ctx context.Context) (string, string, string, error) {
	st := n.store
	if st == nil {
		st = nvramReader{run: n.run}
	}
	iface, err1 := st.Get(ctx, "lan_ifname")
	ip, err2 := st.Get(ctx, "lan_ipaddr")
	mask, err3 := st.Get(ctx, "lan_netmask")
	if err1 != nil || err2 != nil || err3 != nil {
		return "", "", "", errNetworkUnavailable
	}
	iface, ip, mask = oneLine(iface), oneLine(ip), oneLine(mask)
	if iface == "" || ip == "" || mask == "" {
		return "", "", "", errNetworkFailed
	}
	return iface, ip, mask, nil
}

func oneLine(v string) string {
	s := strings.TrimSpace(v)
	if s == "" || strings.ContainsAny(s, "\r\n \t") {
		return ""
	}
	return s
}

type nvramReader struct{ run routernet.Runner }

func (n nvramReader) Get(ctx context.Context, key string) (string, error) {
	switch key {
	case "lan_ifname", "lan_ipaddr", "lan_netmask":
	default:
		return "", errNetworkUnavailable
	}
	out, err := n.run.Run(ctx, []string{"nvram", "get", key})
	if err != nil || len(out) > 256 {
		return "", errNetworkUnavailable
	}
	return string(out), nil
}

func mapNet(err error) error {
	if err == nil {
		return nil
	}
	var failure *routernet.Failure
	if errors.As(err, &failure) && failure.Step == "conflict" {
		return errNetworkConflict
	}
	if errors.Is(err, routernet.ErrTool) || errors.Is(err, routernet.ErrUnknown) {
		return errNetworkUnavailable
	}
	return errNetworkFailed
}

func dnsEndpoint(raw json.RawMessage) (string, int, bool) {
	if len(bytes.TrimSpace(raw)) == 0 || string(raw) == "null" {
		return defaultDNSHost, defaultDNSPort, true
	}
	var text string
	if json.Unmarshal(raw, &text) != nil || text == "" {
		return "", 0, false
	}
	return parseDNSListen(text)
}

func parseDNSListen(raw string) (string, int, bool) {
	if raw == "" || len(raw) > 128 || strings.ContainsAny(raw, " \t\r\n") {
		return "", 0, false
	}
	host, portText, err := net.SplitHostPort(raw)
	if err != nil {
		return "", 0, false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" {
		return "", 0, false
	}
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsUnspecified() || ip.IsMulticast() || !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
		return "", 0, false
	}
	if len(portText) > 1 && portText[0] == '0' {
		return "", 0, false
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, false
	}
	return ip.String(), port, true
}

func installBootHelper(root string, live bool) error {
	r, err := openBoot(root, live)
	if err != nil {
		return err
	}
	defer r.Close()
	return putHelper(r)
}

func removeBootHelper(root string, live bool) error {
	r, err := openBoot(root, live)
	if err != nil {
		return err
	}
	defer r.Close()
	return dropHelper(r)
}

func installFirewallHelper(root string, live bool) error {
	r, err := openBoot(root, live)
	if err != nil {
		return err
	}
	defer r.Close()
	return putFirewallHelper(r)
}

func removeFirewallHelper(root string, live bool) error {
	r, err := openBoot(root, live)
	if err != nil {
		return err
	}
	defer r.Close()
	return dropFirewallHelper(r)
}

func putFirewallHelper(r *os.Root) error {
	if err := helperParents(r); err != nil {
		return err
	}
	body, exists, err := readNamedHelper(r, fwHelperRel)
	if err != nil {
		return err
	}
	if exists {
		if !bytes.Equal(body, firewallHelperBody) {
			return errNetworkFailed
		}
		return chmodNamedHelper(r, fwHelperRel)
	}
	if err := writeNamedHelper(r, fwHelperNew, firewallHelperBody); err != nil {
		return err
	}
	if err := r.Chmod(fwHelperNew, helperMode); err != nil {
		_ = r.Remove(fwHelperNew)
		return errNetworkFailed
	}
	if err := r.Rename(fwHelperNew, fwHelperRel); err != nil {
		_ = r.Remove(fwHelperNew)
		return errNetworkFailed
	}
	if err := syncScripts(r); err != nil {
		return errNetworkFailed
	}
	return nil
}

func dropFirewallHelper(r *os.Root) error {
	body, exists, err := readNamedHelper(r, fwHelperRel)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	if !bytes.Equal(body, firewallHelperBody) {
		return errNetworkFailed
	}
	if err := r.Remove(fwHelperRel); err != nil {
		return errNetworkFailed
	}
	if err := syncScripts(r); err != nil {
		return errNetworkFailed
	}
	return nil
}

func openBoot(root string, live bool) (*os.Root, error) {
	if root == "" {
		return nil, errNetworkFailed
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, errNetworkUnavailable
	}
	abs = filepath.Clean(abs)
	if live && abs != "/" {
		return nil, errNetworkFailed
	}
	if !live && (abs == "/" || abs == "/jffs" || strings.HasPrefix(abs, "/jffs/")) {
		return nil, errNetworkFailed
	}
	r, err := routernet.OpenTree(abs, "jffs", "scripts")
	if err != nil {
		return nil, errNetworkUnavailable
	}
	return r, nil
}

func putHelper(r *os.Root) error {
	if err := helperParents(r); err != nil {
		return err
	}
	body, exists, err := readHelper(r)
	if err != nil {
		return err
	}
	if exists {
		if !ownedHelper(body) {
			return errNetworkFailed
		}
		if bytes.Equal(body, bootHelperBody) {
			return chmodHelper(r)
		}
		if err := r.Remove(helperRel); err != nil {
			return errNetworkFailed
		}
	}
	if err := writeHelperFile(r); err != nil {
		return err
	}
	if err := r.Chmod(helperNew, helperMode); err != nil {
		_ = r.Remove(helperNew)
		return errNetworkFailed
	}
	if err := r.Rename(helperNew, helperRel); err != nil {
		_ = r.Remove(helperNew)
		return errNetworkFailed
	}
	if err := syncScripts(r); err != nil {
		return errNetworkFailed
	}
	return nil
}

func dropHelper(r *os.Root) error {
	if beforeDropHelper != nil {
		if err := beforeDropHelper(r); err != nil {
			return err
		}
	}
	body, exists, err := readHelper(r)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	if !ownedHelper(body) {
		return errNetworkFailed
	}
	if err := r.Remove(helperRel); err != nil {
		return errNetworkFailed
	}
	if err := syncScripts(r); err != nil {
		return errNetworkFailed
	}
	return nil
}

func helperParents(r *os.Root) error {
	info, err := r.Lstat(".")
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errNetworkUnavailable
	}
	return nil
}

func readHelper(r *os.Root) ([]byte, bool, error) {
	return readNamedHelper(r, helperRel)
}

func readNamedHelper(r *os.Root, name string) ([]byte, bool, error) {
	info, err := r.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errNetworkUnavailable
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, false, errNetworkFailed
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(st.Nlink) != 1 || info.Size() > 4096 {
		return nil, false, errNetworkFailed
	}
	f, err := r.Open(name)
	if err != nil {
		return nil, false, errNetworkUnavailable
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(b) > 4096 {
		return nil, false, errNetworkUnavailable
	}
	return b, true, nil
}

func writeHelperFile(r *os.Root) error {
	return writeNamedHelper(r, helperNew, bootHelperBody)
}

func writeNamedHelper(r *os.Root, name string, body []byte) error {
	info, err := r.Lstat(name)
	switch {
	case err == nil:
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return errNetworkFailed
		}
		if err := r.Remove(name); err != nil {
			return errNetworkFailed
		}
	case !errors.Is(err, os.ErrNotExist):
		return errNetworkUnavailable
	}
	f, err := r.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return errNetworkFailed
	}
	_, werr := f.Write(body)
	serr := f.Sync()
	cerr := f.Close()
	if werr != nil || serr != nil || cerr != nil {
		_ = r.Remove(name)
		return errNetworkFailed
	}
	return nil
}

func chmodHelper(r *os.Root) error {
	return chmodNamedHelper(r, helperRel)
}

func chmodNamedHelper(r *os.Root, name string) error {
	info, err := r.Lstat(name)
	if err != nil || info.Mode().Perm() == helperMode {
		if err != nil {
			return errNetworkFailed
		}
		return nil
	}
	if err := r.Chmod(name, helperMode); err != nil {
		return errNetworkFailed
	}
	return nil
}

func syncScripts(r *os.Root) error {
	d, err := r.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// removeCenter stops a confirmed center, then drops owned rules and the boot
// hook. A failed cleanup or boot revoke returns false before temporary files
// are removed, so a retry still has the marker.
func removeCenter(f center.Files, net networkLifecycle, stopped func() bool) bool {
	_, err := os.Lstat(f.Home)
	missing := os.IsNotExist(err)
	if err != nil && !missing {
		return false
	}
	if !missing && (f.Prepare() != nil || stopped == nil || !stopped()) {
		return false
	}
	if !releaseNet(net) {
		return false
	}
	if f.ClearTemporary() != nil {
		return false
	}
	if missing {
		return true
	}
	// Keep the verified engine image in /tmp for a same-version reinstall.
	// A reboot clears /tmp; the next start re-checks the pinned size and SHA.
	return true
}

func releaseNet(net networkLifecycle) bool {
	if net == nil {
		return false
	}
	ctx := context.Background()
	if net.Cleanup(ctx) != nil {
		return false
	}
	return net.SetBoot(ctx, false) == nil
}
