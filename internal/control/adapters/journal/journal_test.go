//go:build linux || darwin

package journal

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	ctl "github.com/luogangan7-lgtm/route-panel/internal/control/application"
)

func change(id uint64) ctl.Change {
	return ctl.Change{
		Operation: id, Device: 1, Scope: 5, RecoveryPoint: 2, ExpiresMs: 900,
		Expected: ctl.Version{Revision: 7, Fingerprint: ctl.Digest{1}},
		Preview:  ctl.Digest{2}, Candidate: ctl.Digest{3},
	}
}

type target struct {
	view  ctl.Observation
	calls int
	crash bool
	probe func()
}

func baseline(x ctl.Change) *target {
	return &target{view: ctl.Observation{
		Device: x.Device, Saved: x.Expected, Active: x.Expected.Fingerprint,
		Permit: ctl.Permit{Bound: x, NowMs: 100, Exclusive: true, Durable: true, Readback: true, Recoverable: true},
	}}
}

func (d *target) Inspect(ctl.Change) (ctl.Observation, error) {
	if d.probe != nil {
		d.probe()
	}
	return d.view, nil
}
func (d *target) ApplyIfCurrent(x ctl.Change) error {
	d.calls++
	if d.probe != nil {
		d.probe()
	}
	if d.crash {
		os.Exit(29) // Terminate without a reply, deferred flush or unlock.
	}
	d.view.Receipt = ctl.Receipt{Operation: x.Operation, Revision: x.Expected.Revision, Result: ctl.NotWritten}
	return nil
}
func (*target) RestoreIfCurrent(ctl.Change, uint64) error { panic("unexpected rollback") }

func openHome(t *testing.T, dir string) *os.Root {
	t.Helper()
	h, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return h
}

func privateHome(t *testing.T) *os.Root {
	t.Helper()
	dir, err := os.MkdirTemp(t.TempDir(), "operations-")
	if err != nil {
		t.Fatal(err)
	}
	return openHome(t, dir)
}

func TestIndependentWriterAndLostReply(t *testing.T) {
	x := change(11)
	if mode := os.Getenv("RP_JOURNAL_CHILD"); mode != "" {
		h := openHome(t, os.Getenv("RP_JOURNAL_HOME"))
		j := New(h)
		if mode == "busy" {
			if err := j.Lock(); err != ctl.ErrBusy {
				t.Fatal("competing process entered", err)
			}
			c := ctl.Controller{Journal: j, Target: baseline(x)}
			if _, err := c.Reconcile(x.Operation); err != ctl.ErrBusy {
				t.Fatal("competing readback", err)
			}
			if _, err := c.RestoreIfOwned(x); err != ctl.ErrBusy {
				t.Fatal("competing restore", err)
			}
			return
		}
		d := baseline(x)
		d.crash = true
		c := ctl.Controller{Journal: j, Target: d}
		_, err := c.ApplyOnce(c.PlanChange(x), x)
		t.Fatal("did not enter target", err)
	}
	h := privateHome(t)
	if err := Initialize(h); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	child := func(mode string) int {
		t.Helper()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestIndependentWriterAndLostReply$")
		cmd.Env = []string{"RP_JOURNAL_CHILD=" + mode, "RP_JOURNAL_HOME=" + h.Name(), "TMPDIR=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		if err != nil {
			var e *exec.ExitError
			if !errors.As(err, &e) || e.ExitCode() != 29 {
				t.Fatalf("child %s %v %s", mode, err, out)
			}
			return e.ExitCode()
		}
		return 0
	}
	j := New(h)
	next := change(12)
	d := baseline(next)
	c := ctl.Controller{Journal: j, Target: d}
	p := c.PlanChange(next)
	if !p.CanApply() {
		t.Fatal("clean journal rejected")
	}
	if err := j.Lock(); err != nil {
		t.Fatal(err)
	}
	if j.Lock() != ctl.ErrBusy || New(h).Lock() != ctl.ErrBusy || child("busy") != 0 {
		t.Fatal("exclusive lock lost")
	}
	j.Unlock()
	if child("crash") != 29 {
		t.Fatal("missing send")
	}
	if c.PlanChange(next).CanApply() {
		t.Fatal("pending operation ignored")
	}
	if _, err := c.ApplyOnce(p, next); err != ctl.ErrBusy {
		t.Fatal("stale plan started", err)
	}
	if s, err := c.Reconcile(x.Operation); s != ctl.Applying || err != ctl.ErrPending {
		t.Fatal("intent missing after exit", s, err)
	}
	d.view = ctl.Observation{Device: x.Device, Owner: 99, Saved: ctl.Version{Revision: 8, Fingerprint: x.Candidate}, Active: x.Candidate, Verified: true,
		Receipt: ctl.Receipt{Operation: x.Operation, Revision: 8, Result: ctl.Committed}}
	if _, err := c.Reconcile(x.Operation); err != ctl.ErrPending {
		t.Fatal("foreign version accepted", err)
	}
	d.view.Owner = x.Operation
	if s, err := c.Reconcile(x.Operation); s != ctl.Applied || err != nil || d.calls != 0 {
		t.Fatal("late reply or resend", s, err, d.calls)
	}
	next.Expected = d.view.Saved
	next.Candidate = ctl.Digest{4}
	d = baseline(next)
	c.Target = d
	// Both previews precede the manual commit. The scheduled writer uses its own handle.
	scheduled := next
	scheduled.Operation++
	other := baseline(scheduled)
	timer := ctl.Controller{Journal: New(openHome(t, h.Name())), Target: other}
	queued := timer.PlanChange(scheduled)
	manual := c.PlanChange(next)
	if !queued.CanApply() || !manual.CanApply() {
		t.Fatal("expected two plans")
	}
	probes := 0
	d.probe = func() {
		probes++
		if _, err := timer.ApplyOnce(queued, scheduled); err != ctl.ErrBusy || other.calls != 0 {
			t.Fatal("scheduled writer entered", probes, err)
		}
		if _, err := timer.Reconcile(next.Operation); err != ctl.ErrBusy {
			t.Fatal("scheduled readback entered", probes, err)
		}
		if probes == 2 && child("busy") != 0 {
			t.Fatal("process lock lost after replacing journal")
		}
	}
	if s, err := c.ApplyOnce(manual, next); s != ctl.Unchanged || err != nil || d.calls != 1 {
		t.Fatal("second operation", s, err, d.calls)
	}
	d.probe = nil
	if probes != 3 {
		t.Fatal("expected contention during recheck, dispatch and readback", probes)
	}
	if s, err := timer.ApplyOnce(queued, scheduled); s != ctl.Unchanged || err != nil || other.calls != 1 {
		t.Fatal("writer did not release after final readback", s, err, other.calls)
	}
	c.Journal = New(h)
	for id, want := range map[uint64]ctl.Phase{11: ctl.Applied, 12: ctl.Unchanged} {
		if got, err := c.Reconcile(id); err != nil || got != want || d.calls != 1 {
			t.Fatal("history", id, got, err)
		}
	}
	if c.PlanChange(next).CanApply() || c.PlanChange(x).CanApply() {
		t.Fatal("old operation admitted")
	}
}

func TestNoDispatchOnUncertainJournal(t *testing.T) {
	for _, fault := range []string{"missing", "truncated", "changed", "shared", "staging", "directory"} {
		t.Run(fault, func(t *testing.T) {
			h := privateHome(t)
			x := change(1)
			d := baseline(x)
			c := ctl.Controller{Journal: New(h), Target: d}
			if c.PlanChange(x).CanApply() {
				t.Fatal("invented empty state")
			}
			if err := Initialize(h); err != nil {
				t.Fatal(err)
			}
			p := c.PlanChange(x)
			if !p.CanApply() || Initialize(h) == nil {
				t.Fatal("initialization")
			}
			var err error
			switch fault {
			case "missing":
				err = h.Remove("changes")
			case "truncated":
				err = h.WriteFile("changes", []byte("partial"), 0600)
			case "changed":
				data, e := h.ReadFile("changes")
				if e != nil {
					t.Fatal(e)
				}
				data[0] ^= 1
				err = h.WriteFile("changes", data, 0600)
			case "shared":
				err = h.Link("changes", "alias")
			case "staging":
				err = h.WriteFile("changes.new", []byte("partial"), 0600)
			case "directory":
				err = h.Chmod(".", 0755)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err = c.ApplyOnce(p, x); err != ctl.ErrUnknown || d.calls != 0 {
				t.Error("uncertain journal at confirm", err, d.calls)
			}
			if _, err = c.Reconcile(x.Operation); err != ctl.ErrUnknown {
				t.Error("uncertain journal at readback", err)
			}
			if _, err = c.RestoreIfOwned(x); err != ctl.ErrUnknown || d.calls != 0 {
				t.Error("uncertain journal at recovery", err, d.calls)
			}
		})
	}
}

func TestUncertainIntentAfterReopen(t *testing.T) {
	for _, fault := range []string{"file", "directory", "readback"} {
		t.Run(fault, func(t *testing.T) {
			h := privateHome(t)
			if err := Initialize(h); err != nil {
				t.Fatal(err)
			}
			x := change(50)
			d := baseline(x)
			j := New(h)
			c := ctl.Controller{Journal: j, Target: d}
			p := c.PlanChange(x)
			if !p.CanApply() {
				t.Fatal("missing initial plan")
			}
			j.syncFile = func(f *os.File) error {
				if (fault == "file" && f != j.dir) || (fault == "directory" && f == j.dir) {
					return errors.New("sync unavailable")
				}
				if err := f.Sync(); err != nil {
					t.Fatal(err)
				}
				if fault == "readback" && f == j.dir {
					// A second name makes only the final verification fail.
					if err := h.Link("changes", "alias"); err != nil {
						t.Fatal(err)
					}
				}
				return nil
			}
			if s, err := c.ApplyOnce(p, x); s != 0 || err != ctl.ErrUnknown || d.calls != 0 {
				t.Fatal("uncertain publication", s, err, d.calls)
			}
			if fault == "readback" {
				if err := h.Remove("alias"); err != nil {
					t.Fatal(err)
				}
			}
			c.Journal = New(openHome(t, h.Name()))
			if c.PlanChange(x).CanApply() {
				t.Fatal("uncertain operation offered for submission")
			}
			phase, want := ctl.Applying, ctl.ErrPending
			if fault == "file" {
				phase, want = 0, ctl.ErrUnknown
				if _, err := h.Stat("changes.new"); err != nil {
					t.Fatal("missing staging evidence", err)
				}
			}
			if s, err := c.Reconcile(x.Operation); s != phase || err != want {
				t.Fatal("wrong state on reopen", s, err)
			}
			if s, err := c.ApplyOnce(p, x); s != phase || err != want || d.calls != 0 {
				t.Fatal("replayed uncertain intent", s, err, d.calls)
			}
		})
	}
}

func TestBoundedHistory(t *testing.T) {
	h := privateHome(t)
	if err := Initialize(h); err != nil {
		t.Fatal(err)
	}
	x := change(257)
	d := baseline(x)
	j := New(h)
	c := ctl.Controller{Journal: j, Target: d}
	before := c.PlanChange(x)
	if !before.CanApply() {
		t.Fatal("initial plan")
	}
	if err := j.Lock(); err != nil {
		t.Fatal(err)
	}
	rows := make([]ctl.Record, 255)
	for i := range rows {
		rows[i] = ctl.Record{Change: change(uint64(i + 1)), Phase: ctl.Unchanged}
	}
	if err := j.publish(rows); err != nil {
		t.Fatal(err)
	}
	if err := j.Save(ctl.Record{Change: change(256), Phase: ctl.Applying}); err != nil {
		t.Fatal(err)
	}
	j.Unlock()
	d.view.Receipt = ctl.Receipt{Operation: 256, Revision: 7, Result: ctl.NotWritten}
	if s, err := c.Reconcile(256); s != ctl.Unchanged || err != nil {
		t.Fatal("could not finish last record", s, err)
	}
	if c.PlanChange(x).CanApply() {
		t.Fatal("full history offered another send")
	}
	if _, err := c.ApplyOnce(before, x); err == nil || d.calls != 0 {
		t.Fatal("history recycled", err, d.calls)
	}
	if s, err := c.Reconcile(1); err != nil || s != ctl.Unchanged {
		t.Fatal("oldest lost", s, err)
	}
	info, err := h.Stat("changes")
	if err != nil || info.Size() != 39204 {
		t.Fatal("unexpected RPJ1 size", info, err)
	}
	t.Logf("256 records, %d bytes, oldest and newest retained", info.Size())
}

func TestRejectInvalidOrConcurrentSave(t *testing.T) {
	h := privateHome(t)
	if err := Initialize(h); err != nil {
		t.Fatal(err)
	}
	j := New(h)
	if err := j.Lock(); err != nil {
		t.Fatal(err)
	}
	defer j.Unlock()
	r := ctl.Record{Change: change(1), Phase: ctl.Applying}
	if err := j.Save(ctl.Record{Change: change(0), Phase: ctl.Applying}); err == nil {
		t.Fatal("zero ID")
	}
	if err := j.Save(r); err != nil {
		t.Fatal("bad input damaged previous image", err)
	}
	other := r
	other.Change.Candidate = ctl.Digest{5}
	if j.Save(other) != ctl.ErrConflict {
		t.Fatal("operation rebound")
	}
	other.Change = change(2)
	if j.Save(other) != ctl.ErrBusy {
		t.Fatal("second pending record")
	}
	if err := h.WriteFile("changes", []byte("edited"), 0600); err != nil {
		t.Fatal(err)
	}
	r.Phase = ctl.Applied
	if err := j.Save(r); err == nil {
		t.Fatal("overwrote external edit")
	}
	if b, err := h.ReadFile("changes"); err != nil || string(b) != "edited" {
		t.Fatal("unexpected replacement", err)
	}
}

type lostRestore struct {
	*target
	attempts int
}

func (d *lostRestore) RestoreIfCurrent(_ ctl.Change, revision uint64) error {
	if revision != 8 {
		panic("wrong recovery version")
	}
	d.attempts++
	return ctl.ErrUnknown
}

func TestReopenDuringRecovery(t *testing.T) {
	h := privateHome(t)
	if err := Initialize(h); err != nil {
		t.Fatal(err)
	}
	x := change(18)
	j := New(h)
	if err := j.Lock(); err != nil {
		t.Fatal(err)
	}
	if err := j.Save(ctl.Record{Change: x, Phase: ctl.Applying}); err != nil {
		t.Fatal(err)
	}
	j.Unlock()
	d := &lostRestore{target: baseline(x)}
	d.view.Owner = x.Operation
	d.view.Saved = ctl.Version{Revision: 8, Fingerprint: x.Candidate}
	d.view.Receipt = ctl.Receipt{Operation: x.Operation, Revision: 8, Result: ctl.ChangedButFailed}
	c := ctl.Controller{Journal: New(h), Target: d}
	if s, err := c.Reconcile(x.Operation); s != ctl.NeedsRestore || err != ctl.ErrPending || d.attempts != 0 {
		t.Fatal("unexpected automatic restore", s, err)
	}
	for range 2 {
		c.Journal = New(h)
		if s, err := c.RestoreIfOwned(x); s != ctl.Restoring || err != ctl.ErrPending || d.attempts != 1 {
			t.Fatal("lost or repeated restore", s, err, d.attempts)
		}
	}
	d.view.Saved = ctl.Version{Revision: 9, Fingerprint: x.Expected.Fingerprint}
	d.view.Verified = true
	d.view.Receipt = ctl.Receipt{Operation: x.Operation, Revision: 9, Result: ctl.RecoveryCommitted}
	c.Journal = New(h)
	if s, err := c.Reconcile(x.Operation); s != ctl.Restored || err != nil || d.calls != 0 || d.attempts != 1 {
		t.Fatal("recovery readback", s, err)
	}
}
