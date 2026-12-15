package standalone

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/coreconfig"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/coreproc"
)

type Request struct {
	Action  string
	Samples int
	HTML    bool
	Profile []byte
	Confirm string
}

type Reply struct {
	RecoveryID string  `json:"recoveryId,omitempty"`
	LastChange string  `json:"lastChange,omitempty"`
	Status     string  `json:"status"`
	Revision   uint64  `json:"revision"`
	Running    bool    `json:"running"`
	Rollback   bool    `json:"rollbackAvailable"`
	PID        int     `json:"pid,omitempty"`
	Port       int     `json:"mixedPort,omitempty"`
	Preview    *Review `json:"preview,omitempty"`
}

type Review struct {
	Confirm    string `json:"confirm"`
	Expires    int64  `json:"expiresMs"`
	Port       int    `json:"mixedPort"`
	Controller int    `json:"controllerPort"`
	Sources    int    `json:"sources"`
	Pools      int    `json:"pools"`
	Rules      int    `json:"rules"`
	Direct     bool   `json:"allowsDirect"`
}

type approval struct {
	id       string
	revision uint64
	hash     [32]byte
	rollback bool
	deadline time.Time
}

func (a approval) matches(r Request, rev uint64, now time.Time) bool {
	return a.id != "" && r.Confirm == a.id && now.Before(a.deadline) && rev == a.revision &&
		(r.Action == "rollback") == a.rollback && sha256.Sum256(r.Profile) == a.hash
}

// Only the local process owner can ask for a change. Confirmation IDs identify
// previews, never grant access. Holding the lock serializes changes and readback.
type manager struct {
	sync.Mutex
	ctx               context.Context
	dir, file, work   string
	source            coreproc.Source
	saved             version
	pending           approval
	proc              *coreproc.Process
	token             string
	mixed, controller int
	closed            bool
	failure           error
	observers         int
	idle              *time.Timer
}

func randomID() string {
	var raw [32]byte
	rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

// Consecutive generations have separate workspace locks during validation.
func stagePaths(work string) [2]string {
	return [2]string{filepath.Join(work, "even"), filepath.Join(work, "odd")}
}

func (m *manager) spec(raw []byte, rev uint64) (coreproc.Spec, error) {
	secret := randomID()
	built, err := coreconfig.Compile(raw, secret)
	if err != nil {
		return coreproc.Spec{}, err
	}
	return coreproc.Spec{Source: m.source, Dir: stagePaths(m.work)[rev%2], Config: built.Config,
		ControllerPort: built.ControllerPort, MixedPort: built.MixedPort, Token: secret}, nil
}

func (m *manager) start(s coreproc.Spec, handover func() error) error {
	p, err := coreproc.StartAfter(m.ctx, s, handover)
	if err != nil {
		return err
	}
	m.proc, m.token, m.mixed, m.controller = p, s.Token, s.MixedPort, s.ControllerPort
	return nil
}

func (m *manager) stop() error {
	if m.proc == nil {
		return nil
	}
	p := m.proc
	m.proc, m.token, m.mixed, m.controller = nil, "", 0, 0
	return p.Stop()
}

func (m *manager) live() bool {
	if m.proc == nil {
		return false
	}
	select {
	case <-m.proc.Done():
		return false
	default:
		return true
	}
}

func (m *manager) reply(status string) Reply {
	r := Reply{LastChange: m.saved.LastChange, Status: status, Revision: m.saved.Revision, Running: m.live(), Rollback: len(m.saved.Previous) > 0}
	if r.Running {
		r.PID = m.proc.PID()
		r.Port = m.mixed
	}
	return r
}

func (m *manager) sameState() bool {
	v, pending, err := inspect(m.dir, m.saved.Pin)
	return err == nil && pending == "" && v.equal(m.saved)
}

func (m *manager) preview(r Request) Reply {
	m.pending = approval{}
	if len(r.Profile) == 0 || bytes.Equal(m.saved.Current, r.Profile) {
		return m.reply("no_change")
	}
	s, err := m.spec(r.Profile, m.saved.Revision+1)
	if err != nil {
		return m.reply("invalid_profile")
	}
	if coreproc.Check(m.ctx, s) != nil {
		return m.reply("check_failed")
	}
	var info struct {
		Sources, Pools []json.RawMessage
		Rules          []struct{ Target string }
		Fallback       string
	}
	if json.Unmarshal(r.Profile, &info) != nil {
		return m.reply("invalid_profile")
	}
	a := approval{randomID(), m.saved.Revision, sha256.Sum256(r.Profile), r.Action == "rollback", time.Now().Add(2 * time.Minute)}
	m.pending = a
	view := &Review{a.id, a.deadline.UnixMilli(), s.MixedPort, s.ControllerPort, len(info.Sources), len(info.Pools), len(info.Rules), info.Fallback == "DIRECT"}
	for _, rule := range info.Rules {
		if rule.Target == "DIRECT" {
			view.Direct = true
		}
	}
	result := m.reply("preview")
	result.Preview = view
	return result
}

// Only the verified generation is restartable. Before publication, the old
// profile remains authoritative even if this process dies mid-switch.
func (m *manager) apply(r Request) Reply {
	a := m.pending
	m.pending = approval{}
	if !a.matches(r, m.saved.Revision, time.Now()) || m.saved.Revision == ^uint64(0) {
		return m.reply("conflict")
	}
	s, err := m.spec(r.Profile, m.saved.Revision+1)
	if err != nil {
		return m.reply("invalid_profile")
	}
	reason := "check_failed"
	err = m.start(s, func() error {
		if !m.sameState() || m.ctx.Err() != nil || !a.matches(r, m.saved.Revision, time.Now()) {
			reason = "conflict"
			return errState
		}
		if err := m.stop(); err != nil {
			reason = "stop_failed"
			return err
		}
		reason = ""
		return nil
	})
	if reason != "" {
		return m.reply(reason)
	}
	if err == nil && m.live() {
		next := version{Revision: m.saved.Revision + 1, LastChange: a.id, Pin: m.saved.Pin, Current: r.Profile, Previous: m.saved.Current}
		if !m.sameState() {
			return m.halt()
		}
		published, err := save(m.file, next)
		if published {
			if err != nil {
				return m.halt()
			}
			m.saved = next
			if !m.live() {
				return m.reply("exited")
			}
			return m.reply("applied")
		}
	}
	if m.stop() != nil || !m.sameState() {
		return m.halt()
	}
	if m.saved.Revision == 0 {
		return m.reply("start_failed")
	}
	prior, err := m.spec(m.saved.Current, m.saved.Revision)
	if err != nil || m.start(prior, nil) != nil || !m.live() {
		return m.reply("restore_failed")
	}
	return m.reply("restored")
}

func (m *manager) halt() Reply {
	m.closed = true
	m.pending = approval{}
	m.failure = errors.Join(errState, m.stop())
	return Reply{Status: "readback_required"}
}

// Called under the manager lock. Coalesce a burst into a single release
// after the last reader, never a collection per frame.
func (m *manager) releaseAfterIdle() {
	if m.idle != nil {
		m.idle.Stop()
		m.idle = nil
	}
	if m.closed || m.ctx.Err() != nil || m.observers != 0 {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(5*time.Second, func() {
		m.Lock()
		defer m.Unlock()
		if m.idle == timer && m.ctx.Err() == nil && !m.closed && m.observers == 0 {
			m.idle = nil
			debug.FreeOSMemory()
		}
	})
	m.idle = timer
}

func (m *manager) run(r Request) Reply {
	m.Lock()
	defer m.Unlock()
	defer m.releaseAfterIdle()
	if m.closed || m.ctx.Err() != nil {
		return m.reply("unavailable")
	}
	if r.Action == "stop" && r.Confirm == "" && len(r.Profile) == 0 {
		m.closed = true
		if m.failure = m.stop(); m.failure != nil {
			return m.reply("stop_failed")
		}
		return m.reply("stopped")
	}
	if !m.sameState() {
		m.pending = approval{}
		return m.reply("state_changed")
	}
	switch r.Action {
	case "status":
		if r.Confirm == "" && len(r.Profile) == 0 {
			if m.saved.Revision != 0 && !m.live() {
				return m.reply("exited")
			}
			return m.reply("ok")
		}
	case "rollback":
		if len(r.Profile) != 0 || len(m.saved.Previous) == 0 {
			return m.reply("no_rollback")
		}
		r.Profile = m.saved.Previous
		if r.Confirm == "" {
			return m.preview(r)
		}
		return m.apply(r)
	case "preview":
		if r.Confirm == "" {
			return m.preview(r)
		}
	case "apply":
		return m.apply(r)
	}
	return m.reply("invalid_request")
}

func openManager(ctx context.Context, dir, work string, source coreproc.Source, resume string) (*manager, error) {
	if !filepath.IsAbs(source.Binary) || source.SHA256 == [32]byte{} {
		return nil, errState
	}
	saved, pending, err := inspect(dir, source.SHA256)
	if err != nil || pending != resume {
		return nil, errState
	}
	for _, path := range stagePaths(work) {
		if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) || !privateHome(path) {
			return nil, errState
		}
	}
	m := &manager{ctx: ctx, dir: dir, work: work, file: filepath.Join(dir, "current"), source: source, saved: saved}
	if saved.Revision != 0 {
		s, err := m.spec(saved.Current, saved.Revision)
		if err != nil || m.start(s, nil) != nil {
			return nil, errors.New("cannot restore saved profile")
		}
	}
	return m, nil
}
