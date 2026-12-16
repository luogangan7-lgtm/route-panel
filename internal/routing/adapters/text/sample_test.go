package text

import (
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/routing/domain"
)

func TestPreviewSampleUsesCheckedBytes(t *testing.T) {
	const body = "other.example\r\nEXACT.example\r\nexact.example"
	var requests atomic.Int32
	checks := FileChecks{network: localTLS(t, func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) == 1 {
			io.WriteString(w, body)
		} else {
			io.WriteString(w, "replacement.example")
		}
	})}
	s := fixtureSource
	file, err := checks.Approve(CheckApproval{Source: s, Daily: true}, fileURL)
	if err != nil {
		t.Fatal(err)
	}
	cache, _, err := file.Manual(t.Context(), s, fileURL)
	if err != nil {
		t.Fatal(err)
	}
	policy, choice := refreshFixture()
	guard := policy.Rules[0]
	local := domain.Binding{ID: "exception", Kind: domain.Local, Target: domain.Target{Action: domain.Direct}, Digest: [32]byte{2}}
	policy.Rules = slices.Insert(policy.Rules, 1, local)
	original := slices.Clone(policy.Rules)
	group := domain.Binding{ID: s.ID, Kind: domain.RuleSet, Target: choice.Target, Format: s.Format, Behavior: s.Behavior, SourceRevision: s.Revision, Digest: sha256.Sum256([]byte(body))}
	sample := Sample{AtMS: 3100, Host: "Exact.example", Matches: map[domain.Binding]bool{guard: false, local: true, group: false}}
	evidence := maps.Clone(sample.Matches)
	plan, got, err := file.PreviewSample(s, fileURL, policy, choice, sample)
	if err != nil || !got.Known || got.Line != 2 || got.Group != group || got.Impact.AtMS != sample.AtMS ||
		got.Impact.Effect != domain.Changed || got.Impact.Before.Rule != local || got.Impact.After.Rule != group ||
		!slices.Equal(got.Impact.After.Shadowed, []domain.Binding{local}) {
		t.Fatal("missing first matching line or displaced exception", got, err)
	}
	if strings.Contains(strings.ToLower(fmt.Sprintf("%#v %#v", plan, got)), "exact.example") ||
		!maps.Equal(sample.Matches, evidence) || !slices.Equal(policy.Rules, original) || file.file.cache != cache || requests.Load() != 1 {
		t.Fatal("preview retained a host or changed its inputs or source")
	}
	sample.Host = "sub.exact.example"
	sample.Matches[group] = true
	other, miss, err := file.PreviewSample(s, fileURL, policy, choice, sample)
	if err != nil || !other.Matches(plan) || !miss.Known || miss.Line != 0 || miss.Impact.Effect != domain.Unchanged || miss.Impact.After.Rule != local {
		t.Fatal("an exact domain matched its subdomain", miss, err)
	}
	sample.Host = ""
	_, unknown, err := file.PreviewSample(s, fileURL, policy, choice, sample)
	if err != nil || unknown.Known || unknown.Line != 0 || unknown.Impact.Effect != domain.Undetermined || unknown.Impact.After != nil || unknown.Impact.Before.Rule != local {
		t.Fatal("missing host accepted a caller-supplied match", unknown, err)
	}
	sample.Host = "exact.example"
	sample.Matches[guard] = true
	_, protected, err := file.PreviewSample(s, fileURL, policy, choice, sample)
	if err != nil || protected.Impact.Effect != domain.Unchanged || protected.Impact.After.Rule != guard ||
		!slices.Equal(protected.Impact.After.Shadowed, []domain.Binding{group, local}) {
		t.Fatal("a candidate overrode the guard", protected, err)
	}
	for _, input := range []Sample{
		{Host: "exact.example", Matches: sample.Matches},
		{AtMS: 3101, Host: "exact.example.", Matches: sample.Matches},
	} {
		_, partial, err := file.PreviewSample(s, fileURL, policy, choice, input)
		if err != nil || partial.Known || partial.Line != 0 ||
			(input.AtMS == 0 && partial.Impact.Effect != domain.Undetermined) ||
			(input.AtMS > 0 && (partial.Impact.After.Rule != guard || !partial.Impact.After.Partial)) {
			t.Fatal("missing sample evidence reported as conclusive", partial, err)
		}
	}
	if _, changed, err := file.Daily(t.Context(), s, fileURL, 1); err != nil || !changed || requests.Load() != 2 {
		t.Fatal("sample checks fetched or altered the candidate", err)
	}
	if _, _, err := file.Confirm(plan, s, fileURL, policy, choice); err == nil {
		t.Fatal("confirmed a replaced candidate")
	}

	policy.Rules = plan.View().After()
	sample.Matches[guard] = false
	sample.Matches[group] = true
	updated, change, err := file.PreviewSample(s, fileURL, policy, choice, sample)
	if err != nil || !change.Known || change.Line != 0 || change.Impact.Effect != domain.Changed || change.Impact.Before.Rule != group || change.Impact.After.Rule != local {
		t.Fatal("the new body inherited the previous digest's hit", change, err)
	}
	delete(sample.Matches, group)
	_, gap, err := file.PreviewSample(s, fileURL, policy, choice, sample)
	if err != nil || gap.Impact.Effect != domain.Undetermined || gap.Impact.Before != nil || gap.Impact.After.Rule != local {
		t.Fatal("invented old evidence", gap, err)
	}
	confirmed, _, err := file.Confirm(updated, s, fileURL, policy, choice)
	if err != nil || confirmed.Content() != "replacement.example" || requests.Load() != 2 {
		t.Fatal("confirmation lost the previewed bytes", err)
	}
	file.Expire()
	_, invalid, err := file.PreviewSample(s, fileURL, policy, choice, sample)
	if err == nil || invalid != (SampleImpact{}) {
		t.Fatal("expired preview returned evidence")
	}
}

func TestPreviewSampleUsesOnlyObservedIP(t *testing.T) {
	s := fixtureSource
	s.Behavior = domain.IPCIDR
	checks := FileChecks{network: localTLS(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "192.0.2.0/24\r\n2001:db8::/32") })}
	file, err := checks.Approve(CheckApproval{Source: s}, fileURL)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := file.Manual(t.Context(), s, fileURL); err != nil {
		t.Fatal(err)
	}
	policy, choice := refreshFixture()
	choice.NoResolve = true
	for _, tc := range []struct {
		addr   string
		line   int
		effect domain.Effect
	}{
		{"192.0.2.255", 1, domain.Changed}, {"192.0.3.0", 0, domain.Unchanged},
		{"2001:db8::1", 2, domain.Changed}, {"2001:db9::1", 0, domain.Unchanged},
		{"", 0, domain.Undetermined}, {"::ffff:192.0.2.1", 0, domain.Undetermined}, {"fe80::1%test", 0, domain.Undetermined},
	} {
		sample := Sample{AtMS: 3200, Host: "unresolved.example", Matches: map[domain.Binding]bool{policy.Rules[0]: false}}
		if tc.addr != "" {
			sample.Destination = netip.MustParseAddr(tc.addr)
		}
		_, got, err := file.PreviewSample(s, fileURL, policy, choice, sample)
		if err != nil || !got.Group.NoResolve || got.Known != (tc.effect != domain.Undetermined) || got.Line != tc.line || got.Impact.Effect != tc.effect {
			t.Errorf("observed IP %q: %+v, %v", tc.addr, got, err)
		}
	}
}
