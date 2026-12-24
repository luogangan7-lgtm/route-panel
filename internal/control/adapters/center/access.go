// Package center accepts commands from the router's authenticated admin page.
// The firmware /_api endpoint rejects unauthenticated callers (-403), and the
// fixed method forwards one base64url JSON command to the same-UID manager.
package center

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type Files struct {
	Home, Run string
}

var (
	denied = errors.New("unavailable operation")
	codec  = base64.RawURLEncoding.Strict()
)

func private(dir string) bool {
	p, err := filepath.EvalSymlinks(dir)
	if err != nil || p != dir || !filepath.IsAbs(p) {
		return false
	}
	info, err := os.Lstat(p)
	return err == nil && info.Mode() == os.ModeDir|0700 && info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid())
}

// The persistent parent is created by the installer. A reboot may clear
// the two private working directories, never the saved version records.
func (f Files) Prepare() error {
	if !private(f.Home) || !private(f.Run) {
		return denied
	}
	for _, path := range []string{filepath.Join(f.Home, "state"), filepath.Join(f.Run, "broker"), filepath.Join(f.Run, "engine")} {
		if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) || !private(path) {
			return denied
		}
	}
	return nil
}

func read(path string, limit int64, lifetime time.Duration) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Mode() != 0600 || st.Size() < 1 || st.Size() > limit {
		return nil, denied
	}
	s := st.Sys().(*syscall.Stat_t)
	age := time.Since(st.ModTime())
	if s.Uid != uint32(os.Geteuid()) || s.Nlink != 1 || lifetime > 0 && (age < 0 || age >= lifetime) {
		return nil, denied
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != st.Size() {
		return nil, denied
	}
	return data, nil
}

// readOnlyStatus identifies a pure status poll. Those polls never mutate a
// draft or start a job, so they can share the run-directory lock with each
// other instead of fighting over the exclusive lock used by real actions.
func readOnlyStatus(raw []byte) bool {
	var cmd struct {
		Action   string `json:"Action"`
		Revision int    `json:"Revision"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(&cmd) == nil && d.Decode(new(any)) == io.EOF && cmd.Action == "status" && cmd.Revision >= 0
}

// Direct dispatches one plaintext command already authenticated by the router
// admin session. It keeps the request-size bound and private-directory check,
// uses an exclusive run-directory lock for actions and a shared lock for pure
// status polls, and returns a base64url answer for the fixed software-center
// method result format. An exclusive action still rejects concurrent polls
// immediately instead of blocking them behind a 35s dispatch.
func (f Files) Direct(verb, packet string, execute func([]byte) []byte) (string, error) {
	if verb != "direct" || !private(f.Home) || !private(f.Run) || len(packet) > 16384 || strings.ContainsAny(packet, "\r\n") {
		return "", denied
	}
	raw, err := codec.DecodeString(packet)
	if err != nil || len(raw) == 0 {
		return "", denied
	}
	lock, err := os.Open(f.Run)
	if err != nil {
		return "", denied
	}
	defer lock.Close()
	op := syscall.LOCK_EX
	if readOnlyStatus(raw) {
		op = syscall.LOCK_SH
	}
	if syscall.Flock(int(lock.Fd()), op|syscall.LOCK_NB) != nil {
		return "", denied
	}
	return codec.EncodeToString(execute(raw)), nil
}

// ClearTemporary drops a challenge left by a pre-direct version. The new
// transport creates no temporary authorization files.
func (f Files) ClearTemporary() error {
	if !private(f.Run) {
		return denied
	}
	name := filepath.Join(f.Run, "challenge")
	b, err := read(name, 32, 0)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || len(b) != 32 {
		return denied
	}
	if _, err := codec.DecodeString(string(b)); err != nil {
		return denied
	}
	return os.Remove(name)
}
