//go:build routepanel_center && !routepanel_trial

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/standalone"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

const providerCacheLimit = 256 << 10
const providerFeedCacheEntries = 32

type providerFeedKey struct {
	path, expectedSourcesKey string
	inode                    uint64
	size                     int64
	mtime                    int64
}

var providerFeedCacheMu sync.Mutex
var providerFeedCache = map[providerFeedKey]cachedFeed{}
var providerFeedParse = parseCachedFeed

type routerNodeGroup struct {
	Source  string
	Index   int
	Label   string
	Kind    string `json:",omitempty"`
	Members []int
}

type routerRuleView struct {
	ID, Behavior, Format, Target string
}

type cachedFeed struct {
	names     []string
	labels    []string
	protocols []string
	groups    []cachedGroup
}

type cachedGroup struct {
	label   string
	kind    string
	members []string
}

var routeKitChain = []struct {
	id, file, behavior, format, target string
}{
	{"rk-private", "mihomo-private.mrs", "domain", "mrs", "DIRECT"},
	{"rk-webrtc-guard", "mihomo-webrtc-guard.list", "classical", "text", "REJECT"},
	{"rk-ai-block", "mihomo-ai-block.mrs", "domain", "mrs", "REJECT"},
	{"rk-ai", "mihomo-ai.mrs", "domain", "mrs", ""},
	{"rk-ai-ip", "mihomo-ai-ip.mrs", "ipcidr", "mrs", ""},
	{"rk-proxy", "mihomo-proxy.mrs", "domain", "mrs", ""},
	{"rk-direct", "mihomo-direct.mrs", "domain", "mrs", "DIRECT"},
	{"rk-cn-ip", "mihomo-cn-ip.mrs", "ipcidr", "mrs", "DIRECT"},
}

var displayURLName = regexp.MustCompile(`(?i)^(?:(?:[a-z0-9-]+\.)+[a-z]{2,}|(?:[0-9]{1,3}\.){3}[0-9]{1,3})(?::[0-9]+)?(?:/.*)?$`)
var displayUUIDName = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func (p *panel) attachNodeGroups(v *panelView, r standalone.Reply) {
	if v.Router == nil {
		return
	}
	for _, src := range v.Router.Sources {
		if src.Type != "http" || src.ID == "" {
			continue
		}
		feed, ok := p.readProviderCache(src.ID, r.Revision, r.PID)
		if !ok {
			continue
		}
		v.Router.NodeGroups = append(v.Router.NodeGroups, feed.publicGroups(src.ID)...)
		if v.Observe != nil && v.Observe.Providers != nil {
			for pi := range v.Observe.Providers.Items {
				item := &v.Observe.Providers.Items[pi]
				if item.ID != src.ID {
					continue
				}
				projectHealth(item, src.ID, feed)
			}
		}
		if active, ok := p.activeNodeGroup(src.ID, feed, r.LastChange); ok {
			v.Router.ActiveNodeGroup = &active
		}
	}
}

func projectHealth(item *domain.CenterProvider, source string, feed cachedFeed) {
	for hi := range item.Health {
		h := &item.Health[hi]
		prefix := source + ":"
		if !strings.HasPrefix(h.ID, prefix) {
			continue
		}
		i, err := strconv.Atoi(strings.TrimPrefix(h.ID, prefix))
		if err != nil || i < 0 || i >= len(feed.labels) {
			continue
		}
		h.Label, h.Protocol = feed.labels[i], feed.protocols[i]
	}
}

func (p *panel) activeNodeGroup(source string, feed cachedFeed, change string) (routerNodeGroup, bool) {
	rec, err := p.files.Router(change)
	if err != nil || rec.Change == "" {
		return routerNodeGroup{}, false
	}
	var prof struct {
		Pools []struct {
			Type, Filter string
			Sources      []string
		} `json:"pools"`
	}
	if json.Unmarshal(rec.Profile, &prof) != nil {
		return routerNodeGroup{}, false
	}
	filter := ""
	for _, pool := range prof.Pools {
		if pool.Type == "url-test" && len(pool.Sources) == 1 && pool.Sources[0] == source {
			filter = pool.Filter
		}
	}
	if filter == "" {
		return routerNodeGroup{}, false
	}
	for _, group := range feed.publicGroups(source) {
		if got, ok := feed.filterFor(group.Index); ok && got == filter {
			return group, true
		}
	}
	return routerNodeGroup{}, false
}

func (p *panel) readProviderCache(source string, rev uint64, pid int) (cachedFeed, bool) {
	if !sourceLabelOK(source) || p.files.Run == "" {
		return cachedFeed{}, false
	}
	stage := "even"
	if rev%2 == 1 {
		stage = "odd"
	}
	cfg := centerConfigPath(p.work(), stage, pid)
	if cfg == "" {
		return cachedFeed{}, false
	}
	path := filepath.Join(filepath.Dir(cfg), "providers", source+".yaml")
	info, err := os.Stat(path)
	if err != nil {
		clearProviderFeedPath(path)
		return cachedFeed{}, false
	}
	var inode uint64
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		inode = st.Ino
	}
	key := providerFeedKey{path: path, expectedSourcesKey: source, inode: inode, size: info.Size(), mtime: info.ModTime().UnixNano()}
	if key.size <= 0 || key.size > providerCacheLimit {
		clearProviderFeedPath(path)
		return cachedFeed{}, false
	}
	providerFeedCacheMu.Lock()
	if feed, ok := providerFeedCache[key]; ok {
		providerFeedCacheMu.Unlock()
		return cloneCachedFeed(feed), true
	}
	for old := range providerFeedCache {
		if old.path == path {
			delete(providerFeedCache, old)
		}
	}
	providerFeedCacheMu.Unlock()
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) != int(key.size) || !utf8.Valid(raw) {
		return cachedFeed{}, false
	}
	feed, ok := providerFeedParse(raw)
	if !ok {
		return cachedFeed{}, false
	}
	providerFeedCacheMu.Lock()
	for old := range providerFeedCache {
		if old.path == path {
			delete(providerFeedCache, old)
		}
	}
	for len(providerFeedCache) >= providerFeedCacheEntries {
		for old := range providerFeedCache {
			delete(providerFeedCache, old)
			break
		}
	}
	providerFeedCache[key] = cloneCachedFeed(feed)
	providerFeedCacheMu.Unlock()
	return cloneCachedFeed(feed), true
}

func clearProviderFeedPath(path string) {
	providerFeedCacheMu.Lock()
	defer providerFeedCacheMu.Unlock()
	for key := range providerFeedCache {
		if key.path == path {
			delete(providerFeedCache, key)
		}
	}
}

func cloneCachedFeed(feed cachedFeed) cachedFeed {
	feed.names = append([]string(nil), feed.names...)
	feed.labels = append([]string(nil), feed.labels...)
	feed.protocols = append([]string(nil), feed.protocols...)
	groups := make([]cachedGroup, len(feed.groups))
	for i, group := range feed.groups {
		group.members = append([]string(nil), group.members...)
		groups[i] = group
	}
	feed.groups = groups
	return feed
}

func parseCachedFeed(raw []byte) (cachedFeed, bool) {
	var doc struct {
		Proxies []struct {
			Name string `yaml:"name"`
			Type string `yaml:"type"`
		} `yaml:"proxies"`
		Groups []struct {
			Name    string   `yaml:"name"`
			Type    string   `yaml:"type"`
			Proxies []string `yaml:"proxies"`
		} `yaml:"proxy-groups"`
	}
	if yaml.Unmarshal(raw, &doc) != nil || len(doc.Proxies) == 0 || len(doc.Proxies) > 256 {
		return cachedFeed{}, false
	}
	feed := cachedFeed{names: make([]string, 0, len(doc.Proxies))}
	seen := map[string]bool{}
	for _, proxy := range doc.Proxies {
		if proxy.Name == "" || seen[proxy.Name] {
			return cachedFeed{}, false
		}
		seen[proxy.Name] = true
		feed.names = append(feed.names, proxy.Name)
		feed.labels = append(feed.labels, displayNodeLabel(proxy.Name))
		feed.protocols = append(feed.protocols, displayNodeProtocol(proxy.Type))
	}
	if len(doc.Groups) > 64 {
		return cachedFeed{}, false
	}
	for _, group := range doc.Groups {
		kind := strings.ToLower(strings.TrimSpace(group.Type))
		switch kind {
		case "select", "url-test", "fallback", "load-balance":
			feed.groups = append(feed.groups, cachedGroup{label: group.Name, kind: kind, members: group.Proxies})
		}
	}
	return feed, true
}

func (f cachedFeed) publicGroups(source string) []routerNodeGroup {
	var out []routerNodeGroup
	for i := range f.groups {
		members := f.memberIndexes(i)
		if len(members) == 0 {
			continue
		}
		out = append(out, routerNodeGroup{Source: source, Index: i, Label: groupLabel(f.groups[i].label, i), Kind: f.groups[i].kind, Members: members})
	}
	return out
}

func displayNodeLabel(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 48 || strings.Contains(name, "://") || strings.ContainsFunc(name, unicode.IsControl) || strings.ContainsAny(name, "@") || displayURLName.MatchString(name) || displayUUIDName.MatchString(name) {
		return ""
	}
	lower := strings.ToLower(name)
	if strings.Contains(lower, "token") || strings.Contains(lower, "password") || strings.Contains(lower, "passwd") || strings.Contains(lower, "secret") || strings.Contains(lower, "uuid") {
		return ""
	}
	for _, r := range name {
		if unicode.In(r, unicode.Cf) && r != '\u200d' {
			return ""
		}
		if unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) || unicode.IsMark(r) || r == '\u200d' {
			continue
		}
		return ""
	}
	return name
}

func displayNodeProtocol(protocol string) string {
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	if protocol == "" || len(protocol) > 32 {
		return ""
	}
	for _, r := range protocol {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return ""
		}
	}
	return protocol
}

func (f cachedFeed) memberIndexes(index int) []int {
	if index < 0 || index >= len(f.groups) {
		return nil
	}
	byName := map[string]int{}
	for i, name := range f.names {
		byName[name] = i
	}
	groupAt := map[string]int{}
	for i, group := range f.groups {
		groupAt[group.label] = i
	}
	seen := map[string]bool{}
	var walk func(string)
	found := map[int]bool{}
	walk = func(name string) {
		if seen[name] || len(seen) > 512 {
			return
		}
		seen[name] = true
		if i, ok := byName[name]; ok {
			found[i] = true
			return
		}
		next, ok := groupAt[name]
		if !ok {
			return
		}
		for _, member := range f.groups[next].members {
			walk(member)
		}
	}
	for _, member := range f.groups[index].members {
		walk(member)
	}
	out := make([]int, 0, len(found))
	for i := range f.names {
		if found[i] {
			out = append(out, i)
		}
	}
	return out
}

func (f cachedFeed) filterFor(index int) (string, bool) {
	members := f.memberIndexes(index)
	if len(members) == 0 {
		return "", false
	}
	parts := make([]string, 0, len(members))
	for _, i := range members {
		name := f.names[i]
		if name == "" || strings.Contains(name, "`") || strings.ContainsFunc(name, unicode.IsControl) {
			return "", false
		}
		parts = append(parts, "^(?:"+regexp.QuoteMeta(name)+")$")
	}
	filter := strings.Join(parts, "`")
	if len(filter) > 8192 {
		return "", false
	}
	return filter, true
}

func groupLabel(label string, index int) string {
	label = strings.TrimSpace(label)
	if label == "" || !utf8.ValidString(label) || utf8.RuneCountInString(label) > 48 || strings.Contains(label, "://") || strings.ContainsFunc(label, unicode.IsControl) {
		return "分组 " + strconv.Itoa(index+1)
	}
	return label
}

func sourceLabelOK(source string) bool {
	if source == "" || len(source) > 64 {
		return false
	}
	for i, r := range source {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case i > 0 && (r == '_' || r == '.' || r == '-'):
		default:
			return false
		}
	}
	return true
}

func (p *panel) routerUseGroup(c panelCommand, prev standalone.Reply) string {
	if c.SourceID == "" || c.SourceURL != "" || c.SourceInterval != 0 || len(c.SourcePools) != 1 {
		return "router_pool"
	}
	index, err := strconv.Atoi(c.SourcePools[0])
	if err != nil || index < 0 || index > 63 || strconv.Itoa(index) != c.SourcePools[0] {
		return "router_pool"
	}
	prof, boot, code := p.loadRouterProfile(prev)
	if code != "" {
		return code
	}
	known, code := routerKnownSources(prof.Sources)
	if code != "" {
		return code
	}
	if !known[c.SourceID] {
		return "router_source"
	}
	feed, ok := p.readProviderCache(c.SourceID, prev.Revision, prev.PID)
	if !ok {
		return "router_pool"
	}
	filter, ok := feed.filterFor(index)
	if !ok {
		return "router_pool"
	}
	next, code := routerEnsureAuto(prof, c.SourceID)
	if code != "" {
		return code
	}
	next, code = setAutoFilter(next, c.SourceID, filter)
	if code != "" {
		return code
	}
	return p.routerSourcePreview(next, boot, false, prev)
}

func setAutoFilter(prof routerProfile, source, filter string) (routerProfile, string) {
	var pools []map[string]any
	if json.Unmarshal(prof.Pools, &pools) != nil {
		return prof, "router_pool"
	}
	found := false
	for _, pool := range pools {
		sources, _ := pool["sources"].([]any)
		if pool["type"] == "url-test" && len(sources) == 1 && sources[0] == source {
			if filter == "" {
				delete(pool, "filter")
			} else {
				pool["filter"] = filter
			}
			found = true
		}
	}
	if !found {
		return prof, "router_pool"
	}
	raw, err := json.Marshal(pools)
	if err != nil {
		return prof, "router_pool"
	}
	prof.Pools = raw
	return prof, ""
}

func (p *panel) routerRuleChain(c panelCommand, prev standalone.Reply) string {
	if c.SourceID != "" || c.SourceURL != "" || c.SourceInterval != 0 || len(c.SourcePools) != 0 {
		return "router_provider"
	}
	prof, boot, code := p.loadRouterProfile(prev)
	if code != "" {
		return code
	}
	var providers []map[string]any
	if len(prof.RuleProviders) > 0 && json.Unmarshal(prof.RuleProviders, &providers) != nil {
		return "router_rejected"
	}
	have := map[string]bool{}
	for _, item := range providers {
		id, _ := item["id"].(string)
		have[id] = true
	}
	for _, item := range routeKitChain {
		if have[item.id] {
			return "router_provider"
		}
	}
	target := ruleChainTarget(prof)
	if target == "" {
		return "router_rule"
	}
	added := make([]map[string]any, 0, len(routeKitChain))
	rules := make([]map[string]any, 0, len(routeKitChain))
	for _, item := range routeKitChain {
		dest := item.target
		if dest == "" {
			dest = target
		}
		added = append(added, map[string]any{
			"id": item.id, "behavior": item.behavior, "format": item.format,
			"url":      "https://github.com/humaux/route-kit/releases/download/v2026.12.13.1/" + item.file,
			"interval": 86400,
		})
		rules = append(rules, map[string]any{"type": "RULE-SET", "value": item.id, "target": dest})
	}
	var existing []map[string]any
	if len(prof.Rules) > 0 && json.Unmarshal(prof.Rules, &existing) != nil {
		return "router_rejected"
	}
	providers = append(added, providers...)
	rules = append(rules, existing...)
	var err error
	if prof.RuleProviders, err = json.Marshal(providers); err != nil {
		return "router_provider"
	}
	if prof.Rules, err = json.Marshal(rules); err != nil {
		return "router_rule"
	}
	return p.routerSourcePreview(prof, boot, false, prev)
}

func ruleChainTarget(prof routerProfile) string {
	if prof.Fallback != "" && prof.Fallback != "DIRECT" && prof.Fallback != "REJECT" {
		return prof.Fallback
	}
	var pools []struct {
		ID, Type string
	}
	if json.Unmarshal(prof.Pools, &pools) != nil {
		return ""
	}
	for _, pool := range pools {
		if pool.Type == "select" && pool.ID != "" {
			return pool.ID
		}
	}
	return ""
}
