//go:build routepanel_center && !routepanel_trial

package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseCachedFeedProjectsSafeGroupKinds(t *testing.T) {
	raw := []byte(`
proxies:
  - {name: Node-A, type: ss, server: 192.0.2.1, port: 1, password: secret}
  - {name: Node-B, type: ss, server: 192.0.2.2, port: 1, password: secret}
  - {name: Node-C, type: ss, server: 192.0.2.3, port: 1, password: secret}
proxy-groups:
  - {name: Fast, type: ' URL-TEST ', proxies: [Node-A, Node-B]}
  - {name: Backup, type: fallback, proxies: [Node-B, Node-C]}
  - {name: Manual, type: select, proxies: [Node-A, Node-C]}
  - {name: Balanced, type: load-balance, proxies: [Node-A, Node-B]}
  - {name: Unknown, type: relay, proxies: [Node-A, Node-B]}
  - {name: All, type: select, proxies: [Node-A, Node-B, Node-C]}
  - {name: https://evil.example/\"\u0007, type: select, proxies: [Node-A]}
rules: [{rule: DOMAIN, value: secret.example}]
dns: {nameserver: [192.0.2.53]}
script: {code: 'steal()'}
external-controller: 192.0.2.99:9090
`)
	feed, ok := parseCachedFeed(raw)
	if !ok {
		t.Fatal("parseCachedFeed rejected safe YAML")
	}
	groups := feed.publicGroups("sub")
	if len(groups) != 6 {
		t.Fatalf("groups = %+v, want six safe projected groups", groups)
	}
	want := map[string]string{"Fast": "url-test", "Backup": "fallback", "Manual": "select", "Balanced": "load-balance", "Unknown": "select"}
	for _, group := range groups {
		if group.Label == "分组 7" {
			if group.Kind != "select" {
				t.Fatalf("sanitized group kind = %q, want select", group.Kind)
			}
			continue
		}
		if got, present := want[group.Label]; !present || got != group.Kind {
			t.Fatalf("group %q kind = %q, want %q", group.Label, group.Kind, got)
		}
		if strings.Contains(group.Label, "evil.example") || strings.ContainsAny(group.Label, "\x00\a") {
			t.Fatalf("malicious group name leaked: %q", group.Label)
		}
	}
	encoded, _ := json.Marshal(feed)
	if strings.Contains(string(encoded), "secret.example") || strings.Contains(string(encoded), "steal") || strings.Contains(string(encoded), "192.0.2.99") || strings.Contains(string(encoded), "secret") {
		t.Fatalf("subscription-only fields leaked: %s", encoded)
	}
}

func TestNodeOnlyFeedHasNoGroupsAndDefaultAutoHasNoDirect(t *testing.T) {
	feed, ok := parseCachedFeed([]byte(`proxies:
  - {name: Node-A, type: ss, server: 192.0.2.1}
  - {name: Node-B, type: ss, server: 192.0.2.2}
`))
	if !ok || len(feed.groups) != 0 || len(feed.publicGroups("sub")) != 0 {
		t.Fatalf("node-only feed groups = %+v", feed.groups)
	}
	var prof routerProfile
	if err := json.Unmarshal([]byte(`{"sources":[{"id":"sub","type":"http"}],"pools":[{"id":"manual","type":"select","sources":["sub"]}],"groups":[{"id":"entry","type":"select","proxies":["manual"]}],"fallback":"entry"}`), &prof); err != nil {
		t.Fatal(err)
	}
	next, enabled := routerDefaultAuto(prof, "sub")
	if !enabled {
		t.Fatal("default AUTO was not enabled")
	}
	var pools []map[string]any
	if json.Unmarshal(next.Pools, &pools) != nil || len(pools) != 2 || pools[1]["type"] != "url-test" || pools[1]["sources"].([]any)[0] != "sub" {
		t.Fatalf("default AUTO pool = %s", next.Pools)
	}
	if strings.Contains(string(next.Groups), "DIRECT") {
		t.Fatalf("default AUTO added DIRECT fallback: %s", next.Groups)
	}
}

func TestRouterDefaultAutoTargetsNewSourceWhenSwitching(t *testing.T) {
	var prof routerProfile
	if err := json.Unmarshal([]byte(`{"sources":[{"id":"old","type":"http"},{"id":"new","type":"http"}],"pools":[{"id":"manual","type":"select","sources":["old"]},{"id":"auto","type":"url-test","sources":["old"]}],"groups":[{"id":"entry","type":"select","proxies":["auto","manual"]}],"fallback":"entry"}`), &prof); err != nil {
		t.Fatal(err)
	}
	next, enabled := routerDefaultAuto(prof, "new")
	if !enabled {
		t.Fatal("new source did not receive default AUTO")
	}
	var pools []struct {
		Type    string   `json:"type"`
		Sources []string `json:"sources"`
	}
	if json.Unmarshal(next.Pools, &pools) != nil || len(pools) != 3 || pools[2].Type != "url-test" || len(pools[2].Sources) != 1 || pools[2].Sources[0] != "new" {
		t.Fatalf("switched AUTO pools = %s", next.Pools)
	}
	var groups []struct {
		ID      string   `json:"id"`
		Proxies []string `json:"proxies"`
	}
	if json.Unmarshal(next.Groups, &groups) != nil || len(groups) != 1 || len(groups[0].Proxies) == 0 || groups[0].Proxies[0] != "auto-new" {
		t.Fatalf("new AUTO is not the default selector: %s", next.Groups)
	}
	if strings.Contains(string(next.Groups), "DIRECT") {
		t.Fatalf("switched AUTO added DIRECT fallback: %s", next.Groups)
	}
}
