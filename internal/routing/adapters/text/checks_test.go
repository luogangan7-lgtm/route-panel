package text

import (
	"crypto/sha256"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
)

func TestFileChecksDailyAdmissionAndPreview(t *testing.T) {
	const body = "first.example\n"
	var calls atomic.Int32
	network := localTLS(t, func(w http.ResponseWriter, r *http.Request) {
		i := calls.Add(1)
		wantTag := `"v1"`
		if i == 1 || i == 6 {
			wantTag = ""
		}
		if r.Header.Get("If-None-Match") != wantTag {
			t.Error("wrong condition for the approved revision")
		}
		w.Header().Set("ETag", `"v1"`)
		switch i {
		case 1, 6:
			io.WriteString(w, body)
		case 5:
			w.Header().Set("ETag", `"v2"`)
			io.WriteString(w, "updated.example\n")
		case 2, 4:
			w.WriteHeader(http.StatusNotModified)
		case 3:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			t.Error("unexpected GET")
		}
	})
	ctx, s := t.Context(), fixtureSource
	checks := FileChecks{network: network}
	file, err := checks.Approve(CheckApproval{Source: s, Daily: true}, fileURL)
	if err != nil {
		t.Fatal(err)
	}
	old, changed, err := file.Manual(ctx, s, fileURL)
	if err != nil || !changed || old.Candidate().SHA256() != sha256.Sum256([]byte(body)) {
		t.Fatal("missing manual candidate", err)
	}
	policy, choice := refreshFixture()
	plan, err := file.Preview(s, fileURL, policy, choice)
	if err != nil {
		t.Fatal(err)
	}
	got, changed, err := file.Daily(ctx, s, fileURL, 8)
	if err != nil || changed || got != old {
		t.Fatal("daily 304 lost the manual candidate", err)
	}
	for _, day := range []uint64{8, 7, 0} {
		if _, _, err := file.Daily(ctx, s, fileURL, day); err != ErrCheckDay {
			t.Fatal("duplicate, older or zero day admitted", err)
		}
	}
	got, changed, err = file.Daily(ctx, s, fileURL, 9)
	fetchRejected(t, got, changed, err, old)
	if _, _, err := file.Daily(ctx, s, fileURL, 9); err != ErrCheckDay {
		t.Fatal("a failed attempt must consume its day")
	}
	got, changed, err = file.Manual(ctx, s, fileURL)
	if err != nil || changed || got != old {
		t.Fatal("manual retry lost the shared condition", err)
	}
	next := s
	next.Revision++
	other := s
	other.ID = "different"
	for _, input := range []struct {
		source  Source
		address string
	}{{next, fileURL}, {other, fileURL}, {s, fileURL + ".new"}} {
		if _, _, err := file.Daily(ctx, input.source, input.address, 10); err != ErrCheckApproval {
			t.Fatal("daily approval escaped its binding", err)
		}
	}
	if _, err := checks.Approve(CheckApproval{Source: s}, fileURL); err != ErrCheckApproval {
		t.Fatal("same revision changed check mode", err)
	}
	still, err := file.Preview(s, fileURL, policy, choice)
	if err != nil || !plan.Matches(still) {
		t.Fatal("rejection changed preview identity", err)
	}
	candidate, _, err := file.Confirm(plan, s, fileURL, policy, choice)
	if err != nil || candidate != old.Candidate() || calls.Load() != 4 {
		t.Fatal("rejected or failed checks disturbed the preview", err)
	}
	got, changed, err = file.Daily(ctx, s, fileURL, 10)
	if err != nil || !changed || got.Candidate().SHA256() != sha256.Sum256([]byte("updated.example\n")) {
		t.Fatal("daily replacement lost its validated digest", err)
	}
	if _, _, err := file.Confirm(plan, s, fileURL, policy, choice); err == nil {
		t.Fatal("daily replacement still accepted the manual preview")
	}
	plan, err = file.Preview(s, fileURL, policy, choice)
	if err != nil {
		t.Fatal(err)
	}
	candidate, _, err = file.Confirm(plan, s, fileURL, policy, choice)
	if err != nil || candidate != got.Candidate() {
		t.Fatal("preview did not confirm the daily candidate", err)
	}
	current, err := checks.Approve(CheckApproval{Source: next}, fileURL+".new")
	if err != nil || current != file {
		t.Fatal("revision replaced the source instance", err)
	}
	if _, _, err := file.Daily(ctx, next, fileURL+".new", 10); err != ErrCheckApproval {
		t.Fatal("new revision inherited daily permission", err)
	}
	if _, _, err := file.Manual(ctx, s, fileURL); err != ErrCheckApproval {
		t.Fatal("manual used an obsolete approval", err)
	}
	if _, err := checks.Approve(CheckApproval{Source: s, Daily: true}, fileURL); err != ErrCheckApproval {
		t.Fatal("obsolete daily permission was restored", err)
	}
	if _, _, err := file.Confirm(plan, s, fileURL, policy, choice); err == nil {
		t.Fatal("old preview survived reapproval")
	}
	got, _, err = file.Manual(ctx, next, fileURL+".new")
	if err != nil || got.Candidate() != old.Candidate() || calls.Load() != 6 {
		t.Fatal("manual-only revision failed", err)
	}
}

func TestFileChecksConcurrentTriggers(t *testing.T) {
	for _, manualFirst := range []bool{true, false} {
		name := "daily first"
		if manualFirst {
			name = "manual first"
		}
		t.Run(name, func(t *testing.T) {
			const body = "first.example\n"
			started, release := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			network := localTLS(t, func(w http.ResponseWriter, r *http.Request) {
				switch calls.Add(1) {
				case 1:
					close(started)
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
				case 2:
					io.WriteString(w, "other.example\n")
					return
				}
				io.WriteString(w, body)
			})
			ctx, s := t.Context(), fixtureSource
			checks := FileChecks{network: network}
			a, err := checks.Approve(CheckApproval{Source: s, Daily: true}, fileURL)
			if err != nil {
				t.Fatal(err)
			}
			daily, err := checks.Approve(CheckApproval{Source: s, Daily: true}, fileURL)
			if err != nil || daily != a {
				t.Fatal("two callers received different files for the same source", err)
			}
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			invoke := func(manual bool) error {
				if manual {
					_, _, err := a.Manual(ctx, s, fileURL)
					return err
				}
				_, _, err := daily.Daily(ctx, s, fileURL, 11)
				return err
			}
			done := make(chan error, 1)
			go func() { done <- invoke(manualFirst) }()
			select {
			case <-started:
			case err := <-done:
				t.Fatal("first check never reached fixture", err)
			}
			if err := invoke(!manualFirst); err != ErrCheckBusy {
				t.Error("overlapping check must return ErrCheckBusy", err)
			}
			other := s
			other.ID = "second"
			b, err := checks.Approve(CheckApproval{Source: other}, fileURL)
			if err != nil || b == a {
				t.Fatal("distinct source did not get its own file", err)
			}
			if _, _, err := b.Daily(ctx, other, fileURL, 11); err != ErrCheckApproval {
				t.Fatal("fresh source allowed daily by default", err)
			}
			if _, _, err := b.Manual(ctx, other, fileURL); err != nil || calls.Load() != 2 {
				t.Fatal("other source blocked or an overlapping GET escaped", err)
			}
			unblock()
			if err := <-done; err != nil {
				t.Fatal("winning request failed", err)
			}
			err = invoke(false)
			if manualFirst && (err != nil || calls.Load() != 3) ||
				!manualFirst && (err != ErrCheckDay || calls.Load() != 2) {
				t.Fatal("busy check consumed a day or winning daily ran twice", err)
			}
			policy, choice := refreshFixture()
			preview, err := a.Preview(s, fileURL, policy, choice)
			if err != nil {
				t.Fatal(err)
			}
			candidate, _, err := daily.Confirm(preview, s, fileURL, policy, choice)
			if err != nil || candidate.SHA256() != sha256.Sum256([]byte(body)) {
				t.Fatal("concurrent checks returned a different candidate", err)
			}
			t.Logf("requests including second source=%d, selected candidate=%x", calls.Load(), candidate.SHA256())
		})
	}
}

func TestFileChecksExpireDuringDaily(t *testing.T) {
	const body = "first.example\n"
	var calls atomic.Int32
	var file *SourceChecks
	network := localTLS(t, func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 2:
			file.Expire()
			io.WriteString(w, "late.example\n")
		default:
			if r.Header.Get("If-None-Match") != "" {
				t.Error("expired candidate sent a condition")
			}
			w.Header().Set("ETag", `"v1"`)
			io.WriteString(w, body)
		}
	})
	checks := FileChecks{network: network}
	s := fixtureSource
	var err error
	file, err = checks.Approve(CheckApproval{Source: s, Daily: true}, fileURL)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	old, _, err := file.Manual(ctx, s, fileURL)
	if err != nil {
		t.Fatal(err)
	}
	policy, choice := refreshFixture()
	plan, err := file.Preview(s, fileURL, policy, choice)
	if err != nil {
		t.Fatal(err)
	}
	got, changed, err := file.Daily(ctx, s, fileURL, 1)
	fetchRejected(t, got, changed, err, old.Expire())
	if _, _, err := file.Manual(ctx, s, fileURL); err != nil {
		t.Fatal(err)
	}
	if _, _, err := file.Confirm(plan, s, fileURL, policy, choice); err == nil || calls.Load() != 3 {
		t.Fatal("late response or identical refetch restored the obsolete preview")
	}
}

func TestFileChecksRevisionDuringRequest(t *testing.T) {
	const newBody = "new.example\n"
	var calls atomic.Int32
	var checks FileChecks
	s := fixtureSource
	next := s
	next.Revision++
	address := fileURL + ".new"
	updated := make(chan error, 1)
	network := localTLS(t, func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			w.Header().Set("ETag", `"old"`)
			io.WriteString(w, "old.example\n")
		case 2:
			if r.Header.Get("If-None-Match") != `"old"` {
				t.Error("daily check lost the manual condition")
			}
			_, err := checks.Approve(CheckApproval{Source: next, Daily: true}, address)
			updated <- err
			io.WriteString(w, "late.example\n")
		case 3:
			if r.URL.Path != "/fixed.txt.new" || r.Header.Get("If-None-Match") != "" {
				t.Error("replacement fetched the wrong address or reused an obsolete validator")
			}
			io.WriteString(w, newBody)
		default:
			t.Error("unexpected GET")
		}
	})
	checks.network = network
	file, err := checks.Approve(CheckApproval{Source: s, Daily: true}, fileURL)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, _, err := file.Manual(ctx, s, fileURL); err != nil {
		t.Fatal(err)
	}
	policy, choice := refreshFixture()
	oldPlan, err := file.Preview(s, fileURL, policy, choice)
	if err != nil {
		t.Fatal(err)
	}
	cache, changed, err := file.Daily(ctx, s, fileURL, 5)
	if err != ErrCheckApproval || changed || cache != (Cache{}) {
		t.Fatal("superseded request returned a candidate", err)
	}
	if err := <-updated; err != nil {
		t.Fatal(err)
	}
	if _, _, err := file.Daily(ctx, next, address, 5); err != ErrCheckDay {
		t.Fatal("changing revision reset the source day", err)
	}
	cache, changed, err = file.Manual(ctx, next, address)
	if err != nil || !changed || cache.Candidate().SHA256() != sha256.Sum256([]byte(newBody)) {
		t.Fatal("new revision did not verify its own bytes", err)
	}
	if _, _, err := file.Confirm(oldPlan, next, address, policy, choice); err == nil {
		t.Fatal("replacement accepted the old preview")
	}
	if _, _, err := file.Daily(ctx, s, fileURL, 6); err != ErrCheckApproval {
		t.Fatal("old trigger accepted after new candidate", err)
	}
	plan, err := file.Preview(next, address, policy, choice)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := file.Confirm(plan, next, address, policy, choice)
	if err != nil || got != cache.Candidate() || calls.Load() != 3 {
		t.Fatal("obsolete trigger altered the current candidate", err)
	}
}
