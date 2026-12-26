//go:build routepanel_center

package mihomo

import (
	"context"
	"runtime"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

// centerWideBudget bounds a software-center status read. Mihomo's /traffic is a
// server-pushed stream that emits one sample per second, so a fresh connection
// waits up to roughly a second for its first frame. The base Center() budget is
// deliberately short for the standalone build; the software-center view needs
// this wider window so traffic and the fields read after it are observed on a
// real core instead of always timing out. The caller's context still caps the
// total time, and missing readings remain unknown rather than fabricated.
const centerWideBudget = 1500 * time.Millisecond

func init() {
	centerActionRead = func(c *Client, ctx context.Context) (domain.CenterStatus, centerBind) {
		readCtx, cancel := context.WithTimeout(ctx, centerWideBudget)
		defer cancel()
		return c.readCenterWide(readCtx)
	}
}

// centerMemoIdleTTL bounds the shared memo map. The base memo uses a finalizer
// to drop entries, but the sync.Map key is a strong reference, so that
// finalizer never runs for clients replaced after a secret change. The
// software-center read prunes idle entries itself; this code is center-only
// and does not enter the standalone package budget.
const centerMemoIdleTTL = 10 * time.Minute

// freshWide only treats a fully observed frame as reusable. A failed or busy
// read must not freeze the view for the cache window: that would keep a stale
// "unavailable" on screen after the controller recovers.
func (m *centerMemo) freshWide() bool {
	if m.last.State != domain.Observed || m.seen.IsZero() {
		return false
	}
	ttl := m.hold
	if ttl <= 0 {
		ttl = 2 * time.Second
	}
	now := m.clock()
	return !now.Before(m.seen) && now.Sub(m.seen) < ttl
}

// pruneCenterMemos drops memos that no read or write is using. A zero seen
// means the last action intentionally invalidated the cache; it is safe to
// discard once no read is in flight. Each memo's own injectable clock drives
// the idle test so a frozen clock in tests or a monotonic offset in production
// yields the same reclaim decision instead of diverging on the wall clock.
func pruneCenterMemos() {
	centerMemos.Range(func(key, value any) bool {
		m := value.(*centerMemo)
		m.mu.Lock()
		now := m.clock()
		idle := !m.busy && (m.seen.IsZero() || !now.Before(m.seen) && now.Sub(m.seen) >= centerMemoIdleTTL)
		m.mu.Unlock()
		if idle {
			// Clear the base memo's finalizer before dropping the strong key,
			// otherwise a later memo() would try to set it twice and panic.
			if client, ok := key.(*Client); ok {
				runtime.SetFinalizer(client, nil)
			}
			centerMemos.Delete(key)
		}
		return true
	})
}

// CenterWide reads a cached status view with a budget that covers one traffic
// stream frame. It shares the memo and busy flag with Center so there is never
// an overlapping read, but its own cache rule keeps only observed frames.
// Traffic, connections and the inventory reads hit independent controller
// endpoints and run in parallel; the wall time is their maximum, not their sum.
func (c *Client) CenterWide(ctx context.Context) domain.CenterStatus {
	pruneCenterMemos()
	m := memo(c)
	m.mu.Lock()
	if !m.busy && m.freshWide() {
		v := m.last
		m.mu.Unlock()
		return v
	}
	if m.busy {
		v := m.last
		m.mu.Unlock()
		if v.State == "" {
			return domain.CenterStatus{State: domain.Unavailable, Reason: "busy"}
		}
		// Mark the returned copy as in-flight. The page shows 采集中 for a
		// non-observed frame with Reason=busy, while the cached good values
		// remain available for display.
		v.State = domain.Unavailable
		v.Reason = "busy"
		return v
	}
	m.busy = true
	m.mu.Unlock()
	readCtx, cancel := context.WithTimeout(ctx, centerWideBudget)
	defer cancel()
	view, bind := c.readCenterWide(readCtx)
	m.mu.Lock()
	m.busy = false
	if view.State == domain.Observed {
		m.last = view
		m.bind = bind
		m.seen = m.clock()
	} else {
		// Keep the last good frame for the busy path but force a retry now.
		m.seen = time.Time{}
	}
	m.mu.Unlock()
	return view
}

// readCenterWide mirrors readCenter's bounded projections but overlaps the
// traffic stream wait, the active connection read and the inventory reads. It
// uses the same authenticated loop-only exchanges and keeps no extra state.
func (c *Client) readCenterWide(ctx context.Context) (domain.CenterStatus, centerBind) {
	type trafficResult struct {
		traffic domain.Reading[domain.Traffic]
	}
	type connResult struct{ conn *domain.CenterConnections }
	trafficCh := make(chan trafficResult, 1)
	connCh := make(chan connResult, 1)
	go func() {
		stream, why := c.connect(ctx)
		if why != "" {
			trafficCh <- trafficResult{missing[domain.Traffic](why)}
			return
		}
		defer stream.close()
		trafficCh <- trafficResult{stream.traffic()}
	}()
	go func() {
		lane, why := c.connect(ctx)
		if why != "" {
			connCh <- connResult{&domain.CenterConnections{State: fieldState(why), Reason: why}}
			return
		}
		defer lane.close()
		connCh <- connResult{readConnections(lane)}
	}()

	session, why := c.connect(ctx)
	if why != "" {
		return domain.CenterStatus{State: domain.Unavailable, Reason: why}, centerBind{}
	}
	out := domain.CenterStatus{State: domain.Observed, Version: "v1.19.35", AtMS: memo(c).clock().UnixMilli()}
	out.Mode = readMode(session)
	providers, pWhy := readProviders(session)
	groups, gWhy := readGroups(session)
	session.close()
	var bind centerBind
	out.Providers, out.Groups, out.Exit, bind = finishCenter(providers, groups, pWhy, gWhy, c.preferred())
	if out.Exit == nil {
		out.Exit = &domain.CenterExit{State: domain.Unknown}
	}
	out.Traffic = centerTraffic((<-trafficCh).traffic)
	out.Connections = (<-connCh).conn
	return out, bind
}
