package merlin

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const grantName = "routepanel-check.asp"

func PrivateDirectory(st os.FileInfo) bool {
	return st.IsDir() && st.Mode().Perm() == 0700 && int(st.Sys().(*syscall.Stat_t).Uid) == os.Geteuid()
}

// Publish only a complete file. A second name on the same tmpfs identifies
// this installation even if the shared page is subsequently truncated.
func installGrant(web, state string, now int64) error {
	if err := os.Mkdir(state, 0700); err != nil {
		return err
	}
	anchor := filepath.Join(state, grantName)
	_, err := grantPage(state, "", now, "init")
	if err == nil {
		err = os.Link(anchor, filepath.Join(web, grantName))
		if err == nil {
			return nil
		}
		if e := os.Remove(anchor); e != nil {
			return e
		}
	}
	if e := os.Remove(state); e != nil {
		return e
	}
	return err
}

func removeGrant(web, state string) error {
	page, anchor := filepath.Join(web, grantName), filepath.Join(state, grantName)
	pub, perr := os.Lstat(page)
	dir, err := os.Lstat(state)
	if os.IsNotExist(err) && os.IsNotExist(perr) {
		return nil // RAM was cleared at reboot.
	}
	if err != nil || !PrivateDirectory(dir) {
		return errViewer
	}
	own, err := os.Lstat(anchor)
	if os.IsNotExist(err) && os.IsNotExist(perr) {
		// A previous cleanup may have unlinked both names. Only rmdir is safe.
		return os.Remove(state)
	}
	if err != nil || !own.Mode().IsRegular() || int(own.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return errViewer
	}
	if !os.IsNotExist(perr) {
		if perr != nil || !pub.Mode().IsRegular() || !os.SameFile(pub, own) {
			return errViewer
		}
		if err := os.Remove(page); err != nil {
			return err
		}
	}
	if err := os.Remove(anchor); err != nil {
		return err
	}
	return os.Remove(state)
}

func validGrant(line string, now int64) bool {
	if len(line) != 47 || !strings.HasPrefix(line, "rp2.") || line[14] != '.' {
		return false
	}
	issued, err := strconv.ParseInt(line[4:14], 10, 64)
	if err != nil || issued > now || now-issued >= 10 {
		return false
	}
	_, err = hex.DecodeString(line[15:])
	return err == nil
}

func grantLinksMatch(web *os.Root, state string, file os.FileInfo) bool {
	links := file.Sys().(*syscall.Stat_t).Nlink
	if state == "" {
		return links == 1
	}
	if links != 2 {
		return false
	}
	dir, err := os.Lstat(state)
	if err != nil || !PrivateDirectory(dir) {
		return false
	}
	private, err := os.OpenRoot(state)
	if err != nil {
		return false
	}
	defer private.Close()
	opened, err := private.Stat(".")
	if err != nil || !os.SameFile(dir, opened) {
		return false
	}
	publicDir, err := os.Lstat(web.Name())
	if err != nil || !publicDir.IsDir() || os.SameFile(dir, publicDir) {
		return false
	}
	anchor, err := private.Lstat(grantName)
	if err != nil || !os.SameFile(anchor, file) {
		return false
	}
	page, err := os.Lstat(filepath.Join(web.Name(), grantName))
	return err == nil && os.SameFile(page, file)
}

// Only the protected ASP response carries the short-lived challenge. Neither
// the prepare RPC nor the signed sample request transports it. Keep one prior
// generation so overlapping page reads survive a five-second rotation.
func grantPage(dir, state string, now int64, action string) (value string, failure error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", errViewer
	}
	defer root.Close()
	if st, err := root.Lstat(grantName); err == nil && !st.Mode().IsRegular() {
		return "", errViewer
	}
	flags := syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	switch action {
	case "init":
		flags |= os.O_RDWR | os.O_CREATE | os.O_EXCL
	case "prepare":
		flags |= os.O_RDWR
	case "read":
		flags |= os.O_RDONLY
	default:
		return "", errViewer
	}
	f, err := root.OpenFile(grantName, flags, 0600)
	if err != nil {
		return "", errViewer
	}
	defer f.Close()
	if action == "init" {
		defer func() {
			if failure != nil {
				_ = root.Remove(grantName)
			}
		}()
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX) != nil {
		return "", errViewer
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 ||
		int(st.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() || st.Size() > 96 || !grantLinksMatch(root, state, st) {
		return "", errViewer
	}
	b, err := io.ReadAll(io.LimitReader(f, 97))
	if err != nil || len(b) == 0 && state != "" {
		return "", errViewer
	}
	if len(b) != 0 && (len(b) != 48 && len(b) != 96 || !strings.HasPrefix(string(b), "rp2.")) {
		return "", errViewer
	}
	if action == "read" {
		return string(b), nil
	}
	prev := ""
	if len(b) >= 48 {
		line := string(b[:47])
		if validGrant(line, now) {
			if validGrant(line, now+5) {
				return "", nil
			}
			prev = line + "\n"
		}
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	page := "rp2." + strconv.FormatInt(now, 10) + "." + hex.EncodeToString(nonce[:]) + "\n" + prev
	if _, err = f.WriteAt([]byte(page), 0); err != nil || f.Truncate(int64(len(page))) != nil {
		return "", errViewer
	}
	return "", nil
}
