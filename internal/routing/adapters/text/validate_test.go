package text_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/luogangan7-lgtm/route-panel/internal/routing/adapters/text"
	"github.com/luogangan7-lgtm/route-panel/internal/routing/domain"
)

func TestValidatedCandidate(t *testing.T) {
	for _, tc := range []struct {
		name     string
		behavior domain.Behavior
		input    string
		entries  int
	}{
		{"domains CRLF", domain.Domain, "Sub-1.Example.test\r\n3.example.test\r\n", 2},
		{"duplicate domain lines", domain.Domain, "same.test\nsame.test\n", 2},
		{"IPv4 and IPv6", domain.IPCIDR, "0.0.0.0/0\n192.0.2.0/24\n2001:db8::/32\n::1/128", 4},
		{"253 byte domain", domain.Domain, strings.Repeat(strings.Repeat("a", 63)+".", 3) + strings.Repeat("z", 61), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := []byte(tc.input)
			candidate, err := text.ValidateArtifact(domain.Text, tc.behavior, iotest.OneByteReader(bytes.NewReader(source)))
			if err != nil {
				t.Fatal(err)
			}
			clear(source)
			if candidate.Content() != tc.input || candidate.Size() != len(tc.input) ||
				candidate.SHA256() != sha256.Sum256([]byte(tc.input)) || candidate.Entries() != tc.entries {
				t.Fatal("candidate differs from original bytes or entry count")
			}
		})
	}
}

func TestRejectsInvalidContent(t *testing.T) {
	for _, tc := range []struct {
		behavior domain.Behavior
		lines    []string
	}{
		{domain.Domain, []string{
			"", "\n", " \t\r\n", "# comment\n", "example.test\n\n", "example.test\r",
			"<html>failure</html>", "example.test\nproxies:\n  - name: private\n", "#!/bin/sh\nexit 0\n",
			"example.test\nrm -f marker", "example.test\n\xff", "example.test\x00", "café.test",
			"192.0.2.1", "0x7f.0x01", "192.0.2.0/24", "https://example.test", "+.example.test", "*.example.test",
			"example..test", "-bad.test", "bad-.test", "bad_name.test", "single", "example.123", "example.test.",
			strings.Repeat("a", 64) + ".test", strings.Repeat(strings.Repeat("a", 63)+".", 3) + strings.Repeat("z", 62),
		}},
		{domain.IPCIDR, []string{
			"example.test", "192.0.2.1", "192.0.2.1/24", "192.0.2.0/33", "010.0.0.0/8", "192.0.2.0/024",
			"::1/0", "2001:DB8::/32", "2001:0db8::/32", "fe80::%en0/64", "::ffff:192.0.2.0/120",
			"2001:db8::/129", "192.0.2.0/24\n\xff", "192.0.2.0/24,no-resolve",
		}},
	} {
		for _, input := range tc.lines {
			candidate, err := text.ValidateArtifact(domain.Text, tc.behavior, strings.NewReader(input))
			if err == nil || candidate != (text.Candidate{}) {
				t.Errorf("%s accepted invalid fixture %q or returned a partial candidate", tc.behavior, input)
			}
		}
	}
}

type unreadable struct{ t *testing.T }

func (r unreadable) Read([]byte) (int, error) {
	r.t.Fatal("unsupported declaration read its input")
	return 0, io.EOF
}

func TestUnsupportedDeclarationsNeverRead(t *testing.T) {
	for _, f := range []domain.Format{domain.Text, domain.YAML, domain.MRS, "unknown"} {
		for _, b := range []domain.Behavior{domain.Domain, domain.IPCIDR, domain.Classical, "unknown"} {
			if f == domain.Text && (b == domain.Domain || b == domain.IPCIDR) {
				continue
			}
			if c, err := text.ValidateArtifact(f, b, unreadable{t}); err == nil || c != (text.Candidate{}) {
				t.Errorf("accepted unsupported pair %s/%s", f, b)
			}
		}
	}
}

func TestRawByteLimit(t *testing.T) {
	const line = "aa.test\n"
	input := strings.Repeat(line, text.MaxBytes/len(line)-1) + "aaa.test"
	if c, err := text.ValidateArtifact(domain.Text, domain.Domain, strings.NewReader(input)); err != nil || c.Size() != text.MaxBytes {
		t.Fatal("valid content at the byte limit was rejected", err)
	}
	for _, tail := range []string{"\n", "\n" + strings.Repeat(line, 125)} {
		r := strings.NewReader(input + tail)
		if c, err := text.ValidateArtifact(domain.Text, domain.Domain, r); err == nil || c != (text.Candidate{}) || r.Len() != len(tail)-1 {
			t.Fatal("over-limit content was accepted, partially returned, or over-read")
		}
	}
}

func TestFailuresAreAtomicAndRedacted(t *testing.T) {
	const private = "private-fixture-value"
	for _, r := range []io.Reader{
		nil,
		io.MultiReader(strings.NewReader("example.test\n"), iotest.ErrReader(errors.New(private))),
		strings.NewReader("example.test\n" + private + "!"),
	} {
		c, err := text.ValidateArtifact(domain.Text, domain.Domain, r)
		if err == nil || strings.Contains(err.Error(), private) || c != (text.Candidate{}) {
			t.Fatal("expected a redacted error and no partial candidate")
		}
	}
}
