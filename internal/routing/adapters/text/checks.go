package text

import (
	"context"
	"crypto/sha256"
	"errors"
	"sync"

	"github.com/luogangan7-lgtm/route-panel/internal/routing/application"
	"github.com/luogangan7-lgtm/route-panel/internal/routing/domain"
)

var (
	ErrCheckApproval = errors.New("rule file check not approved")
	ErrCheckBusy     = errors.New("rule file check in progress")
	ErrCheckDay      = errors.New("invalid or already attempted rule file check day")
)

// CheckApproval is supplied by the trusted configuration owner. The default is manual only.
type CheckApproval struct {
	Source Source
	Daily  bool
}

// FileChecks retains one file per approved source for the lifetime of this registry.
type FileChecks struct {
	mu      sync.Mutex
	sources map[string]*SourceChecks
	network fetchNetwork
}

// SourceChecks is shared by all callers for one source and must not be copied.
type SourceChecks struct {
	mu          sync.Mutex
	approval    CheckApproval
	addressHash [sha256.Size]byte
	lastDay     uint64
	cancel      context.CancelFunc
	file        HTTPSFile
	network     fetchNetwork
}

// Approve binds the exact address, declaration and mode before either trigger can run.
func (c *FileChecks) Approve(approval CheckApproval, address string) (*SourceChecks, error) {
	s := approval.Source
	if !validFileTarget(s, address) {
		return nil, ErrCheckApproval
	}

	c.mu.Lock()
	if c.sources == nil {
		c.sources = make(map[string]*SourceChecks)
	}
	entry := c.sources[s.ID]
	if entry == nil {
		network := c.network
		if network.lookup == nil {
			network = defaultFetchNetwork()
		}
		entry = &SourceChecks{network: network}
		c.sources[s.ID] = entry
	}
	c.mu.Unlock()

	entry.mu.Lock()
	defer entry.mu.Unlock()
	hash := sha256.Sum256([]byte(address))
	previous := entry.approval.Source.Revision
	if s.Revision < previous || (s.Revision == previous && (entry.approval != approval || entry.addressHash != hash)) {
		return nil, ErrCheckApproval
	}
	if previous != 0 && s.Revision > previous {
		entry.expire()
	}
	entry.approval, entry.addressHash = approval, hash
	return entry, nil
}

func (s *SourceChecks) Expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
}

func (s *SourceChecks) expire() {
	// A check can be admitted before it enters HTTPSFile.check and takes its epoch.
	if s.cancel != nil {
		s.cancel()
	}
	s.file.Expire()
}

func (s *SourceChecks) Manual(ctx context.Context, source Source, address string) (Cache, bool, error) {
	return s.check(ctx, source, address, false, 0)
}

func (s *SourceChecks) Daily(ctx context.Context, source Source, address string, day uint64) (Cache, bool, error) {
	return s.check(ctx, source, address, true, day)
}

func (s *SourceChecks) check(ctx context.Context, source Source, address string, daily bool, day uint64) (Cache, bool, error) {
	s.mu.Lock()
	if source.Revision == 0 || source != s.approval.Source || len(address) > 8192 ||
		sha256.Sum256([]byte(address)) != s.addressHash || (daily && !s.approval.Daily) {
		s.mu.Unlock()
		return Cache{}, false, ErrCheckApproval
	}
	if s.cancel != nil {
		s.mu.Unlock()
		return Cache{}, false, ErrCheckBusy
	}
	if daily {
		if day <= s.lastDay {
			s.mu.Unlock()
			return Cache{}, false, ErrCheckDay
		}
		s.lastDay = day
	}
	ctx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.mu.Unlock()

	cache, changed, err := s.file.check(ctx, source, address, s.network)
	cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancel = nil
	if source != s.approval.Source {
		return Cache{}, false, ErrCheckApproval
	}
	return cache, changed, err
}

func (s *SourceChecks) Preview(source Source, address string, policy domain.PolicyRevision, choice application.RefreshChoice) (application.RefreshPreview, error) {
	return s.file.Preview(source, address, policy, choice)
}

func (s *SourceChecks) Confirm(plan application.RefreshPreview, source Source, address string, policy domain.PolicyRevision, choice application.RefreshChoice) (Candidate, domain.PolicyPreview, error) {
	return s.file.Confirm(plan, source, address, policy, choice)
}
