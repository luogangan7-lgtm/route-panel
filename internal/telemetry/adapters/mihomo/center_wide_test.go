//go:build routepanel_center

package mihomo

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

// TestCenterTrafficStreamFrame reproduces a real Mihomo /traffic stream: a new
// connection waits about one second for the first pushed sample. The status
// read budget must cover that frame, otherwise traffic and connections stay
// permanently unavailable on a real core even though every other field reads.
func TestCenterTrafficStreamFrame(t *testing.T) {
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/traffic" && r.Header.Get("Authorization") != "" {
			time.Sleep(1100 * time.Millisecond)
		}
		centerFixture(w, r)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got := client.CenterWide(ctx)
	if got.Traffic == nil || got.Traffic.State != domain.Observed || got.Traffic.DownloadBPS != 20 {
		t.Fatalf("traffic lost to stream frame: %#v", got.Traffic)
	}
	if got.Connections == nil || got.Connections.State != domain.Observed {
		t.Fatalf("connections lost to stream frame budget: %#v", got.Connections)
	}
}

func TestCenterActDelayCoversTrafficStreamFrame(t *testing.T) {
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/traffic" && r.Header.Get("Authorization") != "" {
			time.Sleep(1100 * time.Millisecond)
		}
		if r.URL.Path == "/proxies/jp-private/delay" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"delay":42}`))
			return
		}
		centerFixture(w, r)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	got := client.CenterAct(ctx, domain.CenterOp{Kind: "delay", Node: "home:0"})
	if got.Code != "ok" || got.DelayMS == nil || *got.DelayMS != 42 {
		t.Fatalf("CenterAct missed 1.1s traffic frame: %#v", got)
	}
}

func TestCenterActUsesOnlyCompleteFreshMemoAndInvalidatesAfterAction(t *testing.T) {
	var providerReads atomic.Int32
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/providers/proxies" && r.Header.Get("Authorization") != "" {
			providerReads.Add(1)
		}
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		centerFixture(w, r)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if got := client.CenterWide(ctx); got.State != domain.Observed || providerReads.Load() != 1 {
		t.Fatalf("initial wide read = %#v, provider reads %d", got, providerReads.Load())
	}
	if got := client.CenterAct(ctx, domain.CenterOp{Kind: "select", Group: "manual", Node: "home:0"}); got.Code != "ok" {
		t.Fatalf("memoized select failed: %#v", got)
	}
	if providerReads.Load() != 1 {
		t.Fatalf("select did not reuse complete memo: %d provider reads", providerReads.Load())
	}
	if got := client.CenterWide(ctx); got.State != domain.Observed || providerReads.Load() != 2 {
		t.Fatalf("action did not invalidate memo: %#v, provider reads %d", got, providerReads.Load())
	}
	if got := client.CenterAct(ctx, domain.CenterOp{Kind: "auto", Group: "ENTRY"}); got.Code != "ok" {
		t.Fatalf("memoized auto failed: %#v", got)
	}
	if providerReads.Load() != 2 {
		t.Fatalf("auto did not reuse complete memo: %d provider reads", providerReads.Load())
	}
}

func TestCenterActFastMemoPathKeepsActionBudget(t *testing.T) {
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			time.Sleep(3 * time.Second)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		centerFixture(w, r)
	})
	if got := client.CenterWide(context.Background()); got.State != domain.Observed {
		t.Fatalf("could not populate memo: %#v", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	started := time.Now()
	got := client.CenterAct(ctx, domain.CenterOp{Kind: "select", Group: "manual", Node: "home:0"})
	if got.Code != "timeout" {
		t.Fatalf("bounded memo action = %#v, want timeout", got)
	}
	if elapsed := time.Since(started); elapsed > 2600*time.Millisecond {
		t.Fatalf("memo action exceeded 2s budget: %s", elapsed)
	}
}

func TestCenterActDoesNotReusePartialObservationMemo(t *testing.T) {
	var providerReads atomic.Int32
	var failProviders atomic.Bool
	failProviders.Store(true)
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/providers/proxies" && r.Header.Get("Authorization") != "" {
			providerReads.Add(1)
		}
		if r.URL.Path == "/providers/proxies" && r.Header.Get("Authorization") != "" && failProviders.Load() {
			http.Error(w, "temporary", http.StatusInternalServerError)
			return
		}
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		centerFixture(w, r)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	partial := client.CenterWide(ctx)
	if partial.State != domain.Observed || partial.Providers == nil || partial.Providers.State == domain.Observed {
		t.Fatalf("fixture did not create a partial observation: %#v", partial)
	}
	failProviders.Store(false)
	if got := client.CenterAct(ctx, domain.CenterOp{Kind: "select", Group: "manual", Node: "home:0"}); got.Code != "ok" {
		t.Fatalf("action with refreshed complete observation failed: %#v", got)
	}
	if providerReads.Load() != 2 {
		t.Fatalf("action reused partial memo; got %d provider reads, want 2", providerReads.Load())
	}
}

// TestCenterWideParallelConnections proves the slow traffic frame does not
// consume the budget needed by the independent connections read. A real core
// pushes one traffic frame per second and answers connections in parallel; a
// sequential reader leaves the second request less than 100ms, which reports
// connections as unavailable even though the controller is healthy.
func TestCenterWideParallelConnections(t *testing.T) {
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			switch r.URL.Path {
			case "/traffic":
				time.Sleep(1400 * time.Millisecond)
			case "/connections":
				time.Sleep(1000 * time.Millisecond)
			}
		}
		centerFixture(w, r)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got := client.CenterWide(ctx)
	if got.Traffic == nil || got.Traffic.State != domain.Observed || got.Traffic.DownloadBPS != 20 {
		t.Fatalf("traffic lost to stream frame: %#v", got.Traffic)
	}
	if got.Connections == nil || got.Connections.State != domain.Observed || got.Connections.Total == nil || *got.Connections.Total != 2 {
		t.Fatalf("connections lost to parallel budget: %#v", got.Connections)
	}
}

// TestCenterWideParallelTrafficFrame keeps the slow traffic frame from being
// added to other controller reads. The stream frame, the inventory reads and
// the active connection read are independent endpoints; their wall time must be
// the maximum, not the sum, or a slow provider pushes traffic past the budget.
func TestCenterWideParallelTrafficFrame(t *testing.T) {
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			switch r.URL.Path {
			case "/traffic":
				time.Sleep(1200 * time.Millisecond)
			case "/providers/proxies":
				time.Sleep(500 * time.Millisecond)
			case "/connections":
				time.Sleep(600 * time.Millisecond)
			}
		}
		centerFixture(w, r)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got := client.CenterWide(ctx)
	if got.Traffic == nil || got.Traffic.State != domain.Observed || got.Traffic.DownloadBPS != 20 {
		t.Fatalf("traffic lost to cumulative reads: %#v", got.Traffic)
	}
	if got.Providers == nil || got.Providers.State != domain.Observed {
		t.Fatalf("providers lost to cumulative reads: %#v", got.Providers)
	}
	if got.Connections == nil || got.Connections.State != domain.Observed {
		t.Fatalf("connections lost to cumulative reads: %#v", got.Connections)
	}
}

// TestCenterWideErrorNotCached prevents a transient controller failure from
// freezing the UI for the full cache window. A failed read must leave the last
// good frame intact and force the next status request to retry immediately.
func TestCenterWideErrorNotCached(t *testing.T) {
	var down atomic.Bool
	down.Store(true)
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		if down.Load() && r.URL.Path == "/version" && r.Header.Get("Authorization") != "" {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		centerFixture(w, r)
	})
	ctx := context.Background()
	if first := client.CenterWide(ctx); first.State != domain.Unavailable {
		t.Fatalf("expected failed read unavailable: %#v", first)
	}
	down.Store(false)
	if second := client.CenterWide(ctx); second.State != domain.Observed || second.Traffic == nil || second.Traffic.State != domain.Observed {
		t.Fatalf("failure cached instead of retried: %#v", second)
	}
}

// TestCenterWideBusyStaleReason makes an overlapping read visible to the view
// instead of presenting a cached frame as a fresh observation.
func TestCenterWideBusyStaleReason(t *testing.T) {
	client := local(t, centerFixture)
	m := memo(client)
	m.mu.Lock()
	m.busy = true
	m.last = domain.CenterStatus{State: domain.Observed, Version: "v1.19.35"}
	m.seen = m.clock()
	m.mu.Unlock()
	got := client.CenterWide(context.Background())
	if got.State != domain.Unavailable || got.Reason != "busy" {
		t.Fatalf("busy frame not marked: %#v", got)
	}
	if m.last.State != domain.Observed || m.last.Reason == "busy" {
		t.Fatal("busy copy mutated the cached frame")
	}
}

// TestCenterWidePrunesIdleMemo covers the real leak: the base memo map holds a
// strong client key, so its finalizer cannot retire clients replaced after a
// controller secret change. The center-only reader must reclaim idle memos.
func TestCenterWidePrunesIdleMemo(t *testing.T) {
	idle := local(t, centerFixture)
	im := memo(idle)
	im.mu.Lock()
	im.seen = im.clock().Add(-centerMemoIdleTTL - time.Second)
	im.mu.Unlock()
	active := local(t, centerFixture)
	am := memo(active)
	am.mu.Lock()
	am.seen = am.clock()
	am.mu.Unlock()
	pruneCenterMemos()
	if _, ok := centerMemos.Load(idle); ok {
		t.Fatal("idle memo retained")
	}
	if _, ok := centerMemos.Load(active); !ok {
		t.Fatal("active memo pruned")
	}
}

// TestCenterWidePruneHonorsMemoClock proves the pruner reads each memo's own
// injectable clock, not the wall clock. A frozen clock far in the past makes
// the entry idle under its own time base; the reclaim must follow that clock
// instead of letting a real time.Now() keep a dead entry alive indefinitely.
func TestCenterWidePruneHonorsMemoClock(t *testing.T) {
	frozen := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	idle := local(t, centerFixture)
	im := memo(idle)
	im.mu.Lock()
	im.now = func() time.Time { return frozen }
	im.seen = frozen.Add(-centerMemoIdleTTL - time.Second)
	im.mu.Unlock()
	pruneCenterMemos()
	if _, ok := centerMemos.Load(idle); ok {
		t.Fatal("idle memo retained despite frozen clock past the idle TTL")
	}
}

func TestCenterWideSwitchFlushesConnections(t *testing.T) {
	var deletes atomic.Int32
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" && r.Method == http.MethodPut {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Header.Get("Authorization") != "" && r.Method == http.MethodDelete && r.URL.Path == "/connections" {
			deletes.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		centerFixture(w, r)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if got := client.CenterWide(ctx); got.State != domain.Observed {
		t.Fatalf("initial wide read = %#v", got)
	}
	if got := client.CenterAct(ctx, domain.CenterOp{Kind: "select", Group: "manual", Node: "home:0"}); got.Code != "ok" {
		t.Fatalf("select failed: %#v", got)
	}
	if got := client.CenterAct(ctx, domain.CenterOp{Kind: "auto", Group: "ENTRY"}); got.Code != "ok" {
		t.Fatalf("auto failed: %#v", got)
	}
	if deletes.Load() != 2 {
		t.Fatalf("expected 2 DELETE /connections flushes, got %d", deletes.Load())
	}
}
