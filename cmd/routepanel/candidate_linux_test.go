//go:build routepanel_center && !routepanel_trial

package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/adapters/provider"
	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/application"
)

// TestCandidateMatchesFinalCompile keeps the candidate preflight and the
// control-side node validation in agreement without starting any core.
func TestCandidateMatchesFinalCompile(t *testing.T) {
	const uuid = "12345678-0000-0000-0000-012345678912"
	const key = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnop0"
	real := "{name: N, type: vless, server: 8.8.4.4, port: 443, uuid: " + uuid + ", tls: true, sni: a.example.org, flow: xtls-rprx-vision, reality-opts: {public-key: " + key + ", short-id: '01ab'}}"
	heads := map[string]string{
		"vless":     "{name: N, type: vless, server: 8.8.4.4, port: 443, uuid: " + uuid + ", tls: true, sni: a.example.org",
		"vmess":     "{name: N, type: vmess, server: 8.8.4.4, port: 443, uuid: " + uuid + ", tls: true, sni: a.example.org",
		"trojan":    "{name: N, type: trojan, server: 8.8.4.4, port: 443, password: pw, sni: a.example.org",
		"hysteria2": "{name: N, type: hysteria2, server: 8.8.4.4, port: 443, password: pw, sni: a.example.org",
		"tuic":      "{name: N, type: tuic, server: 8.8.4.4, port: 443, uuid: " + uuid + ", password: pw, sni: a.example.org",
		"anytls":    "{name: N, type: anytls, server: 8.8.4.4, port: 443, password: pw, sni: a.example.org",
		"ss":        "{name: N, type: ss, server: 8.8.4.4, port: 443, cipher: aes-128-gcm, password: pw",
	}
	extras := []string{
		`, alpn: h2`, `, alpn: [h2]`, `, alpn: [h2, http/1.1]`, `, alpn: [h3]`, `, alpn: []`, `, alpn: [1]`, `, alpn: null`, `, alpn: {a: b}`, `, alpn: true`,
		`, sni: 1`, `, sni: true`, `, sni: [a.com]`, `, sni: '1.2.3.4'`, `, sni: localhost`, `, sni: 'a_b.example'`, `, sni: 'a..b'`, `, sni: null`,
		`, cipher: auto`, `, cipher: 1`, `, cipher: true`, `, cipher: null`, `, cipher: rc4`, `, cipher: [auto]`,
		`, alterId: 0`, `, alterId: 1`, `, alterId: '0'`, `, alterId: 0.0`, `, alterId: null`, `, alterId: true`,
		`, flow: xtls-rprx-vision`, `, flow: 1`, `, flow: null`,
		`, reality: {publicKey: ` + key + `, shortId: '01ab'}`,
		`, reality: {publicKey: bad, shortId: '01ab'}`,
		`, reality: {publicKey: ` + key + `, shortId: zz}`,
		`, reality: {publicKey: ` + key + `, shortId: '0123456789abcdef0'}`,
		`, reality: {publicKey: 1, shortId: '01'}`,
		`, reality: {publicKey: ` + key + `, shortId: 1}`,
		`, reality: {publicKey: ` + key + `, shortId: '01ab', extra: x}`,
		`, reality: null`,
	}
	check := func(t *testing.T, node string) {
		t.Helper()
		rev := application.SourceRevision{Source: "home", Revision: 1}
		f, err := provider.ImportFeed(rev, []byte("proxies:\n  - "+node+"\n"))
		candidate := err == nil && f != nil && f.Protocol(0) != ""
		final := false
		if candidate {
			item, err := f.PrivateNode(context.Background(), 0)
			if err != nil {
				t.Fatalf("accepted node did not bind a private address: %s: %v", node, err)
			}
			_, err = makeProfile(item)
			final = err == nil
		}
		if candidate != final {
			t.Fatalf("candidate acceptance %v differs from final compile %v: %s", candidate, final, node)
		}
	}
	for _, head := range heads {
		for _, extra := range append([]string{""}, extras...) {
			check(t, head+extra+"}")
		}
	}
	check(t, real)
	check(t, strings.Replace(real, "flow: xtls-rprx-vision", "flow: 1", 1))
	check(t, strings.Replace(real, "sni: a.example.org", "sni: '1.2.3.4'", 1))
	check(t, strings.Replace(real, "public-key: "+key, "public-key: bad", 1))
	check(t, strings.Replace(real, "short-id: '01ab'", "short-id: zz", 1))
	check(t, strings.Replace(real, "uuid: "+uuid, "uuid: bad", 1))
	// A mixed synthetic document keeps usable candidates after skipping inapplicable parameters.
	bad := strings.Replace(strings.Replace(real, "name: N", "name: Bad", 1), "public-key: "+key, "public-key: bad", 1)
	mixed := "proxies:\n  - " + real + "\n  - " + bad + "\n  - {name: Keep, type: hysteria2, server: 8.8.4.4, port: 443, password: pw}\n"
	f, err := provider.ImportFeed(application.SourceRevision{Source: "home", Revision: 1}, []byte(mixed))
	if err != nil || f == nil || f.Excluded() != 1 || f.Protocol(0) != "vless" || f.Protocol(1) != "hysteria2" || f.Protocol(2) != "" {
		t.Fatalf("mixed feed did not keep usable nodes: %v %v", err, fmt.Sprint(f))
	}
}
