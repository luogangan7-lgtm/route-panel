package text

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/routing/domain"
)

const fixtureHost = "rules.fixture.dev"
const fileURL = "https://" + fixtureHost + "/fixed.txt"

var fixtureSource = Source{ID: "fixture", Revision: 1, Format: domain.Text, Behavior: domain.Domain}

func TestManualHTTPSBinding(t *testing.T) {
	type step struct {
		path, condition string
		status          int
	}
	steps := []step{
		{"/fixed.txt", "", 200}, {"/fixed.txt", `"v1"`, 304},
		{"/new.txt", "", 304}, {"/new.txt", "", 200},
	}
	var requests atomic.Int32
	network := localTLS(t, func(w http.ResponseWriter, r *http.Request) {
		i := int(requests.Add(1)) - 1
		if i >= len(steps) {
			t.Error("unexpected extra request")
			return
		}
		s := steps[i]
		authority := fixtureHost
		if s.path == "/new.txt" {
			authority += ":443"
		}
		if r.Method != "GET" || r.RequestURI != s.path || r.TLS.ServerName != fixtureHost ||
			r.Host != authority || r.Header.Get("If-None-Match") != s.condition ||
			r.Header.Get("Accept-Encoding") != "identity" || r.Header.Get("Authorization") != "" {
			t.Error("incorrect wire request")
		}
		w.Header().Set("ETag", `"v1"`)
		w.WriteHeader(s.status)
		if s.status == 200 {
			io.WriteString(w, "first.example\n")
		}
	})
	var lookups int
	lookup := network.lookup
	network.lookup = func(ctx context.Context, family, name string) ([]netip.Addr, error) {
		lookups++
		return lookup(ctx, family, name)
	}
	var f HTTPSFile
	ctx, s := context.Background(), fixtureSource
	old, changed, err := f.check(ctx, s, fileURL, network)
	if err != nil || !changed || old.Candidate().Content() != "first.example\n" || old.IfNoneMatch(s) != `"v1"` {
		t.Fatal("first GET failed", err)
	}
	got, changed, err := f.check(ctx, s, fileURL, network)
	if err != nil || changed || got != old {
		t.Fatal("conditional GET failed", err)
	}

	newURL := "https://" + fixtureHost + ":443/new.txt"
	for _, other := range []string{newURL, "https://other.fixture.dev/fixed.txt", "https://" + fixtureHost + ":443/fixed.txt"} {
		got, changed, err = f.check(ctx, s, other, network)
		fetchRejected(t, got, changed, err, old)
	}
	mutated := s
	mutated.Behavior = domain.IPCIDR
	got, changed, err = f.check(ctx, mutated, fileURL, network)
	fetchRejected(t, got, changed, err, old)
	mutated.ID = "another"
	mutated.Revision++
	got, changed, err = f.check(ctx, mutated, newURL, network)
	fetchRejected(t, got, changed, err, old)

	next := s
	next.Revision++
	got, changed, err = f.check(ctx, next, newURL, network)
	fetchRejected(t, got, changed, err, old) // 304 after an unconditional GET
	got, changed, err = f.check(ctx, next, fileURL, network)
	fetchRejected(t, got, changed, err, old) // failure must still bind revision 2
	got, changed, err = f.check(ctx, s, fileURL, network)
	fetchRejected(t, got, changed, err, old)
	got, changed, err = f.check(ctx, next, newURL, network)
	if err != nil || changed || got.IfNoneMatch(next) != `"v1"` || got.IfNoneMatch(s) != "" || requests.Load() != 4 || lookups != 4 {
		t.Fatal("replacement did not independently revalidate", err)
	}
}

func TestManualHTTPSFirstCheckIsExclusive(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	network := localTLS(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		io.WriteString(w, "first.example\n")
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var f HTTPSFile
	done := make(chan bool, 1)
	go func() {
		first, changed, err := f.check(ctx, fixtureSource, fileURL, network)
		done <- err == nil && changed && first.Candidate().Content() == "first.example\n"
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("first request did not reach the fixture")
	}
	got, changed, err := f.check(ctx, fixtureSource, fileURL, network)
	close(release)
	if !<-done || calls.Load() != 1 {
		t.Fatal("overlapping initial check issued another GET or disturbed the first")
	}
	fetchRejected(t, got, changed, err, Cache{})
	got, changed, err = f.check(ctx, fixtureSource, fileURL, network)
	if err != nil || changed || got.Candidate().Content() != "first.example\n" || calls.Load() != 2 {
		t.Fatal("next check did not resume with the validated candidate")
	}
}

func TestManualHTTPSBodyBoundary(t *testing.T) {
	const body = "second.example\n"
	chunk := fmt.Sprintf("Transfer-Encoding: chunked\r\n\r\n%x\r\n%s\r\n", len(body), body)
	for _, tc := range []struct {
		name, wire, trusted string
		accept              bool
	}{
		{"close only", "\r\n" + body, "", false},
		{"close with digest", "\r\n" + body, body, true},
		{"close with wrong digest", "\r\n" + body, body + "third.example\n", false},
		{"complete chunks", chunk + "0\r\n\r\n", "", true},
		{"missing final chunk", chunk, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			network := localTLS(t, func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) == 1 {
					w.Header().Set("ETag", `"v1"`)
					io.WriteString(w, "first.example\n")
					return
				}
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error("could not write fixture response")
					return
				}
				defer conn.Close()
				io.WriteString(conn, "HTTP/1.1 200 OK\r\nConnection: close\r\n"+tc.wire)
			})
			var f HTTPSFile
			s := fixtureSource
			old, _, err := f.check(t.Context(), s, fileURL, network)
			if err != nil {
				t.Fatal("seed GET failed", err)
			}
			if tc.trusted != "" {
				s.Revision++
				s.TrustedSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(tc.trusted)))
			}
			got, changed, err := f.check(t.Context(), s, fileURL, network)
			if tc.accept {
				if err != nil || !changed || got.Candidate().Content() != body {
					t.Fatal("complete body refused", err)
				}
			} else {
				fetchRejected(t, got, changed, err, old)
			}
		})
	}
}

func TestManualHTTPSFailureKeepsCandidate(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	for _, reason := range []string{"invalid text", "interrupted", "redirect", "encoding", "headers", "body", "trailer", "wrong condition", "duplicate validator", "304 bytes", "malformed header", "cancel"} {
		t.Run(reason, func(t *testing.T) {
			var calls atomic.Int32
			started := make(chan struct{})
			network := localTLS(t, func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				w.Header().Set("ETag", `"v1"`)
				if n == 1 {
					io.WriteString(w, "first.example\n")
					return
				}
				if n != 2 {
					t.Error("unexpected retry or redirect")
					return
				}
				switch reason {
				case "invalid text":
					io.WriteString(w, "<secret-fixture>")
				case "interrupted":
					w.Header().Set("Content-Length", "99")
					io.WriteString(w, "first.example\n")
				case "redirect":
					w.Header().Set("Location", "https://other.fixture.dev/secret-fixture")
					w.WriteHeader(302)
				case "encoding":
					w.Header().Set("Content-Encoding", "gzip")
					io.WriteString(w, "first.example\n")
				case "headers":
					w.Header().Set("X-Large", strings.Repeat("x", 64<<10))
					io.WriteString(w, "first.example\n")
				case "body":
					w.Header().Set("ETag", `"new"`)
					io.WriteString(w, strings.Repeat("a.co\n", MaxBytes/5+1))
				case "trailer":
					w.Header().Set("Trailer", "ETag")
					w.(http.Flusher).Flush()
					io.WriteString(w, "first.example\n")
					w.Header().Set("ETag", `"late"`)
				case "wrong condition":
					w.Header().Set("ETag", `"wrong"`)
					w.WriteHeader(304)
				case "duplicate validator":
					w.Header().Add("ETag", `"v1"`)
					w.WriteHeader(304)
				case "304 bytes", "malformed header":
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error("could not write fixture response")
						return
					}
					defer conn.Close()
					if reason == "304 bytes" {
						io.WriteString(conn, "HTTP/1.1 304 Not Modified\r\nETag: \"v1\"\r\n\r\nsecret-fixture")
					} else {
						io.WriteString(conn, "HTTP/1.1 200 OK\r\nsecret-fixture\r\n\r\n")
					}
				case "cancel":
					w.WriteHeader(200)
					w.(http.Flusher).Flush()
					close(started)
					<-r.Context().Done()
				}
			})
			var f HTTPSFile
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			old, _, err := f.check(ctx, fixtureSource, fileURL, network)
			if err != nil {
				t.Fatal("seed GET failed", err)
			}
			if reason == "cancel" {
				go func() {
					select {
					case <-started:
						// The in-flight request owns this file until its body closes.
						got, changed, err := f.check(ctx, fixtureSource, fileURL, network)
						if err == nil || changed || got != old {
							t.Error("overlapping check did not preserve the current candidate")
						}
						cancel()
					case <-ctx.Done():
					}
				}()
			}
			start := time.Now()
			got, changed, err := f.check(ctx, fixtureSource, fileURL, network)
			fetchRejected(t, got, changed, err, old)
			if reason == "cancel" && time.Since(start) >= 5*time.Second {
				t.Error("body cancellation waited for the 10-second request deadline")
			}
			if calls.Load() != 2 {
				t.Fatal("failed GET replayed")
			}
		})
	}
	if logs.Len() != 0 {
		t.Fatal("download emitted a log record")
	}
}

func TestManualHTTPSAdmissionBeforeDNS(t *testing.T) {
	n := fetchNetwork{lookup: func(context.Context, string, string) ([]netip.Addr, error) {
		t.Fatal("invalid input reached DNS")
		return nil, nil
	}}
	for _, address := range []string{
		"http://rules.fixture.dev/r", "https://secret-fixture@rules.fixture.dev/r",
		fileURL + "?token=secret-fixture", fileURL + "?", fileURL + "#fragment", fileURL + "#",
		"https://127.0.0.1/r", "https://[::1]/r", "https://bad.local/r", "https://bad.home.arpa/r",
		"https://local/r", "https://bad.internal/r", "https://bad.onion/r", "https://bad.test/r",
		"https://example.org/r", "https://a.example.com/r", "https://rules.fixture.dev:/r",
		"https://rules.fixture.dev:8443/r", "https://rules.fixture.dev:0443/r",
		"https://Rules.fixture.dev/r", "https://rules.fixture.dev./r", "https://bad_name.dev/r",
	} {
		var f HTTPSFile
		got, changed, err := f.check(context.Background(), fixtureSource, address, n)
		fetchRejected(t, got, changed, err, Cache{})
	}
	for _, field := range []string{"id", "revision", "format", "digest", "canceled"} {
		var f HTTPSFile
		s := fixtureSource
		ctx, cancel := context.WithCancel(context.Background())
		switch field {
		case "id":
			s.ID = ""
		case "revision":
			s.Revision = 0
		case "format":
			s.Format = domain.YAML
		case "digest":
			s.TrustedSHA256 = "secret-fixture"
		case "canceled":
			cancel()
		}
		got, changed, err := f.check(ctx, s, fileURL, n)
		cancel()
		fetchRejected(t, got, changed, err, Cache{})
	}
}

func TestManualHTTPSRejectsEntireUnsafeDNSAnswer(t *testing.T) {
	for _, bad := range []string{"0.1.2.3", "10.0.0.1", "100.127.255.255", "127.0.0.1", "169.254.1.2", "172.31.1.1", "192.0.0.9", "192.0.2.1", "192.31.196.1", "192.52.193.1", "192.88.99.1", "192.168.1.1", "192.175.48.1", "198.19.1.1", "198.51.100.1", "203.0.113.1", "224.0.0.1", "240.0.0.1", "255.255.255.255", "::ffff:127.0.0.1", "2001:db8::1", "empty", "error"} {
		n := fetchNetwork{
			lookup: func(context.Context, string, string) ([]netip.Addr, error) {
				switch bad {
				case "empty":
					return nil, nil
				case "error":
					return nil, errors.New("secret-fixture")
				}
				return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr(bad)}, nil
			},
			dial: func(context.Context, string, string) (net.Conn, error) {
				t.Error("unsafe DNS answer reached dial")
				return nil, errors.New("unexpected dial")
			},
		}
		var f HTTPSFile
		got, changed, err := f.check(context.Background(), fixtureSource, fileURL, n)
		fetchRejected(t, got, changed, err, Cache{})
	}
}

func TestManualHTTPSVerifiesTLSCertificate(t *testing.T) {
	n := localTLS(t, func(http.ResponseWriter, *http.Request) { t.Error("request arrived with a mismatched certificate") })
	oldLookup := n.lookup
	n.lookup = func(ctx context.Context, network, name string) ([]netip.Addr, error) {
		if name != "other.fixture.dev." {
			t.Error("wrong resolver name")
		}
		return oldLookup(ctx, network, fixtureHost+".")
	}
	var f HTTPSFile
	got, changed, err := f.check(context.Background(), fixtureSource, "https://other.fixture.dev/fixed.txt", n)
	fetchRejected(t, got, changed, err, Cache{})
	n.lookup = oldLookup
	n.roots = x509.NewCertPool()
	var untrusted HTTPSFile
	got, changed, err = untrusted.check(context.Background(), fixtureSource, fileURL, n)
	fetchRejected(t, got, changed, err, Cache{})
}

func fetchRejected(t *testing.T, got Cache, changed bool, err error, old Cache) {
	t.Helper()
	if err == nil || changed || got != old {
		t.Fatal("failure did not preserve cache and change flag")
	}
	for _, private := range []string{"secret-fixture", "https://", "fixture.dev", "first.example", "fixed.txt", `"v1"`, "8.8.8.8", "x509:"} {
		if strings.Contains(err.Error(), private) {
			t.Fatal("error disclosed transport or input data")
		}
	}
}

func localTLS(t *testing.T, handler http.HandlerFunc) fetchNetwork {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{fixtureHost}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(handler)
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	return fetchNetwork{
		roots: roots,
		lookup: func(ctx context.Context, network, name string) ([]netip.Addr, error) {
			if network != "ip4" || name != fixtureHost+"." {
				t.Error("DNS must use an absolute IPv4-only query")
			}
			if _, ok := ctx.Deadline(); !ok {
				t.Error("lookup has no deadline")
			}
			return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
		},
		dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			if network != "tcp4" || address != "8.8.8.8:443" {
				t.Error("dial did not use the validated numeric address")
				return nil, errors.New("unexpected dial")
			}
			return (&net.Dialer{}).DialContext(ctx, "tcp4", srv.Listener.Addr().String())
		},
	}
}
