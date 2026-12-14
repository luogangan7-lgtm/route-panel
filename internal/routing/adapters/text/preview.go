package text

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/luogangan7-lgtm/route-panel/internal/routing/application"
	"github.com/luogangan7-lgtm/route-panel/internal/routing/domain"
)

var errFilePreview = errors.New("rule file preview unavailable or changed")

// Preview reads the checked file for the current trusted approval. Dropping the
// returned metadata cancels the preview without changing the cache or policy.
func (f *HTTPSFile) Preview(approved Source, address string, policy domain.PolicyRevision, choice application.RefreshChoice) (application.RefreshPreview, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	plan, _, err := f.plan(approved, address, policy, choice)
	return plan, err
}

// Confirm requires fresh approval, policy and choice. An unchanged group returns
// two zero values and nil. A change returns immutable bytes and a read-only order.
func (f *HTTPSFile) Confirm(expected application.RefreshPreview, approved Source, address string, policy domain.PolicyRevision, choice application.RefreshChoice) (Candidate, domain.PolicyPreview, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	current, file, err := f.plan(approved, address, policy, choice)
	if err != nil {
		return Candidate{}, domain.PolicyPreview{}, err
	}
	if !expected.Matches(current) || sha256.Sum256([]byte(file.Content())) != file.SHA256() {
		return Candidate{}, domain.PolicyPreview{}, errFilePreview
	}
	if !current.Changed() {
		return Candidate{}, domain.PolicyPreview{}, nil
	}
	return file, current.View(), nil
}

func (f *HTTPSFile) plan(approved Source, address string, policy domain.PolicyRevision, choice application.RefreshChoice) (application.RefreshPreview, Candidate, error) {
	source, bound, cache := f.source, f.addressHash, f.cache
	if f.checking || cache.expired || cache.candidate.Size() == 0 || cache.source != approved || source != approved ||
		len(address) > 8192 || sha256.Sum256([]byte(address)) != bound {
		return application.RefreshPreview{}, Candidate{}, errFilePreview
	}

	// Bind even unused pool entries without retaining their IDs or the address.
	scope := sha256.New()
	fmt.Fprintf(scope, "%x:%s:%d:", bound, source.TrustedSHA256, f.epoch)
	for _, id := range slices.Sorted(maps.Keys(policy.Pools)) {
		fmt.Fprintf(scope, "%q:%t;", id, policy.Pools[id])
	}
	group := domain.Binding{ID: source.ID, Kind: domain.RuleSet, Format: source.Format, Behavior: source.Behavior,
		SourceRevision: source.Revision, Digest: cache.candidate.SHA256()}
	plan, err := application.PlanRefresh(policy, choice, group, [32]byte(scope.Sum(nil)))
	if err != nil {
		return application.RefreshPreview{}, Candidate{}, err
	}
	return plan, cache.candidate, nil
}
