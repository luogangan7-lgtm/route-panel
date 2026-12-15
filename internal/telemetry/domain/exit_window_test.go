package domain

import (
	"math"
	"slices"
	"testing"
)

func TestCompareExits(t *testing.T) {
	previous := []ConnectionCounter{
		{"idle", "s", "", "config", 0, 0},
		{"up", "s", "a", "a/shared", 10, 20},
		{"down", "s", "a", "a/shared", 30, 40},
		{"both", "s", "b", "b/shared", 50, 60},
		{"closed", "s", "a", "a/shared", 0, 0},
		{"reused", "s", "a", "a/shared", 0, 0},
		{"rerouted", "s", "a", "a/shared", 0, 0},
		{"provider", "s", "a", "a/shared", 0, 0},
		{"up-reset", "s", "a", "a/shared", 2, 2},
		{"down-reset", "s", "a", "a/shared", 2, 2},
	}
	current := []ConnectionCounter{
		{"idle", "s", "", "config", 0, 0},
		{"both", "s", "b", "b/shared", 53, 66},
		{"up", "s", "a", "a/shared", 12, 20},
		{"down", "s", "a", "a/shared", 30, 47},
		{"new", "s", "a", "a/shared", 100, 100},
		{"reused", "later", "a", "a/shared", 100, 100},
		{"rerouted", "s", "a", "a/other", 100, 100},
		{"provider", "s", "b", "a/shared", 100, 100},
		{"up-reset", "s", "a", "a/shared", 1, 3},
		{"down-reset", "s", "a", "a/shared", 3, 1},
	}
	got := CompareExits(previous, current, len(previous)+1, 2000)
	want := []NodeTransfer{
		{NodeID: "a/shared", Matched: 2, Moving: 2, Upload: 2, Download: 7},
		{NodeID: "b/shared", Matched: 1, Moving: 1, Upload: 3, Download: 6},
		{NodeID: "config", Matched: 1},
	}
	if got == nil || got.ElapsedMS != 2000 || got.PreviousUnmatched != 7 || !slices.Equal(got.Nodes, want) {
		t.Fatalf("got %+v, want 2000 ms, 7 unmatched, nodes %+v", got, want)
	}
}

func TestCompareExitsWindowBounds(t *testing.T) {
	for _, elapsed := range []int64{-1, 0, 6001} {
		if got := CompareExits(nil, nil, 0, elapsed); got != nil {
			t.Errorf("%d ms: got %+v, want no window", elapsed, got)
		}
	}
	for _, elapsed := range []int64{1, 6000} {
		got := CompareExits(nil, nil, 3, elapsed)
		if got == nil || got.ElapsedMS != elapsed || got.PreviousUnmatched != 3 || got.Nodes == nil || len(got.Nodes) != 0 {
			t.Errorf("%d ms: got %+v, want 3 unmatched and empty nodes", elapsed, got)
		}
	}
}

func TestCompareExitsOverflow(t *testing.T) {
	previous := []ConnectionCounter{
		{"first", "s", "", "n", 0, 0},
		{"second", "s", "", "n", 0, 0},
	}
	current := slices.Clone(previous)
	current[0].Upload, current[0].Download = math.MaxUint64-1, math.MaxUint64-1
	current[1].Upload, current[1].Download = 1, 1
	got := CompareExits(previous, current, 2, 1)
	want := NodeTransfer{NodeID: "n", Matched: 2, Moving: 2, Upload: math.MaxUint64, Download: math.MaxUint64}
	if got == nil || len(got.Nodes) != 1 || got.Nodes[0] != want {
		t.Fatalf("exact maximum: got %+v, want %+v", got, want)
	}
	current[1].Upload = 2
	if got := CompareExits(previous, current, 2, 1); got != nil {
		t.Errorf("upload overflow: got %+v, want no window", got)
	}
	current[1].Upload, current[1].Download = 1, 2
	if got := CompareExits(previous, current, 2, 1); got != nil {
		t.Errorf("download overflow: got %+v, want no window", got)
	}
}
