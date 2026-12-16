//go:build linux || darwin

// Package journal stores opaque operation records for controllers sharing a private directory.
package journal

import (
	"crypto/sha256"
	"encoding/binary"
	"io"
	"os"
	"slices"
	"sync"
	"syscall"

	ctl "github.com/luogangan7-lgtm/route-panel/internal/control/application"
)

const (
	format     = "RPJ1"
	maxRecords = 256 // Two complete images fit within 80 KiB before block rounding.
)

type Journal struct {
	home     *os.Root
	syncFile func(*os.File) error
	mu       sync.Mutex
	dir      *os.File
	rows     []ctl.Record
}

// New borrows an already opened home. Missing state never initializes itself.
func New(home *os.Root) *Journal { return &Journal{home: home, syncFile: (*os.File).Sync} }

// Initialize is a separate provisioning step for a fresh, dedicated directory.
func Initialize(home *os.Root) error {
	j := New(home)
	if err := j.enter(); err != nil {
		return err
	}
	defer j.Unlock()
	if entries, err := j.dir.ReadDir(1); len(entries) > 0 {
		return ctl.ErrBusy
	} else if err != io.EOF {
		return ctl.ErrUnknown
	}
	return j.publish(nil)
}

func (j *Journal) enter() error {
	if j.home == nil {
		return ctl.ErrUnknown
	}
	if !j.mu.TryLock() {
		return ctl.ErrBusy
	}
	dir, err := j.home.Open(".")
	if err != nil {
		j.mu.Unlock()
		return ctl.ErrUnknown
	}
	j.dir = dir
	info, err := dir.Stat()
	if err != nil || info.Mode() != os.ModeDir|0700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		j.Unlock()
		return ctl.ErrUnknown
	}
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		j.Unlock()
		if err == syscall.EWOULDBLOCK {
			return ctl.ErrBusy
		}
		return ctl.ErrUnknown
	}
	return nil
}

func (j *Journal) Lock() error {
	if err := j.enter(); err != nil {
		return err
	}
	rows, err := j.read()
	if err != nil {
		j.Unlock()
		return err
	}
	j.rows = rows
	return nil
}

func (j *Journal) Unlock() {
	j.dir.Close()
	j.dir = nil
	j.rows = nil
	j.mu.Unlock()
}

func (j *Journal) read() ([]ctl.Record, error) {
	if _, err := j.home.Lstat("changes.new"); !os.IsNotExist(err) {
		return nil, ctl.ErrUnknown
	}
	size := binary.Size(ctl.Record{})
	const header = sha256.Size + len(format)
	info, err := j.home.Lstat("changes")
	if err != nil || info.Mode() != 0600 || info.Size() < int64(header) || info.Size() > int64(header+maxRecords*size) {
		return nil, ctl.ErrUnknown
	}
	stat := info.Sys().(*syscall.Stat_t)
	if stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
		return nil, ctl.ErrUnknown
	}
	f, err := j.home.OpenFile("changes", os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, ctl.ErrUnknown
	}
	defer f.Close()
	if current, err := f.Stat(); err != nil || !os.SameFile(info, current) {
		return nil, ctl.ErrUnknown
	}
	raw, err := io.ReadAll(io.LimitReader(f, info.Size()+1))
	if err != nil || int64(len(raw)) != info.Size() || string(raw[sha256.Size:header]) != format ||
		sha256.Sum256(raw[sha256.Size:]) != [sha256.Size]byte(raw[:sha256.Size]) || (len(raw)-header)%size != 0 {
		return nil, ctl.ErrUnknown
	}
	rows := make([]ctl.Record, (len(raw)-header)/size)
	if _, err := binary.Decode(raw[header:], binary.BigEndian, rows); err != nil {
		return nil, ctl.ErrUnknown
	}
	if !valid(rows) {
		return nil, ctl.ErrUnknown
	}
	return rows, nil
}

func valid(rows []ctl.Record) bool {
	seen, pending := map[uint64]bool{}, map[uint64]bool{}
	for _, r := range rows {
		x := r.Change
		if x.Operation == 0 || x.Device == 0 || seen[x.Operation] || r.Phase < ctl.Applying || r.Phase > ctl.RestoreFailed || r.Pending() && pending[x.Device] {
			return false
		}
		seen[x.Operation] = true
		if r.Pending() {
			pending[x.Device] = true
		}
	}
	return len(rows) <= maxRecords
}

func (j *Journal) Find(id uint64) (ctl.Record, error) {
	if j.dir == nil {
		return ctl.Record{}, ctl.ErrUnknown
	}
	for _, r := range j.rows {
		if r.Change.Operation == id {
			return r, nil
		}
	}
	// Existing operations remain queryable and can still be reconciled at capacity.
	if len(j.rows) == maxRecords {
		return ctl.Record{}, ctl.ErrReadOnly
	}
	return ctl.Record{}, nil
}

func (j *Journal) Pending(device uint64) (uint64, error) {
	if j.dir == nil {
		return 0, ctl.ErrUnknown
	}
	for _, r := range j.rows {
		if r.Change.Device == device && r.Pending() {
			return r.Change.Operation, nil
		}
	}
	return 0, nil
}

func (j *Journal) Save(r ctl.Record) error {
	if j.dir == nil {
		return ctl.ErrUnknown
	}
	current, err := j.read()
	if err != nil || !slices.Equal(j.rows, current) {
		return ctl.ErrUnknown
	}
	for i, old := range current {
		if old.Change.Operation != r.Change.Operation {
			continue
		}
		if old.Change != r.Change || !old.Pending() {
			return ctl.ErrConflict
		}
		current[i] = r
		return j.publish(current)
	}
	if id, err := j.Pending(r.Change.Device); err != nil || id != 0 || r.Phase != ctl.Applying || len(current) >= maxRecords {
		return ctl.ErrBusy
	}
	return j.publish(append(current, r))
}

func (j *Journal) publish(rows []ctl.Record) error {
	if !valid(rows) {
		return ctl.ErrUnknown
	}
	body, err := binary.Append([]byte(format), binary.BigEndian, rows)
	if err != nil {
		return ctl.ErrUnknown
	}
	sum := sha256.Sum256(body)
	f, err := j.home.OpenFile("changes.new", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return ctl.ErrUnknown
	}
	if _, err = f.Write(append(sum[:], body...)); err == nil {
		err = j.syncFile(f)
	}
	if closeErr := f.Close(); err != nil || closeErr != nil || j.home.Rename("changes.new", "changes") != nil || j.syncFile(j.dir) != nil {
		return ctl.ErrUnknown
	}
	got, err := j.read()
	if err != nil || !slices.Equal(rows, got) {
		return ctl.ErrUnknown
	}
	j.rows = got
	return nil
}
