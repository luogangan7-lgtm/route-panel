package coreconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
const fixture = `{"version":1,"mixedPort":17890,"controllerPort":19090,"sources":[{"id":"home","nodes":[{"name":"日本 01","type":"socks5","server":"127.0.0.1","port":19191}]},{"id":"away","nodes":[{"name":"日本 01","type":"http","server":"127.0.0.2","port":19192}]},{"id":"unused","nodes":[{"name":"reserve","type":"http","server":"127.0.0.3","port":19193}]}],"pools":[{"id":"default","sources":["away","home"]},{"id":"travel","sources":["away"]}],"rules":[{"type":"DOMAIN-SUFFIX","value":"example.org","target":"default"},{"type":"DOMAIN","value":"test.example","target":"DIRECT"},{"type":"IP-CIDR","value":"192.0.2.0/24","target":"REJECT"}],"fallback":"travel"}`

func compileFixture(t *testing.T, profile string) map[string]any {
	t.Helper()
	b, err := Compile([]byte(profile), token)
	if err != nil {
		t.Fatal(err)
	}
	if b.MixedPort != 17890 || b.ControllerPort != 19090 {
		t.Fatal("bundle ports differ from profile")
	}
	var config map[string]any
	if err := json.Unmarshal(b.Config, &config); err != nil {
		t.Fatal("output is not a JSON object")
	}
	return config
}

func TestCompileIsolationAndRules(t *testing.T) {
	c := compileFixture(t, fixture)
	for key, want := range map[string]any{
		"mixed-port": float64(17890), "bind-address": "127.0.0.1", "external-controller": "127.0.0.1:19090",
		"allow-lan": false, "ipv6": false, "mode": "rule", "redir-port": float64(0), "tproxy-port": float64(0),
		"tun": map[string]any{"enable": false}, "geo-auto-update": false, "log-level": "silent",
		"profile":  map[string]any{"store-selected": false, "store-fake-ip": false},
		"geox-url": map[string]any{"geoip": "", "geosite": "", "mmdb": "", "asn": ""},
	} {
		if !reflect.DeepEqual(c[key], want) {
			t.Errorf("unexpected %s setting", key)
		}
	}
	if c["secret"] != token || c["dns"].(map[string]any)["enable"] != false {
		t.Fatal("controller authorization or DNS policy changed")
	}
	providers := c["proxy-providers"].(map[string]any)
	if len(providers) != 3 {
		t.Fatal("inline sources missing")
	}
	home, away := providers["src:home"].(map[string]any), providers["src:away"].(map[string]any)
	for _, p := range providers {
		m := p.(map[string]any)
		if m["type"] != "inline" || !reflect.DeepEqual(m["health-check"], map[string]any{"enable": false}) || len(m) != 3 {
			t.Fatal("provider may fetch a remote or schedule a check")
		}
	}
	name := func(p map[string]any) any { return p["payload"].([]any)[0].(map[string]any)["name"] }
	if name(home) != "node:home:日本 01" || name(away) != "node:away:日本 01" {
		t.Fatal("equal node names lost source identity")
	}
	wantGroups := []any{
		map[string]any{"name": "default", "type": "select", "use": []any{"src:away", "src:home"}},
		map[string]any{"name": "travel", "type": "select", "use": []any{"src:away"}},
	}
	if !reflect.DeepEqual(c["proxy-groups"], wantGroups) {
		t.Error("pool did not preserve exactly the selected providers in order")
	}
	wantRules := []any{"DOMAIN-SUFFIX,example.org,default", "DOMAIN,test.example,DIRECT", "IP-CIDR,192.0.2.0/24,REJECT,no-resolve", "MATCH,travel"}
	if !reflect.DeepEqual(c["rules"], wantRules) {
		t.Error("ordered rules, no-resolve or final explicit target changed")
	}
}

func TestLargePoolsShareSources(t *testing.T) {
	var profile object
	if err := json.Unmarshal([]byte(fixture), &profile); err != nil {
		t.Fatal(err)
	}
	for _, src := range profile["sources"].([]any)[:2] {
		source := src.(map[string]any)
		node := source["nodes"].([]any)[0].(map[string]any)
		nodes := make([]object, 128)
		for i := range nodes {
			nodes[i] = object{"name": fmt.Sprintf("%080d", i), "type": node["type"], "server": node["server"], "port": node["port"]}
		}
		source["nodes"] = nodes
	}
	pools := []object{{"id": "default", "sources": []string{"away", "home"}}}
	for i := 1; i < 16; i++ {
		pools = append(pools, object{"id": fmt.Sprintf("pool%d", i), "sources": []string{"home", "away"}})
	}
	profile["fallback"] = "default"
	for _, tc := range []struct {
		pools, want int
		escaped     bool
	}{{1, 1, false}, {10, 10, false}, {11, 15, false}, {3, 7, true}} {
		profile["pools"] = pools[:tc.pools]
		raw, err := json.Marshal(profile)
		if err != nil {
			t.Fatal(err)
		}
		if tc.escaped {
			raw = bytes.ReplaceAll(raw, bytes.Repeat([]byte("0"), 77), bytes.Repeat([]byte("&"), 77))
		}
		got := compileFixture(t, string(raw))["proxy-groups"].([]any)
		if len(got) != tc.want {
			t.Errorf("%d pools produced %d groups, want %d", tc.pools, len(got), tc.want)
		}
	}
	profile["pools"] = pools
	raw, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	c := compileFixture(t, string(raw))
	groups := c["proxy-groups"].([]any)
	if len(groups) != len(pools)+4 {
		t.Fatalf("got %d groups, want 16 pools and two levels for each selected source", len(groups))
	}
	for i, name := range []string{"away", "home"} {
		leaf := map[string]any{"name": "pool:src:" + name, "type": "select", "hidden": true, "use": []any{"src:" + name}}
		ref := map[string]any{"name": "ref:src:" + name, "type": "select", "hidden": true, "proxies": []any{"pool:src:" + name}}
		if !reflect.DeepEqual(groups[2*i], leaf) || !reflect.DeepEqual(groups[2*i+1], ref) {
			t.Fatalf("wrong source at %d", i)
		}
		payload := c["proxy-providers"].(map[string]any)["src:"+name].(map[string]any)["payload"].([]any)
		if len(payload) != 128 || payload[0].(map[string]any)["name"] != "node:"+name+":"+strings.Repeat("0", 80) {
			t.Fatal("source lost nodes or changed node identity")
		}
	}
	for i, pool := range pools {
		names := pool["sources"].([]string)
		want := map[string]any{"name": pool["id"], "type": "select", "proxies": []any{"ref:src:" + names[0], "ref:src:" + names[1]}}
		if !reflect.DeepEqual(groups[i+4], want) {
			t.Fatalf("pool %d changed membership or order", i)
		}
	}
	rejected(t, bytes.Replace(raw, []byte(`"fallback":"default"`), []byte(`"fallback":"pool:src:home"`), 1), token)
}

func TestNoRules(t *testing.T) {
	start := strings.Index(fixture, `"rules":`)
	base := fixture[:start]
	for _, middle := range []string{"", `"rules":[],`} {
		c := compileFixture(t, base+middle+`"fallback":"REJECT"}`)
		if !reflect.DeepEqual(c["rules"], []any{"MATCH,REJECT"}) {
			t.Fatal("empty policy did not preserve explicit fallback")
		}
	}
}

func rejected(t *testing.T, raw []byte, credential string) {
	t.Helper()
	b, err := Compile(raw, credential)
	if err == nil || !reflect.DeepEqual(b, Bundle{}) {
		t.Fatal("invalid input produced a bundle or succeeded")
	}
	for _, secret := range []string{token, "private-sentinel", "192.0.2.17", "日本 01"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatal("diagnostic exposed an input value")
		}
	}
}

func TestProfileDepthBoundary(t *testing.T) {
	valid := map[string]any{
		"name": "sample", "type": "vmess", "server": "proxy.example", "port": 443, "uuid": testUUID,
		"network": "ws", "tls": false,
		"ws-opts": map[string]any{"path": "/ws", "headers": map[string]any{"Host": "edge.example.org"}},
	}
	compileFixture(t, nodeProfile(t, valid))

	overDeep := map[string]any{
		"name": "sample", "type": "vmess", "server": "proxy.example", "port": 443, "uuid": testUUID,
		"network": "ws", "tls": false,
		"ws-opts": map[string]any{"path": "/ws", "headers": map[string]any{"Host": map[string]any{"nested": "x"}}},
	}
	_, err := Compile([]byte(nodeProfile(t, overDeep)), token)
	if err == nil || err.Error() != errJSON.Error() {
		t.Fatalf("depth 8 profile was not rejected by strict JSON reader: %v", err)
	}
}

func TestStrictProfile(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement string }{
		{"duplicate", "\"version\":1", `"version":0,"\u0076ersion":1`},
		{"wrong case", "mixedPort", "MixedPort"}, {"unknown root", `"version":1`, `"private-sentinel":1,"version":1`},
		{"unknown source", `"id":"home"`, `"id":"home","path":"private-sentinel"`},
		{"duplicate nested", `"port":19191`, `"port":1,"port":19191`}, {"unknown node", `"port":19191`, `"port":19191,"unknown-node-field":true`},
		{"not integer", "17890", "1.789e4"}, {"over port", "17890", "65536"}, {"zero port", "19191", "0"},
		{"wrong type", "19191", `"19191"`}, {"unsupported version", `"version":1`, `"version":2`},
		{"port collision", "17890", "19090"}, {"negative", "19191", "-2"}, {"wrong sources", `["away","home"]`, `null`},
		{"empty pool", `["away","home"]`, "[]"}, {"unknown member", `["away","home"]`, `["away","missing"]`},
		{"duplicate member", `["away","home"]`, `["home","home"]`},
		{"missing fallback", `,"fallback":"travel"`, ""}, {"unknown fallback", `"fallback":"travel"`, `"fallback":"GLOBAL"`},
		{"null node", `"name":"日本 01"`, `"name":null`},
		{"source collision", `"id":"unused"`, `"id":"home"`}, {"pool collision", `"id":"travel"`, `"id":"default"`},
		{"reserved pool", `"id":"default"`, `"id":"REJECT"`}, {"bad id", `"id":"default"`, `"id":"x,DIRECT"`},
		{"unsafe name", "日本 01", `bad\"quote`}, {"delimiter in name", "日本 01", "two,three"},
		{"unknown target", `"target":"default"`, `"target":"src:home"`},
		{"bad suffix", "example.org", "*.example.org"}, {"rule delimiter", "example.org", "example.org,DIRECT"},
		{"cidr with host bits", "192.0.2.0/24", "192.0.2.17/24"}, {"non prefix", "192.0.2.0/24", "192.0.2.17"},
		{"bad rule", "DOMAIN-SUFFIX", "MATCH"}, {"empty source", `[{"name":"reserve","type":"http","server":"127.0.0.3","port":19193}]`, "[]"},
		{"duplicate node", `{"name":"reserve","type":"http","server":"127.0.0.3","port":19193}`, `{"name":"reserve","type":"http","server":"127.0.0.3","port":19193},{"name":"reserve","type":"socks5","server":"127.0.0.4","port":19194}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := strings.Replace(fixture, tc.old, tc.replacement, 1)
			if raw == fixture {
				t.Fatal("fixture did not change")
			}
			rejected(t, []byte(raw), token)
		})
	}
	for _, raw := range [][]byte{nil, []byte("[]"), []byte(fixture + " {}"), []byte(fixture + "x"), append([]byte(fixture), bytes.Repeat([]byte(" "), 256*1024)...), bytes.Replace([]byte(fixture), []byte("日本"), []byte{0xff}, 1)} {
		rejected(t, raw, token)
	}
	for _, bad := range []string{"", token[:63], token + "0", strings.ToUpper(token), strings.Repeat("g", 64), "private-sentinel"} {
		rejected(t, []byte(fixture), bad)
	}
}
