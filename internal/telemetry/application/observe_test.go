package application

import (
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

func sample(ms int64, boot, source string, bytes uint64) domain.Snapshot {
	return domain.Snapshot{AtMS: ms, Source: "mihomo", BootID: boot, Controller: domain.Known("v1.19.35"),
		Traffic:       domain.Known(domain.Traffic{UploadTotal: bytes, DownloadTotal: bytes * 2}),
		Groups:        domain.Known([]domain.Group{{ID: "pool", Choice: domain.Known(domain.Choice{ProviderID: source, NodeID: "same-node-id"})}}),
		EffectiveExit: domain.Unknown,
	}
}

func TestOnlyContinuousEvidence(t *testing.T) {
	s := sample(1000, "boot-a", "home", 10)
	o := Observer{Read: func() domain.Snapshot { return s }}
	first := o.Next()
	if first.Delta != nil || len(first.Switches) != 0 {
		t.Fatal(first)
	}
	s = sample(3000, "boot-a", "travel", 13)
	next := o.Next()
	if next.Delta == nil || next.Delta.Upload != 3 || next.Delta.Download != 6 || len(next.Switches) != 1 || next.Switches[0].Before.ProviderID != "home" || next.Switches[0].After.ProviderID != "travel" || next.EffectiveExit != domain.Unknown {
		t.Fatal(next)
	}
	s = sample(5000, "boot-a", "travel", 13)
	if f := o.Next(); f.Delta == nil || f.Delta.Upload != 0 || len(f.Switches) != 0 {
		t.Fatal(f)
	}
	for _, tc := range []domain.Snapshot{
		sample(7000, "boot-b", "home", 77),
		sample(7000, "boot-a", "home", 1),
		sample(5000, "boot-a", "home", 80),
		sample(4000, "boot-a", "home", 80),
		sample(65000, "boot-a", "home", 80),
		sample(7000, "", "home", 80),
	} {
		s = sample(5000, "boot-a", "travel", 13)
		o.Next()
		s = tc
		if f := o.Next(); f.Delta != nil || len(f.Switches) != 0 {
			t.Fatal("inferred across discontinuity", f)
		}
	}
}

func TestNoReplayOrZeroFill(t *testing.T) {
	s := sample(1000, "boot-a", "home", 20)
	o := Observer{Read: func() domain.Snapshot { return s }}
	o.Next()
	s.AtMS = 3000
	s.Traffic = domain.Reading[domain.Traffic]{State: domain.Unavailable}
	gap := o.Next()
	if gap.Traffic.Value != nil || gap.Delta != nil || len(gap.Window) != 2 || gap.Window[1].Traffic != nil {
		t.Fatal(gap)
	}
	s = sample(5000, "boot-a", "travel", 99)
	if f := o.Next(); f.Delta != nil || len(f.Switches) != 0 {
		t.Fatal(f)
	}
	s = domain.Snapshot{AtMS: 7000, Controller: domain.Reading[string]{State: domain.Unavailable, Reason: "denied"}}
	if f := o.Next(); len(f.Window) != 0 || f.Delta != nil {
		t.Fatal(f)
	}
	s = sample(9000, "boot-a", "travel", 101)
	if f := o.Next(); len(f.Window) != 1 || f.Delta != nil {
		t.Fatal(f)
	}
	for range 35 {
		s.AtMS += 2000
		o.Next()
	}
	s.AtMS += 2000
	f := o.Next()
	if len(f.Window) != 30 || f.Window[0].AtMS != f.AtMS-58000 || gap.Window[0].AtMS != 1000 {
		t.Fatal("unbounded or overwritten history")
	}
	s.AtMS += 65000
	if f := o.Next(); len(f.Window) != 1 {
		t.Fatal("expired points")
	}
}

func TestCounterResetOrSampleGapBreaksChart(t *testing.T) {
	s := sample(1000, "", "home", 50)
	o := Observer{Read: func() domain.Snapshot { return s }}
	o.Next()
	s = sample(3000, "", "home", 2)
	if f := o.Next(); len(f.Window) != 1 || f.Delta != nil {
		t.Error("connected across reset")
	}
	s = sample(12000, "", "home", 123)
	if f := o.Next(); len(f.Window) != 1 || f.Delta != nil {
		t.Error("connected across sample gap")
	}
	s = sample(14000, "", "home", 200)
	if f := o.Next(); len(f.Window) != 2 || f.Delta != nil {
		t.Errorf("without a boot ID, expected two rate samples and no delta, got %d and %v", len(f.Window), f.Delta)
	}
}

func TestExitWindowAcrossMissingTraffic(t *testing.T) {
	for _, tc := range []struct {
		name           string
		up, down       uint64
		step, recovery int64
		wantPoints     int
	}{
		{"upload reset", 99, 201, 2000, 5000, 1},
		{"download reset", 101, 199, 2000, 5000, 1},
		{"both reset", 99, 199, 2000, 5000, 1},
		{"equal", 100, 200, 2000, 5000, 3},
		{"increase", 101, 201, 2000, 5000, 3},
		{"just inside minute", 99, 199, 5000, 60999, 1},
		{"just outside minute", 99, 199, 5000, 61001, 12},
		{"baseline outside 30 points", 99, 199, 1000, 31000, 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := sample(1000, "boot", "home", 100)
			active := domain.Known(domain.Activity{Total: 1, Nodes: []domain.ActiveNode{{NodeID: "n", Connections: 1}}})
			s.Active = &active
			o := Observer{Read: func() domain.Snapshot { return s }}
			o.Next()
			s.Traffic = domain.Reading[domain.Traffic]{State: domain.Unavailable}
			// The collector pairs connection reads before passing the snapshot to the observer.
			for at := s.AtMS + tc.step; at <= tc.recovery-1000; at += tc.step {
				s.ExitWindow = &domain.ExitWindow{ReadAtMS: at, ElapsedMS: at - s.AtMS}
				s.AtMS = at
				if f := o.Next(); f.ExitWindow != s.ExitWindow || f.Active != &active || f.Delta != nil {
					t.Fatalf("lost independent connection reading at %d: %+v", at, f)
				}
			}
			transfer := domain.NodeTransfer{NodeID: "n", Matched: 1, Moving: 1, Upload: 9}
			s.ExitWindow = &domain.ExitWindow{ReadAtMS: tc.recovery, ElapsedMS: tc.recovery - s.AtMS, Nodes: []domain.NodeTransfer{transfer}}
			s.AtMS = tc.recovery
			s.Traffic = domain.Known(domain.Traffic{UploadBPS: 7, DownloadBPS: 11, UploadTotal: tc.up, DownloadTotal: tc.down})
			f := o.Next()
			if len(s.ExitWindow.Nodes) != 1 || s.ExitWindow.Nodes[0] != transfer {
				t.Fatal("observer changed the collector's transfer")
			}
			if len(f.Window) != tc.wantPoints || f.Window[len(f.Window)-1] != (Point{s.AtMS, s.Traffic.Value}) {
				t.Errorf("recovery history has %d points, want %d ending at current reading", len(f.Window), tc.wantPoints)
			}
			wantExit := s.ExitWindow
			if tc.wantPoints == 1 {
				wantExit = nil
			}
			if f.ExitWindow != wantExit || f.Active != &active || f.Traffic != s.Traffic || f.Delta != nil || len(f.Switches) != 0 {
				t.Errorf("unexpected recovery frame: exit=%+v active=%+v traffic=%+v delta=%+v changes=%v", f.ExitWindow, f.Active, f.Traffic, f.Delta, f.Switches)
			}
			s.AtMS += 2000
			s.ExitWindow = &domain.ExitWindow{ReadAtMS: s.AtMS, ElapsedMS: 2000}
			s.Traffic = domain.Known(domain.Traffic{UploadTotal: tc.up + 3, DownloadTotal: tc.down + 5})
			if next := o.Next(); next.ExitWindow != s.ExitWindow || next.Delta == nil || *next.Delta != (domain.Delta{FromMS: tc.recovery, Upload: 3, Download: 5}) {
				t.Fatalf("next adjacent pair: exit=%+v delta=%+v", next.ExitWindow, next.Delta)
			}
		})
	}
}

func TestExitWindowRequiresContinuousFrames(t *testing.T) {
	for _, tc := range []struct {
		name string
		at   int64
		boot string
	}{
		{"boot changed", 3000, "new"},
		{"repeated clock", 1000, "boot"},
		{"clock reversal", 999, "boot"},
		{"stale", 7001, "boot"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := sample(1000, "boot", "home", 100)
			s.ExitWindow = &domain.ExitWindow{ReadAtMS: 1000, ElapsedMS: 500}
			o := Observer{Read: func() domain.Snapshot { return s }}
			if f := o.Next(); f.ExitWindow != nil {
				t.Error("first output carried a previous interval")
			}
			s.AtMS, s.BootID = tc.at, tc.boot
			if f := o.Next(); f.ExitWindow != nil || len(f.Window) != 1 {
				t.Errorf("joined discontinuous frames: exit=%+v points=%d", f.ExitWindow, len(f.Window))
			}
			s.Controller = domain.Reading[string]{State: domain.Unavailable}
			if f := o.Next(); f.ExitWindow != nil || len(f.Window) != 0 {
				t.Error("unavailable controller carried history")
			}
			s.Controller = domain.Known("v1.19.35")
			s.AtMS += 2000
			if f := o.Next(); f.ExitWindow != nil || len(f.Window) != 1 {
				t.Error("joined frames across controller interruption")
			}
		})
	}
}
