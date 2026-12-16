package provider

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/application"
	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/domain"
)

const link = "https://feed.example.com/private-catalog"
const fixture = `{"proxies":[{"name":"one","type":"http","server":"127.0.0.1","port":19191}]}`

func approved(address string) HTTPSApproval {
	return HTTPSApproval{
		Catalog:       application.SourceRevision{Source: "travel", Revision: 9},
		AddressSHA256: sha256.Sum256([]byte(address)), Destination: netip.MustParseAddr("8.8.8.8"),
		ValidUntil: time.Now().Add(time.Minute),
	}
}

func TestRequireLinkApprovalBeforeDial(t *testing.T) {
	a := approved(link)
	n := httpsNetwork{dial: func(context.Context, string, string) (net.Conn, error) {
		t.Error("unexpected dial")
		return nil, application.ErrUnavailableCatalog
	}}
	reject := func(ctx context.Context, p HTTPSApproval, id domain.SourceID, address string) {
		t.Helper()
		if got, err := p.fetch(ctx, id, address, n); got != nil || err != application.ErrUnavailableCatalog {
			t.Fatal("unsafe result", err)
		}
	}
	reject(t.Context(), a, "home", link)
	reject(t.Context(), a, "travel", link+"2")
	b := a
	b.ValidUntil = time.Now().Add(-time.Second)
	reject(t.Context(), b, "travel", link)
	b = a
	b.Catalog.Revision = 0
	reject(t.Context(), b, "travel", link)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	reject(ctx, a, "travel", link)
	if got, err := a.Fetch(ctx, "travel", link); got != nil || err != application.ErrUnavailableCatalog {
		t.Fatal("cancelled public entry")
	}
	for _, bad := range []string{"http://feed.example.com/p", link + "?foo", "https://user@feed.example.com/p", link + "#x", "https://127.0.0.1/p", "https://feed.example.com:8443/p", link + "/../escape", link + "%20", link + strings.Repeat("a", 8192)} {
		reject(t.Context(), approved(bad), "travel", bad)
	}
	for _, ip := range []string{"::1", "::ffff:8.8.8.8", "0.1.2.3", "10.0.1.1", "100.64.0.1", "127.0.0.1", "169.254.1.2", "172.31.255.255", "192.0.0.9", "192.0.2.1", "192.31.196.2", "192.52.193.2", "192.88.99.2", "192.168.1.2", "192.175.48.1", "198.18.0.1", "198.51.100.2", "203.0.113.9", "224.0.0.2", "240.0.0.1"} {
		b = a
		b.Destination = netip.MustParseAddr(ip)
		reject(t.Context(), b, "travel", link)
	}
}

func TestHTTPSUsesEarliestDeadline(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		parent, approval, want time.Duration
	}{
		{"cap", 30, 60, 10}, {"control", 2, 20, 2}, {"approval", 30, 3, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				ctx, cancel := context.WithTimeout(t.Context(), tc.parent*time.Second)
				defer cancel()
				a := approved(link)
				a.ValidUntil = start.Add(tc.approval * time.Second)
				done := make(chan struct{})
				n := httpsNetwork{dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
					defer close(done)
					<-ctx.Done()
					return nil, ctx.Err()
				}}
				got, err := a.fetch(ctx, "travel", link, n)
				<-done
				if got != nil || err != application.ErrUnavailableCatalog || time.Since(start) != tc.want*time.Second {
					t.Fatal("late result", err, time.Since(start))
				}
			})
		})
	}
}

func testFeed(t *testing.T, h http.HandlerFunc) httpsNetwork {
	t.Helper()
	server := httptest.NewUnstartedServer(h)
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	t.Cleanup(server.Close)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	return httpsNetwork{roots: roots, dial: func(ctx context.Context, network, endpoint string) (net.Conn, error) {
		if network != "tcp4" || endpoint != "8.8.8.8:443" {
			t.Error("unbound destination")
			return nil, application.ErrUnavailableCatalog
		}
		return new(net.Dialer).DialContext(ctx, "tcp4", server.Listener.Addr().String())
	}}
}

func TestHTTPSRefreshAndFailureIsolation(t *testing.T) {
	var requests atomic.Int32
	n := testFeed(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "feed.example.com" || r.Method != "GET" || r.URL.RequestURI() != "/private-catalog" || r.TLS.ServerName != r.Host ||
			r.Header.Get("Accept-Encoding") != "identity" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Error("request binding")
		}
		switch requests.Add(1) {
		case 1:
			w.Header().Set("Subscription-Userinfo", "upload=7; download=3; total=100")
			io.WriteString(w, fixture)
		case 2:
			w.Header().Set("Location", link)
			w.WriteHeader(302)
		default:
			t.Error("unapproved retry")
		}
	})
	a := approved(link)
	reading, err := a.fetch(t.Context(), "travel", link, n)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reading.ReadSubscription("home"); err != application.ErrUnavailableCatalog {
		t.Fatal("wrong source")
	}
	var o application.SourceObservation
	target := application.SourceRevision{Source: "travel"}
	at := time.Now().UnixMilli()
	p, err := o.Refresh(target, at, nil, nil, reading)
	old, ok := o.LastSuccess()
	if err != nil || !ok || old.Catalog.Revision != 9 || p.CandidateSHA256 != sha256.Sum256([]byte(fixture)) || old.Provider.UsedBytes.Value != 10 ||
		old.Provider.TotalBytes.Value != 100 || len(p.Added) != 1 || strings.Contains(fmt.Sprint(p, old, reading), "private-catalog") {
		t.Fatal("preview or metadata", err)
	}
	exposed, _ := reading.ReadSubscription("travel")
	exposed.Catalog.Nodes[0] = "edited"
	again, _ := reading.ReadSubscription("travel")
	if !reflect.DeepEqual(old, again) {
		t.Fatal("mutable receipt")
	}
	failed, err := a.fetch(t.Context(), "travel", link, n)
	if failed != nil || err != application.ErrUnavailableCatalog || requests.Load() != 2 {
		t.Fatal("redirect or leaked failure", err)
	}
	if _, err := o.Refresh(target, max(at+1, time.Now().UnixMilli()), nil, nil, failed); err != application.ErrUnavailableCatalog {
		t.Fatal(err)
	}
	if got, ok := o.LastSuccess(); !ok || !reflect.DeepEqual(old, got) || o.LastSuccessUnixMilli != at || o.LastAttemptError() == nil {
		t.Fatal("previous observation lost")
	}
}

func TestRejectUnexpectedHTTPSResponse(t *testing.T) {
	for _, mode := range []string{"certificate", "digest", "header", "body", "partial", "trailer", "missing-length", "pinned", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var called atomic.Int32
			n := testFeed(t, func(w http.ResponseWriter, r *http.Request) {
				called.Add(1)
				switch mode {
				case "header":
					w.Header().Set("X-Extra", strings.Repeat("z", 20<<10))
				case "body":
					w.Header().Set("Content-Length", fmt.Sprint(MaxBytes+1))
				case "partial":
					w.Header().Set("Content-Length", fmt.Sprint(len(fixture)+7))
				case "trailer":
					w.Header().Set("Trailer", "X-End")
					w.(http.Flusher).Flush()
				case "missing-length", "pinned":
					w.(http.Flusher).Flush()
				case "cancel":
					w.Header().Set("Content-Length", fmt.Sprint(len(fixture)))
					w.(http.Flusher).Flush()
					cancel()
					<-r.Context().Done()
					return
				}
				io.WriteString(w, fixture)
				if mode == "trailer" {
					w.Header().Set("X-End", "unexpected")
				}
			})
			addr := link
			if mode == "certificate" {
				addr = "https://wrong.feed.example.com/private-catalog"
			}
			a := approved(addr)
			if mode == "pinned" || mode == "trailer" {
				a.BodySHA256 = sha256.Sum256([]byte(fixture))
			}
			if mode == "digest" {
				a.BodySHA256 = sha256.Sum256([]byte("other"))
			}
			got, err := a.fetch(ctx, "travel", addr, n)
			if mode == "pinned" {
				if err != nil || got == nil {
					t.Fatal("trusted complete receipt", err)
				}
			} else if err != application.ErrUnavailableCatalog || got != nil {
				t.Fatal("invalid response accepted", err)
			}
			if (mode == "certificate" && called.Load() != 0) || (mode != "certificate" && called.Load() != 1) {
				t.Fatal("wrong request count", called.Load())
			}
		})
	}
}
