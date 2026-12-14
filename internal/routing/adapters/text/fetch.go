package text

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/routing/domain"
)

// HTTPSFile holds one approved source's revision binding and last good candidate
// in memory. Retain one instance per source and do not copy it after first use.
type HTTPSFile struct {
	mu          sync.Mutex
	source      Source
	addressHash [sha256.Size]byte
	cache       Cache
	checking    bool
	epoch       string
}

// Expire invalidates pending checks and previews but retains the last good bytes.
func (f *HTTPSFile) Expire() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cache = f.cache.Expire()
	f.epoch = rand.Text()
}

// Check manually fetches one exact URL supplied by the trusted approval boundary.
// A failed check returns the previous cache. A new revision stays bound even on failure.
func (f *HTTPSFile) Check(ctx context.Context, source Source, address string) (Cache, bool, error) {
	return f.check(ctx, source, address, defaultFetchNetwork())
}

func defaultFetchNetwork() fetchNetwork {
	return fetchNetwork{
		lookup: net.DefaultResolver.LookupNetIP,
		dial:   (&net.Dialer{}).DialContext,
	}
}

type fetchNetwork struct {
	lookup func(context.Context, string, string) ([]netip.Addr, error)
	dial   func(context.Context, string, string) (net.Conn, error)
	roots  *x509.CertPool
}

var (
	hexDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)
	errTarget = errors.New("invalid rule file target")
	errFetch  = errors.New("rule file request failed")
)

func (f *HTTPSFile) check(ctx context.Context, source Source, address string, network fetchNetwork) (Cache, bool, error) {
	f.mu.Lock()
	old, epoch := f.cache, f.epoch
	if f.checking {
		f.mu.Unlock()
		return old, false, errors.New("rule file check in progress")
	}
	if !validFileTarget(source, address) {
		f.mu.Unlock()
		return old, false, errTarget
	}
	hash := sha256.Sum256([]byte(address))
	if (f.source.ID != "" && source.ID != f.source.ID) || source.Revision < f.source.Revision ||
		(source.Revision == f.source.Revision && (source != f.source || hash != f.addressHash)) {
		f.mu.Unlock()
		return old, false, errors.New("invalid rule file revision")
	}
	f.source, f.addressHash, f.checking = source, hash, true
	f.mu.Unlock()

	next, changed, err := network.get(ctx, source, address, old)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checking = false
	if f.epoch != epoch {
		return f.cache, false, errors.New("rule file check expired")
	}
	// The same bytes can return after a replacement or a new file instance.
	if changed {
		f.epoch = rand.Text()
	}
	f.cache = next
	return next, changed, err
}

func validFileTarget(s Source, address string) bool {
	return approvedFileURL(address) && sourceID.MatchString(s.ID) && s.Revision != 0 &&
		s.Format == domain.Text && (s.Behavior == domain.Domain || s.Behavior == domain.IPCIDR) &&
		(s.TrustedSHA256 == "" || hexDigest.MatchString(s.TrustedSHA256))
}

func approvedFileURL(address string) bool {
	if len(address) > 8192 || strings.ContainsAny(address, "?#\\") {
		return false
	}
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.User != nil || u.String() != address {
		return false
	}
	host := u.Hostname()
	if !validDomain(host) || host != strings.ToLower(host) || (u.Host != host && u.Host != host+":443") {
		return false
	}
	for _, suffix := range strings.Fields("localhost local localdomain localnet lan internal intranet corp home mail private test invalid example onion alt arpa i2p example.com example.net example.org") {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return false
		}
	}
	return true
}

// IANA IPv4 Special-Purpose Address Registry (2026-12-08), including its
// globally reachable exceptions. IsGlobalUnicast excludes multicast separately.
var specialIPv4 = [...]netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.31.196.0/24"), netip.MustParsePrefix("192.52.193.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("192.175.48.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

func publicIPv4(ip netip.Addr) bool {
	if !ip.Is4() || !ip.IsGlobalUnicast() {
		return false
	}
	for _, prefix := range specialIPv4 {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func (n fetchNetwork) get(ctx context.Context, source Source, address string, old Cache) (Cache, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil || ctx.Err() != nil {
		return old, false, errFetch
	}
	host := req.URL.Hostname()
	ips, err := n.lookup(ctx, "ip4", host+".")
	if err != nil || len(ips) == 0 {
		return old, false, errFetch
	}
	for _, ip := range ips {
		if !publicIPv4(ip.Unmap()) {
			return old, false, errTarget
		}
	}
	target := net.JoinHostPort(ips[0].Unmap().String(), "443")
	conn, err := n.dial(ctx, "tcp4", target)
	if err != nil {
		return old, false, errFetch
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	secure := tls.Client(conn, &tls.Config{ServerName: host, RootCAs: n.roots, MinVersion: tls.VersionTLS12})
	if err := secure.HandshakeContext(ctx); err != nil {
		return old, false, errFetch
	}
	req.Close = true
	req.Header.Set("Accept-Encoding", "identity")
	if tag := old.IfNoneMatch(source); tag != "" {
		req.Header.Set("If-None-Match", tag)
	}
	if err := req.Write(secure); err != nil {
		return old, false, errFetch
	}
	// Bound the standard HTTP/1 parser before it can allocate oversized fields.
	wire := &io.LimitedReader{R: secure, N: 16 << 10}
	reader := bufio.NewReader(wire)
	resp, err := http.ReadResponse(reader, req)
	if err != nil {
		return old, false, errFetch
	}
	wire.N = math.MaxInt64 // ValidateArtifact now enforces the payload limit.
	defer func() {
		wire.N = 0 // Closing a rejected response must not drain more network bytes.
		resp.Body.Close()
	}()
	if resp.ProtoMajor != 1 || resp.ProtoMinor > 1 || len(resp.Trailer) != 0 {
		return old, false, errFetch
	}
	if resp.StatusCode == http.StatusOK {
		// EOF alone cannot distinguish a full file from a valid prefix (RFC 9112 §6.3).
		chunked := len(resp.TransferEncoding) == 1 && resp.TransferEncoding[0] == "chunked"
		if resp.ContentLength > MaxBytes || (resp.ContentLength < 0 && !chunked && source.TrustedSHA256 == "") {
			return old, false, errFetch
		}
	}
	var body io.Reader = resp.Body
	if resp.StatusCode == http.StatusNotModified {
		// ReadResponse hides bytes after 304 headers. Our single-use connection must end here.
		body = reader
	}
	next, changed, err := Refresh(source, req.Header.Get("If-None-Match"), old, Response{
		StatusCode: resp.StatusCode, ETag: resp.Header.Values("ETag"),
		ContentEncoding: resp.Header.Values("Content-Encoding"), Uncompressed: resp.Uncompressed,
		Body: body,
	})
	if ctx.Err() != nil || len(resp.Trailer) != 0 {
		return old, false, errFetch
	}
	return next, changed, err
}
