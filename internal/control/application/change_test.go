package application

import (
	"errors"
	"testing"
)

var offline = errors.New("fixture details must stay private")

type ledger struct {
	records                      map[uint64]Record
	locked, failSave             bool
	lockErr, findErr, pendingErr error
}

func (l *ledger) Lock() error {
	if l.lockErr != nil {
		return l.lockErr
	}
	if l.locked {
		return offline
	}
	l.locked = true
	return nil
}
func (l *ledger) Unlock()                        { l.locked = false }
func (l *ledger) Find(op uint64) (Record, error) { return l.records[op], l.findErr }
func (l *ledger) Pending(device uint64) (uint64, error) {
	if l.pendingErr != nil {
		return 0, l.pendingErr
	}
	for op, r := range l.records {
		if r.Change.Device == device && r.Pending() {
			return op, nil
		}
	}
	return 0, nil
}
func (l *ledger) Save(r Record) error {
	if l.failSave || !l.locked {
		return offline
	}
	l.records[r.Change.Operation] = r
	return nil
}

type device struct {
	v                        Observation
	applies, restores, reads int
	afterWrite               func(Change)
	lost, readFailed         bool
}

func (d *device) Inspect(Change) (Observation, error) {
	d.reads++
	if d.readFailed {
		return Observation{}, offline
	}
	return d.v, nil
}
func (d *device) ApplyIfCurrent(c Change) error {
	d.applies++
	if d.afterWrite != nil {
		d.afterWrite(c)
	}
	if d.lost {
		return offline
	}
	return nil
}
func (d *device) RestoreIfCurrent(c Change, rev uint64) error {
	d.restores++
	if d.v.Saved.Revision != rev || d.v.Owner != c.Operation {
		return offline
	}
	if d.afterWrite != nil {
		d.afterWrite(c)
	}
	if d.lost {
		return offline
	}
	return nil
}

func example() (Controller, *ledger, *device, Change) {
	c := Change{Operation: 7, Device: 15, Expected: Version{2, Digest{1}}, Candidate: Digest{2}, Preview: Digest{3}, Scope: 1, RecoveryPoint: 2, ExpiresMs: 100}
	l := &ledger{records: map[uint64]Record{}}
	d := &device{v: Observation{Device: c.Device, Saved: c.Expected, Active: c.Expected.Fingerprint,
		Permit: Permit{Bound: c, NowMs: 12, Exclusive: true, Durable: true, Readback: true, Recoverable: true}, Verified: true}}
	d.afterWrite = func(c Change) {
		d.v.Owner = c.Operation
		d.v.Saved = Version{3, c.Candidate}
		d.v.Active = c.Candidate
		d.v.Receipt = Receipt{c.Operation, 3, Committed}
	}
	return Controller{l, d}, l, d, c
}

func TestConfirmBindsPreviewAndRechecksPermission(t *testing.T) {
	for _, change := range []func(*Change){
		func(x *Change) { x.Operation++ }, func(x *Change) { x.Device++ },
		func(x *Change) { x.Expected.Revision++ }, func(x *Change) { x.Expected.Fingerprint[1]++ },
		func(x *Change) { x.Preview[1]++ }, func(x *Change) { x.Candidate[1]++ },
		func(x *Change) { x.Scope++ }, func(x *Change) { x.RecoveryPoint++ }, func(x *Change) { x.ExpiresMs++ },
	} {
		ctl, l, d, c := example()
		p := ctl.PlanChange(c)
		if !p.CanApply() {
			t.Fatal("expected preview")
		}
		change(&c)
		if _, err := ctl.ApplyOnce(p, c); !errors.Is(err, ErrConflict) || d.applies != 0 || len(l.records) != 0 {
			t.Fatalf("changed confirmation %v", err)
		}
	}
	for _, tc := range []struct {
		name   string
		want   error
		change func(*Observation)
	}{
		{"exclusive", ErrReadOnly, func(o *Observation) { o.Permit.Exclusive = false }},
		{"durable", ErrReadOnly, func(o *Observation) { o.Permit.Durable = false }},
		{"readback", ErrReadOnly, func(o *Observation) { o.Permit.Readback = false }},
		{"recoverable", ErrReadOnly, func(o *Observation) { o.Permit.Recoverable = false }},
		{"at-expiry", ErrReadOnly, func(o *Observation) { o.Permit.NowMs = o.Permit.Bound.ExpiresMs }},
		{"expired", ErrReadOnly, func(o *Observation) { o.Permit.NowMs = o.Permit.Bound.ExpiresMs + 1 }},
		{"missing-clock", ErrReadOnly, func(o *Observation) { o.Permit.NowMs = 0 }},
		{"scope", ErrReadOnly, func(o *Observation) { o.Permit.Bound.Scope++ }},
		{"preview", ErrReadOnly, func(o *Observation) { o.Permit.Bound.Preview[1]++ }},
		{"device", ErrReadOnly, func(o *Observation) { o.Device++ }},
		{"saved-revision", ErrConflict, func(o *Observation) { o.Saved.Revision++ }},
		{"active-fingerprint", ErrConflict, func(o *Observation) { o.Active[1]++ }},
		{"saved-fingerprint", ErrConflict, func(o *Observation) { o.Saved.Fingerprint[1]++ }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctl, l, d, c := example()
			p := ctl.PlanChange(c)
			if !p.CanApply() {
				t.Fatal("expected preview")
			}
			orig := d.v
			tc.change(&d.v)
			denied := ctl.PlanChange(c)
			if denied.CanApply() {
				t.Fatal("unsafe preview")
			}
			if _, err := ctl.ApplyOnce(p, c); !errors.Is(err, tc.want) || d.applies != 0 || len(l.records) != 0 {
				t.Fatalf("got %v, want %v without writes, applies=%d records=%d", err, tc.want, d.applies, len(l.records))
			}
			d.v = orig
			if _, err := ctl.ApplyOnce(denied, c); !errors.Is(err, ErrReadOnly) || d.applies != 0 || len(l.records) != 0 {
				t.Fatalf("read-only plan should require new preview, got %v", err)
			}
		})
	}
}

func TestConfirmUnavailableEvidence(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail func(*ledger, *device)
		want error
	}{
		{"busy", func(l *ledger, _ *device) { l.lockErr = ErrBusy }, ErrBusy},
		{"lock", func(l *ledger, _ *device) { l.lockErr = offline }, ErrUnknown},
		{"lookup", func(l *ledger, _ *device) { l.findErr = offline }, ErrUnknown},
		{"pending", func(l *ledger, _ *device) { l.pendingErr = offline }, ErrUnknown},
		{"target", func(_ *ledger, d *device) { d.readFailed = true }, ErrReadOnly},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, l, d, x := example()
			p := c.PlanChange(x)
			if !p.CanApply() {
				t.Fatal("missing initial plan")
			}
			tc.fail(l, d)
			if s, err := c.ApplyOnce(p, x); s != 0 || err != tc.want {
				t.Errorf("confirm: %v %v, want %v", s, err, tc.want)
			}
			if d.applies != 0 || d.restores != 0 || l.locked || len(l.records) != 0 {
				t.Fatal("changed state or retained lock")
			}
		})
	}
}

func TestLostReplyOnlyReconcilesOriginal(t *testing.T) {
	ctl, l, d, c := example()
	next, other := c, c
	next.Operation++
	other.Candidate[2]++
	d.v.Permit.Bound = next
	inFlight := ctl.PlanChange(next)
	d.v.Permit.Bound = other
	sameID := ctl.PlanChange(other)
	d.v.Permit.Bound = c
	p := ctl.PlanChange(c)
	d.lost = true
	d.afterWrite = func(x Change) {
		if r := l.records[x.Operation]; r.Change != x || r.Phase != Applying {
			t.Fatal("intent missing before send")
		}
	}
	if s, err := ctl.ApplyOnce(p, c); s != Applying || err != ErrPending {
		t.Fatalf("lost reply %v %v", s, err)
	}
	if s, err := ctl.ApplyOnce(p, c); s != Applying || err != ErrPending || d.applies != 1 {
		t.Fatal("sent twice")
	}
	d.v.Permit.Bound = next
	if ctl.PlanChange(next).CanApply() {
		t.Error("offered a second change before reconciliation")
	}
	if _, err := ctl.ApplyOnce(inFlight, next); err != ErrBusy {
		t.Fatalf("not locked %v", err)
	}
	d.v.Permit.Bound = other
	if ctl.PlanChange(other).CanApply() {
		t.Error("offered a previously used operation number")
	}
	if _, err := ctl.ApplyOnce(sameID, other); err != ErrConflict {
		t.Fatalf("rebound operation %v", err)
	}
	if _, err := ctl.Reconcile(next.Operation); err != ErrUnknown {
		t.Fatal("unregistered operation")
	}
	d.v.Permit = Permit{}
	d.readFailed = true
	if s, err := ctl.Reconcile(c.Operation); s != Applying || err != ErrPending {
		t.Fatal("lost readback should stay pending")
	}
	d.readFailed = false
	d.v.Saved = Version{3, c.Candidate}
	d.v.Active = c.Candidate
	d.v.Owner = c.Operation
	if s, err := ctl.Reconcile(c.Operation); s != Applying || err != ErrPending {
		t.Fatal("matched bytes cannot stand in for a receipt")
	}
	d.v.Receipt = Receipt{c.Operation, 3, Committed}
	if s, err := ctl.Reconcile(c.Operation); s != Applied || err != nil {
		t.Fatalf("late result %v %v", s, err)
	}
	if s, err := ctl.ApplyOnce(p, c); s != Applied || err != nil || d.applies != 1 || d.restores != 0 {
		t.Fatal("replayed after successful readback")
	}
}

func TestApplyRequiresConsistentReadback(t *testing.T) {
	for i, breakProof := range []func(*Observation){
		func(o *Observation) { o.Owner++ }, func(o *Observation) { o.Saved.Revision++ }, func(o *Observation) { o.Receipt.Operation++ },
		func(o *Observation) { o.Saved.Fingerprint[2]++ }, func(o *Observation) { o.Active[2]++ }, func(o *Observation) { o.Verified = false },
		func(o *Observation) { o.Device++ }, func(o *Observation) { o.Receipt.Revision = 2; o.Saved.Revision = 2 },
	} {
		ctl, _, d, c := example()
		change := d.afterWrite
		d.afterWrite = func(c Change) { change(c); breakProof(&d.v) }
		if s, err := ctl.ApplyOnce(ctl.PlanChange(c), c); s != Applying || err != ErrPending || d.restores != 0 {
			t.Fatalf("accepted inconsistent observation %d, %v %v", i, s, err)
		}
	}
	ctl, l, d, c := example()
	p := ctl.PlanChange(c)
	l.failSave = true
	if s, err := ctl.ApplyOnce(p, c); s != 0 || err != ErrUnknown || d.applies != 0 {
		t.Fatal("sent before journal commit")
	}
	l.failSave = false
	d.afterWrite = func(Change) { l.failSave = true; d.v.Receipt = Receipt{c.Operation, c.Expected.Revision, NotWritten} }
	if s, err := ctl.ApplyOnce(p, c); s != Applying || err != ErrPending {
		t.Fatal("lost durable result")
	}
	l.failSave = false
	if s, err := ctl.Reconcile(c.Operation); s != Unchanged || err != nil || d.applies != 1 {
		t.Fatalf("unchanged %v %v", s, err)
	}
}

func TestRestoreNeedsFreshOwnershipAndOneAttempt(t *testing.T) {
	for _, test := range []string{"foreign", "newer", "unauthorized", "not-healthy", "lost", "rejected", "ok"} {
		t.Run(test, func(t *testing.T) {
			ctl, l, d, c := example()
			p := ctl.PlanChange(c)
			apply := d.afterWrite
			d.afterWrite = func(c Change) {
				apply(c)
				d.v.Receipt.Result = ChangedButFailed
				d.v.Verified = false
			}
			if s, err := ctl.ApplyOnce(p, c); s != NeedsRestore || err != ErrPending || d.restores != 0 {
				t.Fatalf("explicit failure %v %v", s, err)
			}
			if _, err := ctl.Reconcile(c.Operation); err != ErrPending || d.restores != 0 {
				t.Fatal("reconciliation wrote to device")
			}
			mismatch := c
			mismatch.RecoveryPoint++
			if _, err := ctl.RestoreIfOwned(mismatch); err != ErrConflict || d.restores != 0 {
				t.Fatal("unsafe recovery point")
			}
			switch test {
			case "foreign":
				d.v.Owner++
			case "newer":
				d.v.Saved.Revision++
				d.v.Receipt.Revision++
			case "unauthorized":
				d.v.Permit.Recoverable = false
			case "lost":
				d.lost = true
			}
			d.afterWrite = func(c Change) {
				if r := l.records[c.Operation]; r.Phase != Restoring || r.FailedRevision != 3 {
					t.Fatal("restore not journaled")
				}
				if test == "rejected" {
					d.v.Receipt.Result = RecoveryRejected
					return
				}
				d.v.Saved = Version{4, c.Expected.Fingerprint}
				d.v.Active = c.Expected.Fingerprint
				d.v.Verified = test != "not-healthy"
				d.v.Receipt = Receipt{c.Operation, 4, RecoveryCommitted}
			}
			s, err := ctl.RestoreIfOwned(c)
			switch test {
			case "foreign", "newer", "unauthorized":
				if err == nil || d.restores != 0 {
					t.Fatal("restored without ownership")
				}
				return
			case "not-healthy", "lost":
				if s != Restoring || err != ErrPending {
					t.Fatal("unproved restore")
				}
			case "rejected":
				if s != RestoreFailed || err != ErrPending || !l.records[c.Operation].Pending() {
					t.Fatal("failed recovery must block")
				}
			case "ok":
				if s != Restored || err != nil {
					t.Fatal("expected restored")
				}
			}
			ctl.RestoreIfOwned(c)
			if test == "lost" {
				if s, e := ctl.Reconcile(c.Operation); e != nil || s != Restored {
					t.Fatal("did not recover lost receipt")
				}
			}
			if d.restores != 1 || d.applies != 1 {
				t.Fatal("retry")
			}
		})
	}
}
