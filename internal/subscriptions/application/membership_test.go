package application

import (
	"slices"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/domain"
)

func membershipState() MembershipState {
	return MembershipState{
		Pools: map[string]PoolSnapshot{
			"default": {6, map[domain.SourceID]uint64{"home": 2, "travel": 11}},
			"trip":    {6, map[domain.SourceID]uint64{"travel": 11}},
		},
		Eligible: map[domain.SourceID]bool{"home": true, "travel": true},
		Catalogs: map[domain.SourceID]SourceCatalog{
			"home":   {"home", 2, []domain.NodeID{"sg02", "jp01", "hk01", "us01"}},
			"travel": {"travel", 11, []domain.NodeID{"jp01", "uk01", "us02"}},
		},
	}
}

func TestMembershipSelection(t *testing.T) {
	state := membershipState()
	target := PoolRef{"default", 6}
	travel := []domain.SourceID{"travel"}
	both := []domain.SourceID{"home", "travel"}
	check := func(target PoolRef, selection []domain.SourceID, size int) MembershipPlan {
		t.Helper()
		plan, err := PlanPoolMembership(target, state, selection)
		if err != nil {
			t.Fatal(err)
		}
		got := plan.View()
		if got.Pool != target || len(got.Candidates) != size || len(got.Sources) != len(selection) {
			t.Fatalf("selection %v: %+v", selection, got)
		}
		var want []domain.NodeRef
		for i, id := range selection {
			catalog := state.Catalogs[id]
			if got.Sources[i] != (SourceRevision{id, catalog.Revision}) {
				t.Fatalf("wrong source version: %+v", got.Sources[i])
			}
			for _, node := range catalog.Nodes {
				want = append(want, domain.NodeRef{Source: id, Node: node})
			}
		}
		confirmed, err := plan.Confirm(state)
		if err != nil || !slices.Equal(got.Candidates, want) || !slices.Equal(confirmed.Candidates, want) ||
			confirmed.Pool != target || !slices.Equal(confirmed.Sources, got.Sources) {
			t.Fatalf("preview %+v, confirmation %+v, want %v: %v", got, confirmed, want, err)
		}
		return plan
	}

	check(PoolRef{"trip", 6}, travel, 3)
	original := check(target, both, 7)
	state.Catalogs["reserve"] = SourceCatalog{"reserve", 1, []domain.NodeID{"jp01", "sg03"}}
	state.Eligible["reserve"] = true
	confirmed, err := original.Confirm(state)
	if err != nil || len(confirmed.Candidates) != 7 {
		t.Fatalf("new source changed existing preview: %+v %v", confirmed, err)
	}
	check(target, both, 7)
	check(target, []domain.SourceID{"reserve", "travel", "home"}, 9)
	if len(state.Pools["default"].SourceRevisions) != 2 || len(state.Pools["trip"].SourceRevisions) != 1 {
		t.Fatal("preview or confirmation changed a pool")
	}
}

func TestMembershipConfirmRechecksOriginalPreview(t *testing.T) {
	target := PoolRef{"default", 6}
	for _, tc := range []struct {
		name   string
		change func(MembershipState)
	}{
		{"target gone, same revision on other pool", func(s MembershipState) { delete(s.Pools, "default") }},
		{"membership revision", func(s MembershipState) { s.Pools["default"] = PoolSnapshot{7, s.Pools["default"].SourceRevisions} }},
		{"changed membership at same revision", func(s MembershipState) { delete(s.Pools["default"].SourceRevisions, "home") }},
		{"authorization revoked", func(s MembershipState) { delete(s.Eligible, "travel") }},
		{"source no longer eligible", func(s MembershipState) { s.Eligible["travel"] = false }},
		{"selected catalog gone", func(s MembershipState) { delete(s.Catalogs, "travel") }},
		{"pool source revision alone", func(s MembershipState) { s.Pools["default"].SourceRevisions["travel"]++ }},
		{"catalog and pool source revision", func(s MembershipState) {
			s.Pools["default"].SourceRevisions["travel"]++
			catalog := s.Catalogs["travel"]
			catalog.Revision++
			s.Catalogs["travel"] = catalog
		}},
		{"candidate at same revision", func(s MembershipState) { s.Catalogs["travel"].Nodes[0] = "replacement" }},
		{"order at same revision", func(s MembershipState) { slices.Reverse(s.Catalogs["travel"].Nodes) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := membershipState()
			plan, err := PlanPoolMembership(target, state, []domain.SourceID{"travel"})
			if err != nil {
				t.Fatal(err)
			}
			tc.change(state)
			got, err := plan.Confirm(state)
			if err == nil || got.Pool != (PoolRef{}) || len(got.Sources)+len(got.Candidates) != 0 {
				t.Fatalf("accepted changed state or exposed partial result: %+v, %v", got, err)
			}
		})
	}
}

func TestMembershipNewlySelectedCatalog(t *testing.T) {
	state := membershipState()
	state.Eligible["reserve"] = true
	state.Catalogs["reserve"] = SourceCatalog{"reserve", 21, []domain.NodeID{"jp01"}}
	plan, err := PlanPoolMembership(PoolRef{"trip", 6}, state, []domain.SourceID{"reserve"})
	if err != nil {
		t.Fatal(err)
	}
	// A removed source's catalog and eligibility are outside the proposed selection.
	delete(state.Eligible, "travel")
	delete(state.Catalogs, "travel")
	state.Pools["trip"].SourceRevisions["travel"]++
	if got, err := plan.Confirm(state); err != nil || !slices.Equal(got.Sources, []SourceRevision{{"reserve", 21}}) {
		t.Fatalf("unselected source invalidated confirmation: %+v %v", got, err)
	}
	state.Catalogs["reserve"] = SourceCatalog{"reserve", 22, []domain.NodeID{"jp01"}}
	if _, err := plan.Confirm(state); err == nil {
		t.Fatal("accepted changed revision of a newly selected source")
	}
}

func TestMembershipDetachesInputsAndViews(t *testing.T) {
	state := membershipState()
	target := PoolRef{"default", 6}
	selected := []domain.SourceID{"travel", "home"}
	plan, err := PlanPoolMembership(target, state, selected)
	if err != nil {
		t.Fatal(err)
	}
	for _, view := range []MembershipPreview{plan.View(), func() MembershipPreview {
		got, err := plan.Confirm(state)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}()} {
		view.Pool.ID = "trip"
		view.Sources[0] = SourceRevision{"reserve", 999}
		view.Candidates[0] = domain.NodeRef{Source: "reserve", Node: "injected"}
	}
	if !slices.Equal(selected, []domain.SourceID{"travel", "home"}) ||
		!slices.Equal(state.Catalogs["travel"].Nodes, []domain.NodeID{"jp01", "uk01", "us02"}) ||
		state.Pools["default"].SourceRevisions["travel"] != 11 {
		t.Fatal("preview changed its inputs")
	}
	selected[0] = "reserve"
	state.Catalogs["travel"].Nodes[0] = "changed"
	delete(state.Pools["default"].SourceRevisions, "home")
	got, err := plan.Confirm(membershipState())
	if err != nil || got.Pool != target || !slices.Equal(got.Sources, []SourceRevision{{"travel", 11}, {"home", 2}}) ||
		len(got.Candidates) != 7 || got.Candidates[0] != (domain.NodeRef{Source: "travel", Node: "jp01"}) {
		t.Fatalf("inputs or returned slices changed the pinned preview: %+v %v", got, err)
	}
}

func TestMembershipRejectsInvalidInputs(t *testing.T) {
	for _, tc := range []struct {
		name     string
		target   PoolRef
		selected []domain.SourceID
		change   func(MembershipState)
	}{
		{"missing pool ID", PoolRef{"", 6}, []domain.SourceID{"travel"}, nil},
		{"unknown pool", PoolRef{"other", 6}, []domain.SourceID{"travel"}, nil},
		{"stale membership", PoolRef{"trip", 5}, []domain.SourceID{"travel"}, nil},
		{"zero membership", PoolRef{"trip", 0}, []domain.SourceID{"travel"}, func(s MembershipState) { s.Pools["trip"] = PoolSnapshot{0, s.Pools["trip"].SourceRevisions} }},
		{"empty snapshot", PoolRef{"trip", 6}, []domain.SourceID{"travel"}, func(s MembershipState) { s.Pools["trip"] = PoolSnapshot{6, nil} }},
		{"malformed reference", PoolRef{"trip", 6}, []domain.SourceID{"travel"}, func(s MembershipState) { s.Pools["trip"].SourceRevisions[""] = 1 }},
		{"zero reference", PoolRef{"trip", 6}, []domain.SourceID{"travel"}, func(s MembershipState) { s.Pools["trip"].SourceRevisions["travel"] = 0 }},
		{"empty selection", PoolRef{"trip", 6}, nil, nil},
		{"empty source ID", PoolRef{"trip", 6}, []domain.SourceID{""}, nil},
		{"duplicate selection", PoolRef{"trip", 6}, []domain.SourceID{"home", "travel", "home"}, nil},
		{"no authorization", PoolRef{"trip", 6}, []domain.SourceID{"travel", "home"}, func(s MembershipState) { delete(s.Eligible, "home") }},
		{"ineligible", PoolRef{"trip", 6}, []domain.SourceID{"travel"}, func(s MembershipState) { s.Eligible["travel"] = false }},
		{"no catalog", PoolRef{"trip", 6}, []domain.SourceID{"home"}, func(s MembershipState) { delete(s.Catalogs, "home") }},
		{"catalog source mismatch", PoolRef{"trip", 6}, []domain.SourceID{"home"}, func(s MembershipState) { s.Catalogs["home"] = s.Catalogs["travel"] }},
		{"zero new revision", PoolRef{"trip", 6}, []domain.SourceID{"home"}, func(s MembershipState) { s.Catalogs["home"] = SourceCatalog{"home", 0, []domain.NodeID{"jp01"}} }},
		{"stale existing reference", PoolRef{"trip", 6}, []domain.SourceID{"travel"}, func(s MembershipState) { s.Pools["trip"].SourceRevisions["travel"] = 10 }},
		{"empty catalog", PoolRef{"trip", 6}, []domain.SourceID{"home"}, func(s MembershipState) { s.Catalogs["home"] = SourceCatalog{"home", 1, nil} }},
		{"ambiguous node", PoolRef{"trip", 6}, []domain.SourceID{"travel"}, func(s MembershipState) { s.Catalogs["travel"].Nodes[1] = "jp01" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := membershipState()
			if tc.change != nil {
				tc.change(state)
			}
			plan, err := PlanPoolMembership(tc.target, state, tc.selected)
			view := plan.View()
			if err == nil || view.Pool != (PoolRef{}) || len(view.Candidates)+len(view.Sources) != 0 {
				t.Fatalf("invalid input returned preview: %+v %v", view, err)
			}
		})
	}
	if _, err := (MembershipPlan{}).Confirm(membershipState()); err == nil {
		t.Fatal("confirmed a zero plan")
	}
}
