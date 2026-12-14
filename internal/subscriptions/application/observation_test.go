package application

import (
	"errors"
	"slices"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/domain"
)

type subscriptionFixture struct {
	calls   []domain.SourceID
	reading SourceReading
	err     error
}

func (f *subscriptionFixture) ReadSubscription(source domain.SourceID) (SourceReading, error) {
	f.calls = append(f.calls, source)
	return f.reading, f.err
}

func TestUsageMayChangeWithoutANewActiveCatalog(t *testing.T) {
	var state SourceObservation
	active := SourceCatalog{"travel", 2, []domain.NodeID{"t1", "t2"}}
	target := SourceRevision{"travel", 2}
	pools := map[string]PoolSnapshot{"both": {7, map[domain.SourceID]uint64{"travel": 2, "home": 1}}}
	r := &subscriptionFixture{reading: SourceReading{Catalog: active, ObservedUnixMilli: 10}}
	for i, used := range []uint64{0, 42} {
		r.reading.ObservedUnixMilli += int64(i)
		r.reading.Provider.UsedBytes = ByteCount{Value: used, Known: true}
		p, err := state.Refresh(target, 20+int64(i), &active, pools, r)
		got, ok := state.LastSuccess()
		if err != nil || !ok || got.Provider.UsedBytes != r.reading.Provider.UsedBytes || p.Source != target.Source || p.BaseRevision != 2 || p.CandidateRevision != 2 || !slices.Equal(p.Unchanged, active.Nodes) || len(p.Added)+len(p.Removed)+len(p.AffectedPools) != 0 {
			t.Fatalf("quota-only observation was not retained: %+v %v", p, err)
		}
		p.Unchanged[0] = "edited"
		if active.Nodes[0] != "t1" {
			t.Fatal("preview changed active catalog")
		}
	}
	r.reading.ObservedUnixMilli = 12
	r.reading.Catalog.Nodes = []domain.NodeID{"t2", "t1"}
	var first SourceObservation
	if _, err := first.Refresh(target, 30, &active, pools, r); err == nil {
		t.Fatal("accepted different contents at the active revision")
	}
	r.reading.Catalog = active
	r.reading.Catalog.Source = "home"
	if _, err := first.Refresh(target, 31, &active, pools, r); err == nil {
		t.Fatal("quota rebound to another source")
	}
	if _, err := state.Refresh(target, 32, &active, pools, nil); err != ErrUnavailableCatalog || state.LastSuccessUnixMilli != 21 {
		t.Fatal("missing reader lost the last reading")
	}
}

func TestRefreshPreviewsOnlyTheRequestedSource(t *testing.T) {
	var home, travel SourceObservation
	homeRead := &subscriptionFixture{reading: SourceReading{
		Catalog:           SourceCatalog{"home", 2, []domain.NodeID{"h1", "h2", "h3", "h4"}},
		ObservedUnixMilli: 8, ExpiresUnixMilli: 100,
	}}
	h, err := home.Refresh(SourceRevision{"home", 0}, 10, nil, nil, homeRead)
	if err != nil || !slices.Equal(h.Added, homeRead.reading.Catalog.Nodes) || len(h.AffectedPools) != 0 {
		t.Fatalf("home preview: %+v, %v", h, err)
	}
	active := SourceCatalog{"travel", 4, []domain.NodeID{"t1", "t2", "t3"}}
	pools := map[string]PoolSnapshot{
		"home-only":   {2, map[domain.SourceID]uint64{"home": 2}},
		"both":        {7, map[domain.SourceID]uint64{"home": 2, "travel": 4}},
		"travel-only": {3, map[domain.SourceID]uint64{"travel": 4}},
	}
	travelRead := &subscriptionFixture{reading: SourceReading{
		Catalog:           SourceCatalog{"travel", 5, []domain.NodeID{"t2", "t3", "t4"}},
		ObservedUnixMilli: 11, ExpiresUnixMilli: 30,
		Provider: SubscriptionUsage{UsedBytes: ByteCount{Known: true}, TotalBytes: ByteCount{Known: true, Value: 100}},
		Local:    SubscriptionUsage{UsedBytes: ByteCount{Known: true, Value: 7}},
	}}
	got, err := travel.Refresh(SourceRevision{"travel", 4}, 12, &active, pools, travelRead)
	if err != nil || got.BaseRevision != 4 || got.CandidateRevision != 5 ||
		!slices.Equal(got.AffectedPools, []PoolRef{{"both", 7}, {"travel-only", 3}}) ||
		!slices.Equal(got.Added, []domain.NodeID{"t4"}) || !slices.Equal(got.Removed, []domain.NodeID{"t1"}) ||
		!slices.Equal(got.Unchanged, []domain.NodeID{"t2", "t3"}) {
		t.Fatalf("travel preview: %+v, %v", got, err)
	}
	got.Added[0] = "edited-preview"
	travelRead.reading.Catalog.Nodes[0] = "edited-input"
	saved, ok := travel.LastSuccess()
	if !ok || saved.Catalog.Source != "travel" || saved.Catalog.Revision != 5 ||
		!slices.Equal(saved.Catalog.Nodes, []domain.NodeID{"t2", "t3", "t4"}) ||
		saved.Provider.UsedBytes != (ByteCount{Known: true}) || saved.Provider.TotalBytes != (ByteCount{Known: true, Value: 100}) ||
		saved.Local.UsedBytes != (ByteCount{Known: true, Value: 7}) || saved.Local.TotalBytes.Known ||
		!saved.UnexpiredAt(12) || saved.UnexpiredAt(30) {
		t.Fatalf("wrong travel observation: %+v", saved)
	}
	saved.Catalog.Nodes[0] = "edited-output"
	again, _ := travel.LastSuccess()
	homeSaved, _ := home.LastSuccess()
	if again.Catalog.Nodes[0] != "t2" || home.LastAttemptUnixMilli != 10 || homeSaved.Catalog.Revision != 2 ||
		!slices.Equal(homeSaved.Catalog.Nodes, []domain.NodeID{"h1", "h2", "h3", "h4"}) ||
		active.Revision != 4 || !slices.Equal(active.Nodes, []domain.NodeID{"t1", "t2", "t3"}) ||
		pools["both"].SourceRevisions["travel"] != 4 || pools["travel-only"].SourceRevisions["travel"] != 4 ||
		len(pools["home-only"].SourceRevisions) != 1 || pools["home-only"].SourceRevisions["home"] != 2 ||
		!slices.Equal(homeRead.calls, []domain.SourceID{"home"}) || !slices.Equal(travelRead.calls, []domain.SourceID{"travel"}) {
		t.Fatal("refresh altered a retained observation, active input, pool membership, or another source")
	}
}

func TestRefreshFailureAndRecoveryKeepQuotaWithItsReading(t *testing.T) {
	var state SourceObservation
	target := SourceRevision{"travel", 0}
	reader := &subscriptionFixture{err: errors.New("private link, node label and credential")}
	failed := func(at int64) {
		t.Helper()
		p, err := state.Refresh(target, at, nil, nil, reader)
		if err != ErrUnavailableCatalog || state.LastAttemptError() != err || state.LastFailure != err ||
			state.LastFailureUnixMilli != at || state.LastAttemptUnixMilli != at {
			t.Fatal("reader failure must only expose the fixed unavailable result")
		}
		assertNoPreview(t, p)
	}
	failed(10)
	if _, ok := state.LastSuccess(); ok || state.LastSuccessUnixMilli != 0 {
		t.Fatal("first failure created a successful observation")
	}
	reader.err = nil
	reader.reading = SourceReading{
		Catalog: SourceCatalog{"travel", 1, []domain.NodeID{"t1"}}, ObservedUnixMilli: 18, ExpiresUnixMilli: 25,
		Provider: SubscriptionUsage{TotalBytes: ByteCount{Known: true, Value: 400}},
	}
	if _, err := state.Refresh(target, 20, nil, nil, reader); err != nil {
		t.Fatal(err)
	}
	reader.reading.ObservedUnixMilli = 19
	reader.reading.Provider.UsedBytes = ByteCount{Known: true, Value: 8}
	if _, err := state.Refresh(target, 22, nil, nil, reader); err != nil {
		t.Fatalf("later quota sample for the same immutable catalog: %v", err)
	}
	reader.err = errors.New("private upstream response")
	failed(25)
	old, ok := state.LastSuccess()
	if !ok || state.LastSuccessUnixMilli != 22 || old.ObservedUnixMilli != 19 || old.ExpiresUnixMilli != 25 ||
		old.Catalog.Revision != 1 || old.Provider.TotalBytes != (ByteCount{Known: true, Value: 400}) ||
		old.Provider.UsedBytes != (ByteCount{Known: true, Value: 8}) ||
		old.UnexpiredAt(25) || old.UnexpiredAt(17) {
		t.Fatalf("failure lost or renewed the previous reading: %+v", old)
	}
	reader.err = nil
	reader.reading = SourceReading{Catalog: SourceCatalog{"travel", 2, []domain.NodeID{"t2"}}, ObservedUnixMilli: 28}
	_, err := state.Refresh(target, 30, nil, nil, reader)
	next, ok := state.LastSuccess()
	if state.LastFailure != ErrUnavailableCatalog || state.LastFailureUnixMilli != 25 {
		t.Fatal("recovery erased the most recent sanitized failure")
	}
	if err != nil || !ok || state.LastAttemptError() != nil || state.LastAttemptUnixMilli != 30 || state.LastSuccessUnixMilli != 30 ||
		next.Catalog.Revision != 2 || next.Provider != (SubscriptionUsage{}) || next.Local != (SubscriptionUsage{}) || next.UnexpiredAt(30) {
		t.Fatalf("new revision carried old quota or expiry: %+v, %v", next, err)
	}
	reader.reading = SourceReading{Catalog: SourceCatalog{Source: "travel", Revision: 3}, ObservedUnixMilli: 31}
	if _, err := state.Refresh(target, 32, nil, nil, reader); err != ErrEmptyCatalog || state.LastFailure != err ||
		state.LastFailureUnixMilli != 32 || state.LastAttemptError() != err || state.LastSuccessUnixMilli != 30 {
		t.Fatal("a later failure should replace only the failed check")
	}
}

func TestRefreshRejectsStaleOrConflictingReadings(t *testing.T) {
	target := SourceRevision{"travel", 1}
	active := SourceCatalog{"travel", 1, []domain.NodeID{"old"}}
	for _, tc := range []struct {
		name   string
		change func(*SourceReading)
	}{
		{"wrong result source", func(r *SourceReading) { r.Catalog.Source = "home" }},
		{"empty", func(r *SourceReading) { r.Catalog.Nodes = nil }},
		{"ambiguous nodes", func(r *SourceReading) { r.Catalog.Nodes = []domain.NodeID{"x", "x"} }},
		{"expired at read", func(r *SourceReading) { r.ExpiresUnixMilli = 30 }},
		{"older response", func(r *SourceReading) { r.ObservedUnixMilli = 17 }},
		{"same sample time", func(r *SourceReading) { r.ObservedUnixMilli = 18 }},
		{"future sample", func(r *SourceReading) { r.ObservedUnixMilli = 31 }},
		{"revision older than last success but newer than active", func(r *SourceReading) { r.Catalog.Revision = 2 }},
		{"different nodes at observed revision", func(r *SourceReading) { r.Catalog.Revision = 3 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var state SourceObservation
			reader := &subscriptionFixture{reading: SourceReading{
				Catalog: SourceCatalog{"travel", 3, []domain.NodeID{"good"}}, ObservedUnixMilli: 18, ExpiresUnixMilli: 50,
				Local: SubscriptionUsage{UsedBytes: ByteCount{Known: true, Value: 9}},
			}}
			if _, err := state.Refresh(target, 20, &active, nil, reader); err != nil {
				t.Fatal(err)
			}
			reader.reading = SourceReading{Catalog: SourceCatalog{"travel", 4, []domain.NodeID{"different"}}, ObservedUnixMilli: 29}
			tc.change(&reader.reading)
			p, err := state.Refresh(target, 30, &active, nil, reader)
			saved, ok := state.LastSuccess()
			if err == nil || state.LastFailure != err || state.LastAttemptUnixMilli != 30 || state.LastSuccessUnixMilli != 20 ||
				!ok || saved.Catalog.Revision != 3 || !slices.Equal(saved.Catalog.Nodes, []domain.NodeID{"good"}) ||
				saved.ObservedUnixMilli != 18 || saved.ExpiresUnixMilli != 50 || saved.Local.UsedBytes != (ByteCount{Known: true, Value: 9}) {
				t.Fatalf("rejected read overwrote the successful record: %+v, %v", saved, err)
			}
			assertNoPreview(t, p)
		})
	}
}

func TestRefreshRejectsWrongRecordAndOutOfOrderAttemptsBeforeRead(t *testing.T) {
	reader := &subscriptionFixture{reading: SourceReading{
		Catalog: SourceCatalog{"home", 2, []domain.NodeID{"h"}}, ObservedUnixMilli: 18,
	}}
	var home SourceObservation
	if _, err := home.Refresh(SourceRevision{"home", 0}, 20, nil, nil, reader); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		source domain.SourceID
		at     int64
	}{{"travel", 21}, {"", 21}, {"home", 20}, {"home", 19}} {
		p, err := home.Refresh(SourceRevision{tc.source, 0}, tc.at, nil, nil, reader)
		assertNoPreview(t, p)
		saved, ok := home.LastSuccess()
		if err == nil || len(reader.calls) != 1 || home.LastFailure != nil || home.LastAttemptUnixMilli != 20 ||
			home.LastSuccessUnixMilli != 20 || !ok || saved.Catalog.Source != "home" || saved.Catalog.Revision != 2 {
			t.Fatal("invalid request touched a reader or an existing observation")
		}
	}
}
