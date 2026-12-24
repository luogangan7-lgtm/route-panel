//go:build linux || darwin

package routernet

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const (
	bootBegin = "# RP-ROUTEPANEL-BEGIN\n"
	bootEnd   = "# RP-ROUTEPANEL-END\n"
	// bootBlock is inert unless a future card installs the helper.
	// Apply does not write this block.
	bootBlock = "# RP-ROUTEPANEL-BEGIN\n" +
		"# routepanel explicit hook; Apply does not install this block\n" +
		"[ -x /jffs/scripts/routepanel.boot ] && /jffs/scripts/routepanel.boot\n" +
		"# RP-ROUTEPANEL-END\n"
	bootScript = "services-start"
	bootNew    = "services-start.new"
	bootBytes  = "services-start.routepanel-bytes"
	bootMeta   = "services-start.routepanel-meta"
	maxScript  = 1 << 20

	firewallBegin = "# RP-ROUTEPANEL-FW-BEGIN\n"
	firewallEnd   = "# RP-ROUTEPANEL-FW-END\n"
	firewallBlock = "# RP-ROUTEPANEL-FW-BEGIN\n" +
		"# routepanel firewall hook; Apply does not install this block\n" +
		"[ -f /jffs/scripts/routepanel.fw ] && [ ! -L /jffs/scripts/routepanel.fw ] && /bin/sh /jffs/scripts/routepanel.fw\n" +
		"# RP-ROUTEPANEL-FW-END\n"
	firewallScript = "firewall-start"
	firewallNew    = "firewall-start.new"
	firewallBytes  = "firewall-start.routepanel-bytes"
	firewallMeta   = "firewall-start.routepanel-meta"
)

type scriptHook struct {
	script, neu, bytes, meta, begin, end, block string
}

var bootHook = scriptHook{bootScript, bootNew, bootBytes, bootMeta, bootBegin, bootEnd, bootBlock}
var firewallHook = scriptHook{firewallScript, firewallNew, firewallBytes, firewallMeta, firewallBegin, firewallEnd, firewallBlock}

// beforeScriptCommit runs after a replacement file is ready and before it is renamed into place.
// Tests use it to change the original between the read and the commit.
var beforeScriptCommit func(*os.Root) error

// InstallBootHook appends the marked block under root/jffs/scripts/services-start.
// The original bytes are stored beside it first. live must be set to allow a real /jffs root.
// Apply never calls this.
func InstallBootHook(root string, live bool) error {
	r, err := openScripts(root, live)
	if err != nil {
		return err
	}
	defer r.Close()
	return installHook(r, bootHook)
}

// InstallFirewallHook appends the firewall block under root/jffs/scripts/firewall-start.
// A missing firewall-start is created and removed again by UninstallFirewallHook.
func InstallFirewallHook(root string, live bool) error {
	r, err := openScripts(root, live)
	if err != nil {
		return err
	}
	defer r.Close()
	return installHook(r, firewallHook)
}

// UninstallFirewallHook restores the bytes saved by InstallFirewallHook.
func UninstallFirewallHook(root string, live bool) error {
	r, err := openScripts(root, live)
	if err != nil {
		return err
	}
	defer r.Close()
	return uninstallHook(r, firewallHook)
}

// UninstallBootHook restores the bytes saved by InstallBootHook.
// It refuses when the file no longer matches that saved prefix plus the marked block.
func UninstallBootHook(root string, live bool) error {
	r, err := openScripts(root, live)
	if err != nil {
		return err
	}
	defer r.Close()
	return uninstallHook(r, bootHook)
}

func openScripts(root string, live bool) (*os.Root, error) {
	abs, err := bootRoot(root, live)
	if err != nil {
		return nil, err
	}
	r, err := OpenTree(abs, "jffs", "scripts")
	if err != nil {
		return nil, fail(ErrUnknown, "script")
	}
	return r, nil
}

func bootRoot(root string, live bool) (string, error) {
	if root == "" {
		return "", fail(ErrUnknown, "script")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", fail(ErrUnknown, "script")
	}
	abs = filepath.Clean(abs)
	if !live && livePath(abs) {
		return "", fail(ErrUnknown, "script")
	}
	if live && abs != string(filepath.Separator) {
		return "", fail(ErrUnknown, "script")
	}
	return abs, nil
}

func livePath(abs string) bool {
	if abs == string(filepath.Separator) || abs == "/jffs" || strings.HasPrefix(abs, "/jffs/") {
		return true
	}
	boot := filepath.Clean(filepath.Join(abs, bootScript))
	fw := filepath.Clean(filepath.Join(abs, firewallScript))
	return boot == "/jffs/scripts/services-start" || fw == "/jffs/scripts/firewall-start"
}

func installHook(r *os.Root, h scriptHook) error {
	if err := bootParents(r, h); err != nil {
		return err
	}
	current, exists, err := readScript(r, h)
	if err != nil {
		return err
	}
	if err := blockShape(current, h); err != nil {
		return err
	}
	original, existed, mode, haveBackup, err := readBackup(r, h)
	if err != nil {
		return err
	}
	if haveBackup {
		if exists && bytes.Equal(current, compose(original, h)) {
			return nil
		}
		same := exists && bytes.Equal(current, original) || !exists && !existed && len(original) == 0
		if !same {
			return fail(ErrUnknown, "script")
		}
		return replaceScript(r, h, compose(original, h), modeOrDefault(existed, mode), current, exists)
	}
	if bytes.Contains(current, []byte(h.begin)) {
		return fail(ErrUnknown, "script")
	}
	metaMode := os.FileMode(0755)
	if exists {
		info, err := r.Lstat(h.script)
		if err != nil {
			return fail(ErrUnknown, "script")
		}
		metaMode = info.Mode().Perm()
	}
	if err := writeNew(r, h.bytes, current, true); err != nil {
		return err
	}
	if err := writeNew(r, h.meta, encodeMeta(exists, metaMode), true); err != nil {
		_ = r.Remove(h.bytes)
		return err
	}
	if err := syncDir(r, "."); err != nil {
		return fail(ErrFailed, "script")
	}
	return replaceScript(r, h, compose(current, h), metaMode, current, exists)
}

func uninstallHook(r *os.Root, h scriptHook) error {
	if err := bootParents(r, h); err != nil {
		return err
	}
	current, exists, err := readScript(r, h)
	if err != nil {
		return err
	}
	original, existed, mode, haveBackup, err := readBackup(r, h)
	if err != nil {
		return err
	}
	if !haveBackup {
		if !exists || !bytes.Contains(current, []byte(h.begin)) {
			return nil
		}
		return fail(ErrUnknown, "script")
	}
	already := (exists && bytes.Equal(current, original)) || (!exists && !existed && len(original) == 0)
	if already {
		return removeBackup(r, h)
	}
	if !exists || !bytes.Equal(current, compose(original, h)) {
		return fail(ErrConflict, "script")
	}
	if err := restoreUninstall(r, h, original, existed, mode); err != nil {
		return err
	}
	return removeBackup(r, h)
}

func removeBackup(r *os.Root, h scriptHook) error {
	if err := r.Remove(h.bytes); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fail(ErrFailed, "script")
	}
	if err := r.Remove(h.meta); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fail(ErrFailed, "script")
	}
	if err := syncDir(r, "."); err != nil {
		return fail(ErrFailed, "script")
	}
	return nil
}

func restoreUninstall(r *os.Root, h scriptHook, original []byte, existed bool, mode os.FileMode) error {
	if !existed {
		return removeMatched(r, h, compose(original, h))
	}
	return replaceScript(r, h, original, modeOrDefault(true, mode), compose(original, h), true)
}

func removeMatched(r *os.Root, h scriptHook, want []byte) error {
	f, err := lockScript(r, h)
	if err != nil {
		return err
	}
	defer unlockScript(f)
	body, err := readFD(f)
	if err != nil || !bytes.Equal(body, want) {
		return fail(ErrConflict, "script")
	}
	if err := r.Remove(h.script); err != nil {
		return fail(ErrFailed, "script")
	}
	if err := syncDir(r, "."); err != nil {
		return fail(ErrFailed, "script")
	}
	return nil
}

func replaceScript(r *os.Root, h scriptHook, data []byte, mode os.FileMode, prev []byte, had bool) error {
	if len(data) > maxScript {
		return fail(ErrUnknown, "script")
	}
	if had {
		f, err := lockScript(r, h)
		if err != nil {
			return err
		}
		defer unlockScript(f)
		body, err := readFD(f)
		if err != nil || !bytes.Equal(body, prev) {
			return fail(ErrConflict, "script")
		}
	} else if _, err := r.Lstat(h.script); !errors.Is(err, os.ErrNotExist) {
		return fail(ErrUnknown, "script")
	}
	if err := writeNew(r, h.neu, data, false); err != nil {
		return err
	}
	if err := r.Chmod(h.neu, mode.Perm()); err != nil {
		_ = r.Remove(h.neu)
		return fail(ErrFailed, "script")
	}
	if beforeScriptCommit != nil {
		if err := beforeScriptCommit(r); err != nil {
			_ = r.Remove(h.neu)
			return err
		}
	}
	if had {
		body, exists, err := readScript(r, h)
		if err != nil || !exists || !bytes.Equal(body, prev) {
			_ = r.Remove(h.neu)
			if err != nil {
				return err
			}
			return fail(ErrConflict, "script")
		}
	} else if _, err := r.Lstat(h.script); !errors.Is(err, os.ErrNotExist) {
		_ = r.Remove(h.neu)
		return fail(ErrConflict, "script")
	}
	if err := r.Rename(h.neu, h.script); err != nil {
		_ = r.Remove(h.neu)
		return fail(ErrFailed, "script")
	}
	if err := syncDir(r, "."); err != nil {
		return fail(ErrFailed, "script")
	}
	return nil
}

func writeNew(r *os.Root, name string, data []byte, excl bool) error {
	if len(data) > maxScript {
		return fail(ErrUnknown, "script")
	}
	info, err := r.Lstat(name)
	switch {
	case err == nil:
		if err := rejectPlain(info); err != nil {
			return err
		}
		if excl {
			return fail(ErrUnknown, "script")
		}
		if err := r.Remove(name); err != nil {
			return fail(ErrFailed, "script")
		}
	case !errors.Is(err, os.ErrNotExist):
		return fail(ErrUnknown, "script")
	}
	f, err := r.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return fail(ErrFailed, "script")
	}
	st, sterr := f.Stat()
	_, werr := f.Write(data)
	serr := f.Sync()
	cerr := f.Close()
	if sterr != nil || rejectPlain(st) != nil || werr != nil || serr != nil || cerr != nil {
		_ = r.Remove(name)
		return fail(ErrFailed, "script")
	}
	return nil
}

func rejectPlain(info os.FileInfo) error {
	if info == nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fail(ErrUnknown, "script")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(st.Nlink) != 1 {
		return fail(ErrUnknown, "script")
	}
	return nil
}

func lockScript(r *os.Root, h scriptHook) (*os.File, error) {
	info, err := r.Lstat(h.script)
	if err != nil || rejectPlain(info) != nil {
		return nil, fail(ErrUnknown, "script")
	}
	f, err := r.OpenFile(h.script, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fail(ErrUnknown, "script")
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, fail(ErrUnknown, "script")
	}
	st, err := f.Stat()
	if err != nil || rejectPlain(st) != nil || !os.SameFile(info, st) {
		unlockScript(f)
		return nil, fail(ErrUnknown, "script")
	}
	return f, nil
}

func unlockScript(f *os.File) {
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_ = f.Close()
}

func readFD(f *os.File) ([]byte, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxScript+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxScript {
		return nil, os.ErrInvalid
	}
	return b, nil
}

func bootParents(r *os.Root, h scriptHook) error {
	info, err := r.Lstat(h.script)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fail(ErrUnknown, "script")
	}
	return rejectPlain(info)
}

func readScript(r *os.Root, h scriptHook) ([]byte, bool, error) {
	info, err := r.Lstat(h.script)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil || rejectPlain(info) != nil {
		return nil, false, fail(ErrUnknown, "script")
	}
	b, err := readLimit(r, h.script, maxScript)
	if err != nil {
		return nil, false, fail(ErrUnknown, "script")
	}
	return b, true, nil
}

func readBackup(r *os.Root, h scriptHook) ([]byte, bool, os.FileMode, bool, error) {
	_, err := r.Lstat(h.meta)
	if errors.Is(err, os.ErrNotExist) {
		if _, berr := r.Lstat(h.bytes); berr == nil {
			return nil, false, 0, false, fail(ErrUnknown, "script")
		}
		return nil, false, 0, false, nil
	}
	if err != nil {
		return nil, false, 0, false, fail(ErrUnknown, "script")
	}
	meta, err := readLimit(r, h.meta, 128)
	if err != nil {
		return nil, false, 0, false, fail(ErrUnknown, "script")
	}
	existed, mode, err := parseMeta(meta)
	if err != nil {
		return nil, false, 0, false, err
	}
	body, err := readLimit(r, h.bytes, maxScript)
	if err != nil {
		return nil, false, 0, false, fail(ErrUnknown, "script")
	}
	return body, existed, mode, true, nil
}

func parseMeta(b []byte) (bool, os.FileMode, error) {
	lines := strings.Split(string(b), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "existed=") || !strings.HasPrefix(lines[1], "mode=") {
		return false, 0, fail(ErrUnknown, "script")
	}
	existed := false
	switch strings.TrimPrefix(lines[0], "existed=") {
	case "yes":
		existed = true
	case "no":
	default:
		return false, 0, fail(ErrUnknown, "script")
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(lines[1], "mode="), 8, 32)
	if err != nil || n&^0777 != 0 {
		return false, 0, fail(ErrUnknown, "script")
	}
	return existed, os.FileMode(n), nil
}

func encodeMeta(existed bool, mode os.FileMode) []byte {
	flag := "no"
	if existed {
		flag = "yes"
	}
	return []byte(fmt.Sprintf("existed=%s\nmode=%04o\n", flag, mode.Perm()))
}

func compose(original []byte, h scriptHook) []byte {
	out := append([]byte(nil), original...)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	return append(out, h.block...)
}

func blockShape(b []byte, h scriptHook) error {
	beg := bytes.Count(b, []byte(h.begin))
	end := bytes.Count(b, []byte(h.end))
	if beg != end || beg > 1 {
		return fail(ErrUnknown, "script")
	}
	if beg == 1 && !bytes.Contains(b, []byte(h.block)) {
		return fail(ErrUnknown, "script")
	}
	return nil
}

func modeOrDefault(existed bool, mode os.FileMode) os.FileMode {
	if !existed || mode == 0 {
		return 0755
	}
	return mode.Perm()
}

func readLimit(r *os.Root, name string, max int) ([]byte, error) {
	info, err := r.Lstat(name)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	f, err := r.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, int64(max)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > max {
		return nil, os.ErrInvalid
	}
	return b, nil
}

func syncDir(r *os.Root, dir string) error {
	f, err := r.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
