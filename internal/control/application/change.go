package application

import "errors"

type Digest [32]byte

type Version struct {
	Revision    uint64
	Fingerprint Digest
}

// Change contains only opaque references and digests of the reviewed input.
type Change struct {
	Operation, Device    uint64
	Expected             Version
	Preview, Candidate   Digest
	Scope, RecoveryPoint uint64
	ExpiresMs            int64
}

type Permit struct {
	Bound                                     Change
	NowMs                                     int64
	Exclusive, Durable, Readback, Recoverable bool
}

type Result uint8

const (
	Committed Result = iota + 1
	NotWritten
	ChangedButFailed
	RecoveryCommitted
	RecoveryRejected
)

type Receipt struct {
	Operation, Revision uint64
	Result              Result
}

type Observation struct {
	Device, Owner uint64
	Saved         Version
	Active        Digest
	Verified      bool
	Receipt       Receipt
	Permit        Permit
}

type Phase uint8

const (
	Applying Phase = iota + 1
	Applied
	Unchanged
	NeedsRestore
	Restoring
	Restored
	RestoreFailed
)

type Record struct {
	Change         Change
	Phase          Phase
	FailedRevision uint64
}

func (r Record) Pending() bool {
	return r.Phase != Applied && r.Phase != Unchanged && r.Phase != Restored
}

// Journal serializes competing controllers. Lock reports ErrBusy only for contention.
// A successful Save must survive a restart.
type Journal interface {
	Lock() error
	Unlock()
	Find(operation uint64) (Record, error)
	Pending(device uint64) (uint64, error)
	Save(Record) error
}

// Target must independently enforce the permission and compare versions at the write boundary.
type Target interface {
	Inspect(Change) (Observation, error)
	ApplyIfCurrent(Change) error
	RestoreIfCurrent(Change, uint64) error
}

type Controller struct {
	Journal Journal
	Target  Target
}

var (
	ErrConflict = errors.New("change conflicts with preview")
	ErrReadOnly = errors.New("preview only")
	ErrBusy     = errors.New("device unavailable for changes")
	ErrPending  = errors.New("pending reconciliation")
	ErrUnknown  = errors.New("operation unavailable")
)

type Plan struct{ approved Change }

func (p Plan) CanApply() bool { return p.approved.Operation != 0 }

func (x Change) valid() bool {
	return x.Operation != 0 && x.Device != 0 && x.Expected.Revision != 0 &&
		x.Expected.Fingerprint != (Digest{}) && x.Candidate != (Digest{}) && x.Candidate != x.Expected.Fingerprint &&
		x.Preview != (Digest{}) && x.Scope != 0 && x.RecoveryPoint != 0 && x.ExpiresMs > 0
}

func (o Observation) permits(x Change) bool {
	p := o.Permit
	return o.Device == x.Device && p.Bound == x && p.NowMs > 0 && p.NowMs < x.ExpiresMs &&
		p.Exclusive && p.Durable && p.Readback && p.Recoverable
}

func (o Observation) baseline(x Change) bool {
	return o.Saved == x.Expected && o.Active == x.Expected.Fingerprint
}

func (r Record) status() (Phase, error) {
	if r.Pending() {
		return r.Phase, ErrPending
	}
	return r.Phase, nil
}

// Called under the journal lock at preview and again at confirmation.
func (c Controller) check(x Change) (Phase, error) {
	r, err := c.Journal.Find(x.Operation)
	if err != nil {
		return 0, ErrUnknown
	}
	if r != (Record{}) {
		if r.Change != x {
			return 0, ErrConflict
		}
		return r.status()
	}
	op, err := c.Journal.Pending(x.Device)
	if err != nil {
		return 0, ErrUnknown
	}
	if op != 0 {
		return 0, ErrBusy
	}
	o, err := c.Target.Inspect(x)
	if err != nil || !o.permits(x) {
		return 0, ErrReadOnly
	}
	if !o.baseline(x) {
		return 0, ErrConflict
	}
	return 0, nil
}

func (c Controller) PlanChange(x Change) Plan {
	if !x.valid() || c.Journal == nil || c.Target == nil || c.lockJournal() != nil {
		return Plan{}
	}
	defer c.Journal.Unlock()
	if s, err := c.check(x); s != 0 || err != nil {
		return Plan{}
	}
	return Plan{approved: x}
}

func (c Controller) lockJournal() error {
	err := c.Journal.Lock()
	if err != nil && err != ErrBusy {
		return ErrUnknown
	}
	return err
}

func (c Controller) ApplyOnce(p Plan, x Change) (Phase, error) {
	if !p.CanApply() || c.Journal == nil || c.Target == nil {
		return 0, ErrReadOnly
	}
	if p.approved != x {
		return 0, ErrConflict
	}
	if err := c.lockJournal(); err != nil {
		return 0, err
	}
	defer c.Journal.Unlock()
	if s, err := c.check(x); s != 0 || err != nil {
		return s, err
	}
	r := Record{Change: x, Phase: Applying}
	if c.Journal.Save(r) != nil {
		return 0, ErrUnknown
	}
	// A lost reply leaves an intent. Only Reconcile may advance it.
	if c.Target.ApplyIfCurrent(x) != nil {
		return r.status()
	}
	return c.read(r)
}

// Reconcile may record a readback. It never invokes either mutation.
func (c Controller) Reconcile(operation uint64) (Phase, error) {
	if c.Journal == nil || c.Target == nil || operation == 0 {
		return 0, ErrUnknown
	}
	if err := c.lockJournal(); err != nil {
		return 0, err
	}
	defer c.Journal.Unlock()
	r, err := c.Journal.Find(operation)
	if err != nil || r.Change.Operation != operation || !r.Change.valid() {
		return 0, ErrUnknown
	}
	if !r.Pending() {
		return r.status()
	}
	return c.read(r)
}

func (c Controller) read(r Record) (Phase, error) {
	x := r.Change
	o, err := c.Target.Inspect(x)
	if err != nil || o.Device != x.Device || o.Receipt.Operation != x.Operation || o.Receipt.Revision != o.Saved.Revision {
		return r.status()
	}
	next := r
	switch r.Phase {
	case Applying:
		switch {
		case o.Receipt.Result == NotWritten && o.baseline(x):
			next.Phase = Unchanged
		case o.owned(x) && o.Receipt.Result == Committed && o.Active == x.Candidate && o.Verified:
			next.Phase = Applied
		case o.owned(x) && o.Receipt.Result == ChangedButFailed:
			next.Phase = NeedsRestore
			next.FailedRevision = o.Saved.Revision
		}
	case Restoring, RestoreFailed:
		switch {
		case o.Receipt.Result == RecoveryCommitted && o.Owner == x.Operation && o.Saved.Revision > r.FailedRevision &&
			o.Saved.Fingerprint == x.Expected.Fingerprint && o.Active == x.Expected.Fingerprint && o.Verified:
			next.Phase = Restored
		case o.Receipt.Result == RecoveryRejected && o.owned(x) && o.Saved.Revision == r.FailedRevision:
			next.Phase = RestoreFailed
		}
	}
	if next != r && c.Journal.Save(next) != nil {
		return r.status()
	}
	return next.status()
}

func (o Observation) owned(x Change) bool {
	return o.Owner == x.Operation && o.Saved.Revision > x.Expected.Revision && o.Saved.Fingerprint == x.Candidate
}

func (c Controller) RestoreIfOwned(x Change) (Phase, error) {
	if !x.valid() || c.Journal == nil || c.Target == nil {
		return 0, ErrReadOnly
	}
	if err := c.lockJournal(); err != nil {
		return 0, err
	}
	defer c.Journal.Unlock()
	r, err := c.Journal.Find(x.Operation)
	if err != nil || r == (Record{}) {
		return 0, ErrUnknown
	}
	if r.Change != x {
		return 0, ErrConflict
	}
	if r.Phase != NeedsRestore {
		return r.status()
	}
	o, err := c.Target.Inspect(x)
	if err != nil || !o.permits(x) {
		return r.Phase, ErrReadOnly
	}
	if !o.owned(x) || o.Saved.Revision != r.FailedRevision || o.Receipt != (Receipt{x.Operation, r.FailedRevision, ChangedButFailed}) {
		return r.Phase, ErrConflict
	}
	r.Phase = Restoring
	if c.Journal.Save(r) != nil {
		return 0, ErrUnknown
	}
	if c.Target.RestoreIfCurrent(x, r.FailedRevision) != nil {
		return r.status()
	}
	return c.read(r)
}
