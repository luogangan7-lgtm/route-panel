package application

import (
	"errors"
	"slices"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/domain"
)

// MembershipState is one trusted read of pools, currently authorized and usable
// sources, and their catalogs. Confirmation requires a fresh read.
type MembershipState struct {
	Pools    map[string]PoolSnapshot
	Eligible map[domain.SourceID]bool
	Catalogs map[domain.SourceID]SourceCatalog
}

type SourceRevision struct {
	Source   domain.SourceID
	Revision uint64
}

type MembershipPreview struct {
	Pool       PoolRef
	Sources    []SourceRevision
	Candidates []domain.NodeRef
}

type MembershipPlan struct {
	previous []domain.SourceID
	preview  MembershipPreview
}

func PlanPoolMembership(target PoolRef, state MembershipState, selected []domain.SourceID) (MembershipPlan, error) {
	pool, ok := state.Pools[target.ID]
	if !ok || target.ID == "" || len(pool.SourceRevisions) == 0 {
		return MembershipPlan{}, errInvalidPool
	}
	if target.MembershipRevision == 0 || pool.MembershipRevision != target.MembershipRevision {
		return MembershipPlan{}, ErrStaleRevision
	}
	var previous []domain.SourceID
	for source, revision := range pool.SourceRevisions {
		if source == "" || revision == 0 {
			return MembershipPlan{}, errInvalidPool
		}
		previous = append(previous, source)
	}
	slices.Sort(previous)

	preview := MembershipPreview{Pool: target}
	nodes := make(map[domain.SourceID][]domain.NodeID, len(selected))
	for _, source := range selected {
		if !state.Eligible[source] {
			return MembershipPlan{}, errors.New("source is not eligible for this pool")
		}
		catalog, ok := state.Catalogs[source]
		if !ok || catalog.Source != source {
			return MembershipPlan{}, ErrUnavailableCatalog
		}
		base, existing := pool.SourceRevisions[source]
		if catalog.Revision == 0 || (existing && base != catalog.Revision) {
			return MembershipPlan{}, ErrStaleRevision
		}
		preview.Sources = append(preview.Sources, SourceRevision{source, catalog.Revision})
		nodes[source] = catalog.Nodes
	}
	candidates, err := domain.ResolvePool(selected, nodes)
	if err != nil {
		return MembershipPlan{}, err
	}
	preview.Candidates = candidates
	return MembershipPlan{previous, preview}, nil
}

func (plan MembershipPlan) View() MembershipPreview {
	return MembershipPreview{
		Pool:       plan.preview.Pool,
		Sources:    slices.Clone(plan.preview.Sources),
		Candidates: slices.Clone(plan.preview.Candidates),
	}
}

func (plan MembershipPlan) Confirm(state MembershipState) (MembershipPreview, error) {
	selected := make([]domain.SourceID, len(plan.preview.Sources))
	for i, source := range plan.preview.Sources {
		selected[i] = source.Source
	}
	current, err := PlanPoolMembership(plan.preview.Pool, state, selected)
	if err != nil {
		return MembershipPreview{}, err
	}
	if !slices.Equal(plan.previous, current.previous) ||
		!slices.Equal(plan.preview.Sources, current.preview.Sources) ||
		!slices.Equal(plan.preview.Candidates, current.preview.Candidates) {
		return MembershipPreview{}, ErrStaleRevision
	}
	return current.preview, nil
}
