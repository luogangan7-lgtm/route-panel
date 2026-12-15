package polling

import (
	"context"
	"sync"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/application"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

type Stream struct {
	read    func(context.Context) domain.Snapshot
	mu      sync.Mutex
	viewers map[chan application.Frame]struct{}
	cancel  context.CancelFunc
	done    chan struct{}
}

// The last unsubscribe waits for read to finish, so read must honor cancellation.
func New(read func(context.Context) domain.Snapshot) *Stream {
	return &Stream{read: read, viewers: make(map[chan application.Frame]struct{})}
}

func (s *Stream) Subscribe() (<-chan application.Frame, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan application.Frame, 1)
	s.viewers[ch] = struct{}{}
	if len(s.viewers) == 1 {
		ctx, cancel := context.WithCancel(context.Background())
		s.cancel = cancel
		s.done = make(chan struct{})
		go s.run(ctx, s.done)
	}
	return ch, func() {
		s.mu.Lock()
		if _, ok := s.viewers[ch]; !ok {
			s.mu.Unlock()
			return
		}
		delete(s.viewers, ch)
		discardQueued(ch)
		close(ch)
		if len(s.viewers) != 0 {
			s.mu.Unlock()
			return
		}
		s.cancel()
		done := s.done
		s.mu.Unlock()
		<-done
	}
}

func (s *Stream) run(ctx context.Context, done chan<- struct{}) {
	defer close(done)
	observer := application.Observer{Read: func() domain.Snapshot { return s.read(ctx) }}
	const period = 2 * time.Second
	delay := period
	for ctx.Err() == nil {
		start := time.Now()
		f := observer.Next()
		if !s.publish(ctx, f) {
			return
		}
		healthy := f.Controller.State == domain.Observed && f.Traffic.State == domain.Observed
		if healthy {
			delay = period
		} else {
			delay = min(30*time.Second, delay*2)
		}
		wait := delay - time.Since(start)
		if !healthy {
			wait = max(period, wait)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func discardQueued(ch <-chan application.Frame) {
	select {
	case <-ch:
	default:
	}
}

func (s *Stream) publish(ctx context.Context, f application.Frame) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return false
	}

	stop := false
	switch f.Controller.Reason {
	case "", "disconnected", "timeout", "http_status":
	default:
		stop = true
	}
	for ch := range s.viewers {
		discardQueued(ch)
		ch <- f
		if stop {
			close(ch)
			delete(s.viewers, ch)
		}
	}
	if stop {
		s.cancel()
	}
	return !stop
}
