//go:build routepanel_center

package mihomo

import (
	"context"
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

// CenterWide reads a cached status view with a budget that covers one traffic
// stream frame. It shares the same memo and busy semantics as Center so the
// software center never opens overlapping reads or stalls on a stale view.
func (c *Client) CenterWide(ctx context.Context) domain.CenterStatus {
	m := memo(c)
	m.mu.Lock()
	if !m.busy && m.fresh() {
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
		return v
	}
	m.busy = true
	m.mu.Unlock()
	readCtx, cancel := context.WithTimeout(ctx, centerWideBudget)
	defer cancel()
	view, _ := c.readCenter(readCtx)
	m.mu.Lock()
	m.busy = false
	m.last = view
	m.seen = m.clock()
	m.mu.Unlock()
	return view
}
