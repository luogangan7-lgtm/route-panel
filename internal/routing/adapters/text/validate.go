// Package text validates local plain-text routing rule candidates.
package text

import (
	"crypto/sha256"
	"errors"
	"io"
	"net/netip"
	"regexp"
	"strings"

	"github.com/luogangan7-lgtm/route-panel/internal/routing/domain"
)

// MaxBytes is the inclusive limit on the complete raw candidate.
const MaxBytes = 1 << 20

// Candidate binds the validated bytes to their digest and entry count.
type Candidate struct {
	content string
	sha256  [sha256.Size]byte
	entries int
}

func (c Candidate) Content() string           { return c.content }
func (c Candidate) SHA256() [sha256.Size]byte { return c.sha256 }
func (c Candidate) Size() int                 { return len(c.content) }
func (c Candidate) Entries() int              { return c.entries }

// ValidateArtifact returns a candidate only after the whole input passes.
func ValidateArtifact(format domain.Format, behavior domain.Behavior, src io.Reader) (Candidate, error) {
	if !format.Supports(behavior) || format != domain.Text || (behavior != domain.Domain && behavior != domain.IPCIDR) {
		return Candidate{}, errors.New("unsupported rule declaration")
	}
	if src == nil {
		return Candidate{}, errors.New("missing rule input")
	}
	raw, err := io.ReadAll(io.LimitReader(src, MaxBytes+1))
	if err != nil {
		return Candidate{}, errors.New("rule input read failed")
	}
	if len(raw) > MaxBytes {
		return Candidate{}, errors.New("rule input exceeds byte limit")
	}
	valid := validDomain
	if behavior == domain.IPCIDR {
		valid = validPrefix
	}
	c := Candidate{content: string(raw)}
	for line := range strings.Lines(c.content) {
		if rest, ok := strings.CutSuffix(line, "\n"); ok {
			line = strings.TrimSuffix(rest, "\r")
		}
		if !valid(line) {
			return Candidate{}, errors.New("invalid rule entry")
		}
		c.entries++
	}
	if c.entries == 0 {
		return Candidate{}, errors.New("empty rule input")
	}
	c.sha256 = sha256.Sum256(raw)
	return c, nil
}

var domainName = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?\.)+[A-Za-z]{2,63}$`)

func validDomain(line string) bool {
	return len(line) <= 253 && domainName.MatchString(line)
}

func validPrefix(line string) bool {
	p, err := netip.ParsePrefix(line)
	return err == nil && !p.Addr().Is4In6() && p == p.Masked() && p.String() == line
}
