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
	for _, kind := range []string{"socks5", "http", "hysteria2", "tuic", "vless", "vmess", "ss", "trojan"} {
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
				want["skip-cert-verify"] = false
			case "hysteria2", "tuic":
				n["password"], want["password"] = pass, pass
				n["sni"], want["sni"] = "cert.example", "cert.example"
				n["alpn"], want["alpn"] = []string{"h3"}, []any{"h3"}
				want["skip-cert-verify"] = false
				if kind == "tuic" {
					n["uuid"], want["uuid"] = testUUID, testUUID
				}
			case "vless", "vmess":
				n["uuid"], want["uuid"] = testUUID, testUUID
				n["sni"], want["servername"] = "cert.example", "cert.example"
				n["alpn"], want["alpn"] = []string{"h2", "http/1.1"}, []any{"h2", "http/1.1"}
				want["network"], want["tls"], want["skip-cert-verify"] = "tcp", true, false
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
		out["tls"] != true || out["skip-cert-verify"] != false || out["network"] != "tcp" ||
		!reflect.DeepEqual(out["reality-opts"], map[string]any{"public-key": key, "short-id": "01ab"}) {
		t.Fatal("VLESS Reality Vision fields lost or changed")
	}
	for _, field := range []string{"sni", "flow", "reality"} {
		n := node()
		delete(n, field)
		rejected(t, []byte(nodeProfile(t, n)), token)
	}
	for field, wrong := range map[string]any{"type": "vmess", "network": "ws", "flow": "unknown", "tls": false, "alpn": []string{"http/1.1"}, "reality": true, "skip-cert-verify": true} {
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
		{"vmess", map[string]any{"uuid": testUUID, "skip-cert-verify": true}}, {"tuic", map[string]any{"uuid": testUUID, "password": "a\nb"}},
		{"vmess", map[string]any{"uuid": "00000000-0000-0000-0000-000000000000"}},
		{"ss", map[string]any{"cipher": "aes-128-gcm"}},
		{"ss", map[string]any{"password": "test", "cipher": "none"}},
		{"ss", map[string]any{"password": "test", "cipher": "aes-256-cfb"}},
		{"ss", map[string]any{"password": "test", "cipher": "aes-128-gcm", "plugin": "example"}},
		{"ss", map[string]any{"password": "test", "cipher": "aes-128-gcm", "sni": "example.org"}},
		{"trojan", nil}, {"trojan", map[string]any{"password": "bad\nvalue"}},
		{"trojan", map[string]any{"password": "test", "tls": false}},
		{"trojan", map[string]any{"password": "test", "skip-cert-verify": true}},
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
