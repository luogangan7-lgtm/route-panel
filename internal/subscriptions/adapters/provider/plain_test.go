package provider

import (
	"context"
	"crypto/sha256"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/application"
)

const httpLink = "http://feed.example.com:80/private-catalog?type=clash"

func TestApprovedHTTPFeed(t *testing.T) {
	var requests, dials atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != "GET" || r.Host != "feed.example.com:80" || r.URL.RequestURI() != "/private-catalog?type=clash" || r.TLS != nil {
			t.Error("wrong target")
		}
		w.Header().Set("Subscription-Userinfo", "upload=5; download=8; total=100")
		io.WriteString(w, sourceYAML)
	}))
	defer s.Close()
	n := httpsNetwork{dial: func(ctx context.Context, network, endpoint string) (net.Conn, error) {
		dials.Add(1)
		if network != "tcp4" || endpoint != "8.8.8.8:80" {
			t.Error("wrong pinned destination")
			return nil, application.ErrUnavailableCatalog
		}
		return new(net.Dialer).DialContext(ctx, network, s.Listener.Addr().String())
	}}
	a := approved(httpLink)
	if f, err := a.fetchFeed(t.Context(), "travel", httpLink, n); err == nil || f != nil || dials.Load() != 0 {
		t.Fatal("HTTPS approval accepted HTTP")
	}
	f, err := HTTPApproval(a).fetchFeed(t.Context(), "travel", httpLink, true, n)
	if err != nil || f == nil || dials.Load() != 1 || requests.Load() != 1 {
		t.Fatal("expected exactly one approved HTTP request")
	}
	r, err := f.ReadSubscription("travel")
	if err != nil || r.ContentSHA256 != sha256.Sum256([]byte(sourceYAML)) || len(r.Catalog.Nodes) != 2 || r.Provider.UsedBytes.Value != 13 || r.Catalog.Revision != a.Catalog.Revision {
		t.Fatal("incorrect source or body")
	}
}

func TestHTTPConsentBeforeNetwork(t *testing.T) {
	unexpected := func(context.Context, string, string) (net.Conn, error) {
		t.Error("unexpected network access")
		return nil, application.ErrUnavailableCatalog
	}
	saved := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: unexpected}
	t.Cleanup(func() { net.DefaultResolver = saved })
	n := httpsNetwork{dial: unexpected}
	a := HTTPApproval(approved(httpLink))
	if ip, err := ResolveHTTPFeed(t.Context(), httpLink, false); err == nil || ip.IsValid() {
		t.Fatal("no consent to resolve")
	}
	reject := func(p HTTPApproval, address string, confirmed bool) {
		t.Helper()
		if f, err := p.fetchFeed(t.Context(), "travel", address, confirmed, n); f != nil || err != application.ErrUnavailableCatalog {
			t.Fatal("expected a fixed error before dialing")
		}
	}
	reject(a, httpLink, false)
	reject(a, httpLink+"x", true)
	b := a
	b.ValidUntil = time.Now().Add(-time.Second)
	reject(b, httpLink, true)
	b = a
	b.Destination = netip.MustParseAddr("192.168.1.1")
	reject(b, httpLink, true)
	b = a
	b.Catalog.Source = "different"
	reject(b, httpLink, true)
	for _, bad := range []string{link, "http://127.0.0.1/p", "http://router.local/p", "http://user@feed.example.com/p", "http://feed.example.com:443/p", "http://feed.example.com/a/../p", httpLink + "&type=clash", httpLink + "#name"} {
		if ip, err := ResolveHTTPFeed(t.Context(), bad, true); err == nil || ip.IsValid() {
			t.Fatal("unsafe URL")
		}
		reject(HTTPApproval(approved(bad)), bad, true)
	}
}

func TestHTTPNoRedirectOrInvalidBody(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusOK} {
		var calls atomic.Int32
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if status == http.StatusFound {
				http.Redirect(w, r, "/changed", status)
				return
			}
			io.WriteString(w, "not a subscription")
		}))
		defer s.Close()
		n := httpsNetwork{dial: func(ctx context.Context, network, endpoint string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, network, s.Listener.Addr().String())
		}}
		const address = "http://feed.example.com/private-catalog"
		f, err := HTTPApproval(approved(address)).fetchFeed(t.Context(), "travel", address, true, n)
		if err != application.ErrUnavailableCatalog || f != nil || calls.Load() != 1 {
			t.Fatalf("unexpected response or retry for %d", status)
		}
	}
}
