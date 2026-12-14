package fixture

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	ctl "github.com/luogangan7-lgtm/route-panel/internal/control/application"
)

// The single-entry fixture only exercises a clean process handoff.
type journal struct {
	mu      sync.Mutex
	path    string
	current ctl.Record
}

func (j *journal) Lock() error {
	if !j.mu.TryLock() {
		return ctl.ErrBusy
	}
	return nil
}
func (j *journal) Unlock() { j.mu.Unlock() }
func (j *journal) Find(id uint64) (ctl.Record, error) {
	if j.current.Change.Operation == id {
		return j.current, nil
	}
	return ctl.Record{}, nil
}
func (j *journal) Pending(device uint64) (uint64, error) {
	if j.current.Change.Device == device && j.current.Pending() {
		return j.current.Change.Operation, nil
	}
	return 0, nil
}
func (j *journal) Save(r ctl.Record) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := os.WriteFile(j.path, b, 0600); err != nil {
		return err
	}
	j.current = r
	return nil
}

type endpoint struct {
	view             ctl.Observation
	entered, release chan struct{}
	attempts         int
}

func (e *endpoint) Inspect(ctl.Change) (ctl.Observation, error) { return e.view, nil }
func (e *endpoint) ApplyIfCurrent(ctl.Change) error {
	e.attempts++
	if e.entered != nil {
		close(e.entered)
		<-e.release
	}
	return errors.New("lost reply")
}
func (e *endpoint) RestoreIfCurrent(ctl.Change, uint64) error { panic("unexpected restore") }

func TestReconcileAfterRestart(t *testing.T) {
	const resumed = "durable intent reconciled without another request"
	x := ctl.Change{
		Operation: 8, Device: 1, Scope: 33, RecoveryPoint: 5, ExpiresMs: 900,
		Expected: ctl.Version{Revision: 4, Fingerprint: ctl.Digest{1}}, Preview: ctl.Digest{2}, Candidate: ctl.Digest{3},
	}
	j := &journal{path: filepath.Join(t.TempDir(), "intent")}
	e := &endpoint{view: ctl.Observation{Device: x.Device, Saved: x.Expected, Active: x.Expected.Fingerprint,
		Permit: ctl.Permit{Bound: x, NowMs: 200, Exclusive: true, Durable: true, Readback: true, Recoverable: true}}}
	controller := ctl.Controller{Journal: j, Target: e}
	if os.Getenv("ROUTEPANEL_TEST_RESUME") == "1" {
		if err := json.NewDecoder(os.Stdin).Decode(&j.current); err != nil {
			t.Fatal(err)
		}
		if j.current.Change != x || j.current.Phase != ctl.Applying {
			t.Fatal("intent was not recovered")
		}
		if controller.PlanChange(x).CanApply() {
			t.Fatal("recovered operation offered for submission")
		}
		next := x
		next.Operation++
		e.view.Permit.Bound = next
		if controller.PlanChange(next).CanApply() {
			t.Fatal("pending intent allowed reapplication")
		}
		if s, err := controller.Reconcile(x.Operation); s != ctl.Applying || err != ctl.ErrPending {
			t.Fatal("missing receipt accepted")
		}
		e.view = ctl.Observation{Device: x.Device, Owner: x.Operation, Saved: ctl.Version{Revision: 5, Fingerprint: x.Candidate}, Active: x.Candidate, Verified: true,
			Receipt: ctl.Receipt{Operation: x.Operation, Revision: 5, Result: ctl.Committed}}
		if s, err := controller.Reconcile(x.Operation); s != ctl.Applied || err != nil || e.attempts != 0 || j.current.Phase != ctl.Applied {
			t.Fatal("late result not reconciled")
		}
		t.Log(resumed)
		return
	}
	plan := controller.PlanChange(x)
	e.entered, e.release = make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() { _, err := controller.ApplyOnce(plan, x); done <- err }()
	select {
	case <-e.entered:
	case err := <-done:
		t.Fatal("first change did not start", err)
	}
	_, second := controller.ApplyOnce(plan, x)
	close(e.release)
	if first := <-done; first != ctl.ErrPending || second != ctl.ErrBusy || e.attempts != 1 {
		t.Fatal("expected one in-flight request", first, second)
	}
	f, err := os.Open(j.path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^"+t.Name()+"$", "-test.v")
	cmd.Env = []string{"ROUTEPANEL_TEST_RESUME=1", "TMPDIR=" + t.TempDir()}
	cmd.Stdin = f
	output, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(output, []byte(resumed)) {
		t.Fatalf("new process %v: %s", err, output)
	}
	t.Logf("new process: %s", output)
}
