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
	bootScript = "jffs/scripts/services-start"
	bootNew    = "jffs/scripts/services-start.new"
	bootBytes  = "jffs/scripts/services-start.routepanel-bytes"
	bootMeta   = "jffs/scripts/services-start.routepanel-meta"
	maxScript  = 1 << 20
)

// InstallBootHook appends the marked block under root/jffs/scripts/services-start.
// The original bytes are stored beside it first. live must be set to allow a real /jffs root.
// Apply never calls this.
func InstallBootHook(root string, live bool) error {
	abs, err := bootRoot(root, live)
	if err != nil {
		return err
	}
	r, err := os.OpenRoot(abs)
	if err != nil {
		return fail(ErrUnknown, "script")
	}
	defer r.Close()
	return installBoot(r)
}

// UninstallBootHook restores the bytes saved by InstallBootHook.
// It refuses when the file no longer matches that saved prefix plus the marked block.
func UninstallBootHook(root string, live bool) error {
	abs, err := bootRoot(root, live)
	if err != nil {
		return err
	}
	r, err := os.OpenRoot(abs)
	if err != nil {
		return fail(ErrUnknown, "script")
	}
	defer r.Close()
	return uninstallBoot(r)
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
	info, err := os.Lstat(abs)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fail(ErrUnknown, "script")
	}
	return abs, nil
}

func livePath(abs string) bool {
	if abs == string(filepath.Separator) || abs == "/jffs" || strings.HasPrefix(abs, "/jffs/") {
		return true
	}
	script := filepath.Clean(filepath.Join(abs, bootScript))
	return script == "/jffs/scripts/services-start"
}

func installBoot(r *os.Root) error {
	if err := bootParents(r); err != nil {
		return err
	}
	current, exists, err := readScript(r)
	if err != nil {
		return err
	}
	if err := blockShape(current); err != nil {
		return err
	}
	original, existed, mode, haveBackup, err := readBackup(r)
	if err != nil {
		return err
	}
	if haveBackup {
		if exists && bytes.Equal(current, compose(original)) {
			return nil
		}
		same := exists && bytes.Equal(current, original) || !exists && !existed && len(original) == 0
		if !same {
			return fail(ErrUnknown, "script")
		}
		return replaceScript(r, compose(original), modeOrDefault(existed, mode))
	}
	if bytes.Contains(current, []byte(bootBegin)) {
		return fail(ErrUnknown, "script")
	}
	metaMode := os.FileMode(0755)
	if exists {
		info, err := r.Lstat(bootScript)
		if err != nil {
			return fail(ErrUnknown, "script")
		}
		metaMode = info.Mode().Perm()
	}
	if err := writeNew(r, bootBytes, current, true); err != nil {
		return err
	}
	if err := writeNew(r, bootMeta, encodeMeta(exists, metaMode), true); err != nil {
		_ = r.Remove(bootBytes)
		return err
	}
	if err := syncDir(r, "jffs/scripts"); err != nil {
		return fail(ErrFailed, "script")
	}
	if err := replaceScript(r, compose(current), metaMode); err != nil {
		if rerr := restoreUninstall(r, current, exists, metaMode); rerr != nil {
			return rerr
		}
		return err
	}
	return nil
}

func uninstallBoot(r *os.Root) error {
	if err := bootParents(r); err != nil {
		return err
	}
	current, exists, err := readScript(r)
	if err != nil {
		return err
	}
	original, existed, mode, haveBackup, err := readBackup(r)
	if err != nil {
		return err
	}
	if !haveBackup {
		if !exists || !bytes.Contains(current, []byte(bootBegin)) {
			return nil
		}
		return fail(ErrUnknown, "script")
	}
	already := (exists && bytes.Equal(current, original)) || (!exists && !existed && len(original) == 0)
	if already {
		return removeBackup(r)
	}
	if !exists || !bytes.Equal(current, compose(original)) {
		return fail(ErrConflict, "script")
	}
	if err := restoreUninstall(r, original, existed, mode); err != nil {
		return err
	}
	return removeBackup(r)
}

func removeBackup(r *os.Root) error {
	if err := r.Remove(bootBytes); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fail(ErrFailed, "script")
	}
	if err := r.Remove(bootMeta); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fail(ErrFailed, "script")
	}
	if err := syncDir(r, "jffs/scripts"); err != nil {
		return fail(ErrFailed, "script")
	}
	return nil
}

func restoreUninstall(r *os.Root, original []byte, existed bool, mode os.FileMode) error {
	if !existed {
		if err := r.Remove(bootScript); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fail(ErrFailed, "script")
		}
		return syncDir(r, "jffs/scripts")
	}
	return replaceScript(r, original, modeOrDefault(true, mode))
}

func replaceScript(r *os.Root, data []byte, mode os.FileMode) error {
	if len(data) > maxScript {
		return fail(ErrUnknown, "script")
	}
	if err := writeNew(r, bootNew, data, false); err != nil {
		return err
	}
	if err := r.Rename(bootNew, bootScript); err != nil {
		_ = r.Remove(bootNew)
		return fail(ErrFailed, "script")
	}
	if err := r.Chmod(bootScript, mode.Perm()); err != nil {
		return fail(ErrFailed, "script")
	}
	if err := syncDir(r, "jffs/scripts"); err != nil {
		return fail(ErrFailed, "script")
	}
	return nil
}

func writeNew(r *os.Root, name string, data []byte, excl bool) error {
	info, err := r.Lstat(name)
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fail(ErrUnknown, "script")
	}
	flag := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if excl {
		if err == nil {
			return fail(ErrUnknown, "script")
		}
		if !errors.Is(err, os.ErrNotExist) {
			return fail(ErrUnknown, "script")
		}
		flag = os.O_CREATE | os.O_EXCL | os.O_WRONLY
	}
	f, err := r.OpenFile(name, flag, 0600)
	if err != nil {
		return fail(ErrFailed, "script")
	}
	_, werr := f.Write(data)
	serr := f.Sync()
	cerr := f.Close()
	if werr != nil || serr != nil || cerr != nil {
		if excl {
			_ = r.Remove(name)
		}
		return fail(ErrFailed, "script")
	}
	return nil
}

func bootParents(r *os.Root) error {
	for _, dir := range []string{"jffs", "jffs/scripts"} {
		info, err := r.Lstat(dir)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fail(ErrUnknown, "script")
		}
	}
	info, err := r.Lstat(bootScript)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fail(ErrUnknown, "script")
	}
	return nil
}

func readScript(r *os.Root) ([]byte, bool, error) {
	info, err := r.Lstat(bootScript)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, false, fail(ErrUnknown, "script")
	}
	b, err := readLimit(r, bootScript, maxScript)
	if err != nil {
		return nil, false, fail(ErrUnknown, "script")
	}
	return b, true, nil
}

func readBackup(r *os.Root) ([]byte, bool, os.FileMode, bool, error) {
	_, err := r.Lstat(bootMeta)
	if errors.Is(err, os.ErrNotExist) {
		if _, berr := r.Lstat(bootBytes); berr == nil {
			return nil, false, 0, false, fail(ErrUnknown, "script")
		}
		return nil, false, 0, false, nil
	}
	if err != nil {
		return nil, false, 0, false, fail(ErrUnknown, "script")
	}
	meta, err := readLimit(r, bootMeta, 128)
	if err != nil {
		return nil, false, 0, false, fail(ErrUnknown, "script")
	}
	existed, mode, err := parseMeta(meta)
	if err != nil {
		return nil, false, 0, false, err
	}
	body, err := readLimit(r, bootBytes, maxScript)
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

func compose(original []byte) []byte {
	out := append([]byte(nil), original...)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	return append(out, bootBlock...)
}

func blockShape(b []byte) error {
	beg := bytes.Count(b, []byte(bootBegin))
	end := bytes.Count(b, []byte(bootEnd))
	if beg != end || beg > 1 {
		return fail(ErrUnknown, "script")
	}
	if beg == 1 && !bytes.Contains(b, []byte(bootBlock)) {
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
