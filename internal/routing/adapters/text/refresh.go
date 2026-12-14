package text

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"regexp"

	"github.com/luogangan7-lgtm/route-panel/internal/routing/domain"
)

// Source describes an already approved source revision. TrustedSHA256, when set,
// is the lowercase hex digest obtained independently of the response.
type Source struct {
	ID            string
	Revision      uint64
	Format        domain.Format
	Behavior      domain.Behavior
	TrustedSHA256 string
}

// Response carries all occurrences of each field and the original, undecoded body.
type Response struct {
	StatusCode      int
	ETag            []string
	ContentEncoding []string
	Uncompressed    bool
	Body            io.Reader
}

// Cache is the last successfully checked candidate for one source. Its zero value is empty.
type Cache struct {
	source    Source
	candidate Candidate
	etag      string
	expired   bool
	history   *binding
}

// Immutable links keep earlier cache snapshots independent without retaining old bodies.
type binding struct {
	tag, body [sha256.Size]byte
	previous  *binding
}

func (c Cache) bind(source Source, tag string, body [sha256.Size]byte) (*binding, error) {
	if c.source != source {
		c.history = nil
	}
	if tag == "" {
		return c.history, nil
	}
	key := sha256.Sum256([]byte(tag))
	count := 0
	for b := c.history; b != nil; b = b.previous {
		if b.tag == key {
			if b.body != body {
				return nil, errors.New("conflicting rule validator")
			}
			return c.history, nil
		}
		count++
	}
	if count >= 1024 {
		return nil, errors.New("rule validator limit reached")
	}
	return &binding{tag: key, body: body, previous: c.history}, nil
}

func (c Cache) Candidate() Candidate { return c.candidate }

// Expire disables revalidation but keeps the tag for detecting conflicting bytes.
func (c Cache) Expire() Cache {
	c.expired = true
	return c
}

// IfNoneMatch returns the single validator eligible for this source revision.
func (c Cache) IfNoneMatch(source Source) string {
	if !c.expired && c.source == source {
		return c.etag
	}
	return ""
}

var (
	sourceID   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	strongETag = regexp.MustCompile(`^"[A-Za-z0-9._-]{1,64}"$`)
)

// Refresh checks one response to source with the If-None-Match actually sent.
// A successful 200 can rotate the ETag even when changed is false.
func Refresh(source Source, sentETag string, current Cache, r Response) (next Cache, changed bool, err error) {
	if !sourceID.MatchString(source.ID) || source.Revision == 0 ||
		(current.source.ID != "" && current.source.ID != source.ID) ||
		source.Revision < current.source.Revision || (source.Revision == current.source.Revision && source != current.source) {
		return current, false, errors.New("invalid rule source revision")
	}
	eligible := current.IfNoneMatch(source)
	if sentETag != "" && sentETag != eligible {
		return current, false, errors.New("stale rule request")
	}
	if len(r.ContentEncoding) != 0 || r.Uncompressed {
		return current, false, errors.New("encoded rule response")
	}
	tag := ""
	if len(r.ETag) > 0 {
		if len(r.ETag) != 1 || !strongETag.MatchString(r.ETag[0]) {
			return current, false, errors.New("invalid rule validator")
		}
		tag = r.ETag[0]
	}

	switch r.StatusCode {
	case 304:
		if sentETag == "" || tag != sentETag {
			return current, false, errors.New("unmatched rule response")
		}
		if r.Body != nil {
			var probe [1]byte
			if n, err := r.Body.Read(probe[:]); n != 0 || err != io.EOF {
				return current, false, errors.New("unexpected rule response body")
			}
		}
		return current, false, nil
	case 200:
		candidate, err := ValidateArtifact(source.Format, source.Behavior, r.Body)
		if err != nil {
			return current, false, err
		}
		sum := candidate.SHA256()
		if source.TrustedSHA256 != "" && hex.EncodeToString(sum[:]) != source.TrustedSHA256 {
			return current, false, errors.New("rule digest mismatch")
		}
		history, err := current.bind(source, tag, sum)
		if err != nil {
			return current, false, err
		}
		changed := current.candidate.Size() == 0 || current.candidate.SHA256() != sum
		return Cache{source: source, candidate: candidate, etag: tag, history: history}, changed, nil
	default:
		return current, false, errors.New("unexpected rule response status")
	}
}
