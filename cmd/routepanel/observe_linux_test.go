//go:build routepanel_center && !routepanel_trial

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/center"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/standalone"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

type fakeCenter struct {
	status      domain.CenterStatus
	result      domain.CenterResult
	acts        []domain.CenterOp
	reads       int
	deadline    time.Time
	actDeadline time.Time
}

func (f *fakeCenter) CenterWide(ctx context.Context) domain.CenterStatus {
	f.reads++
	if d, ok := ctx.Deadline(); ok {
		f.deadline = d
	}
	return f.status
}

func (f *fakeCenter) CenterAct(ctx context.Context, op domain.CenterOp) domain.CenterResult {
	f.acts = append(f.acts, op)
	if deadline, ok := ctx.Deadline(); ok {
		f.actDeadline = deadline
	}
	return f.result
}

func TestPanelObserve(t *testing.T) {
	home := t.TempDir()
	run := t.TempDir()
	if os.Chmod(home, 0700) != nil || os.Chmod(run, 0700) != nil {
		t.Fatal("private dirs")
	}
	fake := &fakeCenter{status: domain.CenterStatus{State: domain.Observed, Version: "v1.19.35", Mode: &domain.CenterField{State: domain.Observed, Value: "rule"}}}
	delay := 15
	fake.result = domain.CenterResult{Code: "ok", DelayMS: &delay}
	p := &panel{
		ctx: context.Background(), files: center.Files{Home: home, Run: run}, centerTest: fake,
		engine: func(r standalone.Request) (standalone.Reply, error) {
			if r.Action != "status" {
				t.Fatalf("observe called the engine: %s", r.Action)
			}
			return standalone.Reply{Status: "ok", Running: true, Revision: 0, PID: 77}, nil
		},
		draft: &pendingFeed{preview: pendingView{Confirm: "keep", Expires: time.Now().Add(time.Minute).UnixMilli()}},
	}
	s := service{p: p, code: "applied"}
	if out, _ := s.request([]byte(`{"Action":"status","ObserveNode":"home:0"}`)); len(out) != 0 {
		t.Fatal("status accepted an observe field")
	}
	if out, _ := s.request([]byte(`{"Action":"observe_delay","ObserveNode":"home:0","Link":"https://secret.invalid/hidden"}`)); len(out) != 0 || len(fake.acts) != 0 {
		t.Fatal("link accepted", out)
	}
	raw, _ := s.request([]byte(`{"Action":"observe_select","ObserveGroup":"ENTRY","ObserveNode":"https://secret.invalid/node"}`))
	if strings.Contains(string(raw), "secret.invalid") || strings.Contains(string(raw), "https://") || len(fake.acts) != 0 || p.draft == nil {
		t.Fatal("rejected select leaked or cleared the preview", string(raw))
	}
	var rejected panelView
	if json.Unmarshal(raw, &rejected) != nil || rejected.Code != "rejected" || rejected.Preview == nil || rejected.Preview.Confirm != "keep" {
		t.Fatal("preview disturbed", string(raw))
	}
	if s.code != "applied" {
		t.Fatal("observe entered the confirm state", s.code)
	}
	measured := domain.Measure{State: domain.Observed, DownloadBPS: 25000, Bytes: 25000, Millis: 1000, Source: domain.MeasureSource, AtMS: 1700000000000}
	fake.result = domain.CenterResult{Code: "ok", Measure: &measured}
	measure, _ := s.request([]byte(`{"Action":"observe_measure"}`))
	if strings.Contains(string(measure), "secret.invalid") || len(fake.acts) != 1 || fake.acts[0].Kind != "measure" || p.draft == nil {
		t.Fatal("measure dialed or cleared state", string(measure))
	}
	var idle panelView
	if json.Unmarshal(measure, &idle) != nil || idle.Code != "measured" || idle.Measure == nil || idle.Measure.State != domain.Observed ||
		idle.Measure.DownloadBPS != 25000 || idle.Measure.Bytes != 25000 || idle.Measure.Millis != 1000 || idle.Measure.Source != domain.MeasureSource ||
		idle.Preview == nil || idle.Preview.Confirm != "keep" || s.code != "applied" {
		t.Fatal("measure", string(measure))
	}
	assertNoSecret(t, string(measure))
	p.draft = nil
	fake.result = domain.CenterResult{Code: "ok", DelayMS: &delay}
	selected, _ := s.request([]byte(`{"Action":"observe_select","ObserveGroup":"ENTRY","ObserveNode":"home:0","Revision":0}`))
	if s.code != "applied" || len(fake.acts) != 2 || fake.acts[1].Kind != "select" || fake.acts[1].Node != "home:0" {
		t.Fatalf("act %#v code %s", fake.acts, s.code)
	}
	var view panelView
	if json.Unmarshal(selected, &view) != nil || view.Code != "selected" || view.DelayMS == nil || *view.DelayMS != 15 || view.Observe == nil || view.Observe.PID != 77 || view.Observe.Version != "v1.19.35" {
		t.Fatalf("selected view %s", selected)
	}
	assertNoSecret(t, string(selected))
	status, _ := s.request([]byte(`{"Action":"status"}`))
	var again panelView
	if json.Unmarshal(status, &again) != nil || again.Code != "applied" || again.Observe == nil || again.Observe.PID != 77 || again.DelayMS != nil {
		t.Fatal("status changed confirm code or kept the action delay", string(status))
	}
	if len(again.Events) == 0 || again.Events[len(again.Events)-1].Code != "select" {
		t.Fatalf("events %#v", again.Events)
	}
	next := &panel{ctx: context.Background(), files: p.files, engine: p.engine}
	reloaded := next.view("idle")
	if len(reloaded.Events) != len(again.Events) {
		t.Fatalf("events did not persist: %#v", reloaded.Events)
	}
	for i := 0; i < domain.EventLimit+5; i++ {
		next.remember("stop", "unknown")
	}
	if len(next.events) != domain.EventLimit {
		t.Fatal("ring", len(next.events))
	}
	body, err := os.ReadFile(filepath.Join(home, "events"))
	if err != nil || strings.Contains(string(body), "secret") || strings.Contains(string(body), "://") {
		t.Fatal("event file", err)
	}
	info, err := os.Stat(filepath.Join(home, "events"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("event mode", info.Mode())
	}
}

func TestPanelObserveMeasureFailure(t *testing.T) {
	home := t.TempDir()
	run := t.TempDir()
	if os.Chmod(home, 0700) != nil || os.Chmod(run, 0700) != nil {
		t.Fatal("private dirs")
	}
	for _, tc := range []struct{ result, code, reason string }{
		{"canceled", "unavailable", "canceled"},
		{"timeout", "timeout", "timeout"},
		{"invalid", "invalid", "invalid"},
	} {
		fake := &fakeCenter{status: domain.CenterStatus{State: domain.Observed, Version: "v1.19.35"}}
		failure := domain.MeasureFailure(tc.result)
		fake.result = domain.CenterResult{Code: tc.result, Reason: tc.result, Measure: &failure}
		p := &panel{ctx: context.Background(), files: center.Files{Home: home, Run: run}, centerTest: fake,
			engine: func(r standalone.Request) (standalone.Reply, error) {
				return standalone.Reply{Status: "ok", Running: true, Revision: 0, PID: 77}, nil
			}}
		s := service{p: p, code: "idle"}
		raw, _ := s.request([]byte(`{"Action":"observe_measure","Revision":0}`))
		assertNoSecret(t, string(raw))
		var view panelView
		if json.Unmarshal(raw, &view) != nil || view.Code != tc.code || view.Measure == nil || view.Measure.State == domain.Observed ||
			view.Measure.Reason != tc.reason || view.Measure.DownloadBPS != 0 || view.Measure.Bytes != 0 || view.Measure.Millis != 0 || view.Measure.Source != "" {
			t.Fatalf("%s: %s", tc.result, raw)
		}
	}
}

func TestPanelObserveRefreshAllowsSubscriptionDownload(t *testing.T) {
	home := t.TempDir()
	run := t.TempDir()
	if os.Chmod(home, 0700) != nil || os.Chmod(run, 0700) != nil {
		t.Fatal("private dirs")
	}
	fake := &fakeCenter{status: domain.CenterStatus{State: domain.Observed, Version: "v1.19.35"}}
	fake.result = domain.CenterResult{Code: "ok"}
	p := &panel{ctx: context.Background(), files: center.Files{Home: home, Run: run}, centerTest: fake,
		engine: func(r standalone.Request) (standalone.Reply, error) {
			return standalone.Reply{Status: "ok", Running: true, Revision: 0, PID: 77}, nil
		}}
	s := service{p: p, code: "idle"}
	started := time.Now()
	raw, _ := s.request([]byte(`{"Action":"observe_refresh","ObserveProvider":"feed","Revision":0}`))
	var view panelView
	if json.Unmarshal(raw, &view) != nil || view.Code != "refreshed" || len(fake.acts) != 1 || fake.acts[0].Kind != "refresh" {
		t.Fatal("refresh", string(raw))
	}
	if fake.actDeadline.Sub(started) < 15*time.Second {
		t.Fatalf("refresh budget %s", fake.actDeadline.Sub(started))
	}
	fake.actDeadline = time.Time{}
	started = time.Now()
	delay := 15
	fake.result = domain.CenterResult{Code: "ok", DelayMS: &delay}
	raw, _ = s.request([]byte(`{"Action":"observe_delay","ObserveNode":"home:0","Revision":0}`))
	if json.Unmarshal(raw, &view) != nil || view.Code != "delay_ok" {
		t.Fatal("delay", string(raw))
	}
	if fake.actDeadline.IsZero() || fake.actDeadline.Sub(started) > 5*time.Second {
		t.Fatalf("delay budget %s", fake.actDeadline.Sub(started))
	}
	assertNoSecret(t, string(raw))
}

func TestPanelObserveMeasureKeepsReadingWhenStatusRereadFails(t *testing.T) {
	home := t.TempDir()
	run := t.TempDir()
	if os.Chmod(home, 0700) != nil || os.Chmod(run, 0700) != nil {
		t.Fatal("private dirs")
	}
	measured := domain.Measure{State: domain.Observed, DownloadBPS: 25000, Bytes: 25000, Millis: 1000, Source: domain.MeasureSource, AtMS: 1700000000000}
	fake := &fakeCenter{status: domain.CenterStatus{State: domain.Observed, Version: "v1.19.35"}}
	fake.result = domain.CenterResult{Code: "ok", Measure: &measured}
	calls := 0
	p := &panel{ctx: context.Background(), files: center.Files{Home: home, Run: run}, centerTest: fake,
		engine: func(r standalone.Request) (standalone.Reply, error) {
			calls++
			// The manager is briefly unreachable right after the measurement
			// window; only a reread after the reading must not be required.
			if calls >= 3 {
				return standalone.Reply{}, errors.New("manager busy")
			}
			return standalone.Reply{Status: "ok", Running: true, Revision: 0, PID: 77}, nil
		}}
	s := service{p: p, code: "idle"}
	raw, _ := s.request([]byte(`{"Action":"observe_measure"}`))
	var view panelView
	if json.Unmarshal(raw, &view) != nil || view.Code != "measured" || view.Measure == nil ||
		view.Measure.DownloadBPS != 25000 || !view.Known || len(fake.acts) != 1 || calls != 2 {
		t.Fatalf("measure lost its reading: calls=%d acts=%d %s", calls, len(fake.acts), raw)
	}
	assertNoSecret(t, string(raw))
}

func TestPanelControllerSecret(t *testing.T) {
	secret := strings.Repeat("ab", 32)
	sentinel := "https://secret.invalid/hidden?token=TOPSECRET"
	dir := t.TempDir()
	if os.Chmod(dir, 0700) != nil {
		t.Fatal("dir")
	}
	path := filepath.Join(dir, "config.yaml")
	writeSecret := func(body string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), mode); err != nil || os.Chmod(path, mode) != nil {
			t.Fatal(err)
		}
	}
	good := `{"external-controller":"127.0.0.1:28742","secret":"` + secret + `","url":"` + sentinel + `"}`
	writeSecret(good, 0600)
	got, ok := controllerSecret(path)
	if !ok || got != secret {
		t.Fatal("secret not read")
	}
	writeSecret(`{"external-controller":"192.0.2.1:28742","secret":"`+secret+`","url":"`+sentinel+`"}`, 0600)
	if _, ok := controllerSecret(path); ok {
		t.Fatal("accepted a non-loopback controller")
	}
	writeSecret(good, 0644)
	if _, ok := controllerSecret(path); ok {
		t.Fatal("accepted a shared config")
	}
	writeSecret(good, 0600)
	other := t.TempDir()
	link := filepath.Join(other, "config.yaml")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, ok := controllerSecret(link); ok {
		t.Fatal("followed a symlink")
	}
	dup := `{"secret":"` + secret + `","secret":"` + secret + `","external-controller":"127.0.0.1:28742"}`
	writeSecret(dup, 0600)
	if _, ok := controllerSecret(path); ok {
		t.Fatal("accepted two secrets")
	}
	home := t.TempDir()
	run := t.TempDir()
	if os.Chmod(home, 0700) != nil || os.Chmod(run, 0700) != nil || os.MkdirAll(filepath.Join(run, "engine", "even"), 0700) != nil {
		t.Fatal("layout")
	}
	cfg := filepath.Join(run, "engine", "even", "config.yaml")
	if err := os.WriteFile(cfg, []byte(`{"external-controller":"10.1.2.3:28742","secret":"`+secret+`","url":"`+sentinel+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	p := &panel{
		ctx: context.Background(), files: center.Files{Home: home, Run: run},
		engine: func(standalone.Request) (standalone.Reply, error) {
			return standalone.Reply{Status: "ok", Running: true, PID: 9}, nil
		},
	}
	view, _ := json.Marshal(p.view("idle"))
	if strings.Contains(string(view), secret) || strings.Contains(string(view), sentinel) || strings.Contains(string(view), "10.1.2.3") {
		t.Fatal("view leaked controller material", string(view))
	}
	var parsed panelView
	if json.Unmarshal(view, &parsed) != nil || parsed.Observe == nil || parsed.Observe.State != domain.Unavailable || parsed.Observe.PID != 9 || parsed.Running != true {
		t.Fatal("unavailable controller changed the running state", string(view))
	}
}

func TestPanelEventFileDropsSecrets(t *testing.T) {
	home := t.TempDir()
	if os.Chmod(home, 0700) != nil {
		t.Fatal("home")
	}
	raw := []byte(`[{"At":1,"Code":"start"},{"At":2,"Code":"https://secret.invalid/a"}]`)
	if err := os.WriteFile(filepath.Join(home, "events"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	p := &panel{ctx: context.Background(), files: center.Files{Home: home, Run: t.TempDir()}}
	p.attachEvents(&panelView{})
	if len(p.events) != 0 {
		t.Fatal("kept a poisoned ring")
	}
	p.remember("start", "started")
	body, err := os.ReadFile(filepath.Join(home, "events"))
	if err != nil || strings.Contains(string(body), "secret.invalid") || !strings.Contains(string(body), `"Code":"start"`) {
		t.Fatal("rewritten ring", string(body), err)
	}
	p.events = []domain.CenterEvent{{At: 3, Code: "unsafe@fixture"}}
	p.saveEvents()
	body, err = os.ReadFile(filepath.Join(home, "events"))
	if err != nil || strings.Contains(string(body), "unsafe@fixture") {
		t.Fatal("saved event containing @", string(body), err)
	}
	for _, poisoned := range [][]byte{
		[]byte(`[{"At":1,"Code":"https://fixture.invalid"}]`),
		[]byte(`[{"At":1,"Code":"name@fixture"}]`),
	} {
		if err := os.WriteFile(filepath.Join(home, "events"), poisoned, 0600); err != nil {
			t.Fatal(err)
		}
		loaded := &panel{ctx: context.Background(), files: center.Files{Home: home, Run: t.TempDir()}}
		loaded.attachEvents(&panelView{})
		if len(loaded.events) != 0 {
			t.Fatalf("kept poisoned event file %q", poisoned)
		}
	}
}

func TestPanelObserveDelayCoalescesDiskWritesAndFlushesActions(t *testing.T) {
	home := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := &panel{ctx: ctx, files: center.Files{Home: home, Run: t.TempDir()}}
	p.remember("observe_delay", "delay_ok")
	path := filepath.Join(home, "events")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	beforeID := before.Sys().(*syscall.Stat_t).Ino
	beforeBody, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < 40; i++ {
		p.remember("observe_delay", "delay_ok")
	}
	if len(p.events) != domain.EventLimit {
		t.Fatalf("ring did not immediately retain the capped delay history: %d", len(p.events))
	}
	afterDelays, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	afterDelayBody, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if afterDelays.Sys().(*syscall.Stat_t).Ino != beforeID || string(afterDelayBody) != string(beforeBody) {
		t.Fatal("coalesced delay events changed the on-disk ring before the flush window")
	}
	p.remember("start", "started")
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.Sys().(*syscall.Stat_t).Ino == beforeID {
		t.Fatal("non-delay event did not flush immediately")
	}
	if len(p.events) != domain.EventLimit {
		t.Fatalf("ring lost events: %d", len(p.events))
	}
	var saved []domain.CenterEvent
	body, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(body, &saved) != nil || len(saved) != domain.EventLimit || saved[len(saved)-1].Code != "start" {
		t.Fatalf("non-delay event did not flush latest ring: %v %v", saved, err)
	}
	cancel()
	waitPanelFlushGone(t, p)
	if err := os.WriteFile(path, []byte(`[{"At":1,"Code":"name@fixture"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	poisoned := &panel{ctx: context.Background(), files: center.Files{Home: home, Run: t.TempDir()}}
	poisoned.attachEvents(&panelView{})
	if len(poisoned.events) != 0 {
		t.Fatal("secret-bearing event file was accepted")
	}
}

func waitPanelFlushGone(t *testing.T, p *panel) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		observeEventFlushMu.Lock()
		_, exists := observeEventFlushAt[p]
		observeEventFlushMu.Unlock()
		if !exists {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("panel flush state was not released")
}

func TestPanelObserveDelayContextCancellationFlushesAndCleansState(t *testing.T) {
	home := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	p := &panel{ctx: ctx, files: center.Files{Home: home, Run: t.TempDir()}}
	p.remember("observe_delay", "delay_ok")
	path := filepath.Join(home, "events")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	p.remember("observe_delay", "delay_ok")
	if len(p.events) != 2 {
		t.Fatalf("event ring did not update immediately: %d", len(p.events))
	}
	observeEventFlushMu.Lock()
	state := observeEventFlushAt[p]
	dirtyAndArmed := state != nil && state.dirty && state.timer != nil && state.stopContext != nil
	observeEventFlushMu.Unlock()
	if !dirtyAndArmed {
		t.Fatal("trailing event was not buffered with a context cleanup hook")
	}
	cancel()
	waitPanelFlushGone(t, p)
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.Sys().(*syscall.Stat_t).Ino == before.Sys().(*syscall.Stat_t).Ino {
		t.Fatal("context cancellation did not flush the trailing event")
	}
	body, err := os.ReadFile(path)
	var events []domain.CenterEvent
	if err != nil || json.Unmarshal(body, &events) != nil || len(events) != 2 {
		t.Fatalf("canceled panel lost buffered events: %q %v", body, err)
	}
}

func assertNoSecret(t *testing.T, text string) {
	t.Helper()
	for _, needle := range []string{"secret.invalid", "TOPSECRET", "://", "10.1.2.3"} {
		if strings.Contains(text, needle) {
			t.Fatalf("leaked %s in %s", needle, text)
		}
	}
}

func TestPanelControllerWorkspaceLayout(t *testing.T) {
	secret := strings.Repeat("cd", 32)
	good := `{"external-controller":"127.0.0.1:28742","secret":"` + secret + `","url":"https://secret.invalid/x"}`
	home := t.TempDir()
	run := t.TempDir()
	if os.Chmod(home, 0700) != nil || os.Chmod(run, 0700) != nil {
		t.Fatal("private dirs")
	}
	work := filepath.Join(run, "engine")
	stage := filepath.Join(work, "even")
	core := filepath.Join(stage, "core-123")
	if os.MkdirAll(core, 0700) != nil || os.Chmod(work, 0700) != nil || os.Chmod(stage, 0700) != nil || os.Chmod(core, 0700) != nil {
		t.Fatal("layout")
	}
	cfg := filepath.Join(core, "config.yaml")
	if os.WriteFile(cfg, []byte(good), 0600) != nil || os.Chmod(cfg, 0600) != nil {
		t.Fatal("config")
	}
	if got := centerConfigPath(work, "even", 0); got != cfg {
		t.Fatalf("workspace config path %q", got)
	}
	if got, ok := controllerSecret(centerConfigPath(work, "even", 9)); !ok || got != secret {
		t.Fatal("workspace secret not read")
	}
	p := &panel{ctx: context.Background(), files: center.Files{Home: home, Run: run}}
	if p.openCenter(0, 9) == nil {
		t.Fatal("coreproc workspace layout left the controller unreadable")
	}
	if err := os.Mkdir(filepath.Join(stage, "core-456"), 0700); err != nil {
		t.Fatal(err)
	}
	if got := centerConfigPath(work, "even", 9); got != "" {
		t.Fatalf("ambiguous workspaces picked %q", got)
	}
	odd := filepath.Join(work, "odd")
	if os.MkdirAll(odd, 0700) != nil || os.Chmod(odd, 0700) != nil {
		t.Fatal("odd")
	}
	other := t.TempDir()
	if os.Chmod(other, 0700) != nil || os.Symlink(other, filepath.Join(odd, "core-link")) != nil {
		t.Fatal("symlink")
	}
	if got := centerConfigPath(work, "odd", 0); got != "" {
		t.Fatalf("followed non-directory workspace %q", got)
	}
}

// TestPanelObserveWideDeadline keeps the caller context long enough for the
// software-center status reader to cover one real traffic stream frame.
func TestPanelObserveWideDeadline(t *testing.T) {
	home := t.TempDir()
	run := t.TempDir()
	if os.Chmod(home, 0700) != nil || os.Chmod(run, 0700) != nil {
		t.Fatal("private dirs")
	}
	fake := &fakeCenter{status: domain.CenterStatus{State: domain.Observed, Version: "v1.19.35"}}
	p := &panel{
		ctx: context.Background(), files: center.Files{Home: home, Run: run}, centerTest: fake,
		engine: func(r standalone.Request) (standalone.Reply, error) {
			return standalone.Reply{Status: "ok", Running: true, Revision: 0, PID: 77}, nil
		},
	}
	s := service{p: p, code: "applied"}
	if out, _ := s.request([]byte(`{"Action":"status"}`)); len(out) == 0 {
		t.Fatal("status returned nothing")
	}
	remaining := time.Until(fake.deadline)
	if fake.deadline.IsZero() || remaining < 1500*time.Millisecond || remaining > 2000*time.Millisecond {
		t.Fatalf("status deadline too short for a traffic frame: %s", remaining)
	}
}
