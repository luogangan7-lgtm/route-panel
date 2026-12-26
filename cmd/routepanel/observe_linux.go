//go:build routepanel_center && !routepanel_trial

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/standalone"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/mihomo"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

const observeEventFlushInterval = 5 * time.Second

type observeEventFlushState struct {
	last        time.Time
	dirty       bool
	timer       *time.Timer
	stopContext func() bool
}

var observeEventFlushMu sync.Mutex
var observeEventFlushAt = map[*panel]*observeEventFlushState{}

// centerAPI is the loopback controller seam. Tests substitute it; production
// builds it from the private core config and never puts the secret on the view.
type centerAPI interface {
	CenterWide(context.Context) domain.CenterStatus
	CenterAct(context.Context, domain.CenterOp) domain.CenterResult
}

func (p *panel) attachEvents(v *panelView) {
	p.eventMu.Lock()
	defer p.eventMu.Unlock()
	p.loadEvents()
	if len(p.events) > 0 {
		v.Events = append([]domain.CenterEvent(nil), p.events...)
	}
}

func (p *panel) attachRuntime(v *panelView, r standalone.Reply) {
	p.attachEvents(v)
	if !v.Known {
		return
	}
	if v.Code == "recovery" || v.Code == "exited" || !r.Running {
		reason := "stopped"
		if v.Code == "recovery" || v.Code == "exited" {
			reason = "unavailable"
		}
		st := &domain.CenterStatus{State: domain.Unavailable, Reason: reason}
		if r.Running {
			st.PID = r.PID
		}
		v.Observe = st
		return
	}
	st := domain.CenterStatus{State: domain.Unavailable, Reason: "unavailable", PID: r.PID}
	if api := p.openCenter(r.Revision, r.PID); api != nil {
		if prefer, ok := api.(interface{ PreferProviders([]string) }); ok {
			prefer.PreferProviders(poolSources(v.Router))
		}
		parent := p.ctx
		if parent == nil {
			parent = context.Background()
		}
		// A status read waits for one Mihomo /traffic stream frame (~1s), so the
		// caller context must outlast the adapter's read budget.
		ctx, cancel := context.WithTimeout(parent, 2*time.Second)
		st = api.CenterWide(ctx)
		cancel()
		st.PID = r.PID
	}
	v.Observe = &st
}

func poolSources(router *routerPublic) []string {
	if router == nil {
		return nil
	}
	seen := map[string]bool{}
	var ids []string
	for _, pool := range router.Pools {
		for _, id := range pool.Sources {
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

func (p *panel) openCenter(rev uint64, pid int) centerAPI {
	if p.centerTest != nil {
		return p.centerTest
	}
	stage := "even"
	if rev%2 == 1 {
		stage = "odd"
	}
	secret, ok := controllerSecret(centerConfigPath(p.work(), stage, pid))
	if !ok {
		p.centerLive = nil
		return nil
	}
	sum := sha256.Sum256([]byte(secret))
	if p.centerLive != nil && p.centerSum == sum {
		return p.centerLive
	}
	client, err := mihomo.New(routerController, secret)
	if err != nil {
		return nil
	}
	p.centerLive = client
	p.centerSum = sum
	return client
}

// centerConfigPath locates the active core's config.yaml. coreproc runs each
// generation inside a private core-* workspace under the stage directory;
// legacy layouts (and tests) place config.yaml directly in the stage directory.
func centerConfigPath(work, stage string, pid int) string {
	stageDir := filepath.Join(work, stage)
	// Prefer the workspace held open by the running core as its second inherited fd.
	if pid > 0 {
		if dir, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/4", pid)); err == nil {
			if filepath.Dir(dir) == stageDir && strings.HasPrefix(filepath.Base(dir), "core-") && !strings.HasSuffix(dir, " (deleted)") {
				return filepath.Join(dir, "config.yaml")
			}
		}
	}
	legacy := filepath.Join(stageDir, "config.yaml")
	if _, err := os.Lstat(legacy); err == nil {
		return legacy
	}
	entries, err := os.ReadDir(stageDir)
	if err != nil {
		return ""
	}
	var found string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !strings.HasPrefix(name, "core-") || len(name) == len("core-") {
			continue
		}
		if found != "" {
			return "" // ambiguous: never guess between workspaces
		}
		found = filepath.Join(stageDir, name, "config.yaml")
	}
	return found
}

func (p *panel) observeAct(c panelCommand) panelView {
	op := domain.CenterOp{Kind: observeKind(c.Action), Group: c.ObserveGroup, Node: c.ObserveNode, Provider: c.ObserveProvider}
	if !op.Valid() {
		p.remember(c.Action, "rejected")
		return p.view("rejected")
	}
	_ = p.view("idle")
	if op.Kind != "measure" && (p.draft != nil || p.router != nil) {
		p.remember(c.Action, "conflict")
		return p.view("conflict")
	}
	prev, err := p.inspect()
	if err != nil || !prev.Running || prev.Revision != c.Revision {
		p.remember(c.Action, "unavailable")
		return p.view("unavailable")
	}
	api := p.openCenter(prev.Revision, prev.PID)
	if api == nil {
		p.remember(c.Action, "unavailable")
		return p.view("unavailable")
	}
	parent := p.ctx
	if parent == nil {
		parent = context.Background()
	}
	timeout := 2500 * time.Millisecond
	if op.Kind == "measure" {
		// A real RT-AX82U needs two /traffic frames (~1s apart) plus the
		// controller handshake; 3s produced a "timeout" reading on device.
		timeout = 6 * time.Second
	}
	if op.Kind == "refresh" {
		// The controller waits for the provider download. 2s returned timeout
		// on device after the subscription had already updated.
		timeout = 26 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	res := api.CenterAct(ctx, op)
	cancel()
	code := observeCode(op.Kind, res.Code)
	p.remember(c.Action, code)
	v := p.viewFrom(code, prev)
	v.DelayMS = res.DelayMS
	v.Measure = res.Measure
	return v
}

func observeKind(action string) string {
	switch action {
	case "observe_delay":
		return "delay"
	case "observe_refresh":
		return "refresh"
	case "observe_select":
		return "select"
	case "observe_auto":
		return "auto"
	case "observe_measure":
		return "measure"
	default:
		return ""
	}
}

func observeCode(kind, result string) string {
	if result != "ok" {
		if result == "" || result == "canceled" {
			return "unavailable"
		}
		return result
	}
	switch kind {
	case "delay":
		return "delay_ok"
	case "refresh":
		return "refreshed"
	case "select":
		return "selected"
	case "auto":
		return "auto_ok"
	case "measure":
		return "measured"
	default:
		return "unavailable"
	}
}

func (p *panel) remember(action, result string) {
	code, ok := domain.EventCode(action, result)
	if !ok {
		return
	}
	p.eventMu.Lock()
	defer p.eventMu.Unlock()
	p.loadEvents()
	p.events = append(p.events, domain.CenterEvent{At: time.Now().UnixMilli(), Code: code})
	if len(p.events) > domain.EventLimit {
		p.events = append([]domain.CenterEvent(nil), p.events[len(p.events)-domain.EventLimit:]...)
	}
	if p.files.Home == "" {
		return
	}
	if action == "observe_delay" {
		observeEventFlushMu.Lock()
		state := observeEventFlushAt[p]
		if state == nil {
			state = &observeEventFlushState{}
			observeEventFlushAt[p] = state
			if p.ctx != nil {
				state.stopContext = context.AfterFunc(p.ctx, func() { p.flushEvents() })
			}
		}
		now := time.Now()
		if state.last.IsZero() || now.Sub(state.last) >= observeEventFlushInterval {
			if state.timer != nil {
				state.timer.Stop()
				state.timer = nil
			}
			state.last = now
			state.dirty = false
			observeEventFlushMu.Unlock()
			p.saveEvents()
			return
		}
		state.dirty = true
		if state.timer == nil {
			wait := observeEventFlushInterval - now.Sub(state.last)
			state.timer = time.AfterFunc(wait, func() { p.flushBufferedEvents() })
		}
		observeEventFlushMu.Unlock()
		return
	}
	observeEventFlushMu.Lock()
	if state := observeEventFlushAt[p]; state != nil {
		if state.timer != nil {
			state.timer.Stop()
			state.timer = nil
		}
		state.dirty = false
		state.last = time.Now()
	}
	observeEventFlushMu.Unlock()
	p.saveEvents()
}

// flushEvents persists buffered events and releases the per-panel timer state
// when the panel context is canceled or a caller stops the panel.
func (p *panel) flushEvents() {
	p.eventMu.Lock()
	observeEventFlushMu.Lock()
	state := observeEventFlushAt[p]
	if state != nil {
		if state.timer != nil {
			state.timer.Stop()
		}
		delete(observeEventFlushAt, p)
	}
	observeEventFlushMu.Unlock()
	if p.files.Home != "" && (state == nil || state.dirty) {
		p.saveEvents()
	}
	p.eventMu.Unlock()
	if state != nil && state.stopContext != nil {
		state.stopContext()
	}
}

func (p *panel) flushBufferedEvents() {
	p.eventMu.Lock()
	defer p.eventMu.Unlock()
	observeEventFlushMu.Lock()
	state := observeEventFlushAt[p]
	if state == nil {
		observeEventFlushMu.Unlock()
		return
	}
	state.timer = nil
	dirty := state.dirty
	state.dirty = false
	state.last = time.Now()
	observeEventFlushMu.Unlock()
	if dirty && p.files.Home != "" {
		p.saveEvents()
	}
}

func (p *panel) loadEvents() {
	if p.eventsOn || p.files.Home == "" {
		return
	}
	p.eventsOn = true
	data, ok := readPrivateFile(filepath.Join(p.files.Home, "events"), 4096)
	if !ok || bytes.Contains(data, []byte("://")) || bytes.Contains(data, []byte("@")) {
		return
	}
	var ev []domain.CenterEvent
	if json.Unmarshal(data, &ev) != nil || len(ev) == 0 || len(ev) > domain.EventLimit {
		return
	}
	for _, e := range ev {
		if e.At <= 0 || !domain.KnownEvent(e.Code) {
			return
		}
	}
	p.events = ev
}

func (p *panel) saveEvents() {
	if p.files.Home == "" {
		return
	}
	raw, err := json.Marshal(p.events)
	if err != nil || len(raw) == 0 || len(raw) > 4096 || bytes.Contains(raw, []byte("://")) || bytes.Contains(raw, []byte("@")) {
		return
	}
	path := filepath.Join(p.files.Home, "events")
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return
	}
	tmp := path + ".tmp"
	if info, err := os.Lstat(tmp); err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
			return
		}
		os.Remove(tmp)
	}
	fd, err := syscall.Open(tmp, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return
	}
	f := os.NewFile(uintptr(fd), "events.tmp")
	_, werr := f.Write(raw)
	cerr := f.Close()
	if werr != nil || cerr != nil || os.Chmod(tmp, 0600) != nil {
		os.Remove(tmp)
		return
	}
	if os.Rename(tmp, path) != nil {
		os.Remove(tmp)
	}
}

func controllerSecret(path string) (string, bool) {
	if filepath.Base(path) != "config.yaml" {
		return "", false
	}
	data, ok := readPrivateFile(path, 1<<20)
	if !ok {
		return "", false
	}
	defer func() {
		for i := range data {
			data[i] = 0
		}
	}()
	const marker = `"external-controller":"127.0.0.1:28742"`
	const key = `"secret":"`
	if bytes.Count(data, []byte(marker)) != 1 || bytes.Count(data, []byte(key)) != 1 {
		return "", false
	}
	rest := data[bytes.Index(data, []byte(key))+len(key):]
	end := bytes.IndexByte(rest, '"')
	if end != 64 || end+1 >= len(rest) || (rest[end+1] != ',' && rest[end+1] != '}') || !hex64(rest[:end]) {
		return "", false
	}
	return string(rest[:end]), true
}

func hex64(b []byte) bool {
	if len(b) != 64 {
		return false
	}
	for _, c := range b {
		if c < '0' || (c > '9' && c < 'a') || c > 'f' {
			return false
		}
	}
	return true
}

func readPrivateFile(path string, limit int64) ([]byte, bool) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, false
	}
	f := os.NewFile(uintptr(fd), filepath.Base(path))
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() <= 0 || info.Size() > limit {
		return nil, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 {
		return nil, false
	}
	data := make([]byte, info.Size())
	if _, err := io.ReadFull(f, data); err != nil {
		return nil, false
	}
	return data, true
}
