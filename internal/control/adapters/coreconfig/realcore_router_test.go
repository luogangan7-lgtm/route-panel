//go:build routepanel_router

package coreconfig

import (
	"encoding/json"
	"os"
	"testing"
)

// realcoreRouterProfile drives the isolated real-core lab in
// scripts/dev/verify-takeover.sh. Every endpoint is loopback or synthetic:
// one inline SOCKS5 node, the fixed router-mode netfilter ports used by the
// production routernet adapter lab, and a local DNS resolver. It contains no
// subscription URL, real node, or credential.
const realcoreRouterProfile = `{"version":2,"mode":"router","mixedPort":28741,"controllerPort":28742,"sources":[{"id":"home","type":"inline","nodes":[{"name":"realcore","type":"socks5","server":"127.0.0.1","port":19191,"udp":true}]}],"pools":[{"id":"manual","type":"select","sources":["home"]}],"rules":[{"type":"DOMAIN","value":"blocked.invalid","target":"REJECT"}],"fallback":"manual","listen":{"allowLan":true,"bindAddress":"*","redirPort":23467,"tproxyPort":23468,"tun":false},"dns":{"enable":true,"listen":"10.99.0.1:23463","ipv6":false,"enhancedMode":"redir-host","defaultNameserver":["127.0.0.1"],"nameserver":["udp://127.0.0.1:5353"]}}`

// TestRouterRealCoreFixture checks the lab profile still compiles to the
// exact listener and capture surface the real-core lab depends on, and writes
// the configuration only when the lab asks for it.
func TestRouterRealCoreFixture(t *testing.T) {
	bundle, err := Compile([]byte(realcoreRouterProfile), token)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(bundle.Config, &config); err != nil {
		t.Fatal("compiled configuration is not a JSON object")
	}
	for key, want := range map[string]any{
		"mode": "rule", "allow-lan": true, "bind-address": "*", "ipv6": false,
		"mixed-port": float64(28741), "external-controller": "127.0.0.1:28742",
		"redir-port": float64(23467), "tproxy-port": float64(23468),
	} {
		if config[key] != want {
			t.Fatalf("unexpected %s setting", key)
		}
	}
	if config["secret"] != token {
		t.Fatal("controller authorization changed")
	}
	dns, ok := config["dns"].(map[string]any)
	if !ok || dns["enable"] != true || dns["listen"] != "10.99.0.1:23463" || dns["enhanced-mode"] != "redir-host" || dns["ipv6"] != false {
		t.Fatal("DNS listener or mode changed")
	}
	if dns["respect-rules"] != true {
		t.Fatal("realcore DNS must follow proxy rules")
	}
	groups, ok := config["proxy-groups"].([]any)
	if !ok || len(groups) != 1 {
		t.Fatal("expected exactly one explicit pool group")
	}
	group := groups[0].(map[string]any)
	if group["name"] != "manual" || group["type"] != "select" {
		t.Fatal("explicit pool group changed")
	}
	if got := group["use"].([]any); len(got) != 1 || got[0] != "src:home" {
		t.Fatal("pool membership is not the explicit inline source")
	}
	if rules, ok := config["rules"].([]any); !ok || len(rules) != 2 || rules[0] != "DOMAIN,blocked.invalid,REJECT" || rules[1] != "MATCH,manual" {
		t.Fatal("rule order or fallback changed")
	}
	providers := config["proxy-providers"].(map[string]any)
	node := providers["src:home"].(map[string]any)["payload"].([]any)[0].(map[string]any)
	if node["name"] != "node:home:realcore" || node["type"] != "socks5" || node["server"] != "127.0.0.1" || node["port"] != float64(19191) || node["udp"] != true {
		t.Fatal("loopback node shape changed")
	}
	if path := os.Getenv("RP_REALCORE_CONFIG"); path != "" {
		if err := os.WriteFile(path, bundle.Config, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
