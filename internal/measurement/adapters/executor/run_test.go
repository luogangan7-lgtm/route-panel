package executor_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/measurement/adapters/executor"
	"github.com/luogangan7-lgtm/route-panel/internal/measurement/application"
)

const sec = time.Second

func window() application.WindowPlan {
	return application.WindowPlan{ExecutionPoint: "terminal", Endpoint: "test-peer", Direction: "upload", Mode: "preflight", PathEvidence: "path-1",
		Consented: true, TargetApproved: true, Budget: 32 << 20, MeasureFrom: sec, Deadline: 8 * sec, MinimumDuration: 2 * sec}
}

func prepare(t *testing.T, id uint64, w application.WindowPlan) application.MeasurementPlan {
	t.Helper()
	p, err := application.PlanMeasurement(id, w, application.Allowance{Known: true, RemainingBytes: w.Budget})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

type peer struct {
	path     string
	calls    []uint64
	transfer func(context.Context, uint64) (*application.PayloadRange, error)
}

func (p *peer) PathEvidence() string { return p.path }
func (p *peer) Transfer(ctx context.Context, w application.WindowPlan, cost uint64) (*application.PayloadRange, error) {
	if w.Endpoint != "test-peer" || w.PathEvidence != p.path || ctx.Err() != nil {
		panic("unapproved dispatch")
	}
	p.calls = append(p.calls, cost)
	return p.transfer(ctx, cost)
}

func TestNoDispatchWithoutApprovalAndAllowance(t *testing.T) {
	w := window()
	q := application.Allowance{Known: true, RemainingBytes: w.Budget}
	for _, edit := range []func(*application.WindowPlan, *application.Allowance){
		func(w *application.WindowPlan, _ *application.Allowance) { w.Consented = false },
		func(w *application.WindowPlan, _ *application.Allowance) { w.TargetApproved = false },
		func(w *application.WindowPlan, _ *application.Allowance) { w.PathEvidence = "" },
		func(w *application.WindowPlan, q *application.Allowance) { w.Budget++; q.RemainingBytes++ },
		func(_ *application.WindowPlan, q *application.Allowance) { q.Known = false },
		func(_ *application.WindowPlan, q *application.Allowance) {
			q.RemainingBytes--
			q.UnknownCostAccepted = true
		},
	} {
		w, q := w, q
		edit(&w, &q)
		if _, err := application.PlanMeasurement(1, w, q); err == nil {
			t.Fatal("admitted an invalid request", w, q)
		}
	}
	if _, err := application.PlanMeasurement(1, w, application.Allowance{UnknownCostAccepted: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := application.PlanMeasurement(0, w, q); err == nil {
		t.Fatal("unaddressable plan")
	}
	var e executor.Executor
	if _, err := e.Run(t.Context(), application.MeasurementPlan{}, []uint64{1}, &peer{path: "path-1"}); err == nil {
		t.Fatal("ran zero plan")
	}
	p := prepare(t, 1, w)
	endpoint := &peer{path: "other"}
	report, err := e.Run(t.Context(), p, []uint64{1}, endpoint)
	if err != nil || report.RunID != p.ID() || report.Window.Stop != application.PathChanged || report.ReservedBytes != 0 || len(endpoint.calls) != 0 {
		t.Fatal("unverified path", report, err)
	}
}

func TestWarmupAndRetrySpendBeforeNextDispatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := window()
		p := prepare(t, 1, w)
		var e executor.Executor
		endpoint := &peer{path: "path-1"}
		endpoint.transfer = func(_ context.Context, n uint64) (*application.PayloadRange, error) {
			time.Sleep(sec)
			offset := uint64(0)
			if len(endpoint.calls) > 1 {
				offset = 20 << 20
			}
			return &application.PayloadRange{Offset: offset, Bytes: n}, nil
		}
		report, err := e.Run(t.Context(), p, []uint64{20 << 20, 5 << 20, 5 << 20, 3 << 20, 1}, endpoint)
		r := report.Window
		if err != nil || !slices.Equal(endpoint.calls, []uint64{20 << 20, 5 << 20, 5 << 20}) || report.ReservedBytes != 30<<20 || r.BudgetUsed != 30<<20 || r.Status != application.Stopped ||
			r.Stop != application.BudgetExhausted || r.BitsPerSecond != nil || r.ReceivedBytes == nil || *r.ReceivedBytes != 5<<20 {
			t.Fatal("charge, dedup or stop", report, err, endpoint.calls)
		}
		if _, err = e.Run(t.Context(), p, []uint64{1}, endpoint); err == nil || len(endpoint.calls) != 3 {
			t.Fatal("same approval started twice")
		}
		endpoint.calls = nil
		report, err = e.Run(t.Context(), prepare(t, 2, w), []uint64{20 << 20, 12 << 20, 1}, endpoint)
		if err != nil || len(endpoint.calls) != 2 || report.ReservedBytes != w.Budget || report.Window.Stop != application.BudgetExhausted {
			t.Fatal("exact budget", report, err, endpoint.calls)
		}
	})
}

func TestInterruptWhileInFlight(t *testing.T) {
	for _, reason := range []application.StopReason{application.Cancelled, application.ResourceAlarm, application.PathChanged, application.ControlLost, application.Expired} {
		t.Run(string(reason), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var e executor.Executor
				ctx, lost := context.WithCancel(t.Context())
				defer lost()
				p := prepare(t, 7, window())
				endpoint := &peer{path: "path-1"}
				endpoint.transfer = func(ctx context.Context, n uint64) (*application.PayloadRange, error) {
					if len(endpoint.calls) < 3 {
						time.Sleep(sec)
						return &application.PayloadRange{Offset: uint64(len(endpoint.calls)-1) * 10, Bytes: n}, nil
					}
					if e.Stop(6, application.Cancelled) {
						t.Fatal("cancelled wrong run")
					}
					if _, err := e.Run(ctx, prepare(t, 8, window()), []uint64{1}, endpoint); err == nil {
						t.Fatal("overlapping run admitted")
					}
					switch reason {
					case application.ControlLost:
						lost()
					case application.Expired:
					default:
						stopped := make(chan bool)
						go func() { stopped <- e.Stop(7, reason) }()
						if !<-stopped || e.Stop(7, application.Cancelled) {
							t.Fatal("could not stop")
						}
					}
					<-ctx.Done()
					if _, err := e.Run(t.Context(), prepare(t, 8, window()), []uint64{1}, endpoint); err == nil {
						t.Fatal("admitted another run while draining")
					}
					return &application.PayloadRange{Offset: 20, Bytes: n}, nil
				}
				result, err := e.Run(ctx, p, []uint64{10, 10, 10, 10}, endpoint)
				r := result.Window
				if err != nil || r.Stop != reason || r.Status != application.Stopped || r.BitsPerSecond != nil || r.ReceivedBytes == nil || *r.ReceivedBytes != 10 || result.ReservedBytes != 30 || len(endpoint.calls) != 3 || e.Stop(7, reason) {
					t.Fatal(result, err, endpoint.calls)
				}
			})
		})
	}
}

func TestNoRateOnUnprovenTransfer(t *testing.T) {
	for _, mode := range []string{"missing", "changed", "interrupted", "invalid", "complete", "preflight"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var e executor.Executor
				w := window()
				w.MeasureFrom = 0
				if mode != "preflight" {
					w.Mode = "measurement"
				}
				endpoint := &peer{path: "path-1"}
				var receipt application.PayloadRange
				endpoint.transfer = func(ctx context.Context, n uint64) (*application.PayloadRange, error) {
					time.Sleep(sec)
					switch mode {
					case "missing":
						return nil, nil
					case "changed":
						endpoint.path = "other"
					case "interrupted":
						return nil, errors.New("private transport error")
					case "invalid":
						return &application.PayloadRange{Bytes: n + 1}, nil
					}
					receipt = application.PayloadRange{Offset: uint64(len(endpoint.calls)-1) * n, Bytes: n}
					return &receipt, nil
				}
				report, err := e.Run(t.Context(), prepare(t, 1, w), []uint64{10, 10}, endpoint)
				r := report.Window
				if err != nil {
					t.Fatal("internal error exposed", err)
				}
				switch mode {
				case "complete":
					if r.Status != application.ValidRate || r.BitsPerSecond == nil || *r.BitsPerSecond != 80 {
						t.Fatal(r)
					}
				case "preflight":
					if r.Status != application.PreflightOnly || r.BitsPerSecond != nil {
						t.Fatal(r)
					}
				case "missing":
					if r.Status != application.InsufficientSample || r.BitsPerSecond != nil || r.ReceivedBytes != nil {
						t.Fatal(r)
					}
				default:
					want := application.TransferFailed
					if mode == "changed" {
						want = application.PathChanged
					}
					if r.Status != application.Stopped || r.Stop != want || r.BitsPerSecond != nil || r.ReceivedBytes != nil ||
						len(endpoint.calls) != 1 || report.ReservedBytes != 10 || r.BudgetUsed != 0 {
						t.Fatal(r, endpoint.calls)
					}
				}
			})
		})
	}
}
