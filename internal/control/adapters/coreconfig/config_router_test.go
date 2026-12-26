//go:build routepanel_router

package coreconfig

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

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

func TestRouterPoolFilterStaysOnURLTest(t *testing.T) {
	profile := strings.Replace(routerFixture, `"type":"url-test","sources":["feed"]`, `"type":"url-test","sources":["feed"],"filter":"^(?:Node-A)$"`, 1)
	c := compileFixture(t, profile)
	found := false
	for _, raw := range c["proxy-groups"].([]any) {
		group := raw.(map[string]any)
		if group["name"] == "auto" {
			found = group["filter"] == "^(?:Node-A)$"
		}
	}
	if !found {
		t.Fatal("url-test pool dropped its node filter")
	}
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
		{"bad pool filter", `"type":"url-test","sources":["feed"]`, `"type":"url-test","sources":["feed"],"filter":"("`},
		{"include-all", `"type":"url-test"`, `"type":"url-test","include-all":true`},
		{"foreign probe", `"type":"url-test","sources":["feed"]`, `"type":"url-test","sources":["feed"],"url":"https://evil.example/private-sentinel"`},
		{"bad tolerance type", `"type":"url-test","sources":["feed"]`, `"type":"url-test","sources":["feed"],"tolerance":"0"`},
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
			if strings.Contains(CompileErr(raw), "subscribe.example") || strings.Contains(CompileErr(raw), "evil.example") || strings.Contains(CompileErr(raw), "token=") || strings.Contains(CompileErr(raw), "private-sentinel") {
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

func TestRouterDNSOmittedRespectRulesFollowsProxy(t *testing.T) {
	raw := strings.Replace(routerFixture, `"respectRules":true,`, "", 1)
	raw = strings.Replace(raw, `"proxyServerNameserver":["tls://1.1.1.1:853"],`, "", 1)
	if strings.Contains(raw, "respectRules") || strings.Contains(raw, "proxyServerNameserver") {
		t.Fatal("fixture still names the DNS follow fields")
	}
	dns := compileFixture(t, raw)["dns"].(map[string]any)
	if dns["respect-rules"] != true {
		t.Fatal("omitted respectRules still lets DNS leave directly")
	}
	if !reflect.DeepEqual(dns["proxy-server-nameserver"], []any{"udp://223.5.5.5:53"}) {
		t.Fatal("omitted proxy server nameserver was not taken from the bootstrap resolver")
	}
	kept := strings.Replace(raw, `"enhancedMode":"redir-host"`, `"enhancedMode":"redir-host","respectRules":false`, 1)
	off := compileFixture(t, kept)["dns"].(map[string]any)
	if off["respect-rules"] != false {
		t.Fatal("explicit respectRules false was overridden")
	}
	if _, ok := off["proxy-server-nameserver"]; ok {
		t.Fatal("explicit direct DNS gained a proxy server nameserver")
	}
}

func TestRouterLargePoolFoldingKeepsHTTPAndURLTest(t *testing.T) {
	var root map[string]any
	if err := json.Unmarshal([]byte(routerFixture), &root); err != nil {
		t.Fatal(err)
	}
	nodes := make([]any, 200)
	for i := range nodes {
		nodes[i] = map[string]any{
			"name": fmt.Sprintf("%03d%s", i, strings.Repeat("n", 100)), "type": "socks5",
			"server": "127.0.0.1", "port": 19191,
		}
	}
	root["sources"] = []any{
		map[string]any{"id": "home", "type": "inline", "nodes": nodes},
		map[string]any{"id": "feed", "type": "http", "url": "https://127.0.0.1/synthetic-subscription", "interval": 3600},
	}
	pools := make([]any, 0, 17)
	for i := 0; i < 16; i++ {
		pools = append(pools, map[string]any{"id": fmt.Sprintf("p%d", i), "type": "select", "sources": []any{"feed", "home"}})
	}
	pools = append(pools, map[string]any{"id": "auto", "type": "url-test", "sources": []any{"feed"}})
	root["pools"] = pools
	delete(root, "groups")
	delete(root, "ruleProviders")
	delete(root, "listen")
	delete(root, "dns")
	root["rules"] = []any{}
	root["fallback"] = "auto"
	raw, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	c := compileFixture(t, string(raw))
	groups := c["proxy-groups"].([]any)
	byName := make(map[string]map[string]any, len(groups))
	for _, raw := range groups {
		g := raw.(map[string]any)
		byName[g["name"].(string)] = g
	}
	for _, src := range []string{"src:feed", "src:home"} {
		leaf := byName["pool:"+src]
		ref := byName["ref:"+src]
		if leaf == nil || ref == nil || leaf["hidden"] != true || ref["hidden"] != true ||
			!reflect.DeepEqual(leaf["use"], []any{src}) || !reflect.DeepEqual(ref["proxies"], []any{"pool:" + src}) {
			t.Fatalf("missing folded source groups for %s: %v", src, groups)
		}
	}
	p0 := byName["p0"]
	if p0 == nil || p0["use"] != nil || !reflect.DeepEqual(p0["proxies"], []any{"ref:src:feed", "ref:src:home"}) {
		t.Fatalf("select pool did not fold: %v", p0)
	}
	auto := byName["auto"]
	if auto == nil || auto["type"] != "url-test" || !reflect.DeepEqual(auto["use"], []any{"src:feed"}) || auto["proxies"] != nil {
		t.Fatalf("url-test pool changed or vanished: %v", auto)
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

func TestRouterLoopbackNodeUDPOptIn(t *testing.T) {
	optIn := strings.Replace(routerFixture, `"server":"127.0.0.1","port":19191}`, `"server":"127.0.0.1","port":19191,"udp":true}`, 1)
	if optIn == routerFixture {
		t.Fatal("fixture did not change")
	}
	c := compileFixture(t, optIn)
	node := c["proxy-providers"].(map[string]any)["src:home"].(map[string]any)["payload"].([]any)[0].(map[string]any)
	if node["udp"] != true || node["type"] != "socks5" || node["name"] != "node:home:日本 01" {
		t.Fatal("router node UDP opt-in was not compiled")
	}
	for _, bad := range []string{`"udp":false`, `"udp":"true"`, `"udp":1`} {
		raw := strings.Replace(routerFixture, `"server":"127.0.0.1","port":19191}`, `"server":"127.0.0.1","port":19191,`+bad+`}`, 1)
		rejected(t, []byte(raw), token)
	}
	// Loopback profiles keep the strict version-2 node shape and never emit UDP.
	loop := `{"version":2,"mode":"loopback","mixedPort":17890,"controllerPort":19090,"sources":[{"id":"home","type":"inline","nodes":[{"name":"realcore","type":"socks5","server":"127.0.0.1","port":19191,"udp":true}]}],"pools":[{"id":"manual","type":"select","sources":["home"]}],"fallback":"manual"}`
	rejected(t, []byte(loop), token)
}

func TestRouterSourceDisplayMetadata(t *testing.T) {
	profile := strings.Replace(routerFixture, `"id":"home","type":"inline"`, `"id":"home","type":"inline","label":"Japan Pool","userNamed":true`, 1)
	profile = strings.Replace(profile, `"id":"feed","type":"http"`, `"id":"feed","type":"http","label":"Feed East","userNamed":false`, 1)
	bundle, err := Compile([]byte(profile), token)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(bundle.Config), "Japan Pool") || strings.Contains(string(bundle.Config), "Feed East") || strings.Contains(string(bundle.Config), "userNamed") {
		t.Fatalf("display metadata leaked into YAML: %s", bundle.Config)
	}
	for _, label := range []string{"https://evil.example", "line\\nfeed", strings.Repeat("界", 49), "abcdefghijklmnop"} {
		bad := strings.Replace(routerFixture, `"id":"feed","type":"http"`, `"id":"feed","type":"http","label":"`+label+`"`, 1)
		if _, err := Compile([]byte(bad), token); err == nil {
			t.Errorf("accepted unsafe label %q", label)
		}
	}
}

func TestRouterNodeDefaultUDP(t *testing.T) {
	const testUUID = "11111111-2222-3333-4444-555555555555"
	profile := fmt.Sprintf(`{"version":2,"mode":"router","mixedPort":17890,"controllerPort":19090,"sources":[{"id":"home","type":"inline","nodes":[
		{"name":"ss-default","type":"ss","server":"ss.example","port":8388,"cipher":"aes-256-gcm","password":"p"},
		{"name":"ss-off","type":"ss","server":"ss.example","port":8389,"cipher":"aes-256-gcm","password":"p","udp":false},
		{"name":"trojan-default","type":"trojan","server":"tr.example","port":443,"password":"p"},
		{"name":"vless-default","type":"vless","server":"vl.example","port":443,"uuid":%q,"network":"ws","ws-opts":{"path":"/ws"}},
		{"name":"vless-off","type":"vless","server":"vl.example","port":8443,"uuid":%q,"udp":false},
		{"name":"vmess-default","type":"vmess","server":"vm.example","port":443,"uuid":%q},
		{"name":"anytls-default","type":"anytls","server":"at.example","port":443,"password":"p"},
		{"name":"anytls-off","type":"anytls","server":"at.example","port":8443,"password":"p","udp":false}
	]}],"pools":[{"id":"manual","type":"select","sources":["home"]}],"fallback":"manual"}`, testUUID, testUUID, testUUID)

	c := compileFixture(t, profile)
	payload := c["proxy-providers"].(map[string]any)["src:home"].(map[string]any)["payload"].([]any)
	gotUDP := map[string]any{}
	for _, raw := range payload {
		node := raw.(map[string]any)
		gotUDP[node["name"].(string)] = node["udp"]
	}
	wantUDP := map[string]any{
		"node:home:ss-default":     true,
		"node:home:ss-off":         false,
		"node:home:trojan-default": true,
		"node:home:vless-default":  true,
		"node:home:vless-off":      false,
		"node:home:vmess-default":  true,
		"node:home:anytls-default": true,
		"node:home:anytls-off":     false,
	}
	if !reflect.DeepEqual(gotUDP, wantUDP) {
		t.Fatalf("router node udp = %#v, want %#v", gotUDP, wantUDP)
	}
	for _, bad := range []string{`"udp":"true"`, `"udp":1`} {
		for _, node := range []string{
			fmt.Sprintf(`{"name":"n","type":"ss","server":"ss.example","port":8388,"cipher":"aes-256-gcm","password":"p",%s}`, bad),
			fmt.Sprintf(`{"name":"n","type":"trojan","server":"tr.example","port":443,"password":"p",%s}`, bad),
			fmt.Sprintf(`{"name":"n","type":"vless","server":"vl.example","port":443,"uuid":%q,%s}`, testUUID, bad),
			fmt.Sprintf(`{"name":"n","type":"vmess","server":"vm.example","port":443,"uuid":%q,%s}`, testUUID, bad),
			fmt.Sprintf(`{"name":"n","type":"anytls","server":"at.example","port":443,"password":"p",%s}`, bad),
		} {
			raw := fmt.Sprintf(`{"version":2,"mode":"router","mixedPort":17890,"controllerPort":19090,"sources":[{"id":"home","type":"inline","nodes":[%s]}],"pools":[{"id":"manual","type":"select","sources":["home"]}],"fallback":"manual"}`, node)
			rejected(t, []byte(raw), token)
		}
	}
	// Loopback mode keeps v1 compileNode untouched (no default udp injected; rejects udp on ss/trojan/vless/vmess).
	loopDefault := fmt.Sprintf(`{"version":2,"mode":"loopback","mixedPort":17890,"controllerPort":19090,"sources":[{"id":"home","type":"inline","nodes":[
		{"name":"ss-loop","type":"ss","server":"ss.example","port":8388,"cipher":"aes-256-gcm","password":"p"},
		{"name":"vless-loop","type":"vless","server":"vl.example","port":443,"uuid":%q},
		{"name":"anytls-loop","type":"anytls","server":"at.example","port":443,"password":"p"}
	]}],"pools":[{"id":"manual","type":"select","sources":["home"]}],"fallback":"manual"}`, testUUID)
	lc := compileFixture(t, loopDefault)
	for _, raw := range lc["proxy-providers"].(map[string]any)["src:home"].(map[string]any)["payload"].([]any) {
		node := raw.(map[string]any)
		if _, exists := node["udp"]; exists {
			t.Fatalf("loopback mode unexpectedly injected udp on %s", node["name"])
		}
	}
	loopReject := `{"version":2,"mode":"loopback","mixedPort":17890,"controllerPort":19090,"sources":[{"id":"home","type":"inline","nodes":[{"name":"ss-loop","type":"ss","server":"ss.example","port":8388,"cipher":"aes-256-gcm","password":"p","udp":true}]}],"pools":[{"id":"manual","type":"select","sources":["home"]}],"fallback":"manual"}`
	rejected(t, []byte(loopReject), token)
}

func TestRouterDNSFakeIPFilter(t *testing.T) {
	redir := compileFixture(t, routerFixture)["dns"].(map[string]any)
	for _, key := range []string{"fake-ip-range", "fake-ip-filter-mode", "fake-ip-filter"} {
		if _, exists := redir[key]; exists {
			t.Fatalf("redir-host must not emit %s", key)
		}
	}
	fakeProfile := strings.Replace(routerFixture, `"enhancedMode":"redir-host"`, `"enhancedMode":"fake-ip"`, 1)
	fakeDNS := compileFixture(t, fakeProfile)["dns"].(map[string]any)
	if fakeDNS["fake-ip-range"] != "198.18.0.1/16" {
		t.Fatalf("fake-ip-range = %v", fakeDNS["fake-ip-range"])
	}
	if fakeDNS["fake-ip-filter-mode"] != "blacklist" {
		t.Fatalf("fake-ip-filter-mode = %v", fakeDNS["fake-ip-filter-mode"])
	}
	wantFilter := []any{
		"*.lan", "*.local", "localhost.ptlogin2.qq.com", "+.msftconnecttest.com", "+.msftncsi.com",
		"time.*.com", "time.*.gov", "time.*.edu.cn", "time.*.apple.com", "ntp.*.com", "+.ntp.org.cn",
	}
	if !reflect.DeepEqual(fakeDNS["fake-ip-filter"], wantFilter) {
		t.Fatalf("fake-ip-filter = %#v, want %#v", fakeDNS["fake-ip-filter"], wantFilter)
	}
}

func TestRouterPrivacyGuard(t *testing.T) {
	wantGuards := []any{
		"AND,((IN-TYPE,TPROXY),(DST-PORT,3478)),REJECT",
		"AND,((IN-TYPE,TPROXY),(DST-PORT,3479)),REJECT",
		"AND,((IN-TYPE,TPROXY),(DST-PORT,5349)),REJECT",
		"AND,((IN-TYPE,TPROXY),(DST-PORT,19302-19309)),REJECT",
		"AND,((IN-TYPE,REDIR),(DST-PORT,853)),REJECT",
		"AND,((IN-TYPE,TPROXY),(DST-PORT,853)),REJECT",
		"AND,((IN-TYPE,TPROXY),(DST-PORT,443)),REJECT",
	}
	t.Run("omitted and false produce identical bytes", func(t *testing.T) {
		base, err := Compile([]byte(routerFixture), token)
		if err != nil {
			t.Fatal(err)
		}
		offRaw := strings.Replace(routerFixture, `"mode":"router"`, `"mode":"router","privacyGuard":false`, 1)
		off, err := Compile([]byte(offRaw), token)
		if err != nil {
			t.Fatal(err)
		}
		if string(base.Config) != string(off.Config) {
			t.Fatal("privacyGuard=false altered compiled config")
		}
		var baseMap map[string]any
		if err := json.Unmarshal(base.Config, &baseMap); err != nil {
			t.Fatal(err)
		}
		feed := baseMap["proxy-providers"].(map[string]any)["src:feed"].(map[string]any)
		if _, exists := feed["override"]; exists {
			t.Fatalf("http provider unexpectedly emitted override without privacyGuard: %#v", feed["override"])
		}
	})
	t.Run("prepended after leading rk-private and private IP-CIDR DIRECT rules", func(t *testing.T) {
		profile := `{"version":2,"mode":"router","privacyGuard":true,"mixedPort":17890,"controllerPort":19090,"sources":[{"id":"home","type":"inline","nodes":[{"name":"n1","type":"socks5","server":"127.0.0.1","port":19191}]}],"pools":[{"id":"manual","type":"select","sources":["home"]}],"ruleProviders":[{"id":"rk-private","behavior":"domain","format":"mrs","url":"https://127.0.0.1/p.mrs","interval":86400},{"id":"rk-direct","behavior":"domain","format":"mrs","url":"https://127.0.0.1/d.mrs","interval":86400},{"id":"rk-cn-ip","behavior":"ipcidr","format":"mrs","url":"https://127.0.0.1/c.mrs","interval":86400}],"rules":[{"type":"RULE-SET","value":"rk-private","target":"DIRECT"},{"type":"IP-CIDR","value":"192.168.0.0/16","target":"DIRECT"},{"type":"RULE-SET","value":"rk-direct","target":"DIRECT"},{"type":"RULE-SET","value":"rk-cn-ip","target":"DIRECT"}],"fallback":"manual"}`
		c := compileFixture(t, profile)
		want := []any{
			"RULE-SET,rk-private,DIRECT",
			"IP-CIDR,192.168.0.0/16,DIRECT,no-resolve",
		}
		want = append(want, wantGuards...)
		want = append(want, "RULE-SET,rk-direct,DIRECT", "RULE-SET,rk-cn-ip,DIRECT,no-resolve", "MATCH,manual")
		if !reflect.DeepEqual(c["rules"], want) {
			t.Fatalf("rules = %#v, want %#v", c["rules"], want)
		}
	})
	t.Run("prepended first when no leading private rules exist", func(t *testing.T) {
		onRaw := strings.Replace(routerFixture, `"mode":"router"`, `"mode":"router","privacyGuard":true`, 1)
		c := compileFixture(t, onRaw)
		rules := c["rules"].([]any)
		if len(rules) < len(wantGuards)+1 || !reflect.DeepEqual(rules[:len(wantGuards)], wantGuards) || rules[len(wantGuards)] != "RULE-SET,ads,REJECT" {
			t.Fatalf("unexpected guard placement: %#v", rules)
		}
		providers := c["proxy-providers"].(map[string]any)
		feed := providers["src:feed"].(map[string]any)
		if !reflect.DeepEqual(feed["override"], map[string]any{"udp": true}) {
			t.Fatalf("http provider override = %#v, want udp=true", feed["override"])
		}
		home := providers["src:home"].(map[string]any)
		if _, exists := home["override"]; exists {
			t.Fatalf("inline provider unexpectedly emitted override: %#v", home["override"])
		}
	})
	t.Run("rejected in loopback mode and for non-bool values", func(t *testing.T) {
		loopOn := `{"version":2,"mode":"loopback","privacyGuard":true,"mixedPort":17890,"controllerPort":19090,"sources":[{"id":"home","type":"inline","nodes":[{"name":"n1","type":"socks5","server":"127.0.0.1","port":19191}]}],"pools":[{"id":"manual","type":"select","sources":["home"]}],"fallback":"manual"}`
		rejected(t, []byte(loopOn), token)
		loopOff := strings.Replace(loopOn, `"privacyGuard":true`, `"privacyGuard":false`, 1)
		rejected(t, []byte(loopOff), token)
		for _, bad := range []string{`"privacyGuard":"true"`, `"privacyGuard":1`, `"privacyGuard":null`} {
			raw := strings.Replace(routerFixture, `"mode":"router"`, `"mode":"router",`+bad, 1)
			rejected(t, []byte(raw), token)
		}
	})
}
