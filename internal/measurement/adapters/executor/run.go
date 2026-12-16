package executor

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/measurement/application"
)

// Peer must check cancellation before I/O, honor the byte grant and stop on ctx.Done.
// PathEvidence reads the current binding locally without starting a transfer.
type Peer interface {
	PathEvidence() string
	Transfer(context.Context, application.WindowPlan, uint64) (*application.PayloadRange, error)
}

type Report struct {
	RunID         uint64
	ReservedBytes uint64
	Window        application.WindowResult
}

// Share one Executor per execution point. Run IDs increase throughout its lifetime.
type Executor struct {
	mu   sync.Mutex
	last uint64
	stop func(application.StopReason) bool
}

func (e *Executor) Stop(id uint64, reason application.StopReason) bool {
	switch reason {
	case application.Cancelled, application.PathChanged, application.ResourceAlarm, application.ControlLost:
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.stop != nil && id == e.last && e.stop(reason)
	}
	return false
}

// Run grants one chunk at a time. Each retry needs its own grant.
func (e *Executor) Run(control context.Context, plan application.MeasurementPlan, costs []uint64, peer Peer) (Report, error) {
	if plan.ID() == 0 || peer == nil || control == nil || len(costs) == 0 {
		return Report{}, errors.New("missing approved plan, peer, control or transfers")
	}
	for _, cost := range costs {
		if cost == 0 {
			return Report{}, errors.New("empty transfer grant")
		}
	}
	e.mu.Lock()
	if e.stop != nil || plan.ID() <= e.last {
		e.mu.Unlock()
		return Report{}, errors.New("busy executor or stale run ID")
	}
	w := plan.Window()
	start := time.Now()
	ctx, cancel := context.WithDeadline(control, start.Add(w.Deadline))
	defer cancel()
	var reason application.StopReason
	e.last = plan.ID()
	e.stop = func(r application.StopReason) bool {
		if ctx.Err() != nil {
			return false
		}
		reason = r
		cancel()
		return true
	}
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.stop = nil
		e.mu.Unlock()
	}()

	report := Report{RunID: plan.ID()}
	var events []application.TransferEvent
	for _, cost := range costs {
		event := application.TransferEvent{Stream: "single", PathEvidence: peer.PathEvidence(), Cost: cost}
		event.From = time.Since(start)
		event.At = event.From
		if ctx.Err() != nil || event.From >= w.Deadline {
			break
		}
		if event.PathEvidence != w.PathEvidence || cost > w.Budget-report.ReservedBytes {
			events = append(events, event)
			break
		}
		report.ReservedBytes += cost
		b, err := peer.Transfer(ctx, w, cost)
		event.PathEvidence = peer.PathEvidence()
		event.At = time.Since(start)
		if ctx.Err() != nil || event.At >= w.Deadline {
			break
		}
		if event.PathEvidence != w.PathEvidence {
			event.Stop = application.PathChanged
		} else if err != nil || !b.ValidFor(cost) {
			event.Stop = application.TransferFailed
		} else if b != nil {
			receipt := *b
			event.Received = &receipt
		}
		events = append(events, event)
		if event.Stop != "" || report.ReservedBytes == w.Budget {
			break
		}
	}

	e.mu.Lock()
	end := time.Since(start)
	if ctx.Err() != nil {
		if reason == "" {
			reason = application.ControlLost
		}
		events = append(events, application.TransferEvent{At: end, Stop: reason})
	}
	cancel()
	e.mu.Unlock()
	var err error
	report.Window, err = application.AccountWindow(w, events, end)
	return report, err
}
