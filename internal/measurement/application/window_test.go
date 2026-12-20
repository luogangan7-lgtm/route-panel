package application

import (
	"math"
	"testing"
	"time"
)

const sec = time.Second

func plan() WindowPlan {
	return WindowPlan{
		Consented: true, TargetApproved: true, ExecutionPoint: "terminal-1", Direction: "download",
		Endpoint: "peer-1", PathEvidence: "binding-1", Mode: "measurement", Budget: 200,
		MeasureFrom: 2 * sec, Deadline: 20 * sec, MinimumDuration: 4 * sec,
	}
}

func transfer(from, at time.Duration, stream string, cost, offset, size uint64) TransferEvent {
	return TransferEvent{
		From: from, At: at, Stream: stream, PathEvidence: "binding-1", Cost: cost,
		Received: &PayloadRange{Offset: offset, Bytes: size},
	}
}

func account(t *testing.T, p WindowPlan, events []TransferEvent, end time.Duration) WindowResult {
	t.Helper()
	r, err := AccountWindow(p, events, end)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func amount(p *uint64, want uint64) bool { return p != nil && *p == want }

func TestPeakConcurrentStreams(t *testing.T) {
	for _, tc := range []struct {
		name  string
		start time.Duration
		peak  int
	}{
		{"sequential", 4 * sec, 1},
		{"touching", 3 * sec, 1},
		{"overlap", 3*sec - 1, 2},
		{"same start", 2 * sec, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := []TransferEvent{
				transfer(2*sec, 3*sec, "a", 10, 0, 10),
				transfer(tc.start, 5*sec, "b", 10, 10, 10),
			}
			r := account(t, plan(), events, 6*sec)
			if r.Status != ValidRate || r.Streams != 2 || r.PeakConcurrentStreams != tc.peak || !amount(r.BitsPerSecond, 40) {
				t.Fatalf("participating %d peak %d want %d status %s", r.Streams, r.PeakConcurrentStreams, tc.peak, r.Status)
			}
		})
	}
	events := []TransferEvent{
		transfer(0, sec, "warm", 5, 0, 5),
		transfer(2*sec, 3*sec, "a", 10, 5, 10),
		transfer(2*sec, 4*sec, "a", 10, 5, 10),
		transfer(3*sec, 4*sec, "b", 10, 15, 10),
		transfer(4*sec, 4*sec, "b", 10, 15, 10),
		transfer(2*sec, 5*sec, "c", 10, 25, 10),
	}
	r := account(t, plan(), events, 6*sec)
	if r.PeakConcurrentStreams != 3 || r.Streams != 3 || !amount(r.ReceivedBytes, 30) {
		t.Fatalf("overlapping retries: %+v", r)
	}
	events[3].From = 2 * sec
	if r := account(t, plan(), events, 6*sec); r.PeakConcurrentStreams != 3 {
		t.Fatalf("counted one stream twice: %+v", r)
	}
}

func TestSharedWindow(t *testing.T) {
	p := plan()
	events := []TransferEvent{
		transfer(0, sec, "warm", 20, 0, 20),
		transfer(2*sec, 4*sec, "a", 60, 10, 60),
		transfer(2*sec, 5*sec, "b", 40, 60, 40),
		transfer(5*sec, 5*sec, "b", 40, 60, 40),
	}
	r := account(t, p, events, 6*sec)
	// Union [0,100) minus warmup [0,20) over the shared four seconds.
	if r.BudgetUsed != 160 {
		t.Errorf("budget used %d, want 160 including warmup", r.BudgetUsed)
	}
	if r.Status != ValidRate || r.Plan != p || r.Streams != 2 || r.Elapsed != 4*sec {
		t.Errorf("invalid shared window: %+v", r)
	}
	if r.ReceivedBytes == nil || r.BitsPerSecond == nil {
		t.Fatalf("same-window result %+v (want 80 unique bytes, 160 bit/s)", r)
	}
	if *r.ReceivedBytes != 80 || *r.BitsPerSecond != 160 {
		t.Errorf("got %d unique bytes, %d bit/s; want 80 unique bytes, 160 bit/s", *r.ReceivedBytes, *r.BitsPerSecond)
	}
}

func TestPreflight(t *testing.T) {
	p := plan()
	p.Mode, p.Budget = "preflight", 32<<20
	events := []TransferEvent{transfer(0, sec, "a", 31<<20, 0, 31<<20), transfer(2*sec, 3*sec, "a", 100, 31<<20, 100)}
	r := account(t, p, events, 6*sec)
	if r.Status != PreflightOnly || r.BitsPerSecond != nil || r.BudgetUsed != 31<<20+100 || !amount(r.ReceivedBytes, 100) {
		t.Fatalf("preflight result %+v", r)
	}
	events[1].Cost = 1 << 20
	r = account(t, p, events, 6*sec)
	if r.BudgetUsed != 32<<20 || r.Stop != BudgetExhausted || r.BitsPerSecond != nil {
		t.Fatalf("warmup must consume preflight budget: %+v", r)
	}
	p.Budget++
	if _, err := AccountWindow(p, nil, 0); err == nil {
		t.Fatal("accepted a preflight budget over 32 MiB")
	}
}

func TestWindowEvidence(t *testing.T) {
	p := plan()
	p.Direction = "upload"
	unconfirmed := transfer(2*sec, 3*sec, "a", 60, 0, 60)
	unconfirmed.Received = nil
	warmup := transfer(0, sec, "a", 80, 0, 80)
	warmup.Received = nil
	zero := transfer(2*sec, 3*sec, "a", 60, 0, 0)
	good := transfer(2*sec, 3*sec, "b", 20, 60, 20)
	for _, tc := range []struct {
		name   string
		events []TransferEvent
		end    time.Duration
		want   WindowStatus
	}{
		{"warmup only", []TransferEvent{transfer(0, sec, "w", 20, 0, 20)}, 2 * sec, NoWindow},
		{"no receiver evidence", nil, 6 * sec, InsufficientSample},
		{"point receipt alone", []TransferEvent{transfer(3*sec, 3*sec, "a", 10, 0, 10)}, 6 * sec, InsufficientSample},
		{"short interval", []TransferEvent{good}, 6*sec - 1, InsufficientSample},
		{"upload without receipt", []TransferEvent{unconfirmed}, 6 * sec, InsufficientSample},
		{"partial upload evidence", []TransferEvent{unconfirmed, good}, 6 * sec, InsufficientSample},
		{"missing warmup receipt before retry", []TransferEvent{warmup, good}, 6 * sec, InsufficientSample},
		{"receipt straddles warmup boundary", []TransferEvent{transfer(sec, 3*sec, "a", 60, 40, 60), good}, 6 * sec, InsufficientSample},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := account(t, p, tc.events, tc.end)
			if r.Status != tc.want || r.BitsPerSecond != nil {
				t.Fatalf("result %+v", r)
			}
			if tc.name == "point receipt alone" && (r.BudgetUsed != 10 || !amount(r.ReceivedBytes, 10) || r.Streams != 1 || r.PeakConcurrentStreams != 0) {
				t.Fatalf("point receipt lost counts: %+v", r)
			}
			if tc.name == "upload without receipt" && (r.ReceivedBytes != nil || r.BudgetUsed != 60) {
				t.Fatalf("missing receipt became a count: %+v", r)
			}
			if (tc.name == "partial upload evidence" || tc.name == "receipt straddles warmup boundary") && !amount(r.ReceivedBytes, 20) {
				t.Fatalf("lost confirmed bytes: %+v", r)
			}
		})
	}
	for _, event := range []TransferEvent{zero, good} {
		r := account(t, p, []TransferEvent{event}, 6*sec)
		if r.Status != ValidRate || !amount(r.ReceivedBytes, event.Received.Bytes) || !amount(r.BitsPerSecond, 2*event.Received.Bytes) {
			t.Fatalf("receiver-confirmed upload: %+v", r)
		}
	}
}

func TestFirstStopIsTerminal(t *testing.T) {
	p := plan()
	first := transfer(2*sec, 3*sec, "a", 10, 0, 10)
	next := transfer(4*sec, 5*sec, "b", 20, 10, 20)
	for _, cause := range []StopReason{Cancelled, PathChanged, ControlLost, ResourceAlarm} {
		r := account(t, p, []TransferEvent{first, {At: 4 * sec, Stop: cause}, next}, 10*sec)
		if r.Status != Stopped || r.Stop != cause || r.BudgetUsed != 10 || !amount(r.ReceivedBytes, 10) || r.BitsPerSecond != nil {
			t.Fatalf("%s revived a stopped window: %+v", cause, r)
		}
	}
	for _, tc := range []struct {
		name     string
		mutate   func(*WindowPlan, *TransferEvent)
		stop     StopReason
		wantUsed uint64
	}{
		{"changed binding", func(_ *WindowPlan, e *TransferEvent) { e.PathEvidence = "binding-2" }, PathChanged, 10},
		{"missing binding", func(_ *WindowPlan, e *TransferEvent) { e.PathEvidence = "" }, PathChanged, 10},
		{"at deadline", func(p *WindowPlan, e *TransferEvent) { p.Deadline = e.At }, Expired, 10},
		{"over budget", func(p *WindowPlan, _ *TransferEvent) { p.Budget = 29 }, BudgetExhausted, 10},
		{"exact budget", func(p *WindowPlan, _ *TransferEvent) { p.Budget = 30 }, BudgetExhausted, 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, e := p, next
			tc.mutate(&q, &e)
			r := account(t, q, []TransferEvent{first, e, transfer(6*sec, 7*sec, "later", 1, 120, 1)}, 10*sec)
			if r.Status != Stopped || r.Stop != tc.stop || r.BudgetUsed != tc.wantUsed || r.BitsPerSecond != nil {
				t.Fatalf("result %+v", r)
			}
		})
	}
	r := account(t, p, []TransferEvent{first}, p.Deadline+1)
	if r.Stop != Expired || r.BitsPerSecond != nil {
		t.Fatalf("expired without another transfer: %+v", r)
	}
}

func TestStopAtDeadline(t *testing.T) {
	deadline := 8 * sec
	first := transfer(2*sec, 3*sec, "a", 10, 0, 10)
	for _, reason := range []StopReason{Cancelled, ControlLost} {
		for _, tc := range []struct {
			name string
			at   time.Duration
			want StopReason
		}{
			{"before", deadline - time.Nanosecond, reason},
			{"same", deadline, Expired},
			{"after", deadline + time.Nanosecond, Expired},
		} {
			t.Run(string(reason)+" "+tc.name, func(t *testing.T) {
				p := plan()
				p.Deadline = deadline
				r := account(t, p, []TransferEvent{first, {At: tc.at, Stop: reason}}, deadline+sec)
				if r.Status != Stopped || r.Stop != tc.want || r.BitsPerSecond != nil || r.BudgetUsed != 10 {
					t.Fatalf("at %s: %+v", tc.at, r)
				}
			})
		}
	}
}

func TestWideWindow(t *testing.T) {
	p := plan()
	p.Budget = math.MaxUint64
	for _, n := range []uint64{1<<32 - 1, 1 << 32, 1<<32 + 1, 10_000_000_000} {
		r := account(t, p, []TransferEvent{transfer(2*sec, 9*sec, "a", n, 0, n)}, 10*sec)
		if r.Status != ValidRate || !amount(r.ReceivedBytes, n) || !amount(r.BitsPerSecond, n) {
			t.Fatalf("%d bytes over 8s: %+v", n, r)
		}
	}
	r := account(t, p, []TransferEvent{transfer(2*sec, 3*sec, "a", math.MaxUint64-5, 0, 10), transfer(3*sec, 4*sec, "b", 6, 10, 6)}, 10*sec)
	if r.Stop != BudgetExhausted || r.BudgetUsed != math.MaxUint64-5 || !amount(r.ReceivedBytes, 10) {
		t.Fatalf("budget addition wrapped: %+v", r)
	}
	p.MinimumDuration = time.Nanosecond
	if _, err := AccountWindow(p, []TransferEvent{transfer(2*sec, 2*sec+1, "a", math.MaxUint64-1, 0, math.MaxUint64-1)}, 2*sec+1); err == nil {
		t.Fatal("rate overflow accepted")
	}
}

func TestRejectInvalidInputs(t *testing.T) {
	for _, change := range []func(*WindowPlan){
		func(p *WindowPlan) { p.Consented = false }, func(p *WindowPlan) { p.TargetApproved = false },
		func(p *WindowPlan) { p.Direction = "other" }, func(p *WindowPlan) { p.Mode = "" },
		func(p *WindowPlan) { p.PathEvidence = " " }, func(p *WindowPlan) { p.ExecutionPoint = "" }, func(p *WindowPlan) { p.Endpoint = "" },
		func(p *WindowPlan) { p.Budget = 0 }, func(p *WindowPlan) { p.MinimumDuration = 0 }, func(p *WindowPlan) { p.MeasureFrom = -1 },
		func(p *WindowPlan) { p.Deadline = p.MeasureFrom },
	} {
		p := plan()
		change(&p)
		if _, err := AccountWindow(p, nil, 0); err == nil {
			t.Fatalf("invalid plan accepted: %+v", p)
		}
	}
	for _, events := range [][]TransferEvent{
		{transfer(0, sec, "", 10, 0, 10)}, {transfer(-1, sec, "a", 10, 0, 10)},
		{transfer(sec, 0, "a", 10, 0, 10)}, {transfer(0, sec, "a", 10, 0, 11)},
		{transfer(0, sec, "a", 10, math.MaxUint64-5, 10)},
		{transfer(0, 3*sec, "a", 1, 0, 1), transfer(0, 2*sec, "b", 1, 1, 1)},
		{transfer(0, 8*sec, "a", 1, 0, 1)}, {{At: sec, Stop: "unknown"}},
	} {
		if _, err := AccountWindow(plan(), events, 6*sec); err == nil {
			t.Fatalf("invalid events accepted: %+v", events)
		}
	}
}
