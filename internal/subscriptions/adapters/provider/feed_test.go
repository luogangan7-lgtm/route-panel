package provider

import (
	"crypto/sha256"
	"encoding/base64"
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
		strings.Replace(one, "fixture", "fixture, skip-cert-verify: 'true'", 1),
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
	if len(f.nodes) != 8 || f.Excluded() != 1 {
		t.Fatalf("mixed feed: nodes=%d excluded=%d", len(f.nodes), f.Excluded())
	}
	for i, kind := range []string{"vless", "vmess", "hysteria2", "tuic", "hysteria2", "hysteria2", "hysteria2", "anytls"} {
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
		"{name: Only, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, udp: null}",
		"{name: Only, type: hysteria2, server: 8.8.4.4, port: null, password: fixture}",
		"{name: Only, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, skip-cert-verify: null}",
	} {
		doc := parseDocument("travel", []byte("proxies:\n  - "+node+"\n"))
		if doc == nil || len(doc.nodes) != 0 || doc.Excluded() != 1 {
			t.Fatalf("null field not excluded: %s", node)
		}
	}
	for _, node := range []string{
		"{name: Only, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, sni: null}",
		"{name: Only, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, alpn: null}",
		"{name: Only, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, ports: null}",
	} {
		doc := parseDocument("travel", []byte("proxies:\n  - "+node+"\n"))
		if doc == nil || len(doc.nodes) != 1 || doc.Excluded() != 0 {
			t.Fatalf("null optional field not treated as missing: %s", node)
		}
		item, err := doc.PrivateNode(t.Context(), 0)
		if err != nil || strings.Contains(string(item), "null") || strings.Contains(string(item), `"ports"`) || strings.Contains(string(item), `"alpn"`) || strings.Contains(string(item), `"sni"`) {
			t.Fatalf("null optional field retained: %s %v", item, err)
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

type riskReporter interface {
	Risk(int) bool
}

func syntheticNodesYAML() string {
	const uuid = "12345678-0000-0000-0000-012345678912"
	key := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("x", 32)))
	return fmt.Sprintf(`mixed-port: 9999
dns: {enable: true}
rules: [MATCH,DIRECT]
proxies:
  - name: Vision
    type: vless
    server: 8.8.4.4
    port: 443
    uuid: %s
    tls: true
    servername: vision.example.org
    flow: xtls-rprx-vision
    reality-opts: {public-key: %s, short-id: '01ab'}
    client-fingerprint: chrome
  - name: WsPlain
    type: vmess
    server: 8.8.8.8
    port: 443
    uuid: %s
    alterId: 0
    cipher: auto
    network: ws
    tls: false
    servername: ws.example.org
    ws-opts:
      path: /ws?ed=2048
      headers:
        Host: ws.example.org
  - name: Hy2
    type: hysteria2
    server: 1.1.1.1
    port: 443
    password: fixture-hy2
    ports: null
    fast-open: true
    skip-cert-verify: true
    sni: hy2.example.org
    alpn: [h3]
  - name: Tuic
    type: tuic
    server: 9.9.9.9
    port: 443
    uuid: %s
    password: fixture-tuic
    sni: tuic.example.org
    alpn: [h3]
    disable-sni: true
    congestion-controller: bbr
    reduce-rtt: true
    udp-relay-mode: native
    fast-open: true
    skip-cert-verify: true
  - name: Any
    type: anytls
    server: 4.2.2.2
    port: 443
    password: fixture-anytls
    sni: anytls.example.org
    client-fingerprint: chrome
    idle-session-check-interval: 30
    idle-session-timeout: 30
    udp: true
    skip-cert-verify: true
`, uuid, key, uuid, uuid)
}

func TestSyntheticSubscriptionNodes(t *testing.T) {
	f := parseFeed("travel", []byte(syntheticNodesYAML()))
	if f == nil || len(f.nodes) != 5 || f.Excluded() != 0 {
		t.Fatalf("synthetic feed: %+v excluded=%d", f, f.Excluded())
	}
	want := []string{"vless", "vmess", "hysteria2", "tuic", "anytls"}
	for i, kind := range want {
		if f.Protocol(i) != kind {
			t.Fatalf("protocol %d = %q, want %q", i, f.Protocol(i), kind)
		}
	}
	privateNode := func(i int) map[string]any {
		t.Helper()
		item, err := f.PrivateNode(t.Context(), i)
		if err != nil {
			t.Fatalf("private node %d: %v", i, err)
		}
		var m map[string]any
		if err := json.Unmarshal(item, &m); err != nil {
			t.Fatalf("private node %d JSON: %v", i, err)
		}
		for key, value := range m {
			if value == nil {
				t.Fatalf("private node %d retained null %s", i, key)
			}
		}
		return m
	}
	vision := privateNode(0)
	if reality, _ := vision["reality"].(map[string]any); reality["shortId"] != "01ab" || vision["type"] != "vless" {
		t.Fatalf("vision node fields: %v", vision)
	}
	ws, _ := privateNode(1)["ws-opts"].(map[string]any)
	if m := privateNode(1); m["network"] != "ws" || m["tls"] != false || m["cipher"] != "auto" || ws == nil || ws["path"] != "/ws?ed=2048" {
		t.Fatalf("vmess ws node fields: %v", m)
	}
	if headers, _ := ws["headers"].(map[string]any); headers["Host"] != "ws.example.org" {
		t.Fatalf("vmess ws headers: %v", ws)
	}
	hy2 := privateNode(2)
	if hy2["password"] != "fixture-hy2" || hy2["skip-cert-verify"] != true || hy2["ports"] != nil || hy2["fast-open"] != nil {
		t.Fatalf("hysteria2 node fields: %v", hy2)
	}
	tuic := privateNode(3)
	if tuic["disable-sni"] != true || tuic["congestion-controller"] != "bbr" || tuic["reduce-rtt"] != true ||
		tuic["udp-relay-mode"] != "native" || tuic["fast-open"] != true || tuic["skip-cert-verify"] != true {
		t.Fatalf("tuic node fields: %v", tuic)
	}
	anytls := privateNode(4)
	if anytls["password"] != "fixture-anytls" || anytls["sni"] != "anytls.example.org" || anytls["client-fingerprint"] != "chrome" ||
		anytls["idle-session-check-interval"] != float64(30) || anytls["idle-session-timeout"] != float64(30) ||
		anytls["udp"] != true || anytls["skip-cert-verify"] != true {
		t.Fatalf("anytls node fields: %v", anytls)
	}
}

func TestFeedRiskFlags(t *testing.T) {
	const uuid = "12345678-0000-0000-0000-012345678912"
	body := fmt.Sprintf(`proxies:
  - {name: Hy2Safe, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, skip-cert-verify: false}
  - {name: Hy2Risk, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, skip-cert-verify: true}
  - {name: VmessPlain, type: vmess, server: 8.8.4.4, port: 443, uuid: %s, network: ws, tls: false, ws-opts: {path: /ws}}
  - {name: VmessTLS, type: vmess, server: 8.8.4.4, port: 443, uuid: %s, network: ws, tls: true, ws-opts: {path: /ws}}
  - {name: TuicSafe, type: tuic, server: 8.8.4.4, port: 443, uuid: %s, password: fixture, skip-cert-verify: false}
  - {name: TuicNoSNI, type: tuic, server: 8.8.4.4, port: 443, uuid: %s, password: fixture, disable-sni: true}
  - {name: TuicRisk, type: tuic, server: 8.8.4.4, port: 443, uuid: %s, password: fixture, skip-cert-verify: true}
  - {name: AnySafe, type: anytls, server: 8.8.4.4, port: 443, password: fixture, skip-cert-verify: false}
  - {name: AnyRisk, type: anytls, server: 8.8.4.4, port: 443, password: fixture, skip-cert-verify: true}
`, uuid, uuid, uuid, uuid, uuid)
	f := parseFeed("travel", []byte(body))
	if f == nil || len(f.nodes) != 9 || f.Excluded() != 0 {
		t.Fatalf("risk feed: nodes=%d excluded=%d", len(f.nodes), f.Excluded())
	}
	rr, ok := any(f).(riskReporter)
	if !ok {
		t.Fatal("feed does not expose fixed per-node risk marker")
	}
	want := []bool{false, true, true, false, false, false, true, false, true}
	for i, risk := range want {
		if got := rr.Risk(i); got != risk {
			t.Fatalf("node %d risk = %v, want %v", i, got, risk)
		}
	}
	// Explicit false stays false in the private node, but never becomes true.
	safe, err := f.PrivateNode(t.Context(), 0)
	if err != nil || !strings.Contains(string(safe), `"skip-cert-verify":false`) {
		t.Fatalf("explicit false not retained: %s %v", safe, err)
	}
}

func TestWebSocketProviderRestrictions(t *testing.T) {
	const uuid = "12345678-0000-0000-0000-012345678912"
	base := func(extra string) string {
		return fmt.Sprintf("{name: Only, type: vmess, server: 8.8.4.4, port: 443, uuid: %s, %s}", uuid, extra)
	}
	accepted := base(`network: ws, tls: true, servername: edge.example.org, ws-opts: {path: /socket, headers: {hOsT: edge.example.org}}`)
	doc := parseDocument("travel", []byte("proxies:\n  - "+accepted+"\n"))
	if doc == nil || len(doc.nodes) != 1 || doc.Excluded() != 0 {
		t.Fatalf("case-insensitive ws host rejected: %+v", doc)
	}
	item, err := doc.PrivateNode(t.Context(), 0)
	if err != nil || !strings.Contains(string(item), `"Host":"edge.example.org"`) || !strings.Contains(string(item), `"path":"/socket"`) {
		t.Fatalf("canonical ws options missing: %s %v", item, err)
	}
	relative := base(`network: ws, tls: true, ws-opts: {path: "12345678-0000-0000-0000-012345678912-aa"}`)
	relDoc := parseDocument("travel", []byte("proxies:\n  - "+relative+"\n"))
	if relDoc == nil || len(relDoc.nodes) != 1 || relDoc.Excluded() != 0 {
		t.Fatalf("relative ws path rejected: %+v", relDoc)
	}
	relItem, err := relDoc.PrivateNode(t.Context(), 0)
	if err != nil || !strings.Contains(string(relItem), `"path":"12345678-0000-0000-0000-012345678912-aa"`) {
		t.Fatalf("relative ws path missing: %s %v", relItem, err)
	}
	for _, node := range []string{
		base(`network: ws, tls: true`),
		base(`network: ws, tls: true, ws-opts: {}`),
		base(`network: ws, tls: true, ws-opts: {path: ""}`),
		base(`network: ws, tls: true, ws-opts: {path: "/bad\r\nX: y"}`),
		base(`network: ws, tls: true, ws-opts: {path: /bad space}`),
		base(`network: ws, tls: true, ws-opts: {path: /bad#fragment}`),
		base(`network: ws, tls: true, ws-opts: {path: /` + strings.Repeat("a", 256) + `}`),
		base(`network: ws, tls: true, ws-opts: {path: "` + strings.Repeat("a", 257) + `"}`),
		base(`network: ws, tls: true, ws-opts: {path: 1}`),
		base(`network: ws, tls: true, ws-opts: {path: /ws, headers: {X-Test: 1}}`),
		base(`network: ws, tls: true, ws-opts: {path: /ws, headers: {Host: "bad host"}}`),
		base(`network: ws, tls: true, ws-opts: {path: /ws, headers: {Host: "bad\r\nX: y"}}`),
		base(`network: ws, tls: true, ws-opts: {path: /ws, headers: {Host: edge.example.org, host: edge.example.org}}`),
		base(`network: ws, tls: true, ws-opts: {path: /ws, headers: edge.example.org}`),
		base(`network: ws, tls: true, ws-opts: {path: /ws, max-early-data: 2048}`),
		base(`network: tcp, tls: true, ws-opts: {path: /ws}`),
		base(`network: tcp, tls: false`),
		fmt.Sprintf("{name: Only, type: vless, server: 8.8.4.4, port: 443, uuid: %s, network: ws, tls: false, ws-opts: {path: /ws}}", uuid),
	} {
		single := parseDocument("travel", []byte("proxies:\n  - "+node+"\n"))
		if single == nil || len(single.nodes) != 0 || single.Excluded() != 1 {
			t.Fatalf("invalid ws node accepted: %s", node)
		}
	}
}

func TestHysteria2ProviderRestrictions(t *testing.T) {
	const head = "{name: Only, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture"
	for _, nullPorts := range []string{head + ", ports: null}", head + ", ports: ''}", head + ", ports: []}"} {
		doc := parseDocument("travel", []byte("proxies:\n  - "+nullPorts+"\n"))
		if doc == nil || len(doc.nodes) != 1 || doc.Excluded() != 0 {
			t.Fatalf("empty hysteria2 ports not treated as missing: %s", nullPorts)
		}
		item, err := doc.PrivateNode(t.Context(), 0)
		if err != nil || strings.Contains(string(item), `"ports"`) {
			t.Fatalf("empty ports retained: %s %v", item, err)
		}
	}
	for _, extra := range []string{
		", ports: [443]", ", ports: '443,8448'", ", ports: 443",
		", fast-open: 'true'", ", tls: false", ", skip-cert-verify: 'true'",
		", alpn: [h2]", ", aa: b",
	} {
		doc := parseDocument("travel", []byte("proxies:\n  - "+head+extra+"}\n"))
		if doc == nil || len(doc.nodes) != 0 || doc.Excluded() != 1 {
			t.Fatalf("invalid hysteria2 option accepted: %s", extra)
		}
	}
	for _, fastOpen := range []string{", fast-open: true", ", fast-open: false"} {
		doc := parseDocument("travel", []byte("proxies:\n  - "+head+fastOpen+"}\n"))
		if doc == nil || len(doc.nodes) != 1 || doc.Excluded() != 0 {
			t.Fatalf("benign hysteria2 fast-open rejected: %s", fastOpen)
		}
		item, err := doc.PrivateNode(t.Context(), 0)
		if err != nil || strings.Contains(string(item), "fast-open") {
			t.Fatalf("benign hysteria2 fast-open reached private node: %s %v", item, err)
		}
	}
}

func TestTUICProviderRestrictions(t *testing.T) {
	const uuid = "12345678-0000-0000-0000-012345678912"
	head := fmt.Sprintf("{name: Only, type: tuic, server: 8.8.4.4, port: 443, uuid: %s, password: fixture", uuid)
	valid := head + `, disable-sni: true, congestion-controller: bbr, reduce-rtt: true, udp-relay-mode: native, fast-open: true, skip-cert-verify: true, sni: tuic.example.org, alpn: [h3]}`
	doc := parseDocument("travel", []byte("proxies:\n  - "+valid+"\n"))
	if doc == nil || len(doc.nodes) != 1 || doc.Excluded() != 0 {
		t.Fatal("valid tuic options rejected")
	}
	for _, extra := range []string{
		", congestion-controller: reno", ", congestion-controller: 1",
		", udp-relay-mode: udp", ", udp-relay-mode: 1",
		", disable-sni: 'true'", ", reduce-rtt: 1", ", fast-open: 'yes'",
		", alpn: [h2]", ", alpn: [h3, h3]", ", skip-cert-verify: 1",
		", udp-relay-mode: quic, unknown-option: true",
	} {
		doc := parseDocument("travel", []byte("proxies:\n  - "+head+extra+"}\n"))
		if doc == nil || len(doc.nodes) != 0 || doc.Excluded() != 1 {
			t.Fatalf("invalid tuic option accepted: %s", extra)
		}
	}
}

func TestAnyTLSProviderRestrictions(t *testing.T) {
	const head = "{name: Only, type: anytls, server: 8.8.4.4, port: 443, password: fixture"
	valid := head + `, sni: anytls.example.org, alpn: [h2], client-fingerprint: chrome, idle-session-check-interval: 30, idle-session-timeout: 30, udp: true, skip-cert-verify: true}`
	doc := parseDocument("travel", []byte("proxies:\n  - "+valid+"\n"))
	if doc == nil || len(doc.nodes) != 1 || doc.Excluded() != 0 {
		t.Fatal("valid anytls node rejected")
	}
	item, err := doc.PrivateNode(t.Context(), 0)
	if err != nil || !strings.Contains(string(item), `"client-fingerprint":"chrome"`) ||
		!strings.Contains(string(item), `"udp":true`) || !strings.Contains(string(item), `"idle-session-check-interval":30`) ||
		!strings.Contains(string(item), `"idle-session-timeout":30`) {
		t.Fatalf("anytls private node fields: %s %v", item, err)
	}
	for _, node := range []string{
		"{name: Only, type: anytls, server: 8.8.4.4, port: 443}",
		"{name: Only, type: anytls, server: 8.8.4.4, port: 443, password: ''}",
		`{name: Only, type: anytls, server: 8.8.4.4, port: 443, password: "bad\npass"}`,
		head + `, sni: 1}`,
		head + `, sni: 'bad/.example'}`,
		head + `, alpn: [h3]}`,
		head + `, alpn: h2}`,
		head + `, alpn: [h2, h2]}`,
		head + `, udp: 'true'}`,
		head + `, client-fingerprint: unknown}`,
		head + `, client-fingerprint: 1}`,
		head + `, idle-session-check-interval: '30'}`,
		head + `, idle-session-check-interval: 30.5}`,
		head + `, idle-session-check-interval: -1}`,
		head + `, idle-session-timeout: 86401}`,
		head + `, idle-session-timeout: true}`,
		head + `, skip-cert-verify: 'true'}`,
		head + `, tls: true}`,
		head + `, network: ws}`,
		head + `, ws-opts: {path: /ws}}`,
		head + `, uuid: '12345678-0000-0000-0000-012345678912'}`,
		head + `, fast-open: true}`,
		head + `, foo: bar}`,
	} {
		doc := parseDocument("travel", []byte("proxies:\n  - "+node+"\n"))
		if doc == nil || len(doc.nodes) != 0 || doc.Excluded() != 1 {
			t.Fatalf("invalid anytls node accepted: %s", node)
		}
	}
}

func TestCandidateRealityAndUUIDPreflight(t *testing.T) {
	const uuid = "12345678-0000-0000-0000-012345678912"
	const key = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnop0"
	reality := func(name, id, pub, short string) string {
		return fmt.Sprintf("{name: %s, type: vless, server: 8.8.4.4, port: 443, uuid: %s, tls: true, sni: r.example.org, flow: xtls-rprx-vision, reality-opts: {public-key: %s, short-id: '%s'}}", name, id, pub, short)
	}
	raw := "proxies:\n" +
		"  - {name: Good, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture}\n" +
		"  - " + reality("BadKey", uuid, "bad", "01ab") + "\n" +
		"  - " + reality("BadShort", uuid, key, "zz") + "\n" +
		"  - " + reality("LongShort", uuid, key, "0123456789abcdef0") + "\n" +
		"  - " + reality("BadUUID", "bad", key, "01ab") + "\n" +
		"  - {name: NumericSNI, type: vless, server: 8.8.4.4, port: 443, uuid: " + uuid + ", tls: true, sni: '1.2.3.4'}\n" +
		"  - " + reality("GoodReality", uuid, key, "01ab") + "\n"
	doc, err := ImportFeed(application.SourceRevision{Source: "travel", Revision: 1}, []byte(raw))
	if err != nil || doc == nil || len(doc.nodes) != 2 || doc.Excluded() != 5 || doc.Protocol(0) != "hysteria2" || doc.Protocol(1) != "vless" {
		t.Fatalf("candidate preflight did not exclude inapplicable protocol parameters: %+v %v", doc, err)
	}
	reading, err := doc.ReadSubscription("travel")
	if err != nil || len(reading.Catalog.Nodes) != 2 {
		t.Fatal("excluded candidates entered the catalog", err)
	}
	item, err := doc.PrivateNode(t.Context(), 1)
	if err != nil || !strings.Contains(string(item), `"publicKey":"`+key+`"`) || !strings.Contains(string(item), `"shortId":"01ab"`) {
		t.Fatalf("valid reality node lost: %s %v", item, err)
	}
}
