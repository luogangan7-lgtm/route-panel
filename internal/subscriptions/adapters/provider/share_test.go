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
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/application"
)

const shareID = "12345678-0000-0000-0000-012345678912"
const sampleHy = "hy2://test%3Aword@sample.example.org/?sni=test.example.org&insecure=0#HiddenSample"
const sampleSS = "ss://YWVzLTI1Ni1nY206c2FtcGxl@sample.example.org:8080#Test"
const sampleTrojan = "trojan://sample%3Apass@sample.example.org:443?security=tls&type=tcp&sni=test.example.org"
const sampleV = "vless://" + shareID + "@sample.example.org:8443?encryption=none&security=tls&type=tcp&sni=test.example.org"
const sampleAnyTLS = "anytls://fixture-pass@sample.example.org/?sni=test.example.org"
const vmessSample = `{"v":"2","ps":"HiddenSample","add":"sample.example.org","port":"443","id":"` + shareID + `","aid":"0","scy":"auto","net":"tcp","type":"none","host":"","path":"","tls":"tls","sni":"test.example.org","alpn":"h2,http/1.1"}`

func TestShareFeed(t *testing.T) {
	vm := "vmess://" + base64.StdEncoding.EncodeToString([]byte(vmessSample))
	links := []string{sampleHy, "tuic://" + shareID + ":sample@sample.example.org:443?alpn=h3", sampleV, vm, sampleSS, sampleTrojan, "ssr://unknown", sampleV + "&headerType=http"}
	raw := strings.Join(links, "\r\n") + "\n"
	text := base64.StdEncoding.EncodeToString([]byte(raw))
	for _, v := range []string{raw, text[:48] + "\n" + text[48:], base64.RawURLEncoding.EncodeToString([]byte(raw))} {
		f := parseFeed("home", []byte(v))
		if f == nil || f.Excluded() != 2 || len(f.nodes) != 6 {
			t.Fatal("expected six candidates and two exclusions")
		}
		for i, kind := range []string{"hysteria2", "tuic", "vless", "vmess", "ss", "trojan"} {
			node, err := f.node(i, netip.MustParseAddr("8.8.4.4"))
			var m map[string]any
			if err != nil || json.Unmarshal(node, &m) != nil || f.Protocol(i) != kind || m["server"] != "8.8.4.4" || m["type"] != kind || m["name"] != fmt.Sprintf("node-%d", i+1) {
				t.Fatalf("node %d", i)
			}
			if kind == "ss" && (m["cipher"] != "aes-256-gcm" || m["password"] != "sample" || m["sni"] != nil) {
				t.Fatal("wrong SS fields")
			}
			if kind == "hysteria2" && (m["port"] != float64(443) || m["password"] != "test:word") {
				t.Fatal("wrong Hysteria2 defaults")
			}
			if kind == "trojan" && m["password"] != "sample:pass" {
				t.Fatal("wrong Trojan password")
			}
			if kind != "ss" && m["sni"] == nil {
				t.Fatal("original TLS name missing")
			}
		}
	}
}

func TestShareTransports(t *testing.T) {
	legacySS := "ss://" + base64.RawStdEncoding.EncodeToString([]byte("aes-128-gcm:fixture-pass@sample.example.org:443"))
	vmessTCP := "vmess://" + shareID + "@sample.example.org:443?security=tls&encryption=auto"
	vmessWSJSON := strings.Replace(strings.Replace(strings.Replace(vmessSample, `"tcp"`, `"ws"`, 1), `"path":""`, `"path":"/socket"`, 1), `"host":""`, `"host":"edge.example.org"`, 1)
	vmessWSJSONFalseTLS := strings.Replace(vmessWSJSON, `"tls":"tls"`, `"tls":false`, 1)
	vmessWSJSONFalseTLSString := strings.Replace(vmessWSJSON, `"tls":"tls"`, `"tls":"false"`, 1)
	vmessWSJSONEmptyTLS := strings.Replace(vmessWSJSON, `"tls":"tls"`, `"tls":""`, 1)
	cases := []struct {
		name, link, kind, network string
		port                      int
		tls                       any
	}{
		{"ss SIP002", sampleSS, "ss", "", 8080, nil},
		{"ss legacy", legacySS, "ss", "", 443, nil},
		{"trojan", sampleTrojan, "trojan", "", 443, nil},
		{"hysteria2", "hysteria2://fixture-pass@sample.example.org:443?sni=test.example.org", "hysteria2", "", 443, nil},
		{"hy2", sampleHy, "hysteria2", "", 443, nil},
		{"tuic v5", "tuic://" + shareID + ":fixture-pass@sample.example.org:443?alpn=h3", "tuic", "", 443, nil},
		{"vless tcp tls", sampleV, "vless", "tcp", 8443, true},
		{"vless ws tls", "vless://" + shareID + "@sample.example.org:443?security=tls&type=ws&path=%2Fsocket&host=edge.example.org", "vless", "ws", 443, true},
		{"vmess tcp tls", vmessTCP, "vmess", "", 443, true},
		{"vmess ws JSON tls", "vmess://" + base64.StdEncoding.EncodeToString([]byte(vmessWSJSON)), "vmess", "ws", 443, true},
		{"vmess ws JSON explicit tls false", "vmess://" + base64.StdEncoding.EncodeToString([]byte(vmessWSJSONFalseTLS)), "vmess", "ws", 443, false},
		{"vmess ws JSON string tls false", "vmess://" + base64.StdEncoding.EncodeToString([]byte(vmessWSJSONFalseTLSString)), "vmess", "ws", 443, false},
		{"vmess ws JSON empty tls", "vmess://" + base64.StdEncoding.EncodeToString([]byte(vmessWSJSONEmptyTLS)), "vmess", "ws", 443, false},
		{"vmess ws tls", "vmess://" + shareID + "@sample.example.org:443?security=tls&type=ws&path=%2Fsocket&host=edge.example.org", "vmess", "ws", 443, true},
		{"vmess ws explicit tls false", "vmess://" + shareID + "@sample.example.org:443?security=none&type=ws&path=%2Fsocket", "vmess", "ws", 443, false},
		{"anytls default port", sampleAnyTLS, "anytls", "", 443, nil},
		{"anytls security tls", "anytls://fixture-pass@sample.example.org/?sni=test.example.org&security=tls", "anytls", "", 443, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := parseFeed("home", []byte(tc.link))
			if f == nil || len(f.nodes) != 1 || f.Protocol(0) != tc.kind {
				t.Fatal("share was not accepted")
			}
			node, err := f.node(0, netip.MustParseAddr("8.8.4.4"))
			var m map[string]any
			if err != nil || json.Unmarshal(node, &m) != nil || m["type"] != tc.kind || m["port"] != float64(tc.port) {
				t.Fatalf("share was not normalized: %v", err)
			}
			if tc.network != "" && m["network"] != tc.network {
				t.Fatal("network was not normalized")
			}
			if tc.tls != nil && m["tls"] != tc.tls {
				t.Fatal("TLS setting was not preserved")
			}
			if (strings.Contains(tc.name, "tls false") || strings.Contains(tc.name, "empty tls")) && !f.risk[0] {
				t.Fatal("insecure transport risk was not retained")
			}
			if tc.kind == "anytls" && (m["password"] != "fixture-pass" || m["sni"] != "test.example.org") {
				t.Fatal("AnyTLS fields were not normalized")
			}
			if tc.network == "ws" {
				options, ok := m["ws-opts"].(map[string]any)
				if !ok || options["path"] != "/socket" {
					t.Fatal("WebSocket options were not normalized")
				}
				if tc.name == "vmess ws JSON tls" {
					headers, ok := options["headers"].(map[string]any)
					if !ok || headers["Host"] != "edge.example.org" {
						t.Fatal("WebSocket Host was not normalized")
					}
				}
			}
		})
	}
}

func TestAnyTLSPasswordUserinfo(t *testing.T) {
	cases := []struct {
		name, link, password string
	}{
		{"official username", "anytls://fixture-pass@sample.example.org", "fixture-pass"},
		{"percent-encoded colon", "anytls://fixture%3Apass@sample.example.org", "fixture:pass"},
		{"userinfo password part", "anytls://fixture-user:fixture-pass@sample.example.org", "fixture-pass"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := parseFeed("home", []byte(tc.link))
			if f == nil || len(f.nodes) != 1 {
				t.Fatal("share was not accepted")
			}
			node, err := f.node(0, netip.MustParseAddr("8.8.4.4"))
			var m map[string]any
			if err != nil || json.Unmarshal(node, &m) != nil || m["password"] != tc.password {
				t.Fatal("AnyTLS password was not normalized from userinfo")
			}
		})
	}
}

func TestShareSources(t *testing.T) {
	doc := "proxies:\n  - {name: one, type: ss, password: test, server: sample.example.org, port: 8080, cipher: chacha20-ietf-poly1305}\n  - {name: two, type: trojan, password: test, server: sample.example.org, port: 443}\n"
	for _, v := range []string{doc, base64.StdEncoding.EncodeToString([]byte(sampleTrojan + "\n" + sampleSS))} {
		n := testFeed(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, v) })
		f, err := approved(link).fetchFeed(t.Context(), "travel", link, n)
		if err != nil || f == nil || len(f.nodes) != 2 {
			t.Fatal("remote feed")
		}
		r, err := f.ReadSubscription("travel")
		if err != nil || r.ContentSHA256 != sha256.Sum256([]byte(v)) || r.Catalog.Revision == 0 {
			t.Fatal("source metadata")
		}
	}
}

func TestLocalImport(t *testing.T) {
	source := application.SourceRevision{Source: "home", Revision: 3}
	for _, text := range []string{
		sourceYAML, sampleSS, sampleHy, sampleV, sampleTrojan,
		"ss://" + base64.RawStdEncoding.EncodeToString([]byte("aes-128-gcm:test@pass@server.example.org:443")) + "#label",
		"ss://chacha20-ietf-poly1305:sample%3Apass@sample.example.org:443",
		"hysteria2://test@server.example.org:443",
		"vless://" + shareID + "@sample.example.org:8443?security=reality&sni=example.org&flow=xtls-rprx-vision&fp=chrome&pbk=ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnop0&sid=0123",
		"vmess://" + shareID + "@sample.example.org:443?security=tls&encryption=auto",
	} {
		f, err := ImportFeed(source, []byte(text))
		if err != nil || f == nil {
			t.Fatal("local feed rejected")
		}
		r, err := f.ReadSubscription("home")
		if err != nil || r.Catalog.Source != "home" || r.Catalog.Revision != 3 || len(r.Catalog.Nodes) == 0 || r.ObservedUnixMilli <= 0 || r.ContentSHA256 != sha256.Sum256([]byte(text)) {
			t.Fatal("wrong import metadata")
		}
		for _, secret := range []string{"HiddenSample", "test:word", "sample.example.org", "sample%3Apass", "fixture-secret", shareID} {
			if strings.Contains(fmt.Sprintf("%v %#v %v", f, f, r), secret) {
				t.Fatal("private fields exposed")
			}
		}
	}
	for _, bad := range []string{"", strings.Repeat("x", MaxBytes+1), "not a feed", "https://feed.example.org/token"} {
		if got, err := ImportFeed(source, []byte(bad)); got != nil || err != application.ErrUnavailableCatalog {
			t.Fatal("accepted wrong input")
		}
	}
	source.Revision = 0
	if _, err := ImportFeed(source, []byte(sampleSS)); err == nil {
		t.Fatal("unversioned")
	}
}

func TestRejectBadShares(t *testing.T) {
	vm := func(s string) string { return "vmess://" + base64.RawStdEncoding.EncodeToString([]byte(s)) }
	for i, v := range []string{
		"hy2://p@127.0.0.1:443", "hy2://p@host.local:443", "hy2://p@sample.org:0", "hy2://p@sample.org:65536", "hy2://p@sample.org:", "hy2://p@sample.org?insecure=1", "hy2://%00@sample.org",
		sampleSS + "\n" + sampleSS, strings.Replace(sampleSS, "#Test", "?plugin=unknown", 1), "ss://none:pw@sample.org:80",
		sampleTrojan + "&allowInsecure=1", sampleTrojan + "&sni=other.org", sampleTrojan + "&type=ws", sampleTrojan + "&random=parameter",
		strings.Replace(sampleV, "security=tls", "security=none", 1), sampleV + "&flow=xtls-rprx-vision", sampleV + "&pbk=test", sampleV + "&alpn=h2%00",
		vm(strings.Replace(vmessSample, `"tls":"tls"`, `"tls":"none","tls":"tls"`, 1)), vm(strings.Replace(vmessSample, `"tcp"`, `"grpc"`, 1)), vm(vmessSample + "{}"),
		"tuic://" + shareID + "@sample.org:443", "http://upstream.example.org/path", vm(base64.StdEncoding.EncodeToString([]byte(sampleSS))),
		"vmess://" + shareID + "@sample.org:443?security=tls&encryption=none", vm(strings.Replace(vmessSample, "auto", "none", 1)),
		"hy2://%FF@sample.org:443", "trojan://test@sample.org:443?type=ws",
		"ssr://fixture", "hysteria://fixture@sample.example.org:443", "socks5://fixture@sample.example.org:1080", "http://fixture@sample.example.org:8080",
		"vless://" + shareID + "@sample.example.org:443?security=tls&type=grpc&serviceName=x",
		"vless://" + shareID + "@sample.example.org:443?security=tls&type=ws&sni=test.example.org",
		"vmess://" + shareID + "@sample.example.org:443?security=tls&type=ws",
		"anytls://fixture-pass@sample.example.org:443?insecure=1",
		base64.StdEncoding.EncodeToString([]byte(base64.StdEncoding.EncodeToString([]byte(sampleSS)))), strings.Repeat(sampleSS+"\n", 257),
	} {
		if parseFeed("travel", []byte(v)) != nil {
			t.Errorf("case %d must not import", i)
		}
	}
}

func TestShareLimit(t *testing.T) {
	var list strings.Builder
	for i := 1; i <= 256; i++ {
		fmt.Fprintf(&list, "hy2://test@sample.org:%d\n", i)
	}
	f := parseFeed("home", []byte(list.String()))
	if f == nil || len(f.nodes) != 256 {
		t.Fatal("maximum list size")
	}
	list.WriteString(sampleSS)
	if parseFeed("home", []byte(list.String())) != nil {
		t.Fatal("oversized list")
	}
}
