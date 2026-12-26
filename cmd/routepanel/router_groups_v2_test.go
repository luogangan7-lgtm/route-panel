//go:build routepanel_center && !routepanel_trial

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/center"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

func TestRouterProviderCacheMemoizesAndInvalidates(t *testing.T) {
	root := t.TempDir()
	providerDir := filepath.Join(root, "run", "engine", "even", "providers")
	if err := os.MkdirAll(providerDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "run", "engine", "even", "config.yaml"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(providerDir, "home.yaml")
	raw := []byte("proxies:\n  - {name: Alpha, type: ss}\nproxy-groups:\n  - {name: Safe, type: url-test, proxies: [Alpha]}\n")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	p := &panel{files: center.Files{Run: filepath.Join(root, "run")}}
	oldParser := providerFeedParse
	parses := 0
	providerFeedParse = func(b []byte) (cachedFeed, bool) { parses++; return parseCachedFeed(b) }
	defer func() { providerFeedParse = oldParser; clearProviderFeedPath(path) }()
	first, ok := p.readProviderCache("home", 0, 0)
	if !ok || parses != 1 {
		t.Fatalf("first parse: ok=%v parses=%d", ok, parses)
	}
	first.groups[0].members[0] = "mutated"
	second, ok := p.readProviderCache("home", 0, 0)
	if !ok || parses != 1 || second.groups[0].members[0] != "Alpha" {
		t.Fatalf("memoized projection mutated or reparsed: ok=%v parses=%d feed=%+v", ok, parses, second)
	}
	changed := []byte("proxies:\n  - {name: Bravo, type: ss}\nproxy-groups:\n  - {name: Safe, type: url-test, proxies: [Bravo]}\n")
	if len(changed) != len(raw) {
		t.Fatal("test needs same-size content change")
	}
	if err := os.WriteFile(path, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, time.Now().Add(time.Second), time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	third, ok := p.readProviderCache("home", 0, 0)
	if !ok || parses != 2 || third.names[0] != "Bravo" {
		t.Fatalf("changed provider did not invalidate: ok=%v parses=%d feed=%+v", ok, parses, third)
	}
}

func TestRouterParseCachedFeedProjectsSafeGroupKinds(t *testing.T) {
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
  - {name: FullBalance, type: load-balance, proxies: [Node-A, Node-B, Node-C]}
  - {name: FullTest, type: url-test, proxies: [Node-A, Node-B, Node-C]}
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
	if len(groups) != 8 {
		t.Fatalf("groups = %+v, want eight safe projected groups", groups)
	}
	want := map[string]string{"Fast": "url-test", "Backup": "fallback", "Manual": "select", "Balanced": "load-balance", "All": "select", "FullBalance": "load-balance", "FullTest": "url-test"}
	for _, group := range groups {
		if group.Label == "Unknown" || group.Kind == "relay" {
			t.Fatalf("unknown cached group was projected: %+v", group)
		}
		if group.Label == "分组 8" {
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

func TestRouterCachedGroupKindsAllowlistOmitsUnknown(t *testing.T) {
	cases := []struct {
		kind string
		keep bool
	}{
		{"select", true},
		{"url-test", true},
		{"fallback", true},
		{"load-balance", true},
		{"relay", false},
		{"smart", false},
		{"custom", false},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			raw := []byte("proxies:\n  - {name: Node-A, type: ss}\n  - {name: Node-B, type: ss}\nproxy-groups:\n  - {name: Probe, type: " + tc.kind + ", proxies: [Node-A, Node-B]}\n")
			feed, ok := parseCachedFeed(raw)
			if !ok {
				t.Fatal("parseCachedFeed rejected safe YAML")
			}
			groups := feed.publicGroups("sub")
			if tc.keep {
				if len(groups) != 1 || groups[0].Kind != tc.kind || groups[0].Label != "Probe" {
					t.Fatalf("supported kind %q projected as %+v", tc.kind, groups)
				}
				return
			}
			if len(groups) != 0 {
				t.Fatalf("unknown kind %q was projected as %+v", tc.kind, groups)
			}
			for _, group := range groups {
				if group.Kind == "select" {
					t.Fatalf("unknown kind %q was relabeled as select", tc.kind)
				}
			}
		})
	}
}

func TestRouterDisplayNodeLabelRejectsUnsafeNames(t *testing.T) {
	unsafe := []string{
		"", strings.Repeat("a", 49), "bad\x07name", "scheme://hidden", "name@host",
		"edge.example.com", "192.0.2.8/path", "12345678-1234-1234-1234-123456789abc", "access token",
		"password hint", "secret label", "bad\u202ename", "bad\u2066name",
	}
	for _, raw := range unsafe {
		feed, ok := parseCachedFeed([]byte("proxies:\n  - {name: '" + strings.ReplaceAll(raw, "'", "''") + "', type: ss}\n"))
		label := displayNodeLabel(raw)
		if label != "" {
			t.Fatal("unsafe display label was not rejected")
		}
		if ok && len(feed.labels) > 0 && feed.labels[0] != "" {
			t.Fatal("unsafe cached label was not empty")
		}
		if !ok {
			feed = cachedFeed{labels: []string{label}}
		}
		encoded, _ := json.Marshal(domain.CenterHealth{ID: "sub:0", Label: feed.labels[0]})
		if raw != "" && strings.Contains(string(encoded), raw) {
			t.Fatal("unsafe health label leaked")
		}
	}
}

func TestRouterDisplayNodeLabelKeepsReadableUnicodeClasses(t *testing.T) {
	names := []string{
		"Tokyo + Seoul", "香港|01", "US/01", "JP#01", "节点—01", "节点–01", "节点＋01",
		"节点【01】", "节点（01）", "节点「01」", "节点★01", "节点×01", "Cafe\u0301", "❤️", "👩\u200d💻", "node²",
	}
	var source strings.Builder
	source.WriteString("proxies:\n")
	for _, name := range names {
		if got := displayNodeLabel(name); got != name {
			t.Fatal("safe readable label was dropped")
		}
		source.WriteString("  - {name: '")
		source.WriteString(name)
		source.WriteString("', type: ss}\n")
	}
	feed, ok := parseCachedFeed([]byte(source.String()))
	if !ok || len(feed.labels) != len(names) {
		t.Fatal("saved-source label projection failed")
	}
	health := make([]domain.CenterHealth, len(names))
	for i := range health {
		health[i].ID = fmt.Sprintf("sub:%d", i)
	}
	item := domain.CenterProvider{ID: "sub", Health: health}
	projectHealth(&item, "sub", feed)
	for i, name := range names {
		if item.Health[i].ID != fmt.Sprintf("sub:%d", i) || item.Health[i].Label != name {
			t.Fatal("health label projection or source:index identity failed")
		}
	}
}

func TestRouterCachedHealthProjectsLabelsAndProtocols(t *testing.T) {
	feed, ok := parseCachedFeed([]byte("proxies:\n  - {name: 'Tokyo 01', type: SS}\n  - {name: '서울-02', type: VLESS}\n"))
	if !ok {
		t.Fatal("cache parse failed")
	}
	item := domain.CenterProvider{ID: "sub", Health: []domain.CenterHealth{{ID: "sub:0"}, {ID: "sub:1"}}}
	projectHealth(&item, "sub", feed)
	if item.Health[0].Label != "Tokyo 01" || item.Health[0].Protocol != "ss" || item.Health[1].Label != "서울-02" || item.Health[1].Protocol != "vless" {
		t.Fatal("health projection mismatch")
	}
	unsafe, ok := parseCachedFeed([]byte("proxies:\n  - {name: 'credential://hidden', type: ss}\n"))
	if !ok {
		t.Fatal("cache parse failed")
	}
	item = domain.CenterProvider{ID: "sub", Health: []domain.CenterHealth{{ID: "sub:0"}}}
	projectHealth(&item, "sub", unsafe)
	encoded, _ := json.Marshal(item)
	if item.Health[0].Label != "" || strings.Contains(string(encoded), "credential://hidden") {
		t.Fatal("unsafe health label leaked")
	}
}

func TestRouterDefaultAutoUsesSoleCachedURLTest(t *testing.T) {
	prof := routerProfile{Pools: json.RawMessage(`[{"id":"manual","type":"select","sources":["sub"]}]`), Groups: json.RawMessage(`[{"id":"entry","type":"select","proxies":["manual"]}]`), Fallback: "entry"}
	feed, ok := parseCachedFeed([]byte("proxies:\n  - {name: Alpha, type: ss}\n  - {name: Beta, type: vmess}\nproxy-groups:\n  - {name: Safe, type: url-test, proxies: [Alpha]}\n"))
	if !ok {
		t.Fatal("cache parse failed")
	}
	next, enabled := routerDefaultAutoWithFeed(prof, "sub", feed, true)
	if !enabled || len(feed.publicGroups("sub")) != 1 {
		t.Fatal("single group missing")
	}
	if !strings.Contains(string(next.Pools), "Alpha") || strings.Contains(string(next.Pools), "Beta") || strings.Contains(string(next.Pools), "DIRECT") {
		t.Fatal("cached auto filter not applied")
	}
	for _, groups := range []string{"", "proxy-groups:\n  - {name: One, type: url-test, proxies: [Alpha]}\n  - {name: Two, type: url-test, proxies: [Beta]}\n"} {
		cache := []byte("proxies:\n  - {name: Alpha, type: ss}\n  - {name: Beta, type: vmess}\n" + groups)
		other, good := parseCachedFeed(cache)
		if !good {
			t.Fatal("cache parse failed")
		}
		switched := routerProfile{Pools: json.RawMessage(`[{"id":"auto","type":"url-test","sources":["sub"]}]`), Groups: json.RawMessage(`[{"id":"entry","type":"select","proxies":["auto"]}]`), Fallback: "entry"}
		unchanged, enabled := routerDefaultAutoWithFeed(switched, "sub", other, true)
		if !enabled || strings.Contains(string(unchanged.Pools), "Alpha") || strings.Contains(string(unchanged.Pools), "DIRECT") {
			t.Fatal("non-unique url-test changed default")
		}
	}
}

func TestRouterNodeOnlyFeedHasNoGroupsAndDefaultAutoHasNoDirect(t *testing.T) {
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
