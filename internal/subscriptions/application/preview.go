package application

import (
	"errors"
	"slices"
	"strings"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/domain"
)

type SourceCatalog struct {
	Source   domain.SourceID
	Revision uint64
	Nodes    []domain.NodeID
}

type PoolSnapshot struct {
	MembershipRevision uint64
	SourceRevisions    map[domain.SourceID]uint64
}

type PoolRef struct {
	ID                 string
	MembershipRevision uint64
}

type SubscriptionPreview struct {
	Source                          domain.SourceID
	BaseRevision, CandidateRevision uint64
	CandidateSHA256                 [32]byte
	Added, Removed, Unchanged       []domain.NodeID
	AffectedPools                   []PoolRef
}

var (
	ErrUnavailableCatalog = errors.New("candidate catalog unavailable")
	ErrEmptyCatalog       = errors.New("empty catalog")
	ErrAmbiguousNode      = errors.New("missing or duplicate node identity")
	ErrStaleRevision      = errors.New("source revision mismatch")
	errInvalidPool        = errors.New("invalid pool snapshot")
)

// PreviewSubscription compares catalogs of one source. A nil current catalog denotes
// a new source. A nil candidate denotes an unsuccessful acquisition.
func PreviewSubscription(source domain.SourceID, base uint64, current, candidate *SourceCatalog, pools map[string]PoolSnapshot) (SubscriptionPreview, error) {
	if candidate == nil {
		return SubscriptionPreview{}, ErrUnavailableCatalog
	}
	if source == "" || candidate.Source != source || (current != nil && current.Source != source) {
		return SubscriptionPreview{}, errors.New("catalog source mismatch")
	}
	if candidate.Revision <= base {
		return SubscriptionPreview{}, ErrStaleRevision
	}
	var oldNodes []domain.NodeID
	var oldIDs map[domain.NodeID]bool
	if current == nil {
		if base != 0 {
			return SubscriptionPreview{}, ErrStaleRevision
		}
	} else {
		if base == 0 || current.Revision != base {
			return SubscriptionPreview{}, ErrStaleRevision
		}
		oldNodes = current.Nodes
		var err error
		oldIDs, err = indexNodes(oldNodes)
		if err != nil {
			return SubscriptionPreview{}, err
		}
	}
	newIDs, err := indexNodes(candidate.Nodes)
	if err != nil {
		return SubscriptionPreview{}, err
	}
	affected, err := affectedPools(source, base, pools)
	if err != nil {
		return SubscriptionPreview{}, err
	}
	preview := SubscriptionPreview{Source: source, BaseRevision: base, CandidateRevision: candidate.Revision, AffectedPools: affected}
	for _, node := range candidate.Nodes {
		if oldIDs[node] {
			preview.Unchanged = append(preview.Unchanged, node)
		} else {
			preview.Added = append(preview.Added, node)
		}
	}
	for _, node := range oldNodes {
		if !newIDs[node] {
			preview.Removed = append(preview.Removed, node)
		}
	}
	return preview, nil
}

func indexNodes(nodes []domain.NodeID) (map[domain.NodeID]bool, error) {
	if len(nodes) == 0 {
		return nil, ErrEmptyCatalog
	}
	ids := make(map[domain.NodeID]bool, len(nodes))
	for _, node := range nodes {
		if node == "" || ids[node] {
			return nil, ErrAmbiguousNode
		}
		ids[node] = true
	}
	return ids, nil
}

func affectedPools(source domain.SourceID, base uint64, pools map[string]PoolSnapshot) ([]PoolRef, error) {
	var affected []PoolRef
	for id, pool := range pools {
		if id == "" || pool.MembershipRevision == 0 || len(pool.SourceRevisions) == 0 {
			return nil, errInvalidPool
		}
		for member, revision := range pool.SourceRevisions {
			if member == "" || revision == 0 || (member == source && revision != base) {
				return nil, errInvalidPool
			}
		}
		if _, selected := pool.SourceRevisions[source]; selected {
			affected = append(affected, PoolRef{id, pool.MembershipRevision})
		}
	}
	slices.SortFunc(affected, func(a, b PoolRef) int { return strings.Compare(a.ID, b.ID) })
	return affected, nil
}
