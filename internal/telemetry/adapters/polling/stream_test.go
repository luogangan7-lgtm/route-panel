package polling

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

func TestOneSamplerUntilLastViewerLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var reads atomic.Int64
		s := New(func(ctx context.Context) domain.Snapshot {
			n := reads.Add(1)
			if n == 3 {
				<-ctx.Done()
			}
			return domain.Snapshot{AtMS: n * 2000, Controller: domain.Known("v1.19.35"), Traffic: domain.Known(domain.Traffic{})}
		})
		a, stopA := s.Subscribe()
		b, stopB := s.Subscribe()
		synctest.Wait()
		if reads.Load() != 1 || (<-a).AtMS != 2000 {
			t.Fatal(reads.Load())
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if reads.Load() != 2 || (<-b).AtMS != 4000 || len((<-a).Window) != 2 {
			t.Fatal("duplicate collection or stalled reader")
		}
		stopA()
		stopA()
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if reads.Load() != 3 {
			t.Fatal(reads.Load())
		}
		stopB()
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if _, open := <-b; open || reads.Load() != 3 {
			t.Fatal("read survived last observer")
		}
		fresh, stop := s.Subscribe()
		defer stop()
		if f := <-fresh; f.AtMS != 8000 || len(f.Window) != 1 {
			t.Fatal("previous session leaked into new view")
		}
	})
}

func TestLastViewerWaitsForInFlightRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		canceled, release := make(chan struct{}), make(chan struct{})
		var reads atomic.Int32
		s := New(func(ctx context.Context) domain.Snapshot {
			if reads.Add(1) != 1 {
				return domain.Snapshot{AtMS: 2000, Controller: domain.Known("v1.19.35")}
			}
			<-ctx.Done()
			close(canceled)
			<-release
			return domain.Snapshot{}
		})
		frames, stop := s.Subscribe()
		synctest.Wait()
		done := make(chan struct{})
		go func() {
			stop()
			close(done)
		}()
		<-canceled
		synctest.Wait()
		select {
		case <-done:
			t.Error("last observer returned before its read exited")
		default:
		}
		fresh, stopFresh := s.Subscribe()
		defer stopFresh()
		close(release)
		<-done
		if _, open := <-frames; open {
			t.Error("canceled read produced a frame")
		}
		if f := <-fresh; f.AtMS != 2000 || len(f.Window) != 1 {
			t.Error("previous read leaked into new subscription")
		}
	})
}

func TestBackoffAndStopOnDenial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		s := New(func(ctx context.Context) domain.Snapshot {
			n := calls.Add(1)
			why := "disconnected"
			if n > 1 {
				why = "denied"
			}
			return domain.Snapshot{Controller: domain.Reading[string]{State: domain.Unavailable, Reason: why}}
		})
		ch, stop := s.Subscribe()
		defer stop()
		<-ch
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if calls.Load() != 1 {
			t.Fatal("no backoff")
		}
		if f := <-ch; f.Controller.Reason != "denied" {
			t.Fatal(f)
		}
		if _, ok := <-ch; ok {
			t.Fatal("credential retry")
		}
		time.Sleep(time.Minute)
		if calls.Load() != 2 {
			t.Fatal(calls.Load())
		}
	})
}

func TestLeaveDiscardsQueuedObservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stream := New(func(context.Context) domain.Snapshot { return domain.Snapshot{Controller: domain.Known("v1.19.35")} })
		ch, stop := stream.Subscribe()
		synctest.Wait()
		if len(ch) != 1 {
			t.Fatal("missing initial snapshot")
		}
		stop()
		if _, ok := <-ch; ok {
			t.Fatal("buffered sample still accessible after unsubscribe")
		}
	})
}

func TestSlowFailureKeepsQuietPeriod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		s := New(func(ctx context.Context) domain.Snapshot {
			calls.Add(1)
			select {
			case <-time.After(4 * time.Second):
			case <-ctx.Done():
			}
			return domain.Snapshot{Controller: domain.Reading[string]{State: domain.Unavailable, Reason: "timeout"}}
		})
		ch, stop := s.Subscribe()
		<-ch
		time.Sleep(1999 * time.Millisecond)
		synctest.Wait()
		if calls.Load() != 1 {
			stop()
			t.Fatal("read restarted immediately after a slow failure")
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		stop()
		if calls.Load() != 2 {
			t.Fatal("expected one retry after quiet period")
		}
	})
}
