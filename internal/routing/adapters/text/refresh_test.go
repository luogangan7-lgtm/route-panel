package text_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/luogangan7-lgtm/route-panel/internal/routing/adapters/text"
	"github.com/luogangan7-lgtm/route-panel/internal/routing/domain"
)

const original = "first.example\r\n"

func response(body, etag string) text.Response {
	r := text.Response{StatusCode: 200, Body: strings.NewReader(body)}
	if etag != "" {
		r.ETag = []string{etag}
	}
	return r
}

func seed(t *testing.T, pin string) (text.Source, text.Cache) {
	t.Helper()
	s := text.Source{ID: "fixture-source", Revision: 1, Format: domain.Text, Behavior: domain.Domain, TrustedSHA256: pin}
	c, changed, err := text.Refresh(s, "", text.Cache{}, response(original, `"v1"`))
	if err != nil || !changed || c.IfNoneMatch(s) != `"v1"` || c.Candidate().Content() != original ||
		c.Candidate().SHA256() != sha256.Sum256([]byte(original)) {
		t.Fatal("first 200 failed to bind the exact bytes and validator", err)
	}
	return s, c
}

func TestRefreshRevalidation(t *testing.T) {
	s, c := seed(t, "")
	next, changed, err := text.Refresh(s, c.IfNoneMatch(s), c, text.Response{StatusCode: 304, ETag: []string{`"v1"`}, Body: strings.NewReader("")})
	if err != nil || changed || next != c {
		t.Fatal("matching 304 did not reuse the validated candidate", err)
	}
	next, changed, err = text.Refresh(s, c.IfNoneMatch(s), c, response(original, `"v2"`))
	if err != nil || changed || next.Candidate() != c.Candidate() || next.IfNoneMatch(s) != `"v2"` || c.IfNoneMatch(s) != `"v1"` {
		t.Fatal("identical 200 failed to rotate just the validator", err)
	}
	assertRejected(t, s, `"v2"`, next, response("other.example\n", `"v1"`))
	raw := []byte("first.example\n")
	r := text.Response{StatusCode: 200, Body: bytes.NewReader(raw)}
	next, changed, err = text.Refresh(s, next.IfNoneMatch(s), next, r)
	clear(raw)
	if err != nil || !changed || next.Candidate().Content() != "first.example\n" || next.IfNoneMatch(s) != "" {
		t.Fatal("new raw bytes without an ETag must replace candidate and clear old condition", err)
	}
}

func TestRefreshValidatorHistory(t *testing.T) {
	for name, tag := range map[string]string{"rotation": `"v2"`, "untagged": ""} {
		t.Run(name, func(t *testing.T) {
			s, start := seed(t, "")
			current, _, err := text.Refresh(s, start.IfNoneMatch(s), start, response("second.example\n", tag))
			if err != nil || current.IfNoneMatch(s) != tag {
				t.Fatal("rotation failed", err)
			}
			assertRejected(t, s, tag, current, response("second.example\n", `"v1"`))
			assertRejected(t, s, "", current.Expire(), response("third.example\n", `"v1"`))
			back, changed, err := text.Refresh(s, tag, current, response(original, `"v1"`))
			if err != nil || !changed || back.IfNoneMatch(s) != `"v1"` {
				t.Fatal("original bytes must remain valid", err)
			}
			assertRejected(t, s, `"v1"`, back, response("third.example\n", `"v1"`))
			if _, _, err := text.Refresh(s, "", start, response(original, `"v2"`)); err != nil {
				t.Fatal("refresh modified an earlier snapshot", err)
			}
		})
	}
}

func TestRefreshValidatorLimit(t *testing.T) {
	s, current := seed(t, "")
	for i := 2; i <= 1024; i++ {
		var err error
		current, _, err = text.Refresh(s, "", current, response(original, fmt.Sprintf(`"v%d"`, i)))
		if err != nil {
			t.Fatal("premature limit", i, err)
		}
	}
	assertRejected(t, s, "", current, response(original, `"extra"`))
	assertRejected(t, s, "", current, response("other.example\n", `"v1"`))
	if _, _, err := text.Refresh(s, "", current, response(original, `"v1"`)); err != nil {
		t.Fatal("known tag refused at the limit", err)
	}
	s.Revision++
	if _, changed, err := text.Refresh(s, "", current, response("other.example\n", `"v1"`)); err != nil || !changed {
		t.Fatal("new revision inherited old bindings", err)
	}
}

func Test304RequiresMatchingRequestAndVerifiedCache(t *testing.T) {
	s, c := seed(t, fmt.Sprintf("%x", sha256.Sum256([]byte(original))))
	good := text.Response{StatusCode: 304, ETag: []string{`"v1"`}}
	for _, field := range []string{"source", "revision", "format", "behavior", "digest", "removed digest"} {
		other := s
		switch field {
		case "source":
			other.ID = "other-source"
		case "revision":
			other.Revision++
		case "format":
			other.Format = domain.MRS
		case "behavior":
			other.Behavior = domain.IPCIDR
		case "digest":
			other.TrustedSHA256 = strings.Repeat("0", 64)
		case "removed digest":
			other.TrustedSHA256 = ""
		}
		if c.IfNoneMatch(other) != "" {
			t.Fatalf("%s change reused the validator", field)
		}
		assertRejected(t, other, `"v1"`, c, good)
	}
	assertRejected(t, s, `"v1"`, text.Cache{}, good)
	assertRejected(t, s, "", c, good)
	assertRejected(t, s, `"stale"`, c, good)
	expired := c.Expire()
	if expired.IfNoneMatch(s) != "" || expired.Candidate() != c.Candidate() || c.IfNoneMatch(s) != `"v1"` {
		t.Fatal("expiration must clear only the new snapshot's validator")
	}
	assertRejected(t, s, c.IfNoneMatch(s), expired, good)
	assertRejected(t, s, "", expired, good)
	untagged, _, err := text.Refresh(s, "", c, response(original, ""))
	if err != nil || untagged.IfNoneMatch(s) != "" {
		t.Fatal("failed to set up an unconditional cached candidate", err)
	}
	assertRejected(t, s, "", untagged, text.Response{StatusCode: 304})
	for _, tags := range [][]string{nil, {`"other"`}, {`W/"v1"`}, {`"v1", "v2"`}, {`"v1"`, `"v1"`}} {
		assertRejected(t, s, `"v1"`, c, text.Response{StatusCode: 304, ETag: tags})
	}
	for _, body := range []io.Reader{strings.NewReader("unexpected"), iotest.ErrReader(errors.New("private-reader-error"))} {
		r := good
		r.Body = body
		assertRejected(t, s, `"v1"`, c, r)
	}
}

func TestRefreshFailurePreservesCandidateAndCondition(t *testing.T) {
	s, c := seed(t, fmt.Sprintf("%x", sha256.Sum256([]byte(original))))
	for _, body := range []io.Reader{
		nil, strings.NewReader(""), strings.NewReader("<html>private-fixture</html>"), strings.NewReader("other.example\n"),
		strings.NewReader(strings.Repeat("x", text.MaxBytes+1)), strings.NewReader("\x1f\x8b\x08"),
		io.MultiReader(strings.NewReader(original), iotest.ErrReader(errors.New("private-reader-error"))),
	} {
		assertRejected(t, s, `"v1"`, c, text.Response{StatusCode: 200, ETag: []string{`"v2"`}, Body: body})
	}
	for _, code := range []int{206, 301, 404, 500} {
		assertRejected(t, s, "", c, text.Response{StatusCode: code, Body: unreadable{t}})
	}
	for _, code := range []int{200, 304} {
		assertRejected(t, s, `"v1"`, c, text.Response{StatusCode: code, ETag: []string{`"v1"`}, ContentEncoding: []string{"gzip"}, Body: unreadable{t}})
		assertRejected(t, s, `"v1"`, c, text.Response{StatusCode: code, ETag: []string{`"v1"`}, Uncompressed: true, Body: unreadable{t}})
	}
	for _, tags := range [][]string{{""}, {"*"}, {`""`}, {`unquoted`}, {`W/"weak"`}, {`"a","b"`}, {`"a"`, `"a"`},
		{"\"a\r\nb\""}, {`"a/b"`}, {`"` + strings.Repeat("a", 65) + `"`}} {
		assertRejected(t, s, "", c, text.Response{StatusCode: 200, ETag: tags, Body: unreadable{t}})
	}
	if next, changed, err := text.Refresh(s, c.IfNoneMatch(s), c, text.Response{StatusCode: 304, ETag: []string{`"v1"`}}); err != nil || changed || next != c {
		t.Fatal("old condition unusable after failed responses", err)
	}
}

func TestRefreshRevisionBindsDeclaration(t *testing.T) {
	s, pinned := seed(t, fmt.Sprintf("%x", sha256.Sum256([]byte(original))))
	t.Run("digest removed", func(t *testing.T) {
		unpinned := s
		unpinned.TrustedSHA256 = ""
		assertRejected(t, unpinned, "", pinned, response("other.example\n", `"v2"`))
	})
	plain, c := seed(t, "")
	t.Run("behavior changed", func(t *testing.T) {
		ip := plain
		ip.Behavior = domain.IPCIDR
		assertRejected(t, ip, "", c, response("192.0.2.0/24", `"ip"`))
	})
	t.Run("conflicting validator after expiry", func(t *testing.T) {
		expired := c.Expire()
		assertRejected(t, plain, "", expired, response("other.example\n", `"v1"`))
		next, changed, err := text.Refresh(plain, "", expired, response(original, `"v1"`))
		if err != nil || changed || next != c {
			t.Fatal("fresh response failed to restore the original condition", err)
		}
	})
}

func TestRefreshSourceAndRevision(t *testing.T) {
	s, c := seed(t, "")
	for _, id := range []string{"", "https://private-fixture:secret@example.test/rules"} {
		other := s
		other.ID = id
		assertRejected(t, other, "", text.Cache{}, response(original, ""))
	}
	foreign := s
	foreign.ID = "other-source"
	assertRejected(t, foreign, "", c, response(original, ""))
	invalid := s
	invalid.Revision = 0
	assertRejected(t, invalid, "", text.Cache{}, response(original, ""))
	assertRejected(t, s, `"v1"`, c, response("other.example\n", `"v1"`))

	updated := s
	updated.Revision++
	updated.TrustedSHA256 = fmt.Sprintf("%x", c.Candidate().SHA256())
	next, changed, err := text.Refresh(updated, "", c, response(original, `"v2"`))
	if err != nil || changed || next.IfNoneMatch(updated) != `"v2"` || next.IfNoneMatch(s) != "" {
		t.Fatal("new revision did not independently validate identical bytes", err)
	}
	assertRejected(t, s, "", next, response(original, ""))
	cidr := text.Source{ID: s.ID, Revision: updated.Revision + 1, Format: domain.Text, Behavior: domain.IPCIDR}
	assertRejected(t, cidr, "", next, response(original, ""))
	parsed, changed, err := text.Refresh(cidr, "", next, response("192.0.2.0/24", `"ip"`))
	if err != nil || !changed || parsed.Candidate().Content() != "192.0.2.0/24" {
		t.Fatal("new declaration did not validate the replacement", err)
	}
}

func assertRejected(t *testing.T, s text.Source, sent string, old text.Cache, r text.Response) {
	t.Helper()
	next, changed, err := text.Refresh(s, sent, old, r)
	if err == nil || changed || next != old {
		t.Fatal("failed refresh must return the original candidate and conditions")
	}
	for _, value := range []string{"private", "secret", "https://", "example", "fixture-source", `"v1"`, `"v2"`, s.TrustedSHA256} {
		if value != "" && strings.Contains(err.Error(), value) {
			t.Fatal("refresh error disclosed input")
		}
	}
}
