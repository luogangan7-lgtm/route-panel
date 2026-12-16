package provider

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/application"
)

const sourceYAML = "mixed-port: 9999\ndns: {enable: true}\nrules: [MATCH,DIRECT]\nproxies:\n" +
	"  - {name: Home, type: hysteria2, server: test.example.org, port: 443, password: fixture-secret, skip-cert-verify: false, alpn: [h3]}\n" +
	"  - {name: Test, type: vless, server: 8.8.8.8, port: 443, tls: true, uuid: 12345678-0000-0000-0000-012345678912, servername: test.example.org, flow: xtls-rprx-vision, reality-opts: {public-key: ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnop0, short-id: '0123'}, client-fingerprint: chrome}\n" +
	"  - {name: Other, type: ss, server: test.example.org, port: 8080, password: skipped}\n"

func TestProtectedFeed(t *testing.T) {
	var calls atomic.Int32
	address := link + "?token=fixture-link&flag=clash"
	n := testFeed(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.RequestURI() != "/private-catalog?token=fixture-link&flag=clash" {
			t.Error("wrong target")
		}
		calls.Add(1)
		w.Header().Set("Subscription-Userinfo", "upload=2; download=9; total=300")
		io.WriteString(w, sourceYAML)
	})
	a := approved(address)
	if _, err := a.fetch(t.Context(), "travel", address, n); err == nil {
		t.Fatal("S1d must still reject queries")
	}
	for _, bad := range []string{"?token=one&token=two", "?token=%0a", "?a=b#fragment", "?token=", "?token=hello world"} {
		if f, err := approved(link+bad).fetchFeed(t.Context(), "travel", link+bad, n); err == nil || f != nil {
			t.Fatal("bad query")
		}
	}
	if f, err := a.fetchFeed(t.Context(), "travel", address+"x", n); err == nil || f != nil || calls.Load() != 0 {
		t.Fatal("changed address was dialed")
	}
	f, err := a.fetchFeed(t.Context(), "travel", address, n)
	if err != nil || f == nil || calls.Load() != 1 {
		t.Fatal("authorized feed", err)
	}
	got, err := f.ReadSubscription("travel")
	if err != nil || len(got.Catalog.Nodes) != 2 || got.ContentSHA256 != sha256.Sum256([]byte(sourceYAML)) || got.Provider.UsedBytes.Value != 11 || f.Excluded() != 1 {
		t.Fatal("projection")
	}
	if _, err := f.ReadSubscription("home"); err == nil {
		t.Fatal("source mismatch")
	}
	var o application.SourceObservation
	if _, err := o.Refresh(application.SourceRevision{Source: "travel"}, time.Now().UnixMilli(), nil, nil, f); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(f)
	for _, private := range []string{"fixture-secret", "fixture-link", "test.example.org", "Home", "12345678"} {
		if strings.Contains(fmt.Sprintf("%s %v %+v %#v", b, f, f, f), private) {
			t.Fatal("private feed exposed")
		}
	}
	if _, err := f.PrivateNode(t.Context(), 2); err == nil {
		t.Fatal("outside approved selection")
	}
	item, err := f.PrivateNode(t.Context(), 1)
	if err != nil || !strings.Contains(string(item), `"shortId":"0123"`) || strings.Contains(string(item), "mixed-port") || strings.Contains(string(item), "rules") || strings.Contains(string(item), "proxy-groups") {
		t.Fatal("invalid private node")
	}
}

func TestProjectionRejectsInvalidSource(t *testing.T) {
	one := "proxies:\n  - {name: A, type: hysteria2, server: test.example.org, port: 443, password: fixture}\n"
	for i, bad := range []string{"", fixture, one + one, one + strings.TrimPrefix(one, "proxies:\n"), one + "---\nproxies: []", one + " \xff",
		strings.Replace(one, "name: A", "name: A, name: B", 1),
		strings.Replace(one, "name: A", "name: &a A", 1),
		strings.Replace(one, "fixture", "!!binary YWJj", 1),
		strings.Replace(one, "fixture", "fixture, skip-cert-verify: true", 1),
		strings.Replace(one, "fixture", "fixture, dialer-proxy: DIRECT", 1),
		strings.Replace(one, "fixture", "fixture, ca: /tmp/other", 1),
		strings.Replace(one, "test.example.org", "127.0.0.1", 1),
		strings.Replace(one, "test.example.org", "10.2.3.4", 1),
		strings.Replace(one, "test.example.org", "router.local", 1),
		strings.Replace(one, "port: 443", "port: 100000", 1),
		strings.Replace(one, "port: 443", "port: 0443", 1),
		strings.Replace(one, "password: fixture", "password: ''", 1),
		strings.Repeat("#", MaxBytes+1) + "\n" + one} {
		if f := parseFeed("travel", []byte(bad)); f != nil {
			t.Fatal("accepted bad feed", i)
		}
	}
	f := parseFeed("travel", []byte(one))
	if f == nil {
		t.Fatal("ordinary YAML")
	}
	if _, err := f.node(0, netip.MustParseAddr("192.168.1.1")); err == nil {
		t.Fatal("private DNS result")
	}
	node, err := f.node(0, netip.MustParseAddr("8.8.4.4"))
	if err != nil || !strings.Contains(string(node), `"server":"8.8.4.4"`) || !strings.Contains(string(node), `"sni":"test.example.org"`) {
		t.Fatal("not bound to public answer with original SNI")
	}
}

func TestFeedNoPrivateDNSOrExpiredPreview(t *testing.T) {
	for _, address := range []string{"http://test.example.org/p", "https://feed.local/a", "https://r.home.arpa/t", "https://feed.example.org/../t", "https://user@test.example.org/p", "https://127.0.0.1/p"} {
		if ip, err := ResolveFeed(t.Context(), address); err != application.ErrUnavailableCatalog || ip.IsValid() {
			t.Fatal("bad feed destination")
		}
	}
	net := testFeed(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Subscription-Userinfo", "expire=1")
		io.WriteString(w, sourceYAML)
	})
	if f, err := approved(link).fetchFeed(t.Context(), "travel", link, net); err != application.ErrUnavailableCatalog || f != nil {
		t.Fatal("expired source")
	}
}

func TestFeedProjectionVariants(t *testing.T) {
	const body = `{"proxies":[
		{"name":"T","type":"tuic","server":"8.8.4.4","port":443,"uuid":"12345678-0000-0000-0000-012345678912","password":"fixture","udp":true},
		{"name":"V","type":"vmess","server":"8.8.4.4","port":443,"tls":true,"uuid":"12345678-0000-0000-0000-012345678912","alterId":0},
		{"name":"W","type":"vless","server":"8.8.4.4","port":443,"tls":true,"uuid":"12345678-0000-0000-0000-012345678912","network":"ws"}
	]}`
	f := parseFeed("home", []byte(body))
	if f == nil || f.Excluded() != 1 || f.Protocol(0) != "tuic" || f.Protocol(1) != "vmess" || f.Protocol(2) != "" {
		t.Fatal("protocol projection")
	}
	for _, bad := range []string{"udp: x", "type: http", "tls: false", "flow: xtls-rprx-vision", "alpn: [h3, *p]"} {
		test := "proxies: [{name: Only, type: hysteria2, server: test.example.org, port: 443, password: fixture, " + bad + "}]"
		if parseFeed("home", []byte(test)) != nil {
			t.Fatal("unsupported option")
		}
	}
}

func TestFeedSkipsNullOrUnsupportedNodes(t *testing.T) {
	const body = `mixed-port: 9999
proxies:
  - {name: V, type: vless, server: 8.8.4.4, port: 443, tls: true, uuid: 12345678-0000-0000-0000-012345678912, sni: test.example.org}
  - {name: M, type: vmess, server: 8.8.4.4, port: 443, tls: true, uuid: 12345678-0000-0000-0000-012345678912}
  - {name: H, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture}
  - {name: T, type: tuic, server: 8.8.4.4, port: 443, uuid: 12345678-0000-0000-0000-012345678912, password: fixture}
  - name: NullPortsBlock
    type: hysteria2
    server: 8.8.4.4
    port: 443
    password: fixture
    ports:
  - {name: NullPortsInline, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, ports: null}
  - {name: NullPassword, type: hysteria2, server: 8.8.4.4, port: 443, password: null}
  - {name: NullAlpn, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, alpn: null}
  - {name: Any, type: anytls, server: 8.8.4.4, port: 443, password: fixture}
`
	f := parseFeed("travel", []byte(body))
	if f == nil {
		t.Fatal("mixed feed rejected as format failure")
	}
	if len(f.nodes) != 4 || f.Excluded() != 5 {
		t.Fatalf("mixed feed: nodes=%d excluded=%d", len(f.nodes), f.Excluded())
	}
	for i, kind := range []string{"vless", "vmess", "hysteria2", "tuic"} {
		if f.Protocol(i) != kind {
			t.Fatalf("protocol %d = %q", i, f.Protocol(i))
		}
	}
	for i := range f.nodes {
		for key, value := range f.nodes[i] {
			if value == nil {
				t.Fatalf("null value retained in mapping: %s", key)
			}
		}
		item, err := f.PrivateNode(t.Context(), i)
		if err != nil || strings.Contains(string(item), ":null") || strings.Contains(string(item), "ports") || strings.Contains(string(item), "alpn") {
			t.Fatalf("private node %d: %s %v", i, item, err)
		}
	}
	for _, node := range []string{
		"{name: Only, type: hysteria2, server: 8.8.4.4, port: 443, password: null}",
		"{name: Only, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, sni: null}",
		"{name: Only, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, udp: null}",
		"{name: Only, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, alpn: null}",
		"{name: Only, type: hysteria2, server: 8.8.4.4, port: null, password: fixture}",
		"{name: Only, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, skip-cert-verify: null}",
	} {
		doc := parseDocument("travel", []byte("proxies:\n  - "+node+"\n"))
		if doc == nil || len(doc.nodes) != 0 || doc.Excluded() != 1 {
			t.Fatalf("null field not excluded: %s", node)
		}
	}
}

func TestFeedExcludesUnknownFieldsAndInvalidPorts(t *testing.T) {
	const body = `proxies:
  - {name: Kept, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture}
  - {name: UnknownPorts, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, ports: [443]}
  - {name: UnknownFoo, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, foo: bar}
  - {name: NullPort, type: hysteria2, server: 8.8.4.4, port: null, password: fixture}
  - {name: ZeroPort, type: hysteria2, server: 8.8.4.4, port: 0, password: fixture}
`
	doc := parseDocument("travel", []byte(body))
	if doc == nil {
		t.Fatal("mixed unknown/invalid nodes rejected as format failure")
	}
	if len(doc.nodes) != 1 || doc.Excluded() != 4 || doc.Protocol(0) != "hysteria2" {
		t.Fatalf("mixed unknown/invalid nodes: nodes=%d excluded=%d", len(doc.nodes), doc.Excluded())
	}
	for key, value := range doc.nodes[0] {
		if key == "ports" || key == "foo" || value == nil {
			t.Fatalf("unknown or null field retained: %s=%v", key, value)
		}
	}
	if doc.nodes[0]["port"] != 443 {
		t.Fatalf("unexpected retained port: %v", doc.nodes[0]["port"])
	}
	item, err := doc.PrivateNode(t.Context(), 0)
	if err != nil || strings.Contains(string(item), "null") || strings.Contains(string(item), `"ports"`) || strings.Contains(string(item), `"foo"`) || strings.Contains(string(item), `"port":0`) {
		t.Fatalf("private node retained null or unknown field: %s %v", item, err)
	}
	if _, err := doc.PrivateNode(t.Context(), 1); err == nil {
		t.Fatal("excluded node is selectable")
	}
	for _, node := range []string{
		"{name: InlinePorts, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, ports: [443]}",
		"{name: InlineFoo, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, foo: bar}",
		"{name: InlineNullPort, type: hysteria2, server: 8.8.4.4, port: null, password: fixture}",
		"{name: InlineZeroPort, type: hysteria2, server: 8.8.4.4, port: 0, password: fixture}",
	} {
		single := parseDocument("travel", []byte("proxies:\n  - "+node+"\n"))
		if single == nil || len(single.nodes) != 0 || single.Excluded() != 1 {
			t.Fatalf("node not excluded: %s", node)
		}
	}
}

func TestFeedKeepsStructuralRejectionWithValidSiblings(t *testing.T) {
	const valid = "  - {name: Good, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture}\n"
	wide := "  - {name: Wide, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture"
	for i := 0; i < 60; i++ {
		wide += fmt.Sprintf(", k%d: x", i)
	}
	wide += "}\n"
	var oversized strings.Builder
	oversized.WriteString("proxies:\n")
	for i := 0; i < 257; i++ {
		fmt.Fprintf(&oversized, "  - {name: N%d, type: anytls, server: 8.8.4.4, port: 443, password: fixture}\n", i)
	}
	for name, extra := range map[string]string{
		"anchor":                  "  - {name: Anchored, type: hysteria2, server: &s 8.8.4.4, port: 443, password: fixture}\n",
		"alias":                   "x: &a value\nproxies:\n" + valid + "  - {name: Aliased, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, sni: *a}\n",
		"merge":                   "  - {name: Merged, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, <<: {a: b}}\n",
		"explicit-tag":            "  - {name: Tagged, type: hysteria2, server: 8.8.4.4, port: 443, password: !!str fixture}\n",
		"duplicate-key":           "  - {name: Dup, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, password: fixture}\n",
		"duplicate-name":          "  - {name: Good, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture}\n",
		"duplicate-name-excluded": "  - {name: Good, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, ports: null}\n",
		"deep":                    "  - {name: Deep, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, alpn: [[[[x]]]]}\n",
		"wide":                    wide,
		"null-anchor":             "  - {name: NullAnchor, type: hysteria2, server: &s 8.8.4.4, port: 443, password: fixture, ports: null}\n",
	} {
		t.Run(name, func(t *testing.T) {
			body := "proxies:\n" + valid + extra
			if strings.HasPrefix(extra, "x: ") {
				body = extra
			}
			if f := parseFeed("travel", []byte(body)); f != nil {
				t.Fatal("structural hazard accepted")
			}
		})
	}
	if f := parseFeed("travel", []byte(oversized.String())); f != nil {
		t.Fatal("oversized candidate list accepted")
	}
}
