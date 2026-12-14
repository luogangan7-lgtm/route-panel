package domain

import (
	"slices"
	"testing"
)

func policyFixture() (PolicyRevision, Binding) {
	defaultPool := Target{Action: UsePool, PoolID: "default"}
	direct, reject := Target{Action: Direct}, Target{Action: Reject}
	p := PolicyRevision{Version: 12, Pools: map[string]bool{"default": true, "travel": true}}
	for i, item := range []struct {
		id       string
		format   Format
		behavior Behavior
		target   Target
	}{
		{"rk-private", MRS, Domain, direct},
		{"rk-webrtc-guard", Text, Classical, reject},
		{"rk-ai-block", MRS, Domain, reject},
		{"rk-ai", MRS, Domain, defaultPool},
		{"rk-ai-ip", MRS, IPCIDR, defaultPool},
		{"rk-proxy", MRS, Domain, defaultPool},
		{"rk-direct", MRS, Domain, direct},
		{"rk-cn-ip", MRS, IPCIDR, direct},
	} {
		p.Rules = append(p.Rules, Binding{ID: item.id, Kind: RuleSet, Format: item.format, Behavior: item.behavior,
			Target: item.target, NoResolve: item.behavior == IPCIDR, SourceRevision: 1, Digest: [32]byte{byte(i + 1)}})
	}
	p.ProtectedPrefix = slices.Clone(p.Rules[:3])
	for i, id := range []string{"domain-a", "domain-b", "domain-c", "domain-d", "ip4-a", "ip4-b", "ip4-c", "ip4-d", "ip4-e", "ip4-f", "ip6-a", "ip6-b", "ip6-c", "region"} {
		p.Rules = append(p.Rules, Binding{ID: id, Kind: Local, Target: direct, Digest: [32]byte{byte(i + 9)}, NoResolve: i >= 4 && i < 13})
	}
	p.Rules = append(p.Rules, Binding{ID: "fallback", Kind: Match, Target: defaultPool})
	return p, Binding{ID: "travel-domains", Kind: RuleSet, Format: Text, Behavior: Domain, SourceRevision: 2, Digest: [32]byte{30}, Target: Target{UsePool, "travel"}}
}

func TestPolicyInsertRefreshAndIsolation(t *testing.T) {
	p, newGroup := policyFixture()
	original := slices.Clone(p.Rules)
	plan, err := p.PreviewGroup(12, 6, newGroup)
	if err != nil {
		t.Fatal(err)
	}
	first := plan.After()
	if len(first) != 24 || first[5] != newGroup || !slices.Equal(first[:5], original[:5]) ||
		!slices.Equal(first[6:], original[5:]) || first[23].Kind != Match || !slices.Equal(p.Rules, original) {
		t.Fatal("insertion changed the order, targets, flags or fallback")
	}
	p.Rules[5].ID = "edited"
	plan.Before()[5].ID = "edited again"
	plan.After()[5].ID = "edited again"
	if !slices.Equal(plan.Before(), original) || !slices.Equal(first, plan.After()) || plan.BaseVersion() != 12 {
		t.Fatal("preview aliases caller state")
	}
	p.Version, p.Rules = 13, first
	update := newGroup
	update.Digest[0]++
	next, err := p.PreviewGroup(13, 6, update)
	if err != nil {
		t.Fatal(err)
	}
	want := slices.Clone(first)
	want[5] = update
	if !slices.Equal(next.After(), want) || !slices.Equal(next.Before(), first) {
		t.Fatal("same link must replace in place")
	}
	same, err := p.PreviewGroup(13, 6, newGroup)
	if err != nil || !slices.Equal(same.After(), first) {
		t.Fatal("same content was inserted twice")
	}
}

func TestPolicyFirstHitEvidence(t *testing.T) {
	p, group := policyFixture()
	plan, err := p.PreviewGroup(12, 6, group)
	if err != nil {
		t.Fatal(err)
	}
	matches := map[Binding]bool{group: true}
	for _, r := range p.Rules {
		matches[r] = false
	}
	matches[p.Rules[5]] = true
	diff := plan.Explain(3100, matches)
	if diff.Effect != Changed || diff.AtMS != 3100 || diff.Before.Rule.ID != "rk-proxy" || diff.After.Rule != group ||
		diff.After.Position != 6 || !slices.Equal(diff.After.Shadowed, []Binding{p.Rules[5]}) {
		t.Fatalf("first hit or shadowing lost: %+v", diff)
	}
	for _, i := range []int{0, 1, 4} {
		r := p.Rules[i]
		matches[r] = true
		got := plan.Explain(3200, matches)
		if got.Effect != Unchanged || got.After.Rule != r || got.Before.Rule != r {
			t.Fatalf("earlier private, guard or IP hit must win: %+v", got)
		}
		matches[r] = false
	}
	delete(matches, group)
	matches[p.Rules[0]] = true
	if got := plan.Explain(3250, matches); got.Effect != Unchanged || !got.After.Partial || got.Before.Partial ||
		got.After.Rule != p.Rules[0] || !slices.Equal(got.After.Shadowed, []Binding{p.Rules[5]}) {
		t.Fatal("a missing later result should limit shadowing evidence, not erase the first hit")
	}
	matches[p.Rules[0]] = false
	if got := plan.Explain(3300, matches); got.Effect != Undetermined || got.After != nil || got.Before.Rule.ID != "rk-proxy" {
		t.Fatal("missing group treated as a miss")
	}
	matches[group] = false
	matches[p.Rules[5]] = false
	if got := plan.Explain(3400, matches); got.Effect != Unchanged || got.Before.Position != 23 || got.After.Position != 24 || got.After.Rule.Kind != Match {
		t.Fatal("moved fallback counted as a routing change")
	}
	if got := plan.Explain(0, matches); got.Effect != Undetermined || got.Before != nil || got.After != nil {
		t.Fatal("untimed evidence accepted")
	}

	updated := p.Rules[5]
	updated.Digest[0]++
	refresh, err := p.PreviewGroup(12, 6, updated)
	if err != nil {
		t.Fatal(err)
	}
	if got := refresh.Explain(3500, matches); got.Effect != Undetermined || got.After != nil {
		t.Fatal("a previous digest supplied a hit for new bytes")
	}
	matches[updated] = true
	if got := refresh.Explain(3600, matches); got.Effect != Changed || got.After.Rule != updated || got.Before.Rule.Kind != Match {
		t.Fatal("updated group must be evaluated from its own evidence")
	}
}

func TestPolicyRejectsInvalidChanges(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*PolicyRevision, *Binding, *int)
	}{
		{"stale", func(p *PolicyRevision, _ *Binding, _ *int) { p.Version++ }},
		{"missing protection", func(p *PolicyRevision, _ *Binding, _ *int) { p.ProtectedPrefix = nil }},
		{"guard target", func(p *PolicyRevision, _ *Binding, _ *int) { p.Rules[1].Target = Target{Action: Direct} }},
		{"guard moved", func(p *PolicyRevision, _ *Binding, _ *int) { p.Rules[1], p.Rules[2] = p.Rules[2], p.Rules[1] }},
		{"guard replaced", func(p *PolicyRevision, g *Binding, i *int) { *g = p.Rules[1]; g.Digest[2]++; *i = 2 }},
		{"shadows private", func(_ *PolicyRevision, _ *Binding, i *int) { *i = 1 }},
		{"past local", func(_ *PolicyRevision, _ *Binding, i *int) { *i = 10 }},
		{"local overwrite", func(p *PolicyRevision, g *Binding, _ *int) { g.ID = p.Rules[8].ID }},
		{"no fallback", func(p *PolicyRevision, _ *Binding, _ *int) { p.Rules = p.Rules[:22] }},
		{"two fallbacks", func(p *PolicyRevision, _ *Binding, _ *int) {
			p.Rules[10] = Binding{ID: "early", Kind: Match, Target: Target{Action: Direct}}
		}},
		{"pool removed", func(p *PolicyRevision, _ *Binding, _ *int) { delete(p.Pools, "default") }},
		{"target missing", func(p *PolicyRevision, _ *Binding, _ *int) { p.Pools["travel"] = false }},
		{"mixed action", func(_ *PolicyRevision, g *Binding, _ *int) { g.Target.Action = Direct }},
		{"unsupported", func(_ *PolicyRevision, g *Binding, _ *int) { g.Format, g.Behavior = MRS, Classical }},
		{"unknown digest", func(_ *PolicyRevision, g *Binding, _ *int) { g.Digest = [32]byte{} }},
		{"older source", func(p *PolicyRevision, g *Binding, _ *int) {
			p.Rules[5].SourceRevision = 2
			*g = p.Rules[5]
			g.SourceRevision--
		}},
		{"move", func(p *PolicyRevision, g *Binding, _ *int) { *g = p.Rules[6] }},
		{"target change", func(p *PolicyRevision, g *Binding, _ *int) { g.ID = p.Rules[5].ID; g.Format = MRS }},
		{"remove no-resolve", func(p *PolicyRevision, g *Binding, i *int) { *g = p.Rules[4]; g.NoResolve = false; *i = 5 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, group := policyFixture()
			position := 6
			tc.edit(&p, &group, &position)
			before := slices.Clone(p.Rules)
			view, err := p.PreviewGroup(12, position, group)
			if err == nil || len(view.After()) != 0 || !slices.Equal(before, p.Rules) {
				t.Fatal("invalid preview accepted or state changed")
			}
		})
	}
}
