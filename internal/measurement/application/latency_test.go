package application

import (
	"slices"
	"testing"
)

var testWindow = LatencyWindow{
	Conditions: LatencyConditions{
		ExecutionPoint: "runner", TargetID: "target", Handshake: "handshake",
		TestProfileID: "profile", PathContextID: "path",
	},
	StartUnixMilli: 1000, EndUnixMilli: 1100,
}

func sample(source, node string, ms int64) LatencyObservation {
	return LatencyObservation{
		Node: LatencyNode{SourceID: source, NodeID: node}, Conditions: testWindow.Conditions,
		PathVerified: true, ObservedUnixMilli: testWindow.StartUnixMilli, Outcome: LatencyMeasured, Milliseconds: ms,
	}
}

func TestCompareLatencyRanksComparableNodes(t *testing.T) {
	fast := sample("b", "z", 1)
	first := sample("a", "x", 2)
	second := sample("a", "y", 2)
	third := sample("b", "x", 2)
	third.ObservedUnixMilli = testWindow.EndUnixMilli
	input := []LatencyObservation{third, second, first, fast}
	saved := slices.Clone(input)
	want := []LatencyObservation{fast, first, second, third}

	for range 2 {
		before := slices.Clone(input)
		result := CompareLatency(testWindow, input)
		if !slices.Equal(result.Ranked, want) || len(result.Incomparable)+len(result.Timeouts)+len(result.Unmeasured) != 0 {
			t.Fatalf("unexpected comparison: %+v", result)
		}
		if !slices.Equal(input, before) {
			t.Fatal("comparison reordered or modified input")
		}
		result.Ranked[0].Milliseconds++
		if !slices.Equal(input, before) {
			t.Fatal("result aliases input")
		}
		slices.Reverse(input)
	}
	if !slices.Equal(input, saved) {
		t.Fatal("input changed")
	}
}

func TestCompareLatencyKeepsOutcomesSeparate(t *testing.T) {
	timeout := sample("a", "x", 0)
	timeout.Outcome = LatencyTimeout
	unmeasured := sample("a", "y", 0)
	unmeasured.Outcome = LatencyUnmeasured
	result := CompareLatency(testWindow, []LatencyObservation{timeout, unmeasured})
	if len(result.Ranked)+len(result.Incomparable) != 0 ||
		!slices.Equal(result.Timeouts, []LatencyObservation{timeout}) ||
		!slices.Equal(result.Unmeasured, []LatencyObservation{unmeasured}) {
		t.Fatalf("unexpected outcomes: %+v", result)
	}
}

func TestCompareLatencyExcludesRepeatedIdentity(t *testing.T) {
	first := sample("a", "x", 3)
	faster := first
	faster.Milliseconds--
	faster.ObservedUnixMilli++
	unique := sample("b", "x", 4)
	for _, repeated := range []LatencyObservation{first, faster} {
		result := CompareLatency(testWindow, []LatencyObservation{first, unique, repeated})
		if !slices.Equal(result.Ranked, []LatencyObservation{unique}) ||
			!slices.Equal(result.Incomparable, []LatencyObservation{first, repeated}) {
			t.Fatalf("duplicate produced a speed ranking: ranked=%v incomparable=%v", result.Ranked, result.Incomparable)
		}
	}
}

func TestCompareLatencyRequiresCompleteEvidence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*LatencyWindow, *LatencyObservation)
	}{
		{"source missing", func(_ *LatencyWindow, s *LatencyObservation) { s.Node.SourceID = "" }},
		{"node blank", func(_ *LatencyWindow, s *LatencyObservation) { s.Node.NodeID = " " }},
		{"execution point", func(_ *LatencyWindow, s *LatencyObservation) { s.Conditions.ExecutionPoint = "elsewhere" }},
		{"target", func(_ *LatencyWindow, s *LatencyObservation) { s.Conditions.TargetID = "other" }},
		{"handshake", func(_ *LatencyWindow, s *LatencyObservation) { s.Conditions.Handshake = "other" }},
		{"test profile", func(_ *LatencyWindow, s *LatencyObservation) { s.Conditions.TestProfileID = "other" }},
		{"path context", func(_ *LatencyWindow, s *LatencyObservation) { s.Conditions.PathContextID = "other" }},
		{"equal but missing conditions", func(w *LatencyWindow, s *LatencyObservation) {
			w.Conditions.TestProfileID = ""
			s.Conditions = w.Conditions
		}},
		{"unverified path", func(_ *LatencyWindow, s *LatencyObservation) { s.PathVerified = false }},
		{"missing observation time", func(_ *LatencyWindow, s *LatencyObservation) { s.ObservedUnixMilli = 0 }},
		{"before start", func(w *LatencyWindow, s *LatencyObservation) { s.ObservedUnixMilli = w.StartUnixMilli - 1 }},
		{"after end", func(w *LatencyWindow, s *LatencyObservation) { s.ObservedUnixMilli = w.EndUnixMilli + 1 }},
		{"missing start", func(w *LatencyWindow, _ *LatencyObservation) { w.StartUnixMilli = 0 }},
		{"reversed window", func(w *LatencyWindow, _ *LatencyObservation) { w.EndUnixMilli = w.StartUnixMilli - 1 }},
		{"missing duration", func(_ *LatencyWindow, s *LatencyObservation) { s.Milliseconds = 0 }},
		{"negative duration", func(_ *LatencyWindow, s *LatencyObservation) { s.Milliseconds = -1 }},
		{"unspecified outcome", func(_ *LatencyWindow, s *LatencyObservation) { s.Outcome = "" }},
		{"timeout with duration", func(_ *LatencyWindow, s *LatencyObservation) { s.Outcome = LatencyTimeout }},
		{"unmeasured with duration", func(_ *LatencyWindow, s *LatencyObservation) { s.Outcome = LatencyUnmeasured }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			window := testWindow
			obs := sample("a", "x", 1)
			tc.change(&window, &obs)
			result := CompareLatency(window, []LatencyObservation{obs})
			if len(result.Ranked)+len(result.Timeouts)+len(result.Unmeasured) != 0 ||
				!slices.Equal(result.Incomparable, []LatencyObservation{obs}) {
				t.Fatalf("insufficient evidence accepted: %+v", result)
			}
		})
	}
}
