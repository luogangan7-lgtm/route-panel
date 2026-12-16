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
