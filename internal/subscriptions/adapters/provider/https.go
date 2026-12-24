package provider

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/application"
	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/domain"
)

// HTTPSApproval comes from a trusted caller, separately from the supplied link.
// Destination pins the approved IPv4. BodySHA256 covers the decoded entity.
type HTTPSApproval struct {
	Catalog                   application.SourceRevision
	AddressSHA256, BodySHA256 [32]byte
	Destination               netip.Addr
	ValidUntil                time.Time
	// After consent, FetchFeed reports a single fixed reason on failure.
	ReportFeedProblem func(FeedProblem)
}

// Fetch closes the connection and returns only a source-bound catalog and usage.
func (a HTTPSApproval) Fetch(ctx context.Context, id domain.SourceID, address string) (application.SubscriptionReader, error) {
	return a.fetch(ctx, id, address, httpsNetwork{dial: new(net.Dialer).DialContext})
}

type httpsNetwork struct {
	dial  func(context.Context, string, string) (net.Conn, error)
	roots *x509.CertPool
}

type downloaded application.SourceReading

func (d downloaded) ReadSubscription(id domain.SourceID) (application.SourceReading, error) {
	if d.Catalog.Source != id {
		return application.SourceReading{}, application.ErrUnavailableCatalog
	}
	d.Catalog.Nodes = slices.Clone(d.Catalog.Nodes)
	return application.SourceReading(d), nil
}

const feedHost = `([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}`
const feedPath = `(/[a-zA-Z0-9._~-]+)+$`

var feedURL = regexp.MustCompile(`^https://` + feedHost + `(:443)?` + feedPath)

// Exclude the IANA IPv4 special-purpose registry, including globally reachable exceptions.
var special = [...]netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.31.196.0/24"), netip.MustParsePrefix("192.52.193.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("192.175.48.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
}

func allowedDestination(ip netip.Addr) bool {
	if !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, prefix := range special {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func (a HTTPSApproval) fetch(parent context.Context, id domain.SourceID, address string, n httpsNetwork) (application.SubscriptionReader, error) {
	var result application.SourceReading
	problem := a.receive(parent, id, address, n, nil, func(r application.SourceReading, data []byte) FeedProblem {
		var err error
		result, err = offlineCatalog(r, data)
		if err != nil {
			return FeedFormat
		}
		return ""
	})
	if problem != "" {
		return nil, application.ErrUnavailableCatalog
	}
	return downloaded(result), nil
}

func (a HTTPSApproval) receive(parent context.Context, id domain.SourceID, address string, n httpsNetwork,
	feedValidator func(string) bool, accept func(application.SourceReading, []byte) FeedProblem) FeedProblem {
	online := feedValidator != nil
	valid := feedValidator
	if !online {
		valid = feedURL.MatchString
	}
	if parent == nil || id != a.Catalog.Source || !sourceID.MatchString(string(id)) || a.Catalog.Revision == 0 ||
		len(address) > 8192 || sha256.Sum256([]byte(address)) != a.AddressSHA256 || !valid(address) || !allowedDestination(a.Destination) {
		return FeedAddress
	}
	deadline := time.Now().Add(10 * time.Second)
	if a.ValidUntil.Before(deadline) {
		deadline = a.ValidUntil
	}
	ctx, cancel := context.WithDeadline(parent, deadline)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if ctx.Err() != nil {
		return FeedConnect
	}
	if err != nil || len(req.URL.Hostname()) > 253 {
		return FeedAddress
	}
	for segment := range strings.SplitSeq(req.URL.Path, "/") {
		if segment == "." || segment == ".." {
			return FeedAddress
		}
	}
	if online {
		req.Header.Set("User-Agent", "clash.meta/1.19.35 RoutePanel")
		req.Header.Set("Accept-Encoding", "gzip")
	} else {
		req.Header.Set("Accept-Encoding", "identity")
	}
	if ip, err := netip.ParseAddr(req.URL.Hostname()); err == nil && ip != a.Destination {
		return FeedAddress
	}
	port := req.URL.Port()
	if port == "" {
		port = "443"
		if req.URL.Scheme == "http" {
			port = "80"
		}
	}
	tr := &http.Transport{
		DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16 << 10,
		TLSClientConfig: &tls.Config{RootCAs: n.roots, MinVersion: tls.VersionTLS12},
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return n.dial(ctx, "tcp4", net.JoinHostPort(a.Destination.String(), port))
		},
	}
	defer tr.CloseIdleConnections()
	// One transaction, with no environment proxy, redirect handling or cookie jar.
	res, err := tr.RoundTrip(req)
	if err != nil {
		return connectionProblem(err)
	}
	defer res.Body.Close()
	if len(res.Trailer) != 0 {
		return FeedIncomplete
	}
	reader := Reader{Approved: a.Catalog, ObservedUnixMilli: time.Now().UnixMilli(), ExpectedSHA256: a.BodySHA256, Address: address, Response: res}
	reading, raw, problem := reader.consume(id, online)
	if problem != "" {
		return problem
	}
	if len(res.Trailer) != 0 || ctx.Err() != nil {
		return FeedIncomplete
	}
	problem = accept(reading, raw)
	if ctx.Err() != nil || !time.Now().Before(deadline) {
		return FeedConnect
	}
	return problem
}
