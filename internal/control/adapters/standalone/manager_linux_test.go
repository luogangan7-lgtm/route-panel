package standalone

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestApprovalBindsGenerationOperationAndBytes(t *testing.T) {
	now := time.Now()
	a := approval{id: "one", revision: 4, hash: sha256.Sum256([]byte("a")), deadline: now.Add(time.Minute)}
	r := Request{Action: "apply", Profile: []byte("a"), Confirm: "one"}
	if !a.matches(r, 4, now) {
		t.Fatal("fresh approval rejected")
	}
	if a.matches(r, 5, now) || a.matches(r, 4, a.deadline) {
		t.Fatal("expired or superseded approval")
	}
	for _, op := range []Request{{Action: "rollback", Profile: r.Profile, Confirm: r.Confirm}, {Action: "apply", Profile: []byte("b"), Confirm: r.Confirm}, {Action: "apply", Profile: r.Profile, Confirm: "two"}} {
		if a.matches(op, 4, now) {
			t.Fatal("preview detached from approved content")
		}
	}
	m := &manager{pending: a, saved: version{Revision: 4}}
	if m.apply(Request{}).Status != "conflict" || m.apply(r).Status != "conflict" {
		t.Fatal("consumed confirmation accepted twice")
	}
}

func TestChangedStateAndLocalScope(t *testing.T) {
	dir := t.TempDir()
	if os.Chmod(dir, 0700) != nil {
		t.Fatal("private dir")
	}
	pin := [32]byte{1}
	m, err := openManager(t.Context(), dir, "/not-installed", pin)
	if err != nil {
		t.Fatal(err)
	}
	for action, want := range map[string]string{"status": "ok", "rollback": "no_rollback", "apply": "conflict", "unknown": "invalid_request"} {
		if got := m.run(Request{Action: action}); got.Status != want || got.Running {
			t.Fatalf("%s %+v", action, got)
		}
	}
	bad := []byte("never-return-the-profile")
	if got := m.run(Request{Action: "preview", Profile: bad}); got.Status != "invalid_profile" || got.Preview != nil {
		t.Fatal("malformed preview")
	}
	if _, err := os.Stat(m.file); !os.IsNotExist(err) {
		t.Fatal("preview wrote state")
	}
	if err := os.WriteFile(m.file, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if got := m.run(Request{Action: "status"}); got.Status != "state_changed" {
		t.Fatal("stale readback")
	}
	if got := m.run(Request{Action: "stop"}); got.Status != "stopped" {
		t.Fatal("stop should remain possible")
	}
	if _, err := openManager(t.Context(), dir, "/not-installed", pin); err == nil {
		t.Fatal("corrupt restart")
	}
}

func TestLocalProtocol(t *testing.T) {
	dir, err := os.MkdirTemp("", "rp-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	path := filepath.Join(dir, socketName)
	if os.WriteFile(path, []byte("unrelated"), 0600) != nil {
		t.Fatal("fixture")
	}
	pin := [32]byte{1}
	if Serve(ctx, dir, "/missing", pin, nil) == nil {
		t.Fatal("socket collision")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "unrelated" {
		t.Fatal("unrelated file lost")
	}
	if os.Remove(path) != nil {
		t.Fatal("remove fixture")
	}
	result := make(chan error, 1)
	go func() { result <- Serve(ctx, dir, "/missing", pin, nil) }()
	call := func(action string) (Reply, error) { return Call(ctx, dir, Request{Action: action}, "", io.Discard) }
	deadline := time.Now().Add(3 * time.Second)
	for {
		if got, err := call("status"); err == nil && got.Status == "ok" {
			break
		}
		select {
		case err := <-result:
			t.Fatal(err)
		case <-time.After(time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("status timed out")
		}
	}
	if Serve(ctx, dir, "/other", pin, nil) == nil {
		t.Fatal("duplicate manager")
	}
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(time.Second))
	if _, err := io.WriteString(conn, `{"Action":"stop","extra":1}`); err != nil {
		t.Fatal(err)
	}
	if conn.CloseWrite() != nil {
		t.Fatal("unavailable")
	}
	if _, err := io.ReadAll(conn); err != nil {
		t.Fatal(err)
	}
	if got, err := call("status"); err != nil || got.Status != "ok" {
		t.Fatal("accepted extra fields")
	}
	if got, err := call("stop"); err != nil || got.Status != "stopped" {
		t.Fatal("stop", got, err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("listener leaked")
	}
}

func TestLocalReplyNeverContainsProfile(t *testing.T) {
	b, err := json.Marshal((&manager{token: "private", saved: version{Current: []byte("private")}}).reply("ok"))
	if err != nil || strings.Contains(string(b), "private") || strings.Contains(string(b), "cHJpdmF0ZQ==") {
		t.Fatal("private data in reply")
	}
}

func TestDoNotReplaceForeignSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "rp-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, socketName)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if os.Chmod(path, 0600) != nil {
		t.Fatal("mode")
	}
	original, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if Serve(ctx, dir, "/none", [32]byte{1}, nil) == nil {
		t.Error("foreign listener displaced")
	}
	if got, err := os.Lstat(path); err != nil || !os.SameFile(original, got) {
		t.Fatal("foreign listener lost")
	}
}

func TestControlSocketReclaimsOnlyStaleEntry(t *testing.T) {
	dir, err := os.MkdirTemp("", "rp-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	l, _, err := controlSocket(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	_, release, err := controlSocket(dir)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, socketName)
	if os.Remove(path) != nil || os.WriteFile(path, []byte("other"), 0600) != nil {
		t.Fatal("replace")
	}
	release()
	if b, err := os.ReadFile(path); err != nil || string(b) != "other" {
		t.Fatal("replacement removed")
	}
}
