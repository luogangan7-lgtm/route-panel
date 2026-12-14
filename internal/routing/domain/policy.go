package domain

import (
	"errors"
	"slices"
)

type Action string

const (
	Direct  Action = "direct"
	Reject  Action = "reject"
	UsePool Action = "pool"
)

type Target struct {
	Action Action
	PoolID string
}

type RuleKind string

const (
	RuleSet RuleKind = "rule-set"
	Local   RuleKind = "local"
	Match   RuleKind = "match"
)

// Binding identifies one verified rule, never its URL or a node display name.
type Binding struct {
	ID             string
	Kind           RuleKind
	Target         Target
	NoResolve      bool
	Format         Format
	Behavior       Behavior
	SourceRevision uint64
	Digest         [32]byte
}

type PolicyRevision struct {
	Version         uint64
	Rules           []Binding
	ProtectedPrefix []Binding
	Pools           map[string]bool
}

type PolicyPreview struct {
	baseVersion   uint64
	before, after []Binding
}

func (p PolicyPreview) BaseVersion() uint64 { return p.baseVersion }
func (p PolicyPreview) Before() []Binding   { return slices.Clone(p.before) }
func (p PolicyPreview) After() []Binding    { return slices.Clone(p.after) }

// PreviewGroup accepts one checked group and its one-based position. A refresh
// may advance the source revision and replace the bytes, never edit the policy.
func (p PolicyRevision) PreviewGroup(expected uint64, position int, group Binding) (PolicyPreview, error) {
	if expected == 0 || p.Version != expected {
		return PolicyPreview{}, errors.New("stale policy")
	}
	n := len(p.ProtectedPrefix)
	if n == 0 || n >= len(p.Rules) || !slices.Equal(p.Rules[:n], p.ProtectedPrefix) || position <= n {
		return PolicyPreview{}, errors.New("protected rules missing or changed")
	}
	if group.Kind != RuleSet || !group.valid(p.Pools) {
		return PolicyPreview{}, errors.New("invalid candidate group or target")
	}
	seen := make(map[string]bool, len(p.Rules))
	groups := 0
	var existing bool
	for i, r := range p.Rules {
		if seen[r.ID] || !r.valid(p.Pools) || (r.Kind == Match) != (i == len(p.Rules)-1) {
			return PolicyPreview{}, errors.New("invalid policy or target")
		}
		seen[r.ID] = true
		if r.Kind == RuleSet {
			if i != groups {
				return PolicyPreview{}, errors.New("group follows local rule")
			}
			groups++
		}
		if r.ID == group.ID {
			existing = true
			if i+1 != position || group.SourceRevision < r.SourceRevision {
				return PolicyPreview{}, errors.New("wrong group position or stale source")
			}
			r.Digest, r.SourceRevision = group.Digest, group.SourceRevision
			if r != group {
				return PolicyPreview{}, errors.New("refresh changed rule binding")
			}
		}
	}
	if position > groups+1 {
		return PolicyPreview{}, errors.New("position outside group list")
	}
	after := make([]Binding, len(p.Rules), len(p.Rules)+1)
	copy(after, p.Rules)
	if existing {
		after[position-1] = group
	} else {
		after = slices.Insert(after, position-1, group)
	}
	return PolicyPreview{expected, slices.Clone(p.Rules), after}, nil
}

func (r Binding) valid(pools map[string]bool) bool {
	switch r.Target.Action {
	case Direct, Reject:
		if r.Target.PoolID != "" {
			return false
		}
	case UsePool:
		if r.Target.PoolID == "" || !pools[r.Target.PoolID] {
			return false
		}
	default:
		return false
	}
	if r.ID == "" {
		return false
	}
	if r.Kind == RuleSet {
		return r.SourceRevision > 0 && r.Format.Supports(r.Behavior) && r.Digest != [32]byte{} &&
			(!r.NoResolve || r.Behavior == IPCIDR)
	}
	if r.SourceRevision != 0 || r.Format != "" || r.Behavior != "" {
		return false
	}
	return r.Kind == Local && r.Digest != [32]byte{} || r.Kind == Match && !r.NoResolve && r.Digest == [32]byte{}
}

type Effect string

const (
	Undetermined Effect = "undetermined"
	Unchanged    Effect = "unchanged"
	Changed      Effect = "changed"
)

type FirstHit struct {
	Position int
	Rule     Binding
	Shadowed []Binding
	Partial  bool
}

type Impact struct {
	AtMS          int64
	Before, After *FirstHit
	Effect        Effect
}

// Explain compares one timed example. Missing evidence differs from a verified miss.
func (p PolicyPreview) Explain(atMS int64, matches map[Binding]bool) Impact {
	if atMS <= 0 {
		return Impact{Effect: Undetermined}
	}
	result := Impact{AtMS: atMS, Before: firstHit(p.before, matches), After: firstHit(p.after, matches), Effect: Undetermined}
	if result.Before != nil && result.After != nil {
		left, right := result.Before.Rule, result.After.Rule
		result.Effect = Unchanged
		if left.ID != right.ID || left.Target != right.Target {
			result.Effect = Changed
		}
	}
	return result
}

func firstHit(rules []Binding, matches map[Binding]bool) *FirstHit {
	var hit *FirstHit
	for i, rule := range rules {
		if rule.Kind == Match {
			if hit == nil {
				return &FirstHit{Position: i + 1, Rule: rule}
			}
			break
		}
		matched, known := matches[rule]
		if !known {
			if hit == nil {
				return nil
			}
			hit.Partial = true
		} else if matched {
			if hit == nil {
				hit = &FirstHit{Position: i + 1, Rule: rule}
			} else {
				hit.Shadowed = append(hit.Shadowed, rule)
			}
		}
	}
	return hit
}
