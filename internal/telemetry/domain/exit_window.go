package domain

import (
	"math"
	"slices"
	"strings"
)

func CompareExits(previous, current []ConnectionCounter, previousProxy int, elapsedMS int64) *ExitWindow {
	if elapsedMS <= 0 || elapsedMS > 6000 {
		return nil
	}
	previousByID := make(map[string]ConnectionCounter, len(previous))
	for _, c := range previous {
		previousByID[c.ID] = c
	}
	byNode := make(map[string]NodeTransfer)
	unmatched := previousProxy
	for _, c := range current {
		old, ok := previousByID[c.ID]
		if !ok || old.Start != c.Start || old.ProviderID != c.ProviderID || old.NodeID != c.NodeID {
			continue
		}
		if c.Upload < old.Upload || c.Download < old.Download {
			continue
		}
		upload, download := c.Upload-old.Upload, c.Download-old.Download
		node := byNode[c.NodeID]
		if upload > math.MaxUint64-node.Upload || download > math.MaxUint64-node.Download {
			return nil
		}
		node.NodeID = c.NodeID
		node.Matched++
		if upload != 0 || download != 0 {
			node.Moving++
		}
		node.Upload += upload
		node.Download += download
		byNode[c.NodeID] = node
		unmatched--
	}
	nodes := make([]NodeTransfer, 0, len(byNode))
	for _, node := range byNode {
		nodes = append(nodes, node)
	}
	slices.SortFunc(nodes, func(a, b NodeTransfer) int {
		return strings.Compare(a.NodeID, b.NodeID)
	})
	return &ExitWindow{ElapsedMS: elapsedMS, PreviousUnmatched: unmatched, Nodes: nodes}
}
