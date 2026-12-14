package merlin

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
)

const grantName = "routepanel-check.asp"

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

// Only the protected ASP response carries the short-lived challenge. Neither
// the prepare RPC nor the signed sample request transports it. Keep one prior
// generation so overlapping page reads survive a five-second rotation.
func grantPage(dir string, now int64, action string) (string, error) {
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
		flags |= os.O_RDWR | os.O_CREATE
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
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX) != nil {
		return "", errViewer
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 ||
		st.Sys().(*syscall.Stat_t).Nlink != 1 || int(st.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() || st.Size() > 96 {
		return "", errViewer
	}
	b, err := io.ReadAll(io.LimitReader(f, 97))
	if err != nil || len(b) != 0 && (len(b) != 48 && len(b) != 96 || !strings.HasPrefix(string(b), "rp2.")) {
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
		if action == "init" {
			_ = root.Remove(grantName)
		}
		return "", errViewer
	}
	return "", nil
}
