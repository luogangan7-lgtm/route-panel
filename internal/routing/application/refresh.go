package application

import (
	"slices"

	"github.com/luogangan7-lgtm/route-panel/internal/routing/domain"
)

// RefreshChoice is the user's selection for one checked rule source.
type RefreshChoice struct {
	BaseVersion uint64
	Position    int
	Target      domain.Target
	NoResolve   bool
}

// RefreshPreview contains approved binding metadata only. The approval digest
// identifies the trusted source approval and the pool snapshot used for the plan.
type RefreshPreview struct {
	order     domain.PolicyPreview
	approval  [32]byte
	position  int
	protected int
	changed   bool
}

func (p RefreshPreview) View() domain.PolicyPreview { return p.order }
func (p RefreshPreview) Changed() bool              { return p.changed }

func PlanRefresh(policy domain.PolicyRevision, choice RefreshChoice, checked domain.Binding, approval [32]byte) (RefreshPreview, error) {
	checked.Target, checked.NoResolve = choice.Target, choice.NoResolve
	order, err := policy.PreviewGroup(choice.BaseVersion, choice.Position, checked)
	if err != nil {
		return RefreshPreview{}, err
	}
	previous := policy.Rules[choice.Position-1]
	return RefreshPreview{
		order: order, approval: approval, position: choice.Position, protected: len(policy.ProtectedPrefix),
		changed: previous.ID != checked.ID || previous.Digest != checked.Digest,
	}, nil
}

// Matches compares two independently planned snapshots, including ordered bindings.
func (p RefreshPreview) Matches(current RefreshPreview) bool {
	return p.position != 0 && p.position == current.position && p.approval == current.approval &&
		p.protected == current.protected && p.order.BaseVersion() == current.order.BaseVersion() &&
		slices.Equal(p.order.Before(), current.order.Before()) &&
		slices.Equal(p.order.After(), current.order.After())
}
