package coreconfig

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

const testUUID = "8651f0aa-fedb-4c55-a091-3a617922c590"

func nodeProfile(t *testing.T, n map[string]any) string {
	t.Helper()
	data, err := json.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	const first = `{"name":"日本 01","type":"socks5","server":"127.0.0.1","port":19191}`
	return strings.Replace(fixture, first, string(data), 1)
}

func TestProtocolMappings(t *testing.T) {
	for _, kind := range []string{"socks5", "http", "hysteria2", "tuic", "vless", "vmess", "ss", "trojan", "anytls"} {
		t.Run(kind, func(t *testing.T) {
			n := map[string]any{"name": "sample", "type": kind, "server": "proxy.example", "port": 443}
			want := map[string]any{"name": "node:home:sample", "type": kind, "server": "proxy.example", "port": float64(443)}
			const pass = "private-sentinel,带\"引号\\x"
			switch kind {
			case "socks5", "http":
				n["server"], want["server"] = "127.0.0.9", "127.0.0.9"
				n["username"], want["username"] = "local", "local"
				n["password"], want["password"] = pass, pass
			case "ss":
				n["password"], want["password"] = pass, pass
				n["cipher"], want["cipher"] = "aes-256-gcm", "aes-256-gcm"
			case "trojan":
				n["password"], want["password"] = pass, pass
				n["network"], want["network"] = "tcp", "tcp"
				n["sni"], want["sni"] = "cert.example", "cert.example"
				n["alpn"], want["alpn"] = []string{"http/1.1"}, []any{"http/1.1"}
			case "hysteria2", "tuic":
				n["password"], want["password"] = pass, pass
				n["sni"], want["sni"] = "cert.example", "cert.example"
				n["alpn"], want["alpn"] = []string{"h3"}, []any{"h3"}
				if kind == "tuic" {
					n["uuid"], want["uuid"] = testUUID, testUUID
				}
			case "anytls":
				n["password"], want["password"] = pass, pass
				n["sni"], want["sni"] = "cert.example", "cert.example"
				n["alpn"], want["alpn"] = []string{"h2", "http/1.1"}, []any{"h2", "http/1.1"}
				n["udp"], want["udp"] = true, true
			case "vless", "vmess":
				n["uuid"], want["uuid"] = testUUID, testUUID
				n["sni"], want["servername"] = "cert.example", "cert.example"
				n["alpn"], want["alpn"] = []string{"h2", "http/1.1"}, []any{"h2", "http/1.1"}
				want["network"], want["tls"] = "tcp", true
				if kind == "vmess" {
					want["cipher"], want["alterId"] = "auto", float64(0)
				}
			}
			profile := nodeProfile(t, n)
			c := compileFixture(t, profile)
			out := c["proxy-providers"].(map[string]any)["src:home"].(map[string]any)["payload"].([]any)[0]
			if !reflect.DeepEqual(out, want) {
				t.Fatal("compiled node differs from the expected native protocol fields")
			}
			a, _ := Compile([]byte(profile), token)
			b, _ := Compile([]byte(profile), token)
			if string(a.Config) != string(b.Config) {
				t.Fatal("same input changed output")
			}
		})
	}
}

func TestVLESSRealityVision(t *testing.T) {
	key := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("x", 32)))
	node := func() map[string]any {
		return map[string]any{
			"name": "sample", "type": "vless", "server": "192.0.2.17", "port": 443, "uuid": testUUID,
			"sni": "cert.example", "flow": "xtls-rprx-vision",
			"reality": map[string]any{"publicKey": key, "shortId": "01ab"},
		}
	}
	c := compileFixture(t, nodeProfile(t, node()))
	out := c["proxy-providers"].(map[string]any)["src:home"].(map[string]any)["payload"].([]any)[0].(map[string]any)
	if out["flow"] != "xtls-rprx-vision" || out["client-fingerprint"] != "chrome" || out["servername"] != "cert.example" ||
		out["tls"] != true || out["skip-cert-verify"] != nil || out["network"] != "tcp" ||
		!reflect.DeepEqual(out["reality-opts"], map[string]any{"public-key": key, "short-id": "01ab"}) {
		t.Fatal("VLESS Reality Vision fields lost or changed")
	}
	for _, field := range []string{"sni", "flow", "reality"} {
		n := node()
		delete(n, field)
		rejected(t, []byte(nodeProfile(t, n)), token)
	}
	for field, wrong := range map[string]any{"type": "vmess", "network": "ws", "flow": "unknown", "tls": false, "alpn": []string{"http/1.1"}, "reality": true} {
		n := node()
		n[field] = wrong
		rejected(t, []byte(nodeProfile(t, n)), token)
	}
	for _, bad := range []map[string]any{
		{"publicKey": key}, {"shortId": "01"}, {"publicKey": key + "=", "shortId": "01"},
		{"publicKey": strings.Repeat("A", 43), "shortId": "01"}, {"publicKey": "private-sentinel", "shortId": "01"},
		{"publicKey": key, "shortId": "a"}, {"publicKey": key, "shortId": 0}, {"publicKey": key, "shortId": "gg"},
		{"publicKey": key, "shortId": strings.Repeat("12", 9)}, {"publicKey": key, "shortId": "ab", "privateKey": "private-sentinel"},
	} {
		n := node()
		n["reality"] = bad
		rejected(t, []byte(nodeProfile(t, n)), token)
	}
}

func TestRejectUnsupportedNodes(t *testing.T) {
	for _, tc := range []struct {
		kind   string
		fields map[string]any
	}{
		{"ftp", nil}, {"http", map[string]any{"server": "proxy.example"}}, {"socks5", map[string]any{"server": "localhost"}},
		{"http", map[string]any{"password": "private-sentinel"}}, {"socks5", map[string]any{"username": "test"}},
		{"http", map[string]any{"username": "private-sentinel", "password": false}},
		{"http", map[string]any{"server": "127.0.0.1", "port": 19090}}, {"socks5", map[string]any{"server": "127.0.0.1", "port": 17890}},
		{"hysteria2", nil}, {"hysteria2", map[string]any{"password": "ok", "sni": "bad/.example"}},
		{"hysteria2", map[string]any{"password": "ok", "uuid": testUUID}}, {"hysteria2", map[string]any{"password": "ok", "alpn": []any{"h2"}}},
		{"hysteria2", map[string]any{"password": "ok", "server": "https://private-sentinel@"}},
		{"tuic", map[string]any{"token": "private-sentinel"}}, {"tuic", map[string]any{"uuid": testUUID}},
		{"tuic", map[string]any{"uuid": "private-sentinel", "password": "test"}},
		{"vless", map[string]any{"uuid": testUUID, "tls": false}}, {"vmess", map[string]any{"uuid": testUUID, "tls": "true"}},
		{"vless", map[string]any{"uuid": testUUID, "network": "ws"}}, {"vless", map[string]any{"uuid": testUUID, "cipher": "auto"}},
		{"vless", map[string]any{"uuid": testUUID, "tls": map[string]any{"insecure": true}}},
		{"vmess", map[string]any{"uuid": testUUID, "cipher": "none"}}, {"vmess", map[string]any{"uuid": testUUID, "alterId": 1}},
		{"tuic", map[string]any{"uuid": testUUID, "password": "a\nb"}},
		{"vmess", map[string]any{"uuid": "00000000-0000-0000-0000-000000000000"}},
		{"ss", map[string]any{"cipher": "aes-128-gcm"}},
		{"ss", map[string]any{"password": "test", "cipher": "none"}},
		{"ss", map[string]any{"password": "test", "cipher": "aes-256-cfb"}},
		{"ss", map[string]any{"password": "test", "cipher": "aes-128-gcm", "plugin": "example"}},
		{"ss", map[string]any{"password": "test", "cipher": "aes-128-gcm", "sni": "example.org"}},
		{"trojan", nil}, {"trojan", map[string]any{"password": "bad\nvalue"}},
		{"trojan", map[string]any{"password": "test", "tls": false}},
		{"trojan", map[string]any{"password": "test", "network": "ws"}},
		{"trojan", map[string]any{"password": "test", "uuid": testUUID}},
	} {
		n := map[string]any{"name": "sample", "type": tc.kind, "server": "127.0.0.9", "port": 443}
		for k, v := range tc.fields {
			n[k] = v
		}
		rejected(t, []byte(nodeProfile(t, n)), token)
	}
}

func TestProfileBounds(t *testing.T) {
	for _, tc := range []struct {
		field string
		max   int
	}{
		{"sources", 64}, {"pools", 64}, {"nodes", 256}, {"rules", 4096},
	} {
		t.Run(tc.field, func(t *testing.T) {
			for _, size := range []int{tc.max, tc.max + 1} {
				node := func(i int) object {
					return object{"name": "n" + strconv.Itoa(i), "type": "socks5", "server": "127.0.0.1", "port": 1080}
				}
				source := object{"id": "s0", "nodes": []object{node(0)}}
				pool := object{"id": "p0", "sources": []string{"s0"}}
				profile := object{"version": 1, "mixedPort": 17890, "controllerPort": 19090, "sources": []object{source}, "pools": []object{pool}, "fallback": "p0"}
				items := make([]object, size)
				for i := range size {
					switch tc.field {
					case "sources":
						items[i] = object{"id": "s" + strconv.Itoa(i), "nodes": []object{node(i)}}
					case "pools":
						items[i] = object{"id": "p" + strconv.Itoa(i), "sources": []string{"s0"}}
					case "nodes":
						items[i] = node(i)
					case "rules":
						items[i] = object{"type": "DOMAIN", "value": "x", "target": "p0"}
					}
				}
				if tc.field == "nodes" {
					source["nodes"] = items
				} else {
					profile[tc.field] = items
				}
				raw, err := json.Marshal(profile)
				if err != nil {
					t.Fatal(err)
				}
				if size == tc.max {
					compileFixture(t, string(raw))
				} else {
					rejected(t, raw, token)
				}
			}
		})
	}
	limit := fixture + strings.Repeat(" ", (256<<10)-len(fixture))
	compileFixture(t, limit)
	rejected(t, []byte(limit+" "), token)
}

func payloadNode(t *testing.T, n map[string]any) map[string]any {
	t.Helper()
	c := compileFixture(t, nodeProfile(t, n))
	return c["proxy-providers"].(map[string]any)["src:home"].(map[string]any)["payload"].([]any)[0].(map[string]any)
}

func TestVMessWebSocket(t *testing.T) {
	base := func() map[string]any {
		return map[string]any{
			"name": "sample", "type": "vmess", "server": "proxy.example", "port": 443, "uuid": testUUID,
			"network": "ws", "tls": false, "sni": "edge.example.org", "cipher": "auto", "alterId": 0,
			"ws-opts": map[string]any{"path": "/ws?ed=2048", "headers": map[string]any{"hOsT": "edge.example.org"}},
		}
	}
	out := payloadNode(t, base())
	if out["network"] != "ws" || out["tls"] != false || out["servername"] != "edge.example.org" ||
		out["cipher"] != "auto" || out["alterId"] != float64(0) {
		t.Fatalf("vmess ws fields: %v", out)
	}
	wantWS := map[string]any{"path": "/ws?ed=2048", "headers": map[string]any{"Host": "edge.example.org"}}
	if !reflect.DeepEqual(out["ws-opts"], wantWS) {
		t.Fatalf("vmess ws options: %v", out["ws-opts"])
	}
	if _, ok := out["skip-cert-verify"]; ok {
		t.Fatalf("default skip-cert-verify output changed: %v", out)
	}
	relative := base()
	relative["ws-opts"].(map[string]any)["path"] = "12345678-0000-0000-0000-012345678912-aa"
	if rel := payloadNode(t, relative); !reflect.DeepEqual(rel["ws-opts"], map[string]any{
		"path": "12345678-0000-0000-0000-012345678912-aa", "headers": map[string]any{"Host": "edge.example.org"},
	}) {
		t.Fatalf("relative ws path rejected or changed: %v", rel["ws-opts"])
	}
	secure := base()
	secure["tls"] = true
	if out := payloadNode(t, secure); out["tls"] != true {
		t.Fatalf("vmess ws TLS flag: %v", out)
	}
	defaultTLS := base()
	delete(defaultTLS, "tls")
	if out := payloadNode(t, defaultTLS); out["tls"] != true {
		t.Fatalf("vmess ws omitted TLS did not stay verified TLS: %v", out)
	}
	for name, mutate := range map[string]func(map[string]any){
		"missing ws options": func(n map[string]any) { delete(n, "ws-opts") },
		"empty path":         func(n map[string]any) { n["ws-opts"].(map[string]any)["path"] = "" },
		"long relative path": func(n map[string]any) { n["ws-opts"].(map[string]any)["path"] = strings.Repeat("a", 257) },
		"crlf path":          func(n map[string]any) { n["ws-opts"].(map[string]any)["path"] = "/ws\r\nX: y" },
		"space path":         func(n map[string]any) { n["ws-opts"].(map[string]any)["path"] = "/ws x" },
		"fragment path":      func(n map[string]any) { n["ws-opts"].(map[string]any)["path"] = "/ws#x" },
		"long path":          func(n map[string]any) { n["ws-opts"].(map[string]any)["path"] = "/" + strings.Repeat("a", 256) },
		"numeric path":       func(n map[string]any) { n["ws-opts"].(map[string]any)["path"] = 1 },
		"other header": func(n map[string]any) {
			n["ws-opts"].(map[string]any)["headers"] = map[string]any{"X-Test": "1"}
		},
		"bad host": func(n map[string]any) {
			n["ws-opts"].(map[string]any)["headers"] = map[string]any{"Host": "bad host"}
		},
		"crlf host": func(n map[string]any) {
			n["ws-opts"].(map[string]any)["headers"] = map[string]any{"Host": "edge.example.org\r\nX: y"}
		},
		"duplicate host case": func(n map[string]any) {
			n["ws-opts"].(map[string]any)["headers"] = map[string]any{"Host": "edge.example.org", "host": "edge.example.org"}
		},
		"headers not map": func(n map[string]any) {
			n["ws-opts"].(map[string]any)["headers"] = "edge.example.org"
		},
		"extra ws option": func(n map[string]any) {
			n["ws-opts"].(map[string]any)["max-early-data"] = 2048
		},
		"ws options on tcp": func(n map[string]any) { n["network"] = "tcp"; n["tls"] = true },
		"vmess tcp plaintext": func(n map[string]any) {
			delete(n, "ws-opts")
			n["network"] = "tcp"
		},
		"wrong tls type": func(n map[string]any) { n["tls"] = "false" },
		"unknown network": func(n map[string]any) {
			n["network"] = "grpc"
		},
	} {
		t.Run(name, func(t *testing.T) {
			n := base()
			mutate(n)
			rejected(t, []byte(nodeProfile(t, n)), token)
		})
	}
	vlessPlain := map[string]any{
		"name": "sample", "type": "vless", "server": "proxy.example", "port": 443, "uuid": testUUID,
		"network": "ws", "tls": false, "ws-opts": map[string]any{"path": "/ws"},
	}
	rejected(t, []byte(nodeProfile(t, vlessPlain)), token)
	vlessSecure := map[string]any{
		"name": "sample", "type": "vless", "server": "proxy.example", "port": 443, "uuid": testUUID,
		"network": "ws", "tls": true, "ws-opts": map[string]any{"path": "/ws"},
	}
	if out := payloadNode(t, vlessSecure); out["network"] != "ws" || out["tls"] != true ||
		!reflect.DeepEqual(out["ws-opts"], map[string]any{"path": "/ws"}) {
		t.Fatalf("vless ws fields: %v", out)
	}
}

func TestSkipCertVerifyOptions(t *testing.T) {
	nodes := map[string]func(bool) map[string]any{
		"trojan": func(skip bool) map[string]any {
			return map[string]any{"name": "sample", "type": "trojan", "server": "proxy.example", "port": 443, "password": "test", "skip-cert-verify": skip}
		},
		"hysteria2": func(skip bool) map[string]any {
			return map[string]any{"name": "sample", "type": "hysteria2", "server": "proxy.example", "port": 443, "password": "test", "skip-cert-verify": skip}
		},
		"tuic": func(skip bool) map[string]any {
			return map[string]any{"name": "sample", "type": "tuic", "server": "proxy.example", "port": 443, "uuid": testUUID, "password": "test", "skip-cert-verify": skip}
		},
		"vless": func(skip bool) map[string]any {
			return map[string]any{"name": "sample", "type": "vless", "server": "proxy.example", "port": 443, "uuid": testUUID, "skip-cert-verify": skip}
		},
		"vmess": func(skip bool) map[string]any {
			return map[string]any{"name": "sample", "type": "vmess", "server": "proxy.example", "port": 443, "uuid": testUUID, "skip-cert-verify": skip}
		},
		"anytls": func(skip bool) map[string]any {
			return map[string]any{"name": "sample", "type": "anytls", "server": "proxy.example", "port": 443, "password": "test", "skip-cert-verify": skip}
		},
	}
	for kind, build := range nodes {
		t.Run(kind, func(t *testing.T) {
			falseNode := payloadNode(t, build(false))
			if _, ok := falseNode["skip-cert-verify"]; ok {
				t.Fatalf("skip-cert-verify false was emitted: %v", falseNode)
			}
			trueNode := payloadNode(t, build(true))
			if trueNode["skip-cert-verify"] != true {
				t.Fatalf("skip-cert-verify true was lost: %v", trueNode)
			}
			for _, bad := range []any{"true", 1, nil} {
				n := build(false)
				n["skip-cert-verify"] = bad
				rejected(t, []byte(nodeProfile(t, n)), token)
			}
		})
	}
}

func TestTUICOptions(t *testing.T) {
	base := func() map[string]any {
		return map[string]any{
			"name": "sample", "type": "tuic", "server": "proxy.example", "port": 443,
			"uuid": testUUID, "password": "test", "sni": "edge.example.org", "alpn": []string{"h3"},
			"disable-sni": true, "congestion-controller": "bbr", "reduce-rtt": true,
			"udp-relay-mode": "native", "fast-open": true, "skip-cert-verify": true,
		}
	}
	out := payloadNode(t, base())
	want := map[string]any{
		"name": "node:home:sample", "type": "tuic", "server": "proxy.example", "port": float64(443),
		"uuid": testUUID, "password": "test", "sni": "edge.example.org", "alpn": []any{"h3"},
		"disable-sni": true, "congestion-controller": "bbr", "reduce-rtt": true,
		"udp-relay-mode": "native", "fast-open": true, "skip-cert-verify": true,
	}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("tuic options: %v", out)
	}
	for _, cc := range []string{"cubic", "new_reno", "bbr_meta_v1", "bbr_meta_v2", "bbr"} {
		n := base()
		n["congestion-controller"] = cc
		if out := payloadNode(t, n); out["congestion-controller"] != cc {
			t.Fatalf("congestion controller %q lost", cc)
		}
	}
	for _, mode := range []string{"quic", "native"} {
		n := base()
		n["udp-relay-mode"] = mode
		if out := payloadNode(t, n); out["udp-relay-mode"] != mode {
			t.Fatalf("udp-relay-mode %q lost", mode)
		}
	}
	for name, mutate := range map[string]func(map[string]any){
		"unknown congestion": func(n map[string]any) { n["congestion-controller"] = "reno" },
		"numeric congestion": func(n map[string]any) { n["congestion-controller"] = 1 },
		"unknown relay mode": func(n map[string]any) { n["udp-relay-mode"] = "udp" },
		"numeric relay mode": func(n map[string]any) { n["udp-relay-mode"] = 1 },
		"string disable sni": func(n map[string]any) { n["disable-sni"] = "true" },
		"numeric reduce rtt": func(n map[string]any) { n["reduce-rtt"] = 1 },
		"string fast open":   func(n map[string]any) { n["fast-open"] = "true" },
		"invalid alpn":       func(n map[string]any) { n["alpn"] = []string{"h2"} },
		"duplicate alpn":     func(n map[string]any) { n["alpn"] = []string{"h3", "h3"} },
		"unknown option":     func(n map[string]any) { n["token"] = "private-sentinel" },
	} {
		t.Run(name, func(t *testing.T) {
			n := base()
			mutate(n)
			rejected(t, []byte(nodeProfile(t, n)), token)
		})
	}
}

func TestAnyTLSOptions(t *testing.T) {
	base := func() map[string]any {
		return map[string]any{
			"name": "sample", "type": "anytls", "server": "proxy.example", "port": 443,
			"password": "test", "sni": "edge.example.org", "alpn": []string{"h2", "http/1.1"},
			"udp": true, "client-fingerprint": "chrome", "idle-session-check-interval": 30,
			"idle-session-timeout": 60, "skip-cert-verify": true,
		}
	}
	out := payloadNode(t, base())
	want := map[string]any{
		"name": "node:home:sample", "type": "anytls", "server": "proxy.example", "port": float64(443),
		"password": "test", "sni": "edge.example.org", "alpn": []any{"h2", "http/1.1"},
		"udp": true, "client-fingerprint": "chrome", "idle-session-check-interval": float64(30),
		"idle-session-timeout": float64(60), "skip-cert-verify": true,
	}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("anytls options: %v", out)
	}
	minimal := map[string]any{"name": "sample", "type": "anytls", "server": "proxy.example", "port": 443, "password": "test"}
	if out := payloadNode(t, minimal); len(out) != 5 || out["password"] != "test" {
		t.Fatalf("minimal anytls node: %v", out)
	}
	for name, mutate := range map[string]func(map[string]any){
		"missing password":     func(n map[string]any) { delete(n, "password") },
		"empty password":       func(n map[string]any) { n["password"] = "" },
		"control password":     func(n map[string]any) { n["password"] = "bad\npass" },
		"bad sni":              func(n map[string]any) { n["sni"] = "bad/.example" },
		"numeric sni":          func(n map[string]any) { n["sni"] = 1 },
		"quic alpn":            func(n map[string]any) { n["alpn"] = []string{"h3"} },
		"string alpn":          func(n map[string]any) { n["alpn"] = "h2" },
		"duplicate alpn":       func(n map[string]any) { n["alpn"] = []string{"h2", "h2"} },
		"string udp":           func(n map[string]any) { n["udp"] = "true" },
		"unknown fingerprint":  func(n map[string]any) { n["client-fingerprint"] = "unknown" },
		"numeric fingerprint":  func(n map[string]any) { n["client-fingerprint"] = 1 },
		"string interval":      func(n map[string]any) { n["idle-session-check-interval"] = "30" },
		"float interval":       func(n map[string]any) { n["idle-session-check-interval"] = 30.5 },
		"negative interval":    func(n map[string]any) { n["idle-session-check-interval"] = -1 },
		"large timeout":        func(n map[string]any) { n["idle-session-timeout"] = 86401 },
		"bool timeout":         func(n map[string]any) { n["idle-session-timeout"] = true },
		"string skip verify":   func(n map[string]any) { n["skip-cert-verify"] = "true" },
		"unsupported tls":      func(n map[string]any) { n["tls"] = true },
		"unsupported network":  func(n map[string]any) { n["network"] = "ws" },
		"unsupported ws":       func(n map[string]any) { n["ws-opts"] = map[string]any{"path": "/ws"} },
		"unsupported uuid":     func(n map[string]any) { n["uuid"] = testUUID },
		"unsupported fastopen": func(n map[string]any) { n["fast-open"] = true },
		"unsupported reality":  func(n map[string]any) { n["reality-opts"] = map[string]any{"public-key": "x", "short-id": "01"} },
		"unknown field":        func(n map[string]any) { n["foo"] = "private-sentinel" },
	} {
		t.Run(name, func(t *testing.T) {
			n := base()
			mutate(n)
			rejected(t, []byte(nodeProfile(t, n)), token)
		})
	}
}

func TestHysteria2Options(t *testing.T) {
	base := func() map[string]any {
		return map[string]any{
			"name": "sample", "type": "hysteria2", "server": "proxy.example", "port": 443,
			"password": "test", "sni": "edge.example.org", "alpn": []string{"h3"}, "skip-cert-verify": true,
		}
	}
	out := payloadNode(t, base())
	want := map[string]any{
		"name": "node:home:sample", "type": "hysteria2", "server": "proxy.example", "port": float64(443),
		"password": "test", "sni": "edge.example.org", "alpn": []any{"h3"}, "skip-cert-verify": true,
	}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("hysteria2 options: %v", out)
	}
	safe := base()
	safe["skip-cert-verify"] = false
	if out := payloadNode(t, safe); out["skip-cert-verify"] != nil {
		t.Fatalf("hysteria2 false skip verify emitted: %v", out)
	}
	withTrueTLS := base()
	withTrueTLS["tls"] = true
	if out := payloadNode(t, withTrueTLS); out["tls"] != nil {
		t.Fatalf("hysteria2 emitted unsupported tls field: %v", out)
	}
	for name, mutate := range map[string]func(map[string]any){
		"null ports":      func(n map[string]any) { n["ports"] = "443" },
		"fast open":       func(n map[string]any) { n["fast-open"] = true },
		"udp flag":        func(n map[string]any) { n["udp"] = true },
		"false tls":       func(n map[string]any) { n["tls"] = false },
		"invalid alpn":    func(n map[string]any) { n["alpn"] = []string{"h2"} },
		"invalid sni":     func(n map[string]any) { n["sni"] = "bad/.example" },
		"wrong skip type": func(n map[string]any) { n["skip-cert-verify"] = "true" },
	} {
		t.Run(name, func(t *testing.T) {
			n := base()
			mutate(n)
			rejected(t, []byte(nodeProfile(t, n)), token)
		})
	}
}
