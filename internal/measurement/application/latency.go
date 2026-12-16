package application

import (
	"slices"
	"strings"
)

type LatencyConditions struct {
	ExecutionPoint string
	TargetID       string
	Handshake      string
	TestProfileID  string
	PathContextID  string
}

type LatencyWindow struct {
	Conditions     LatencyConditions
	StartUnixMilli int64
	EndUnixMilli   int64
}

type LatencyNode struct {
	SourceID string
	NodeID   string
}

type LatencyOutcome string

const (
	LatencyMeasured   LatencyOutcome = "measured"
	LatencyTimeout    LatencyOutcome = "timeout"
	LatencyUnmeasured LatencyOutcome = "unmeasured"
	LatencyUnknown    LatencyOutcome = "unknown"
)

type LatencyObservation struct {
	Node              LatencyNode
	Conditions        LatencyConditions
	PathVerified      bool
	ObservedUnixMilli int64
	Outcome           LatencyOutcome
	Milliseconds      int64
}

type LatencyComparison struct {
	Ranked       []LatencyObservation
	Timeouts     []LatencyObservation
	Unmeasured   []LatencyObservation
	Incomparable []LatencyObservation
}

func validLatencyIDs(ids ...string) bool {
	for _, id := range ids {
		if id == "" || strings.TrimSpace(id) != id {
			return false
		}
	}
	return true
}

// CompareLatency compares authorized, redacted observations within a caller-supplied window.
func CompareLatency(window LatencyWindow, observations []LatencyObservation) LatencyComparison {
	var result LatencyComparison
	c := window.Conditions
	if window.StartUnixMilli <= 0 || window.EndUnixMilli < window.StartUnixMilli ||
		!validLatencyIDs(c.ExecutionPoint, c.TargetID, c.Handshake, c.TestProfileID, c.PathContextID) {
		result.Incomparable = slices.Clone(observations)
		return result
	}

	counts := make(map[LatencyNode]int)
	for _, obs := range observations {
		counts[obs.Node]++
	}
	for _, obs := range observations {
		switch {
		case counts[obs.Node] != 1 || !validLatencyIDs(obs.Node.SourceID, obs.Node.NodeID) ||
			!obs.PathVerified || obs.Conditions != c ||
			obs.ObservedUnixMilli < window.StartUnixMilli || obs.ObservedUnixMilli > window.EndUnixMilli:
			result.Incomparable = append(result.Incomparable, obs)
		case obs.Outcome == LatencyMeasured && obs.Milliseconds > 0:
			result.Ranked = append(result.Ranked, obs)
		case obs.Outcome == LatencyTimeout && obs.Milliseconds == 0:
			result.Timeouts = append(result.Timeouts, obs)
		case obs.Outcome == LatencyUnmeasured && obs.Milliseconds == 0:
			result.Unmeasured = append(result.Unmeasured, obs)
		default:
			result.Incomparable = append(result.Incomparable, obs)
		}
	}

	slices.SortFunc(result.Ranked, func(a, b LatencyObservation) int {
		if a.Milliseconds < b.Milliseconds {
			return -1
		}
		if a.Milliseconds > b.Milliseconds {
			return 1
		}
		if bySource := strings.Compare(a.Node.SourceID, b.Node.SourceID); bySource != 0 {
			return bySource
		}
		return strings.Compare(a.Node.NodeID, b.Node.NodeID)
	})
	return result
}
