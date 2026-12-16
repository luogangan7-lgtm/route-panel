package coreconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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

const routerFixture = `{"version":2,"mode":"router","mixedPort":17890,"controllerPort":19090,"sources":[{"id":"home","type":"inline","nodes":[{"name":"日本 01","type":"socks5","server":"127.0.0.1","port":19191}]},{"id":"feed","type":"http","url":"https://127.0.0.1/synthetic-subscription?k=1","interval":7200,"userAgent":"RoutePanel/2"}],"pools":[{"id":"manual","type":"select","sources":["home","feed"]},{"id":"auto","type":"url-test","sources":["feed"]}],"groups":[{"id":"ENTRY","type":"select","proxies":["NEST","DIRECT"]},{"id":"NEST","type":"select","proxies":["auto","manual"]}],"ruleProviders":[{"id":"ads","behavior":"domain","format":"mrs","url":"https://127.0.0.1/synthetic-rules.mrs","interval":86400,"proxy":"DIRECT"},{"id":"cidrs","behavior":"ipcidr","format":"text","url":"https://127.0.0.1/synthetic-cidr.txt","interval":3600},{"id":"class","behavior":"classical","format":"text","url":"https://127.0.0.1/synthetic-classical.txt","interval":3600,"proxy":"NEST"}],"rules":[{"type":"RULE-SET","value":"ads","target":"REJECT"},{"type":"RULE-SET","value":"cidrs","target":"ENTRY"},{"type":"RULE-SET","value":"class","target":"manual"},{"type":"GEOIP","value":"CN","target":"DIRECT"},{"type":"DOMAIN","value":"test.example","target":"ENTRY"},{"type":"DOMAIN-SUFFIX","value":"example.org","target":"auto"},{"type":"IP-CIDR","value":"192.0.2.0/24","target":"REJECT"},{"type":"IP-CIDR6","value":"2001:db8::/32","target":"DIRECT"}],"fallback":"ENTRY","listen":{"allowLan":true,"bindAddress":"*","redirPort":17990,"tproxyPort":17991,"tun":false},"dns":{"enable":true,"listen":"192.168.50.1:23453","ipv6":false,"enhancedMode":"redir-host","respectRules":true,"defaultNameserver":["223.5.5.5"],"proxyServerNameserver":["tls://1.1.1.1:853"],"directNameserver":["tcp://223.5.5.5:53"],"nameserver":["tls://dns.example:853","udp://8.8.8.8:53"],"nameserverPolicy":[{"match":"+.z.example","servers":["udp://1.1.1.1:53"]},{"match":"rule-set:ads","servers":["tls://1.0.0.1:853"]}]}}`

func TestRouterProfile(t *testing.T) {
	bundle, err := Compile([]byte(routerFixture), token)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(bundle.Config)
	if strings.Index(raw, `"+.z.example"`) < 0 || strings.Index(raw, `"+.z.example"`) > strings.Index(raw, `"rule-set:ads":`) {
		t.Fatal("nameserver policy did not keep declaration order")
	}
	c := compileFixture(t, routerFixture)
	for key, want := range map[string]any{
		"allow-lan": true, "bind-address": "*", "ipv6": false, "redir-port": float64(17990), "tproxy-port": float64(17991),
		"external-controller": "127.0.0.1:19090", "tun": map[string]any{"enable": false},
	} {
		if !reflect.DeepEqual(c[key], want) {
			t.Errorf("unexpected %s setting", key)
		}
	}
	if c["secret"] != token {
		t.Fatal("controller secret missing")
	}
	health := map[string]any{"enable": true, "url": "https://www.gstatic.com/generate_204", "interval": float64(300), "timeout": float64(5000), "lazy": false, "expected-status": "204"}
	providers := c["proxy-providers"].(map[string]any)
	home := providers["src:home"].(map[string]any)
	feed := providers["src:feed"].(map[string]any)
	if home["type"] != "inline" || !reflect.DeepEqual(home["health-check"], health) || home["payload"].([]any)[0].(map[string]any)["name"] != "node:home:日本 01" {
		t.Fatal("inline source lost its name or health check")
	}
	if _, ok := feed["payload"]; ok || feed["type"] != "http" || feed["url"] != "https://127.0.0.1/synthetic-subscription?k=1" || feed["path"] != "providers/feed.yaml" || !reflect.DeepEqual(feed["health-check"], health) {
		t.Fatal("http provider shape changed")
	}
	if !reflect.DeepEqual(feed["header"], map[string]any{"User-Agent": []any{"RoutePanel/2"}}) {
		t.Fatal("provider header was not restricted to the declared user agent")
	}
	wantGroups := []any{
		map[string]any{"name": "manual", "type": "select", "use": []any{"src:home", "src:feed"}},
		map[string]any{"name": "auto", "type": "url-test", "use": []any{"src:feed"}, "url": "https://www.gstatic.com/generate_204", "interval": float64(300), "tolerance": float64(0), "timeout": float64(5000), "lazy": false, "expected-status": "204"},
		map[string]any{"name": "ENTRY", "type": "select", "proxies": []any{"NEST", "DIRECT"}},
		map[string]any{"name": "NEST", "type": "select", "proxies": []any{"auto", "manual"}},
	}
	if !reflect.DeepEqual(c["proxy-groups"], wantGroups) {
		t.Fatalf("groups lost explicit members or order")
	}
	for _, group := range c["proxy-groups"].([]any) {
		if _, ok := group.(map[string]any)["include-all"]; ok {
			t.Fatal("group gained include-all")
		}
	}
	rules := c["rules"].([]any)
	wantRules := []any{
		"RULE-SET,ads,REJECT", "RULE-SET,cidrs,ENTRY,no-resolve", "RULE-SET,class,manual,no-resolve",
		"GEOIP,CN,DIRECT", "DOMAIN,test.example,ENTRY", "DOMAIN-SUFFIX,example.org,auto",
		"IP-CIDR,192.0.2.0/24,REJECT,no-resolve", "IP-CIDR6,2001:db8::/32,DIRECT,no-resolve", "MATCH,ENTRY",
	}
	if !reflect.DeepEqual(rules, wantRules) {
		t.Fatalf("rules changed: %#v", rules)
	}
	providersOut := c["rule-providers"].(map[string]any)
	ads := providersOut["ads"].(map[string]any)
	if ads["type"] != "http" || ads["behavior"] != "domain" || ads["format"] != "mrs" || ads["path"] != "rules/ads.mrs" || ads["proxy"] != "DIRECT" {
		t.Fatal("domain rule provider shape changed")
	}
	dns := c["dns"].(map[string]any)
	if dns["enable"] != true || dns["listen"] != "192.168.50.1:23453" || dns["enhanced-mode"] != "redir-host" || dns["respect-rules"] != true || dns["ipv6"] != false {
		t.Fatal("dns listener or mode changed")
	}
	if !reflect.DeepEqual(dns["default-nameserver"], []any{"udp://223.5.5.5:53"}) || !reflect.DeepEqual(dns["nameserver"], []any{"tls://dns.example:853", "udp://8.8.8.8:53"}) {
		t.Fatal("dns servers were not canonicalized")
	}
	if dns["fallback-filter"].(map[string]any)["geoip"] != false {
		t.Fatal("dns fallback geoip was enabled")
	}
}

func TestLoopbackV2KeepsClosedDefaults(t *testing.T) {
	profile := `{"version":2,"mode":"loopback","mixedPort":17890,"controllerPort":19090,"sources":[{"id":"home","type":"http","url":"https://127.0.0.1/synthetic-subscription","interval":3600},{"id":"local","type":"inline","nodes":[{"name":"日本 01","type":"socks5","server":"127.0.0.1","port":19191}]}],"pools":[{"id":"manual","type":"select","sources":["local","home"]},{"id":"auto","type":"url-test","sources":["home"]}],"fallback":"REJECT"}`
	c := compileFixture(t, profile)
	if c["allow-lan"] != false || c["bind-address"] != "127.0.0.1" || c["external-controller"] != "127.0.0.1:19090" || c["ipv6"] != false {
		t.Fatal("loopback listeners opened")
	}
	if c["redir-port"] != float64(0) || c["tproxy-port"] != float64(0) || !reflect.DeepEqual(c["tun"], map[string]any{"enable": false}) {
		t.Fatal("transparent ports enabled")
	}
	if c["dns"].(map[string]any)["enable"] != false {
		t.Fatal("loopback enabled DNS")
	}
	if _, ok := c["rule-providers"]; ok {
		t.Fatal("absent rule providers were emitted")
	}
	for _, provider := range c["proxy-providers"].(map[string]any) {
		if !reflect.DeepEqual(provider.(map[string]any)["health-check"], map[string]any{"enable": false}) {
			t.Fatal("loopback scheduled a health check")
		}
	}
	rejected(t, []byte(strings.Replace(profile, `"mode":"loopback"`, `"mode":"loopback","listen":{"allowLan":false,"bindAddress":"127.0.0.1"}`, 1)), token)
	rejected(t, []byte(strings.Replace(profile, `"mode":"loopback"`, `"mode":"loopback","dns":{"enable":false}`, 1)), token)
}

func TestRouterRejectsUnsafeInputs(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement string }{
		{"plaintext url", "https://127.0.0.1/synthetic-subscription?k=1", "http://subscribe.example/feed?token=private-sentinel"},
		{"link-local url", "https://127.0.0.1/synthetic-subscription?k=1", "https://169.254.169.254/feed"},
		{"mrs classical", `"behavior":"classical","format":"text"`, `"behavior":"classical","format":"mrs"`},
		{"url userinfo", "https://127.0.0.1/synthetic-subscription?k=1", "https://user:private-sentinel@127.0.0.1/feed"},
		{"short interval", `"interval":7200`, `"interval":299`},
		{"long interval", `"interval":7200`, `"interval":86401`},
		{"bad user agent", `"userAgent":"RoutePanel/2"`, `"userAgent":"bad\nagent"`},
		{"forbidden header", `"userAgent":"RoutePanel/2"`, `"userAgent":"RoutePanel/2","headers":[{"name":"Host","value":"private-sentinel"}]`},
		{"unknown source", `"type":"http"`, `"type":"http","filter":"private-sentinel"`},
		{"include-all", `"type":"url-test"`, `"type":"url-test","include-all":true`},
		{"foreign probe", `"type":"url-test","sources":["feed"]`, `"type":"url-test","sources":["feed"],"url":"https://evil.example/private-sentinel"`},
		{"missing source", `"sources":["feed"]`, `"sources":["missing"]`},
		{"duplicate source", `"sources":["home","feed"]`, `"sources":["home","home"]`},
		{"self group", `"proxies":["NEST","DIRECT"]`, `"proxies":["ENTRY"]`},
		{"group cycle", `"proxies":["auto","manual"]`, `"proxies":["ENTRY"]`},
		{"reject member", `"proxies":["auto","manual"]`, `"proxies":["REJECT"]`},
		{"unknown member", `"proxies":["auto","manual"]`, `"proxies":["feed"]`},
		{"lowercase geoip", `"value":"CN"`, `"value":"cn"`},
		{"ipv4 as ipv6", `"value":"2001:db8::/32"`, `"value":"192.0.2.0/24"`},
		{"ipv6 as ipv4", `"type":"IP-CIDR","value":"192.0.2.0/24"`, `"type":"IP-CIDR","value":"2001:db8::/32"`},
		{"unknown ruleset", `"value":"ads"`, `"value":"missing"`},
		{"unknown target", `"target":"ENTRY"`, `"target":"src:home"`},
		{"public dns", `"listen":"192.168.50.1:23453"`, `"listen":"8.8.8.8:53"`},
		{"unspecified dns", `"listen":"192.168.50.1:23453"`, `"listen":"0.0.0.0:23453"`},
		{"doh", `"tls://dns.example:853"`, `"https://dns.example/dns-query"`},
		{"dns script", `"udp://8.8.8.8:53"`, `"$(reboot)"`},
		{"ipcidr policy", `"match":"rule-set:ads"`, `"match":"rule-set:cidrs"`},
		{"port collision", `"redirPort":17990`, `"redirPort":17890`},
		{"public bind", `"bindAddress":"*"`, `"bindAddress":"1.2.3.4"`},
		{"controller bind", `"bindAddress":"*"`, `"bindAddress":"127.0.0.1:19090"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := strings.Replace(routerFixture, tc.old, tc.replacement, 1)
			if raw == routerFixture {
				t.Fatal("fixture did not change")
			}
			rejected(t, []byte(raw), token)
			if strings.Contains(CompileErr(raw), "subscribe.example") || strings.Contains(CompileErr(raw), "evil.example") || strings.Contains(CompileErr(raw), "token=") {
				t.Fatal("diagnostic exposed a url")
			}
		})
	}
	plain := strings.Replace(routerFixture, `"mode":"router"`, `"mode":"router","allowInsecureHTTP":true`, 1)
	plain = strings.Replace(plain, "https://127.0.0.1/synthetic-subscription?k=1", "http://127.0.0.1/synthetic-subscription", 1)
	c := compileFixture(t, plain)
	if c["proxy-providers"].(map[string]any)["src:feed"].(map[string]any)["url"] != "http://127.0.0.1/synthetic-subscription" {
		t.Fatal("explicit insecure http url was dropped")
	}
	fake := strings.Replace(routerFixture, `"enhancedMode":"redir-host"`, `"enhancedMode":"fake-ip"`, 1)
	if compileFixture(t, fake)["dns"].(map[string]any)["fake-ip-range"] != "198.18.0.1/16" {
		t.Fatal("fake-ip did not keep the fixed range")
	}
	opened := strings.Replace(routerFixture, `"tun":false`, `"tun":true`, 1)
	if !reflect.DeepEqual(compileFixture(t, opened)["tun"], map[string]any{"enable": true}) {
		t.Fatal("tun gained fields beyond enable")
	}
	closed := strings.Replace(routerFixture, `"listen":"192.168.50.1:23453",`, "", 1)
	if compileFixture(t, closed)["dns"].(map[string]any)["listen"] != "127.0.0.1:23453" {
		t.Fatal("dns listen default changed")
	}
}

func CompileErr(profile string) string {
	_, err := Compile([]byte(profile), token)
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestRouterKernelFixture(t *testing.T) {
	dir := os.Getenv("CARD158_OUT")
	for _, profile := range []string{routerFixture, strings.Replace(routerFixture, `{"type":"GEOIP","value":"CN","target":"DIRECT"},`, "", 1)} {
		c := compileFixture(t, profile)
		if c["external-controller"] != "127.0.0.1:19090" || c["bind-address"] == "127.0.0.1:19090" {
			t.Fatal("controller binding escaped the loopback")
		}
	}
	if dir == "" {
		return
	}
	write := func(name, profile string) {
		t.Helper()
		bundle, err := Compile([]byte(profile), token)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), bundle.Config, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("router-kernel-geoip.json", routerFixture)
	write("router-kernel.json", strings.Replace(routerFixture, `{"type":"GEOIP","value":"CN","target":"DIRECT"},`, "", 1))
}
