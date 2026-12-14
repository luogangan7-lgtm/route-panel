package domain

import "errors"

type SourceID string
type NodeID string
type NodeRef struct {
	Source SourceID
	Node   NodeID
}

// ResolvePool expands a proposed membership from one eligible catalog snapshot.
func ResolvePool(selected []SourceID, catalog map[SourceID][]NodeID) ([]NodeRef, error) {
	if len(selected) == 0 {
		return nil, errors.New("pool needs a source")
	}
	var result []NodeRef
	seen := make(map[NodeRef]bool)
	for _, source := range selected {
		nodes := catalog[source]
		if source == "" || len(nodes) == 0 {
			return nil, errors.New("missing or empty source")
		}
		for _, node := range nodes {
			ref := NodeRef{source, node}
			if node == "" || seen[ref] {
				return nil, errors.New("invalid or duplicate member")
			}
			seen[ref] = true
			result = append(result, ref)
		}
	}
	return result, nil
}
