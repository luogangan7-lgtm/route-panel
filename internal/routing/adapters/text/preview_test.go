package text

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/routing/application"
	"github.com/luogangan7-lgtm/route-panel/internal/routing/domain"
)

func refreshFixture() (domain.PolicyRevision, application.RefreshChoice) {
	guard := domain.Binding{ID: "guard", Kind: domain.RuleSet, Format: domain.Text, Behavior: domain.Domain,
		Target: domain.Target{Action: domain.Reject}, SourceRevision: 1, Digest: [32]byte{1}}
	policy := domain.PolicyRevision{Version: 7, Rules: []domain.Binding{guard,
		{ID: "fallback", Kind: domain.Match, Target: domain.Target{Action: domain.Direct}}},
		ProtectedPrefix: []domain.Binding{guard}, Pools: map[string]bool{"pool-1": true}}
	return policy, application.RefreshChoice{BaseVersion: 7, Position: 2, Target: domain.Target{Action: domain.UsePool, PoolID: "pool-1"}}
}

func TestFileRefreshPreviewAndConfirm(t *testing.T) {
	const raw = "first.example\r\n"
	var calls atomic.Int32
	network := localTLS(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"private-tag"`)
		switch calls.Add(1) {
		case 1:
			io.WriteString(w, raw)
		case 2:
			if r.Header.Get("If-None-Match") != `"private-tag"` {
				t.Error("304 without the checked validator")
			}
			w.WriteHeader(304)
		default:
			t.Error("unexpected GET")
		}
	})
	var f HTTPSFile
	s := fixtureSource
	old, _, err := f.check(t.Context(), s, fileURL, network)
	if err != nil {
		t.Fatal(err)
	}
	policy, choice := refreshFixture()
	group := domain.Binding{ID: s.ID, Kind: domain.RuleSet, Format: s.Format, Behavior: s.Behavior,
		SourceRevision: s.Revision, Digest: old.Candidate().SHA256(), Target: choice.Target}
	want, err := policy.PreviewGroup(choice.BaseVersion, choice.Position, group)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.Preview(s, fileURL, policy, choice)
	if err != nil || !plan.Changed() || plan.View().BaseVersion() != policy.Version ||
		!slices.Equal(plan.View().Before(), want.Before()) || !slices.Equal(plan.View().After(), want.After()) {
		t.Fatal("checked bytes did not produce the selected ordered preview", err)
	}
	for _, private := range []string{fixtureHost, "/fixed.txt", "private-tag", "first.example"} {
		if strings.Contains(fmt.Sprintf("%#v", plan), private) {
			t.Fatal("preview retained private input")
		}
	}
	plan.View().After()[1].ID = "discarded edit"
	if calls.Load() != 1 || f.cache != old || !slices.Equal(policy.Rules, want.Before()) {
		t.Fatal("discarding or editing the view changed source or policy")
	}

	for _, tc := range []struct {
		name string
		edit func(*Source, *string, *domain.PolicyRevision, *application.RefreshChoice)
	}{
		{"withdrawn approval", func(s *Source, _ *string, _ *domain.PolicyRevision, _ *application.RefreshChoice) { *s = Source{} }},
		{"pin changed", func(s *Source, _ *string, _ *domain.PolicyRevision, _ *application.RefreshChoice) {
			s.TrustedSHA256 = fmt.Sprintf("%x", group.Digest)
		}},
		{"address changed", func(_ *Source, u *string, _ *domain.PolicyRevision, _ *application.RefreshChoice) {
			*u += "/secret-path"
		}},
		{"policy version", func(_ *Source, _ *string, p *domain.PolicyRevision, _ *application.RefreshChoice) { p.Version++ }},
		{"same policy version", func(_ *Source, _ *string, p *domain.PolicyRevision, _ *application.RefreshChoice) {
			p.Rules[1].ID = "new-fallback"
		}},
		{"pool disabled", func(_ *Source, _ *string, p *domain.PolicyRevision, _ *application.RefreshChoice) {
			p.Pools["pool-1"] = false
		}},
		{"pool inventory", func(_ *Source, _ *string, p *domain.PolicyRevision, _ *application.RefreshChoice) {
			p.Pools["pool-2"] = true
		}},
		{"target", func(_ *Source, _ *string, _ *domain.PolicyRevision, c *application.RefreshChoice) {
			c.Target = domain.Target{Action: domain.Direct}
		}},
		{"position", func(_ *Source, _ *string, _ *domain.PolicyRevision, c *application.RefreshChoice) { c.Position = 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			approved, address := s, fileURL
			current, selected := refreshFixture()
			tc.edit(&approved, &address, &current, &selected)
			bytes, order, err := f.Confirm(plan, approved, address, current, selected)
			if err == nil || bytes != (Candidate{}) || order.BaseVersion() != 0 {
				t.Fatal("changed approval, choice or policy returned a candidate")
			}
			if strings.Contains(err.Error(), address) || strings.Contains(err.Error(), "secret-path") {
				t.Fatal("error contains the file location")
			}
		})
	}
	got, changed, err := f.check(t.Context(), s, fileURL, network)
	if err != nil || changed || got != old {
		t.Fatal("fixture revalidation failed", err)
	}
	bytes, order, err := f.Confirm(plan, s, fileURL, policy, choice)
	if err != nil || bytes != old.Candidate() || bytes.Content() != raw || !slices.Equal(order.After(), want.After()) ||
		f.cache != old || !slices.Equal(policy.Rules, want.Before()) || calls.Load() != 2 {
		t.Fatal("confirmation did not return the original bytes and order", err)
	}

	t.Run("local exception shadowed", func(t *testing.T) {
		current, selected := refreshFixture()
		local := domain.Binding{ID: "exception", Kind: domain.Local, Target: domain.Target{Action: domain.Direct},
			Digest: sha256.Sum256([]byte("DOMAIN,first.example"))}
		current.Rules = slices.Insert(current.Rules, 1, local)
		preview, err := f.Preview(s, fileURL, current, selected)
		if err != nil {
			t.Fatal(err)
		}
		evidence := map[domain.Binding]bool{current.Rules[0]: false, group: true, local: true}
		impact := preview.View().Explain(3000, evidence)
		if impact.Effect != domain.Changed || impact.Before.Rule != local || impact.After.Rule != group ||
			impact.After.Position != selected.Position || !slices.Equal(impact.After.Shadowed, []domain.Binding{local}) {
			t.Fatal("preview missed the local exception displaced by the downloaded group")
		}
		file, confirmed, err := f.Confirm(preview, s, fileURL, current, selected)
		wantOrder := []domain.Binding{current.Rules[0], group, local, current.Rules[2]}
		if err != nil || file != old.Candidate() || !slices.Equal(confirmed.After(), wantOrder) || calls.Load() != 2 {
			t.Fatal("confirmation lost the exception, changed the bytes or refetched", err)
		}
	})
}

func TestFileRefreshSameRevisionReplacement(t *testing.T) {
	const first, second = "first.example\n", "second.example\n"
	var calls atomic.Int32
	network := localTLS(t, func(w http.ResponseWriter, _ *http.Request) {
		switch calls.Add(1) {
		case 1:
			w.Header().Set("ETag", `"one"`)
			io.WriteString(w, first)
		case 2:
			w.Header().Set("ETag", `"one"`)
			io.WriteString(w, second)
		case 3, 5:
			w.Header().Set("ETag", `"two"`)
			io.WriteString(w, second)
		case 4:
			w.WriteHeader(503)
		default:
			t.Error("unexpected GET")
		}
	})
	var f HTTPSFile
	s := fixtureSource
	p, c := refreshFixture()
	old, _, err := f.check(t.Context(), s, fileURL, network)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.Preview(s, fileURL, p, c)
	if err != nil {
		t.Fatal(err)
	}
	kept, changed, err := f.check(t.Context(), s, fileURL, network)
	if err == nil || changed || kept != old {
		t.Fatal("conflicting validator replaced good bytes")
	}
	bytes, _, err := f.Confirm(plan, s, fileURL, p, c)
	if err != nil || bytes.Content() != first {
		t.Fatal("failed same-revision check lost original candidate", err)
	}

	newCache, changed, err := f.check(t.Context(), s, fileURL, network)
	if err != nil || !changed || newCache.Candidate().Content() != second {
		t.Fatal("replacement GET failed", err)
	}
	bytes, order, err := f.Confirm(plan, s, fileURL, p, c)
	if err == nil || bytes != (Candidate{}) || order.BaseVersion() != 0 {
		t.Fatal("same source revision substituted different bytes after preview")
	}
	newPlan, err := f.Preview(s, fileURL, p, c)
	if err != nil {
		t.Fatal(err)
	}
	bytes, order, err = f.Confirm(newPlan, s, fileURL, p, c)
	if err != nil || bytes.Content() != second {
		t.Fatal("new preview could not confirm its bytes", err)
	}

	revised := s
	revised.Revision++
	kept, changed, err = f.check(t.Context(), revised, fileURL, network)
	if err == nil || changed || kept != newCache {
		t.Fatal("failed revision did not preserve last cache")
	}
	for _, approved := range []Source{s, revised} {
		if _, err := f.Preview(approved, fileURL, p, c); err == nil {
			t.Fatal("failed revision made old cache eligible")
		}
		if _, _, err := f.Confirm(newPlan, approved, fileURL, p, c); err == nil {
			t.Fatal("confirmed stale source revision")
		}
	}
	_, changed, err = f.check(t.Context(), revised, fileURL, network)
	if err != nil || changed {
		t.Fatal("identical bytes on next revision", err)
	}
	p.Rules = order.After() // A trusted read of an existing group with this digest.
	p.Version++
	c.BaseVersion = p.Version
	noop, err := f.Preview(revised, fileURL, p, c)
	if err != nil || noop.Changed() {
		t.Fatal("revision-only change requested a handoff", err)
	}
	bytes, order, err = f.Confirm(noop, revised, fileURL, p, c)
	if err != nil || bytes != (Candidate{}) || order.BaseVersion() != 0 || calls.Load() != 5 {
		t.Fatal("unchanged content produced a handoff or extra GET", err)
	}
}

func TestFileRefreshCandidateLifetime(t *testing.T) {
	for _, tc := range []struct {
		name        string
		replace     bool
		newInstance bool
	}{
		{name: "same bytes remain current"},
		{name: "replacement then original bytes", replace: true},
		{name: "recreated cache", newInstance: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			network := localTLS(t, func(w http.ResponseWriter, _ *http.Request) {
				if calls.Add(1) == 2 && tc.replace {
					w.Header().Set("ETag", `"b"`)
					io.WriteString(w, "second.example")
					return
				}
				w.Header().Set("ETag", `"a"`)
				io.WriteString(w, "first.example")
			})
			f := new(HTTPSFile)
			s := fixtureSource
			p, c := refreshFixture()
			check := func(wantChanged bool) Candidate {
				t.Helper()
				cache, changed, err := f.check(t.Context(), s, fileURL, network)
				if err != nil || changed != wantChanged {
					t.Fatal("unexpected refresh", changed, err)
				}
				return cache.Candidate()
			}
			first := check(true)
			plan, err := f.Preview(s, fileURL, p, c)
			if err != nil {
				t.Fatal(err)
			}
			if tc.replace {
				check(true)
			}
			if tc.newInstance {
				f = new(HTTPSFile)
			}
			lost := tc.replace || tc.newInstance
			if check(lost) != first {
				t.Fatal("expected original bytes")
			}
			requests := calls.Load()
			file, order, err := f.Confirm(plan, s, fileURL, p, c)
			if lost {
				if err == nil || file != (Candidate{}) || order.BaseVersion() != 0 {
					t.Error("original preview revived after candidate loss")
				}
			} else if err != nil || file != first || order.BaseVersion() != p.Version {
				t.Error("unchanged candidate lost its preview")
			}
			fresh, err := f.Preview(s, fileURL, p, c)
			if err != nil {
				t.Fatal(err)
			}
			file, order, err = f.Confirm(fresh, s, fileURL, p, c)
			if err != nil || file != first || order.BaseVersion() != p.Version || calls.Load() != requests {
				t.Fatal("fresh preview lost the accepted bytes or refetched")
			}
		})
	}
}

func TestFileRefreshUnavailableDuringCheck(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	network := localTLS(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			io.WriteString(w, "first.example")
			return
		}
		close(started)
		<-r.Context().Done()
	})
	var f HTTPSFile
	s := fixtureSource
	p, c := refreshFixture()
	if _, err := f.Preview(s, fileURL, p, c); err == nil {
		t.Fatal("empty cache previewed")
	}
	old, _, err := f.check(t.Context(), s, fileURL, network)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.Preview(s, fileURL, p, c)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		_, _, err := f.check(ctx, s, fileURL, network)
		finished <- err
	}()
	select {
	case <-started:
	case err := <-finished:
		t.Fatal("second request ended before reaching fixture", err)
	}
	if _, err := f.Preview(s, fileURL, p, c); err == nil {
		t.Error("preview used busy cache")
	}
	if _, _, err := f.Confirm(plan, s, fileURL, p, c); err == nil {
		t.Error("confirmation used busy cache")
	}
	cancel()
	if err := <-finished; err == nil || f.cache != old || calls.Load() != 2 {
		t.Fatal("canceled check changed cache or retried")
	}
}

func TestFileRefreshExpiryInvalidatesPreview(t *testing.T) {
	var calls atomic.Int32
	network := localTLS(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") != "" {
			t.Error("expired validator sent")
		}
		w.Header().Set("ETag", `"one"`)
		if calls.Add(1) == 2 {
			io.WriteString(w, "conflict.example")
			return
		}
		io.WriteString(w, "first.example")
	})
	var f HTTPSFile
	s := fixtureSource
	p, c := refreshFixture()
	old, _, err := f.check(t.Context(), s, fileURL, network)
	if err != nil || old.IfNoneMatch(s) == "" {
		t.Fatal("missing initial validator", err)
	}
	plan, err := f.Preview(s, fileURL, p, c)
	if err != nil {
		t.Fatal(err)
	}
	f.Expire()
	if _, err := f.Preview(s, fileURL, p, c); err == nil {
		t.Error("preview used expired cache")
	}
	if file, order, err := f.Confirm(plan, s, fileURL, p, c); err == nil || file != (Candidate{}) || order.BaseVersion() != 0 {
		t.Error("confirmation used expired cache")
	}
	if kept, changed, err := f.check(t.Context(), s, fileURL, network); err == nil || changed || kept != old.Expire() {
		t.Fatal("expiry lost content or tag history")
	}
	if _, changed, err := f.check(t.Context(), s, fileURL, network); err != nil || changed {
		t.Fatal("identical fresh bytes", err)
	}
	if _, _, err := f.Confirm(plan, s, fileURL, p, c); err == nil {
		t.Fatal("rechecking identical bytes revived an expired preview")
	}
	fresh, err := f.Preview(s, fileURL, p, c)
	if err != nil {
		t.Fatal(err)
	}
	if file, _, err := f.Confirm(fresh, s, fileURL, p, c); err != nil || file != old.Candidate() || calls.Load() != 3 {
		t.Fatal("fresh preview failed or caused an extra GET", err)
	}
}

func TestFileExpiryDuringCheck(t *testing.T) {
	var f HTTPSFile
	network := localTLS(t, func(w http.ResponseWriter, _ *http.Request) {
		f.Expire()
		io.WriteString(w, "late.example")
	})
	if got, changed, err := f.check(t.Context(), fixtureSource, fileURL, network); err == nil || changed || got.Candidate() != (Candidate{}) {
		t.Fatal("in-flight response defeated expiry")
	}
}
