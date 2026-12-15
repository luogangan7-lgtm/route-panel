package standalone

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/coreproc"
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
	m, err := openManager(t.Context(), dir, dir, coreproc.Source{Binary: "/not-installed", SHA256: pin}, "")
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
	if _, err := openManager(t.Context(), dir, dir, coreproc.Source{Binary: "/not-installed", SHA256: pin}, ""); err == nil {
		t.Fatal("corrupt restart")
	}
}

func TestRejectStateInReservedStage(t *testing.T) {
	for _, name := range []string{"odd", "even", "odd/persist", "even/sub/persist"} {
		t.Run(name, func(t *testing.T) {
			work := t.TempDir()
			dir := filepath.Join(work, name)
			if os.Chmod(work, 0700) != nil || os.MkdirAll(dir, 0700) != nil {
				t.Fatal("private fixture")
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if err := Serve(ctx, dir, work, coreproc.Source{Binary: "/missing", SHA256: [32]byte{1}}, "", nil); err != errState {
				t.Fatal("accepted state directory reserved for kernel staging")
			}
		})
	}
}

func TestFailedResumeKeepsReceipt(t *testing.T) {
	dir, work := t.TempDir(), t.TempDir()
	if os.Chmod(dir, 0700) != nil || os.Chmod(work, 0700) != nil {
		t.Fatal("private fixture")
	}
	pin := [32]byte{4}
	v := version{Pin: pin, Revision: 1, Current: []byte("invalid profile"), LastChange: randomID()}
	if ok, err := save(filepath.Join(dir, "current"), v); !ok || err != nil {
		t.Fatal("save fixture", err)
	}
	f, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if mark(f, version{Pin: pin}, v) != nil {
		t.Fatal("pending fixture")
	}
	before, err := SavedStatus(dir, pin)
	if err != nil || before.Status != "readback_required" || before.RecoveryID == "" {
		t.Fatal("missing receipt")
	}
	fail := func(reason string) {
		t.Helper()
		if Serve(t.Context(), dir, work, coreproc.Source{Binary: "/missing", SHA256: pin}, before.RecoveryID, nil) == nil {
			t.Fatal(reason, "unexpected start")
		}
		if after, err := SavedStatus(dir, pin); err != nil || after != before {
			t.Fatal(reason, "failed start consumed recovery")
		}
	}
	even := filepath.Join(work, "even")
	if os.WriteFile(even, []byte("occupied"), 0600) != nil {
		t.Fatal("stage collision fixture")
	}
	fail("invalid stage")
	if os.Remove(even) != nil {
		t.Fatal("clear fixture")
	}
	fail("invalid saved profile")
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
	if Serve(ctx, dir, "", coreproc.Source{Binary: "/missing", SHA256: pin}, "", nil) == nil {
		t.Fatal("socket collision")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "unrelated" {
		t.Fatal("unrelated file lost")
	}
	if os.Remove(path) != nil {
		t.Fatal("remove fixture")
	}
	result := make(chan error, 1)
	work := t.TempDir()
	if os.Chmod(work, 0700) != nil {
		t.Fatal("private workspace")
	}
	go func() { result <- Serve(ctx, dir, work, coreproc.Source{Binary: "/missing", SHA256: pin}, "", nil) }()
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
	if Serve(ctx, dir, "", coreproc.Source{Binary: "/other", SHA256: pin}, "", nil) == nil {
		t.Fatal("duplicate manager")
	}
	for _, stage := range []string{"even", "odd"} {
		if !privateHome(filepath.Join(work, stage)) {
			t.Fatal("missing private stage")
		}
		if _, err := os.Stat(filepath.Join(dir, stage)); !os.IsNotExist(err) {
			t.Fatal("staging in persistent directory")
		}
	}
	if lock, err := acquire(work); err == nil {
		lock.Close()
		t.Fatal("running workspace is not exclusive")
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
	lock, err := acquire(work)
	if err != nil {
		t.Fatal("workspace not released")
	}
	defer lock.Close()
	probe, done := context.WithTimeout(ctx, time.Second)
	defer done()
	for _, bad := range []string{work, filepath.Join(dir, "missing"), "."} {
		if err := Serve(probe, dir, bad, coreproc.Source{Binary: "/missing", SHA256: pin}, "", nil); err != errState {
			t.Fatal("invalid or occupied workspace silently accepted")
		}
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
	if Serve(ctx, dir, "", coreproc.Source{Binary: "/none", SHA256: [32]byte{1}}, "", nil) == nil {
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

func TestControlSocketInterruptedBind(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, socketName)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	l.SetUnlinkOnClose(false)
	defer l.Close()
	// The cold launcher uses umask 077. A crash before chmod leaves 0700.
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := controlSocket(dir); err != errLocal {
		t.Fatal("live listener replaced")
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := controlSocket(dir); err != errLocal {
		t.Fatal("nonprivate socket reclaimed")
	}
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Link(path, alias); err != nil {
		t.Fatal(err)
	}
	if _, _, err := controlSocket(dir); err != errLocal {
		t.Fatal("linked socket reclaimed")
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	_, release, err := controlSocket(dir)
	if err != nil {
		t.Fatal("interrupted bind blocked restart", err)
	}
	defer release()
	if got, err := os.Lstat(path); err != nil || got.Mode() != os.ModeSocket|0600 {
		t.Fatal("recovered socket is not private")
	}
}

func forcedCollections() uint32 {
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return stats.NumForcedGC
}

func TestObserverOutlastsArmedRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &manager{dir: t.TempDir(), ctx: t.Context(), proc: &coreproc.Process{}}
		before := forcedCollections()
		if m.run(Request{Action: "status"}).Status != "ok" || m.idle == nil {
			t.Fatal("release not armed")
		}
		watch := func(context.Context, *coreproc.Process, int, string, int, bool, io.Writer) int {
			time.Sleep(6 * time.Second)
			synctest.Wait()
			if forcedCollections() != before {
				t.Error("previous timer fired during observation")
			}
			return 0
		}
		if m.observe(t.Context(), Request{Samples: 1}, io.Discard, watch).Status != "observed" {
			t.Fatal("observation failed")
		}
		time.Sleep(5*time.Second - time.Nanosecond)
		synctest.Wait()
		if forcedCollections() != before {
			t.Fatal("released before five idle seconds")
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		if forcedCollections() != before+1 {
			t.Fatal("expected one release at five idle seconds")
		}
		time.Sleep(6 * time.Second)
		synctest.Wait()
		if forcedCollections() != before+1 {
			t.Fatal("repeated release without activity")
		}
	})
}

func TestReclaimOnlyAfterLastObserver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &manager{dir: t.TempDir(), ctx: t.Context(), proc: &coreproc.Process{}}
		release := make(chan struct{})
		done := make(chan Reply, 1)
		watch := func(ctx context.Context, _ *coreproc.Process, _ int, _ string, n int, _ bool, _ io.Writer) int {
			if n == 30 {
				<-release
			}
			return 0
		}
		before := forcedCollections()
		go func() { done <- m.observe(t.Context(), Request{Samples: 30}, io.Discard, watch) }()
		synctest.Wait()
		if m.observe(t.Context(), Request{Samples: 1}, io.Discard, watch).Status != "observed" {
			t.Error("second reader failed")
		}
		time.Sleep(10 * time.Second)
		if forcedCollections() != before {
			t.Error("released memory while still sampling")
		}
		close(release)
		if (<-done).Status != "observed" {
			t.Fatal("first reader failed")
		}
		for range 4 {
			time.Sleep(2 * time.Second)
			if m.run(Request{Action: "status"}).Status != "ok" {
				t.Fatal("readback failed")
			}
		}
		if forcedCollections() != before {
			t.Fatal("forced a collection during a burst")
		}
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if forcedCollections() != before+1 {
			t.Fatal("expected one release after the last reader went idle")
		}
	})
}

func TestObserverDisconnect(t *testing.T) {
	dir, err := os.MkdirTemp("", "rp-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	m, err := openManager(ctx, dir, dir, coreproc.Source{Binary: "/none", SHA256: [32]byte{1}}, "")
	if err != nil {
		t.Fatal(err)
	}
	m.proc = &coreproc.Process{} // Only lifetime is relevant to this test.
	l, cleanup, err := controlSocket(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	sampled := make(chan int, 4)
	ended := make(chan int, 2)
	next := make(chan struct{})
	watch := func(ctx context.Context, _ *coreproc.Process, _ int, _ string, n int, _ bool, _ io.Writer) int {
		sampled <- n
		select {
		case <-ctx.Done():
			ended <- n
			return 130
		case <-next:
			sampled <- n
			return 0
		}
	}
	get := func(ch <-chan int) int {
		t.Helper()
		select {
		case n := <-ch:
			return n
		case <-time.After(3 * time.Second):
			t.Fatal("observer did not respond to client disconnect")
			return 0
		}
	}
	start := func(client context.Context, n int) <-chan int {
		t.Helper()
		go func() {
			c, err := l.AcceptUnix()
			if err == nil {
				m.handle(c, stop, watch)
			}
		}()
		result := make(chan int, 1)
		go func() {
			r, err := Call(client, dir, Request{Action: "observe", Samples: n, HTML: true}, "", io.Discard)
			if err == nil && r.Status == "observed" {
				result <- n
			} else {
				result <- 0
			}
		}()
		if get(sampled) != n {
			t.Fatal("wrong observer")
		}
		return result
	}
	client, cancel := context.WithCancel(ctx)
	defer cancel()
	a := start(client, 30)
	b := start(ctx, 2)
	cancel()
	if get(a) != 0 || get(ended) != 30 || ctx.Err() != nil {
		t.Fatal("wrong cancellation scope")
	}
	close(next)
	if get(sampled) != 2 || get(b) != 2 || len(sampled) != 0 {
		t.Fatal("only the attached observer should take another sample")
	}
}
