package text

import (
	"net/netip"
	"strings"

	"github.com/luogangan7-lgtm/route-panel/internal/routing/application"
	"github.com/luogangan7-lgtm/route-panel/internal/routing/domain"
)

// Sample describes one observation. Matches is trusted evidence for other bindings
// on this path at this time. Destination is the IP already available at this rule.
type Sample struct {
	AtMS        int64
	Host        string
	Destination netip.Addr
	Matches     map[domain.Binding]bool
}

// Line is the first matching line (one-based), or zero for a miss when Known.
type SampleImpact struct {
	Group  domain.Binding
	Known  bool
	Line   int
	Impact domain.Impact
}

// PreviewSample evaluates the same immutable candidate as the returned plan.
// It neither resolves names nor retains the observed host or IP.
func (s *SourceChecks) PreviewSample(source Source, address string, policy domain.PolicyRevision, choice application.RefreshChoice, sample Sample) (application.RefreshPreview, SampleImpact, error) {
	s.file.mu.Lock()
	plan, file, err := s.file.plan(source, address, policy, choice)
	s.file.mu.Unlock()
	if err != nil {
		return application.RefreshPreview{}, SampleImpact{}, err
	}
	order := plan.View()
	group := order.After()[choice.Position-1]
	evidence := make(map[domain.Binding]bool)
	for _, rule := range policy.Rules {
		if matched, ok := sample.Matches[rule]; ok && rule != group {
			evidence[rule] = matched
		}
	}
	line, known := file.matchLine(group.Behavior, sample)
	if known {
		evidence[group] = line > 0
	}
	return plan, SampleImpact{Group: group, Known: known, Line: line, Impact: order.Explain(sample.AtMS, evidence)}, nil
}

func (c Candidate) matchLine(behavior domain.Behavior, sample Sample) (int, bool) {
	ip := sample.Destination
	if sample.AtMS <= 0 || behavior == domain.Domain && !validDomain(sample.Host) ||
		behavior == domain.IPCIDR && (!ip.IsValid() || ip.Is4In6() || ip.Zone() != "") {
		return 0, false
	}
	n := 0
	for line := range strings.Lines(c.content) {
		n++
		entry := strings.TrimRight(line, "\r\n")
		if behavior == domain.Domain {
			if strings.EqualFold(entry, sample.Host) {
				return n, true
			}
		} else if netip.MustParsePrefix(entry).Contains(ip) {
			return n, true
		}
	}
	return 0, true
}
