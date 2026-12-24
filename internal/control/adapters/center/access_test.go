package center

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func isolated(t *testing.T) Files {
	t.Helper()
	root := t.TempDir()
	// private() requires EvalSymlinks(dir) == dir. On macOS t.TempDir() lives
	// under /var -> /private/var, so resolve the fixture root to its real path
	// without weakening the production ownership/symlink check.
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	f := Files{Home: filepath.Join(root, "home"), Run: filepath.Join(root, "work")}
	for _, d := range []string{f.Home, f.Run} {
		if os.Mkdir(d, 0700) != nil {
			t.Fatal("mkdir")
		}
	}
	return f
}

func directPacket(command string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(command))
}

func TestDirectCallNeedsNoPairingMaterial(t *testing.T) {
	f := isolated(t)
	if f.Prepare() != nil {
		t.Fatal("prepare")
	}
	var got []byte
	answer, err := f.Direct("direct", directPacket(`{"Action":"status"}`), func(b []byte) []byte {
		got = append([]byte(nil), b...)
		return []byte("view")
	})
	if err != nil || string(got) != `{"Action":"status"}` || answer != base64.RawURLEncoding.EncodeToString([]byte("view")) {
		t.Fatal("direct call", err, string(got), answer)
	}
	if _, err := os.Lstat(filepath.Join(f.Home, "owner")); !os.IsNotExist(err) {
		t.Fatal("pairing material created")
	}
	if _, err := os.Lstat(filepath.Join(f.Run, "challenge")); !os.IsNotExist(err) {
		t.Fatal("challenge file created")
	}
}

func TestDirectRejectsBadVerbInputAndDirectories(t *testing.T) {
	f := isolated(t)
	if f.Prepare() != nil {
		t.Fatal("prepare")
	}
	calls := 0
	execute := func([]byte) []byte { calls++; return nil }
	for _, tc := range []struct {
		verb, packet string
	}{
		{"pair", directPacket(`{}`)},
		{"challenge", "0"},
		{"call", directPacket(`{}`)},
		{"invite", "0"},
		{"direct", ""},
		{"direct", "%%%"},
		{"direct", strings.Repeat("x", 16385)},
		{"direct", directPacket(`{}`) + "\n"},
	} {
		if _, err := f.Direct(tc.verb, tc.packet, execute); err == nil {
			t.Fatal("accepted", tc.verb, len(tc.packet))
		}
	}
	if calls != 0 {
		t.Fatal("dispatch ran for rejected input")
	}
	if err := os.Chmod(f.Home, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Direct("direct", directPacket(`{}`), execute); err == nil || calls != 0 {
		t.Fatal("accepted a non-private home")
	}
	_ = os.Chmod(f.Home, 0700)
	bad := Files{Home: f.Home, Run: filepath.Join(t.TempDir(), "missing")}
	if _, err := bad.Direct("direct", directPacket(`{}`), execute); err == nil || calls != 0 {
		t.Fatal("accepted a missing run directory")
	}
}

func TestDirectStatusSharesTheRunLockAndWritesStayExclusive(t *testing.T) {
	f := isolated(t)
	if f.Prepare() != nil {
		t.Fatal("prepare")
	}
	hold := func(op int) func() {
		lock, err := os.Open(f.Run)
		if err != nil {
			t.Fatal(err)
		}
		if syscall.Flock(int(lock.Fd()), op|syscall.LOCK_NB) != nil {
			t.Fatal("hold")
		}
		return func() {
			_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
			_ = lock.Close()
		}
	}
	execute := func(b []byte) []byte { return []byte("ok") }
	status := directPacket(`{"Action":"status","Revision":3}`)
	write := directPacket(`{"Action":"observe_refresh","ObserveProvider":"home"}`)

	release := hold(syscall.LOCK_SH)
	if _, err := f.Direct("direct", status, execute); err != nil {
		t.Fatal("read-only status should share the run lock", err)
	}
	if _, err := f.Direct("direct", write, execute); err == nil {
		t.Fatal("write ran under a shared reader")
	}
	release()

	release = hold(syscall.LOCK_EX)
	if _, err := f.Direct("direct", status, execute); err == nil {
		t.Fatal("status ran under an exclusive writer")
	}
	release()
}

func TestClearTemporaryRemovesLegacyChallengeOnly(t *testing.T) {
	f := isolated(t)
	if f.Prepare() != nil || f.ClearTemporary() != nil || f.ClearTemporary() != nil {
		t.Fatal("empty cleanup")
	}
	challenge := filepath.Join(f.Run, "challenge")
	if os.WriteFile(challenge, []byte("not-base64!not-base64!not-base64!"), 0600) != nil {
		t.Fatal("write")
	}
	if f.ClearTemporary() == nil {
		t.Fatal("removed an unrelated challenge file")
	}
	if err := os.WriteFile(challenge, []byte("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.ClearTemporary(); err != nil {
		t.Fatal("cleanup", err)
	}
	if _, err := os.Lstat(challenge); !os.IsNotExist(err) {
		t.Fatal("challenge remained")
	}
}

func TestPrepareRejectsSymlinkedRun(t *testing.T) {
	f := isolated(t)
	other := filepath.Join(t.TempDir(), "other")
	if os.Mkdir(other, 0700) != nil {
		t.Fatal("mkdir")
	}
	if os.Remove(f.Run) != nil || os.Symlink(other, f.Run) != nil {
		t.Fatal("symlink")
	}
	if f.Prepare() == nil || !errors.Is(f.Prepare(), denied) {
		t.Fatal("accepted symlink")
	}
}
