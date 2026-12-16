package provider

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/application"
)

func TestPublicFeedAddress(t *testing.T) {
	const path = "/demo-folder/profile.yaml?name=profile.yaml"
	const address = "http://8.8.8.8:49001" + path
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.Host != "8.8.8.8:49001" || r.URL.RequestURI() != path || r.TLS != nil {
			t.Error("wrong HTTP target")
		}
		io.WriteString(w, sourceYAML)
	}))
	defer server.Close()
	saved := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		t.Error("literal address must not use DNS")
		return nil, application.ErrUnavailableCatalog
	}}
	t.Cleanup(func() { net.DefaultResolver = saved })
	n := httpsNetwork{dial: func(ctx context.Context, network, endpoint string) (net.Conn, error) {
		if network != "tcp4" || endpoint != "8.8.8.8:49001" {
			t.Error("lost approved address or port")
			return nil, application.ErrUnavailableCatalog
		}
		return new(net.Dialer).DialContext(ctx, network, server.Listener.Addr().String())
	}}
	a := HTTPApproval(approved(address))
	if ip, err := ResolveHTTPFeed(t.Context(), address, false); err == nil || ip.IsValid() {
		t.Fatal("resolved without explicit consent")
	}
	if ip, err := ResolveHTTPFeed(t.Context(), address, true); err != nil || ip != a.Destination {
		t.Fatal("public IPv4 and explicit port rejected")
	}
	other := a
	other.Destination = netip.MustParseAddr("8.8.4.4")
	if f, err := other.fetchFeed(t.Context(), "travel", address, true, n); err == nil || f != nil {
		t.Fatal("literal and destination differ")
	}
	if f, err := a.fetchFeed(t.Context(), "travel", strings.Replace(address, "49001", "49002", 1), true, n); err == nil || f != nil {
		t.Fatal("unapproved port")
	}
	if f, err := a.fetchFeed(t.Context(), "travel", address, false, n); err == nil || f != nil || calls.Load() != 0 {
		t.Fatal("network before acceptance")
	}
	f, err := a.fetchFeed(t.Context(), "travel", address, true, n)
	if err != nil || f == nil || f.Protocol(0) != "hysteria2" || calls.Load() != 1 {
		t.Fatal("public port not read exactly once")
	}
}

func TestSubscriptionResponseVariants(t *testing.T) {
	const address = "https://1234.example.com/sub?token=fixture-only"
	for _, kind := range []string{"identity", "client", "chunked", "gzip", "chunked-gzip", "base64"} {
		t.Run(kind, func(t *testing.T) {
			var calls atomic.Int32
			body := sourceYAML
			if kind == "base64" {
				body = base64.StdEncoding.EncodeToString([]byte(sampleTrojan + "\n" + sampleSS))
			}
			n := testFeed(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Host != "1234.example.com" || r.TLS.ServerName != r.Host || r.URL.RequestURI() != "/sub?token=fixture-only" {
					t.Error("changed request")
				}
				if kind == "client" && (!strings.Contains(r.UserAgent(), "clash.meta/") || !strings.Contains(r.UserAgent(), "RoutePanel")) {
					http.Error(w, "choose a supported format", http.StatusNotAcceptable)
					return
				}
				var data bytes.Buffer
				if strings.Contains(kind, "gzip") {
					w.Header().Set("Content-Encoding", "gzip")
					gz := gzip.NewWriter(&data)
					io.WriteString(gz, body)
					if err := gz.Close(); err != nil {
						t.Error(err)
					}
				} else {
					data.WriteString(body)
				}
				if strings.HasPrefix(kind, "chunked") {
					w.(http.Flusher).Flush()
				}
				w.Write(data.Bytes())
			})
			if !feedAddress(address) {
				t.Fatal("numeric subdomain or token query rejected")
			}
			a := approved(address)
			f, err := a.fetchFeed(t.Context(), "travel", address, n)
			if err != nil || f == nil || calls.Load() != 1 {
				t.Fatal("valid subscription not read exactly once")
			}
			r, err := f.ReadSubscription("travel")
			if err != nil || r.ContentSHA256 != sha256.Sum256([]byte(body)) || len(r.Catalog.Nodes) != 2 {
				t.Fatal("wrong candidates or decoded digest")
			}
		})
	}
}

func TestQuotedProviderPort(t *testing.T) {
	raw := strings.ReplaceAll(sourceYAML, "port: 443", "port: '443'")
	f := parseFeed("travel", []byte(raw))
	if f == nil || f.Protocol(0) != "hysteria2" || f.Protocol(1) != "vless" || f.Excluded() != 1 {
		t.Fatal("quoted decimal port dropped otherwise valid entries")
	}
}

func TestFeedPortPolicy(t *testing.T) {
	for _, addr := range []string{
		"8.8.8.8:00080", "8.8.8.8:08080", "8.8.8.8:65536", "8.8.8.8:0", "8.8.8.8:21", "8.8.8.8:443", "8.8.8.8:+2777",
		"008.008.008.008:9000", "8.8.8.8:", "127.1:18080", "[::1]:18080", "[::ffff:8.8.8.8]:18080", "[8.8.8.8]:18080",
		"feed.local:18080", "user@feed.example.com:18080", "192.168.1.1:18080", "100.64.0.1:18080", "169.254.1.1:18080",
		"127.0.0.1:18080", "198.18.0.1:18080", "feed.example.com:1023", "feed.example.com:", "feed.example.com:80:81",
	} {
		if plainAddress("http://" + addr + "/sub") {
			t.Fatal("unsafe or ambiguous destination", addr)
		}
	}
	if !plainAddress("http://feed.example.com:1024/file") || !feedAddress("https://8.8.8.8:65535/file") || feedAddress("https://8.8.8.8:80/file") {
		t.Fatal("wrong feed port bounds")
	}
}

func TestFeedFramingAndPins(t *testing.T) {
	var zipped bytes.Buffer
	zip := func(data string) []byte {
		zipped.Reset()
		g := gzip.NewWriter(&zipped)
		io.WriteString(g, data)
		if err := g.Close(); err != nil {
			t.Fatal(err)
		}
		return bytes.Clone(zipped.Bytes())
	}
	good := zip(sourceYAML)
	for _, kind := range []string{"truncated-chunk", "truncated-gzip", "joined", "garbage", "close", "trailer", "bad-pin", "oversize", "big-gzip", "other-codec", "gzip-encoding-twice", "multiple"} {
		t.Run(kind, func(t *testing.T) {
			var calls atomic.Int32
			n := testFeed(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				switch kind {
				case "truncated-chunk", "close":
					c, b, e := w.(http.Hijacker).Hijack()
					if e != nil {
						t.Error(e)
						return
					}
					defer c.Close()
					b.WriteString("HTTP/1.1 200 OK\r\nConnection: close\r\n")
					if kind == "truncated-chunk" {
						b.WriteString("Transfer-Encoding: chunked\r\n\r\n" + strconv.FormatInt(int64(len(sourceYAML)), 16) + "\r\n" + sourceYAML + "\r\n")
					} else {
						b.WriteString("\r\n" + sourceYAML)
					}
					b.Flush()
					return
				case "trailer":
					w.Header().Add("Trailer", "X-Extra")
					io.WriteString(w, sourceYAML)
					w.Header().Set("X-Extra", "x")
					return
				case "oversize":
					w.(http.Flusher).Flush()
					io.WriteString(w, sourceYAML+strings.Repeat(" ", MaxBytes))
					return
				case "other-codec":
					w.Header().Set("Content-Encoding", "br")
					io.WriteString(w, sourceYAML)
					return
				}
				w.Header().Set("Content-Encoding", "gzip")
				switch kind {
				case "truncated-gzip":
					w.Write(good[:len(good)-1])
				case "joined":
					w.Write(good)
					w.Write(zip(" "))
				case "garbage":
					w.Write(good)
					w.Write([]byte("x"))
				case "big-gzip":
					w.Write(zip(sourceYAML + strings.Repeat(" ", MaxBytes)))
				case "bad-pin":
					w.Write(good)
				case "gzip-encoding-twice":
					w.Header().Add("Content-Encoding", "gzip")
					w.Write(good)
				case "multiple":
					w.Header().Set("Content-Encoding", "gzip, gzip")
					w.Write(good)
				}
			})
			a := approved(link)
			if kind == "bad-pin" {
				a.BodySHA256 = sha256.Sum256(good)
			}
			if f, e := a.fetchFeed(t.Context(), "travel", link, n); e != application.ErrUnavailableCatalog || f != nil || calls.Load() != 1 {
				t.Fatal("invalid body accepted, error leaked or unexpected retry")
			}
		})
	}
}

func TestFeedProblemUsesOnlyFixedCategories(t *testing.T) {
	for _, tc := range []struct {
		want        FeedProblem
		status      int
		body, usage string
	}{
		{FeedRedirect, 302, "redirect to private location", ""},
		{FeedDenied, 403, "refused secret", ""},
		{FeedStatus, 503, "diagnostic information", ""},
		{FeedFormat, 200, "<!doctype html><title>log in</title>", ""},
		{FeedNoNodes, 200, "proxies: [{name: fixture, type: unknown, server: test.example.com, port: 443}]", ""},
		{FeedNoNodes, 200, "ssr://unknown", ""},
		{FeedUsage, 200, sourceYAML, "expire=unreadable"},
		{FeedExpired, 200, sourceYAML, "expire=1"},
		{FeedCertificate, 200, sourceYAML, ""},
		{"", 200, sourceYAML, ""},
	} {
		t.Run(string(tc.want), func(t *testing.T) {
			a := approved(link)
			var reports []FeedProblem
			a.ReportFeedProblem = func(p FeedProblem) { reports = append(reports, p) }
			n := testFeed(t, func(w http.ResponseWriter, r *http.Request) {
				if tc.usage != "" {
					w.Header().Set("Subscription-Userinfo", tc.usage)
				}
				if tc.status == 302 {
					w.Header().Set("Location", "https://ignored.invalid/secret")
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			})
			if tc.want == FeedCertificate {
				n.roots = x509.NewCertPool()
			}
			f, err := a.fetchFeed(t.Context(), "travel", link, n)
			if tc.want == "" {
				if f == nil || err != nil || len(reports) != 0 {
					t.Fatal("reported failure on valid input")
				}
			} else if f != nil || err != application.ErrUnavailableCatalog || len(reports) != 1 || reports[0] != tc.want {
				t.Fatal("incorrect failure classification")
			}
		})
	}
}

func TestFeedHTTPSCustomPort(t *testing.T) {
	const address = "https://feed.example.com:10443/dir/profile.yaml?mode=standard&name=a%2Bb"
	a := approved(address)
	a.BodySHA256 = sha256.Sum256([]byte(sourceYAML))
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.ServerName != "feed.example.com" || r.Host != "feed.example.com:10443" || r.RequestURI != "/dir/profile.yaml?mode=standard&name=a%2Bb" || r.Header.Get("Accept-Encoding") != "gzip" {
			t.Error("host, TLS name, query or encoding changed")
		}
		w.Header().Set("Content-Encoding", "gzip")
		w.(http.Flusher).Flush()
		gz := gzip.NewWriter(w)
		io.WriteString(gz, sourceYAML)
		if err := gz.Close(); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	n := httpsNetwork{roots: roots, dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if network != "tcp4" || addr != "8.8.8.8:10443" {
			t.Error("custom port not dialed")
			return nil, application.ErrUnavailableCatalog
		}
		return new(net.Dialer).DialContext(ctx, network, server.Listener.Addr().String())
	}}
	if f, err := a.fetchFeed(t.Context(), "travel", address, n); err != nil || f == nil {
		t.Fatal("authenticated transfer failed")
	}
}

func TestResolveFeedProblems(t *testing.T) {
	saved := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("offline synthetic resolver")
	}}
	t.Cleanup(func() { net.DefaultResolver = saved })

	for _, tc := range []struct {
		address string
		want    FeedProblem
	}{
		{"http://8.8.8.8:49001/sub", FeedAddress},
		{"https://192.168.1.1/sub", FeedAddress},
		{"https://feed.example.com:80/sub", FeedAddress},
		{"https://feed.example.com/../sub", FeedAddress},
		{"https://feed.example.com/sub", FeedConnect},
		{"https://8.8.8.8:10443/sub?token=fixture", ""},
	} {
		t.Run(tc.address, func(t *testing.T) {
			ip, problem := ResolveFeedProblem(t.Context(), tc.address)
			if problem != tc.want || (problem == "") != ip.IsValid() {
				t.Fatal("wrong resolved destination or category")
			}
			if tc.want == "" && ip != netip.MustParseAddr("8.8.8.8") {
				t.Fatal("wrong literal destination")
			}
		})
	}
	if ip, problem := ResolveHTTPFeedProblem(t.Context(), "http://8.8.8.8:49001/sub", false); problem != FeedDenied || ip.IsValid() {
		t.Fatal("HTTP resolved without consent")
	}
	if ip, problem := ResolveHTTPFeedProblem(t.Context(), "http://8.8.8.8:49001/sub", true); problem != "" || ip != netip.MustParseAddr("8.8.8.8") {
		t.Fatal("confirmed HTTP literal rejected")
	}
	if ip, err := ResolveFeed(t.Context(), "https://feed.example.com/sub"); err != application.ErrUnavailableCatalog || ip.IsValid() {
		t.Fatal("legacy resolver error contract changed")
	}
}

func TestFeedNullAndUnsupportedClassification(t *testing.T) {
	const mixed = `proxies:
  - {name: Kept, type: hysteria2, server: test.example.com, port: 443, password: fixture}
  - {name: NullPorts, type: hysteria2, server: test.example.com, port: 443, password: fixture, ports: null}
  - {name: Unsupported, type: wireguard, server: test.example.com, port: 443, password: fixture}
`
	var reports []FeedProblem
	a := approved(link)
	a.ReportFeedProblem = func(p FeedProblem) { reports = append(reports, p) }
	n := testFeed(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, mixed)
	})
	f, err := a.fetchFeed(t.Context(), "travel", link, n)
	if err != nil || f == nil || len(reports) != 0 || f.Excluded() != 1 || f.Protocol(0) != "hysteria2" || f.Protocol(1) != "hysteria2" || f.Protocol(2) != "" {
		t.Fatal("mixed feed with null optional field or unsupported node")
	}
	r, err := f.ReadSubscription("travel")
	if err != nil || len(r.Catalog.Nodes) != 2 {
		t.Fatal("projection after exclusions")
	}
	for _, body := range []string{
		"proxies: [{name: Only, type: hysteria2, server: test.example.com, port: 443, password: null}]",
		"proxies:\n  - name: Only\n    type: hysteria2\n    server: test.example.com\n    port: 443\n    password: fixture\n    ports: [443]\n",
		"proxies: [{name: Only, type: anytls, server: test.example.com, port: 443}]",
	} {
		var got []FeedProblem
		b := approved(link)
		b.ReportFeedProblem = func(p FeedProblem) { got = append(got, p) }
		m := testFeed(t, func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, body)
		})
		if f, err := b.fetchFeed(t.Context(), "travel", link, m); err == nil || f != nil || len(got) != 1 || got[0] != FeedNoNodes {
			t.Fatalf("all-inapplicable classification: %v %v %v", err, f, got)
		}
		source := application.SourceRevision{Source: "travel", Revision: 1}
		if local, err := ImportFeed(source, []byte(body)); local != nil || err == nil {
			t.Fatal("local all-inapplicable feed accepted")
		}
	}
}
