package application

import (
	"errors"
	"slices"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/domain"
)

func TestPreviewRefresh(t *testing.T) {
	old := SourceCatalog{"s2", 5, []domain.NodeID{"n6", "n2", "n1", "n3"}}
	next := SourceCatalog{"s2", 8, []domain.NodeID{"n5", "n3", "n4", "n2"}}
	pools := map[string]PoolSnapshot{
		"p3": {4, map[domain.SourceID]uint64{"s2": 5}},
		"p1": {7, map[domain.SourceID]uint64{"s1": 2, "s2": 5}},
		"p2": {1, map[domain.SourceID]uint64{"s1": 2}},
	}
	for range 3 {
		got, err := PreviewSubscription("s2", 5, &old, &next, pools)
		if err != nil {
			t.Fatal(err)
		}
		if got.Source != "s2" || got.BaseRevision != 5 || got.CandidateRevision != 8 ||
			!slices.Equal(got.Added, []domain.NodeID{"n5", "n4"}) ||
			!slices.Equal(got.Removed, []domain.NodeID{"n6", "n1"}) ||
			!slices.Equal(got.Unchanged, []domain.NodeID{"n3", "n2"}) ||
			!slices.Equal(got.AffectedPools, []PoolRef{{"p1", 7}, {"p3", 4}}) {
			t.Fatalf("wrong preview: %+v", got)
		}
		got.Added[0], got.Removed[0], got.Unchanged[0] = "other", "other", "other"
	}
	if !slices.Equal(old.Nodes, []domain.NodeID{"n6", "n2", "n1", "n3"}) ||
		!slices.Equal(next.Nodes, []domain.NodeID{"n5", "n3", "n4", "n2"}) ||
		pools["p1"].SourceRevisions["s1"] != 2 || pools["p1"].SourceRevisions["s2"] != 5 {
		t.Fatal("preview modified the inputs")
	}
}

func TestPreviewNewSourceStaysOutsideExistingPool(t *testing.T) {
	old := SourceCatalog{"s1", 2, []domain.NodeID{"n1"}}
	pools := map[string]PoolSnapshot{"p1": {4, map[domain.SourceID]uint64{"s1": 2, "s2": 5}}}
	next := SourceCatalog{"s1", 3, []domain.NodeID{"n1"}}
	refresh, err := PreviewSubscription("s1", 2, &old, &next, pools)
	if err != nil || !slices.Equal(refresh.Unchanged, old.Nodes) || !slices.Equal(refresh.AffectedPools, []PoolRef{{"p1", 4}}) {
		t.Fatalf("identical nodes but new source revision: %+v, %v", refresh, err)
	}
	third := SourceCatalog{"s3", 1, []domain.NodeID{"n1"}}
	add, err := PreviewSubscription("s3", 0, nil, &third, pools)
	if err != nil || add.Source != "s3" || add.BaseRevision != 0 || add.CandidateRevision != 1 ||
		!slices.Equal(add.Added, third.Nodes) || len(add.Removed)+len(add.Unchanged)+len(add.AffectedPools) != 0 {
		t.Fatalf("source-local ID on new source: %+v, %v", add, err)
	}
	if len(pools["p1"].SourceRevisions) != 2 {
		t.Fatal("added an unselected source to the existing pool")
	}
}

func TestPreviewRejectsUnusableCatalogOrSnapshot(t *testing.T) {
	old := &SourceCatalog{"s1", 2, []domain.NodeID{"n2"}}
	next := &SourceCatalog{"s1", 3, []domain.NodeID{"n3"}}
	duplicate := &SourceCatalog{"s1", 3, []domain.NodeID{"n1", "n1"}}
	for _, tc := range []struct {
		name      string
		source    domain.SourceID
		base      uint64
		old, next *SourceCatalog
		want      error
	}{
		{"failed acquisition", "s1", 2, old, nil, ErrUnavailableCatalog},
		{"empty candidate", "s1", 2, old, &SourceCatalog{"s1", 3, nil}, ErrEmptyCatalog},
		{"empty current", "s1", 2, &SourceCatalog{"s1", 2, nil}, next, ErrEmptyCatalog},
		{"ambiguous candidate", "s1", 2, old, duplicate, ErrAmbiguousNode},
		{"ambiguous current", "s1", 3, duplicate, &SourceCatalog{"s1", 4, next.Nodes}, ErrAmbiguousNode},
		{"missing node identity", "s1", 2, old, &SourceCatalog{"s1", 3, []domain.NodeID{""}}, ErrAmbiguousNode},
		{"missing source", "", 0, nil, next, nil},
		{"foreign candidate", "s2", 0, nil, next, nil},
		{"foreign baseline", "s2", 2, old, &SourceCatalog{"s2", 3, next.Nodes}, nil},
		{"stale baseline", "s1", 1, old, next, ErrStaleRevision},
		{"existing source on creation", "s1", 0, old, next, ErrStaleRevision},
		{"absent source on refresh", "s1", 2, nil, next, ErrStaleRevision},
		{"zero current revision", "s1", 0, &SourceCatalog{"s1", 0, old.Nodes}, next, ErrStaleRevision},
		{"zero initial revision", "s1", 0, nil, &SourceCatalog{"s1", 0, next.Nodes}, ErrStaleRevision},
		{"replayed candidate", "s1", 2, old, old, ErrStaleRevision},
		{"older candidate", "s1", 2, old, &SourceCatalog{"s1", 1, next.Nodes}, ErrStaleRevision},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := PreviewSubscription(tc.source, tc.base, tc.old, tc.next, nil)
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("unexpected error %v; want rejection %v", err, tc.want)
			}
			assertNoPreview(t, got)
		})
	}
}

func TestPreviewRejectsInvalidPoolSnapshots(t *testing.T) {
	old := SourceCatalog{"s1", 2, []domain.NodeID{"n1"}}
	next := SourceCatalog{"s1", 3, []domain.NodeID{"n2"}}
	for _, pools := range []map[string]PoolSnapshot{
		{"": {1, map[domain.SourceID]uint64{"s1": 2}}},
		{"p": {0, map[domain.SourceID]uint64{"s1": 2}}},
		{"p": {1, nil}},
		{"p": {1, map[domain.SourceID]uint64{"": 2}}},
		{"p": {1, map[domain.SourceID]uint64{"s2": 0}}},
		{"p": {1, map[domain.SourceID]uint64{"s1": 1}}},
	} {
		got, err := PreviewSubscription("s1", 2, &old, &next, pools)
		if err == nil {
			t.Fatalf("accepted malformed or stale pool: %v", pools)
		}
		assertNoPreview(t, got)
	}
	pools := map[string]PoolSnapshot{"p": {1, map[domain.SourceID]uint64{"s1": 2}}}
	got, err := PreviewSubscription("s1", 0, nil, &next, pools)
	if err == nil {
		t.Fatal("new source already referenced by a pool")
	}
	assertNoPreview(t, got)
}

func assertNoPreview(t *testing.T, got SubscriptionPreview) {
	t.Helper()
	if got.Source != "" || got.BaseRevision != 0 || got.CandidateRevision != 0 ||
		len(got.Added)+len(got.Removed)+len(got.Unchanged)+len(got.AffectedPools) != 0 {
		t.Fatalf("rejection returned a partial preview: %+v", got)
	}
}
