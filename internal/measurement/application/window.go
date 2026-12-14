package application

import (
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/measurement/domain"
)

type WindowPlan struct {
	ExecutionPoint, Direction, Endpoint, PathEvidence string
	Consented, TargetApproved                         bool
	Mode                                              string // "preflight" or "measurement"
	Budget                                            uint64
	MeasureFrom, Deadline, MinimumDuration            time.Duration
}

// PayloadRange uses one logical payload address space for every stream and retry in the run.
type PayloadRange struct {
	Offset, Bytes uint64
}

type TransferEvent struct {
	From, At             time.Duration
	Stream, PathEvidence string
	Cost                 uint64
	Received             *PayloadRange // nil when the receiver supplied no proof
	Stop                 StopReason
}

type StopReason string

const (
	Cancelled       StopReason = "cancelled"
	PathChanged     StopReason = "path_changed"
	ControlLost     StopReason = "control_lost"
	ResourceAlarm   StopReason = "resource_alarm"
	Expired         StopReason = "expired"
	BudgetExhausted StopReason = "budget_exhausted"
)

type WindowStatus string

const (
	NoWindow           WindowStatus = "no_window"
	InsufficientSample WindowStatus = "insufficient_sample"
	PreflightOnly      WindowStatus = "preflight_only"
	ValidRate          WindowStatus = "valid_rate"
	Stopped            WindowStatus = "stopped"
)

type WindowResult struct {
	Plan                         WindowPlan
	Status                       WindowStatus
	Stop                         StopReason
	BudgetUsed                   uint64
	Elapsed                      time.Duration
	Streams                      int
	ReceivedBytes, BitsPerSecond *uint64
}

// AccountWindow evaluates one synthetic trace ordered by monotonic observation time.
// finishedAt is the observed closing time on the same clock as the plan and events.
func AccountWindow(p WindowPlan, events []TransferEvent, finishedAt time.Duration) (WindowResult, error) {
	if !p.Consented || !p.TargetApproved || strings.TrimSpace(p.ExecutionPoint) == "" ||
		strings.TrimSpace(p.Endpoint) == "" || strings.TrimSpace(p.PathEvidence) == "" {
		return WindowResult{}, errors.New("missing consent, approved target, execution point or path evidence")
	}
	if (p.Direction != "upload" && p.Direction != "download") ||
		(p.Mode != "preflight" && p.Mode != "measurement") {
		return WindowResult{}, errors.New("invalid transfer direction or mode")
	}
	if p.Budget == 0 || (p.Mode == "preflight" && p.Budget > 32<<20) ||
		p.MeasureFrom < 0 || p.Deadline <= p.MeasureFrom || p.MinimumDuration <= 0 || finishedAt < 0 {
		return WindowResult{}, errors.New("invalid byte or time bounds")
	}

	r := WindowResult{Plan: p}
	streams := make(map[string]struct{})
	var measured, warmup []PayloadRange
	var previous time.Duration
	var incomplete bool
	end := finishedAt
	for _, e := range events {
		if e.At < previous || e.At > finishedAt {
			return WindowResult{}, errors.New("observation outside monotonic trace")
		}
		previous = e.At
		if e.At >= p.Deadline {
			r.Stop, end = Expired, p.Deadline
			break
		}
		if e.Stop != "" {
			switch e.Stop {
			case Cancelled, PathChanged, ControlLost, ResourceAlarm:
				r.Stop, end = e.Stop, e.At
			default:
				return WindowResult{}, errors.New("invalid stop reason")
			}
			break
		}
		if e.PathEvidence != p.PathEvidence {
			r.Stop, end = PathChanged, e.At
			break
		}
		if e.From < 0 || e.From > e.At || strings.TrimSpace(e.Stream) == "" {
			return WindowResult{}, errors.New("invalid transfer interval or stream")
		}
		if e.Cost > p.Budget-r.BudgetUsed {
			r.Stop, end = BudgetExhausted, e.At
			break
		}
		r.BudgetUsed += e.Cost
		b := e.Received
		if b != nil && (b.Bytes > e.Cost || b.Bytes > math.MaxUint64-b.Offset) {
			return WindowResult{}, errors.New("invalid receiver payload range")
		}
		switch {
		case e.From >= p.MeasureFrom:
			streams[e.Stream] = struct{}{}
			if b == nil {
				incomplete = true
			} else {
				measured = append(measured, *b)
			}
		case e.At > p.MeasureFrom:
			incomplete = true // No receipt splits this transfer at the warmup boundary.
		case b != nil:
			warmup = append(warmup, *b)
		case e.Cost > 0:
			incomplete = true // A later receipt may duplicate the unconfirmed warmup.
		}
		if r.BudgetUsed == p.Budget {
			r.Stop, end = BudgetExhausted, e.At
			break
		}
	}
	if r.Stop == "" && finishedAt >= p.Deadline {
		r.Stop, end = Expired, p.Deadline
	}
	r.Streams = len(streams)
	r.Elapsed = max(0, end-p.MeasureFrom)
	if len(measured) != 0 && r.Elapsed > 0 {
		received := uniqueBytes(append(measured, warmup...)) - uniqueBytes(warmup)
		r.ReceivedBytes = &received
	}
	switch {
	case r.Stop != "":
		r.Status = Stopped
	case r.Elapsed == 0:
		r.Status = NoWindow
	case r.Elapsed < p.MinimumDuration || r.ReceivedBytes == nil || incomplete:
		r.Status = InsufficientSample
	case p.Mode == "preflight":
		r.Status = PreflightOnly
	default:
		rate, err := domain.MeasuredBitsPerSecond(*r.ReceivedBytes, r.Elapsed)
		if err != nil {
			return WindowResult{}, err
		}
		r.Status, r.BitsPerSecond = ValidRate, &rate
	}
	return r, nil
}

func uniqueBytes(ranges []PayloadRange) uint64 {
	slices.SortFunc(ranges, func(a, b PayloadRange) int {
		switch {
		case a.Offset < b.Offset:
			return -1
		case a.Offset > b.Offset:
			return 1
		default:
			return 0
		}
	})
	var end, total uint64
	for _, r := range ranges {
		next := r.Offset + r.Bytes
		if next > end {
			total += next - max(end, r.Offset)
			end = next
		}
	}
	return total
}
