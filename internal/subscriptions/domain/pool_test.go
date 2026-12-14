package domain

import (
	"slices"
	"testing"
)

func TestSelectedSourcesOnly(t *testing.T) {
	catalog := map[SourceID][]NodeID{
		"home":   {"sg02", "jp01", "hk01", "us01"},
		"travel": {"jp01", "us02", "uk01"},
		"new":    {"jp02", "sg03"},
	}
	for _, tc := range []struct {
		selected []SourceID
		size     int
	}{
		{[]SourceID{"travel"}, 3},
		{[]SourceID{"home", "travel"}, 7},
		{[]SourceID{"home", "travel", "new"}, 9},
	} {
		nodes, err := ResolvePool(tc.selected, catalog)
		if err != nil || len(nodes) != tc.size {
			t.Fatalf("selection %v: got %v err %v", tc.selected, nodes, err)
		}
		for _, n := range nodes {
			if !slices.Contains(tc.selected, n.Source) {
				t.Fatalf("unselected source %v", n)
			}
		}
		if !slices.Contains(nodes, NodeRef{"travel", "jp01"}) || (tc.size > 3 && !slices.Contains(nodes, NodeRef{"home", "jp01"})) {
			t.Fatalf("same local ID lost origin: %v", nodes)
		}
	}
	before, _ := ResolvePool([]SourceID{"home", "travel"}, catalog)
	catalog["travel"] = []NodeID{"jp03", "uk01"}
	after, err := ResolvePool([]SourceID{"home", "travel"}, catalog)
	if err != nil || len(after) != 6 || !slices.Equal(before[:4], after[:4]) || slices.Contains(after, NodeRef{"travel", "jp01"}) || !slices.Contains(after, NodeRef{"travel", "jp03"}) {
		t.Fatalf("unexpected refresh: %v, %v", after, err)
	}
}

func TestRejectIncompleteMembership(t *testing.T) {
	catalog := map[SourceID][]NodeID{"home": {"a"}, "empty": {}, "duplicate": {"a", "a"}, "invalid": {""}, "": {"x"}}
	for _, ids := range [][]SourceID{nil, {""}, {"home", "home"}, {"home", "unknown"}, {"home", "empty"}, {"duplicate"}, {"invalid"}} {
		if ns, err := ResolvePool(ids, catalog); err == nil || len(ns) != 0 {
			t.Fatalf("accepted invalid selection %v: %v", ids, ns)
		}
	}
}
