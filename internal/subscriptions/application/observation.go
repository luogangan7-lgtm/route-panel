package application

import (
	"errors"
	"slices"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/domain"
)

type ByteCount struct {
	Value uint64
	Known bool
}

type SubscriptionUsage struct {
	UsedBytes, TotalBytes ByteCount
}

type SourceReading struct {
	Catalog                             SourceCatalog
	ContentSHA256                       [32]byte
	ObservedUnixMilli, ExpiresUnixMilli int64
	Provider, Local                     SubscriptionUsage
	SuggestedName                       string
}

// UnexpiredAt requires a reported expiry. It does not grant pool membership.
func (r SourceReading) UnexpiredAt(atUnixMilli int64) bool {
	return r.ObservedUnixMilli > 0 && r.ObservedUnixMilli <= atUnixMilli && atUnixMilli < r.ExpiresUnixMilli
}

type SubscriptionReader interface {
	ReadSubscription(source domain.SourceID) (SourceReading, error)
}

type SourceObservation struct {
	Source                                     domain.SourceID
	LastAttemptUnixMilli, LastSuccessUnixMilli int64
	LastFailureUnixMilli                       int64
	LastFailure                                error
	lastSuccess                                SourceReading
}

// LastAttemptError clears on recovery without losing the last failed check.
func (o SourceObservation) LastAttemptError() error {
	if o.LastFailureUnixMilli == o.LastAttemptUnixMilli {
		return o.LastFailure
	}
	return nil
}

func (o SourceObservation) LastSuccess() (SourceReading, bool) {
	r := o.lastSuccess
	r.Catalog.Nodes = slices.Clone(r.Catalog.Nodes)
	return r, o.LastSuccessUnixMilli != 0
}

// Refresh reads one authorized source and compares its candidate with the active snapshot.
func (o *SourceObservation) Refresh(target SourceRevision, atUnixMilli int64, active *SourceCatalog, pools map[string]PoolSnapshot, reader SubscriptionReader) (SubscriptionPreview, error) {
	if target.Source == "" || (o.Source != "" && o.Source != target.Source) || (active != nil && active.Source != target.Source) {
		return SubscriptionPreview{}, errors.New("subscription source mismatch")
	}
	if atUnixMilli <= o.LastAttemptUnixMilli {
		return SubscriptionPreview{}, errors.New("stale or ambiguous refresh attempt")
	}

	var preview SubscriptionPreview
	var reading SourceReading
	err := ErrUnavailableCatalog
	if reader != nil {
		reading, err = reader.ReadSubscription(target.Source)
	}
	switch {
	case err != nil:
		err = ErrUnavailableCatalog
	case reading.ObservedUnixMilli <= o.lastSuccess.ObservedUnixMilli || reading.ObservedUnixMilli > atUnixMilli:
		err = errors.New("stale or invalid reading time")
	case reading.ExpiresUnixMilli != 0 && !reading.UnexpiredAt(atUnixMilli):
		err = errors.New("expired subscription reading")
	case reading.Catalog.Revision < o.lastSuccess.Catalog.Revision:
		err = ErrStaleRevision
	case reading.Catalog.Revision == o.lastSuccess.Catalog.Revision && o.lastSuccess.ContentSHA256 != [32]byte{} && reading.ContentSHA256 != o.lastSuccess.ContentSHA256:
		err = ErrStaleRevision
	case reading.Catalog.Revision == o.lastSuccess.Catalog.Revision && !slices.Equal(reading.Catalog.Nodes, o.lastSuccess.Catalog.Nodes):
		err = ErrStaleRevision
	case active != nil && reading.Catalog.Revision == target.Revision:
		// Quota can change independently of the active catalog.
		if active.Revision != target.Revision || target.Revision == 0 || reading.Catalog.Source != target.Source || !slices.Equal(reading.Catalog.Nodes, active.Nodes) {
			err = ErrStaleRevision
			break
		}
		if _, err = indexNodes(active.Nodes); err != nil {
			break
		}
		if _, err = affectedPools(target.Source, target.Revision, pools); err != nil {
			break
		}
		preview = SubscriptionPreview{Source: target.Source, BaseRevision: target.Revision, CandidateRevision: target.Revision, Unchanged: slices.Clone(active.Nodes)}
	default:
		preview, err = PreviewSubscription(target.Source, target.Revision, active, &reading.Catalog, pools)
	}
	o.Source = target.Source
	o.LastAttemptUnixMilli = atUnixMilli
	if err != nil {
		o.LastFailure, o.LastFailureUnixMilli = err, atUnixMilli
	} else {
		preview.CandidateSHA256 = reading.ContentSHA256
		reading.Catalog.Nodes = slices.Clone(reading.Catalog.Nodes)
		o.lastSuccess = reading
		o.LastSuccessUnixMilli = atUnixMilli
	}
	return preview, err
}
