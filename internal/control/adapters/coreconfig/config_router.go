//go:build routepanel_router

package coreconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	healthURL        = "https://www.gstatic.com/generate_204"
	minInterval      = 300
	maxInterval      = 86400
	defaultDNSListen = "127.0.0.1:23453"
)

var (
	geoCode    = regexp.MustCompile(`^[A-Z]{2}$`)
	headerName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,31}$`)

	defaultFakeIPFilter = []string{
		"*.lan",
		"*.local",
		"localhost.ptlogin2.qq.com",
		"+.msftconnecttest.com",
		"+.msftncsi.com",
		"time.*.com",
		"time.*.gov",
		"time.*.edu.cn",
		"time.*.apple.com",
		"ntp.*.com",
		"+.ntp.org.cn",
	}

	privacyGuardRules = []string{
		"AND,((IN-TYPE,TPROXY),(DST-PORT,3478)),REJECT",
		"AND,((IN-TYPE,TPROXY),(DST-PORT,3479)),REJECT",
		"AND,((IN-TYPE,TPROXY),(DST-PORT,5349)),REJECT",
		"AND,((IN-TYPE,TPROXY),(DST-PORT,19302-19309)),REJECT",
		"AND,((IN-TYPE,REDIR),(DST-PORT,853)),REJECT",
		"AND,((IN-TYPE,TPROXY),(DST-PORT,853)),REJECT",
		"AND,((IN-TYPE,TPROXY),(DST-PORT,443)),REJECT",
	}

	privateDirectPrefixes = []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("fc00::/7"),
		netip.MustParsePrefix("fe80::/10"),
		netip.MustParsePrefix("::1/128"),
	}
)

func compileV2(root object, token string) (Bundle, error) {
	if !root.only("version", "mode", "mixedPort", "controllerPort", "allowInsecureHTTP", "sources", "pools", "groups", "rules", "ruleProviders", "fallback", "listen", "dns", "privacyGuard") || integer(root["version"]) != 2 {
		return Bundle{}, errors.New("invalid profile header")
	}
	mode := root.text("mode")
	if mode != "loopback" && mode != "router" {
		return Bundle{}, errors.New("invalid profile header")
	}
	router := mode == "router"
	_, listenGiven := root["listen"]
	_, dnsGiven := root["dns"]
	_, privacyGiven := root["privacyGuard"]
	if !router && (listenGiven || dnsGiven || privacyGiven) {
		return Bundle{}, errors.New("router settings require router mode")
	}
	privacyGuard := false
	if v, given := root["privacyGuard"]; given {
		flag, ok := v.(bool)
		if !ok {
			return Bundle{}, errors.New("invalid profile header")
		}
		privacyGuard = flag
	}
	allowHTTP := false
	if v, given := root["allowInsecureHTTP"]; given {
		flag, ok := v.(bool)
		if !ok {
			return Bundle{}, errors.New("invalid profile header")
		}
		allowHTTP = flag
	}
	mixed, controller := port(root["mixedPort"]), port(root["controllerPort"])
	if mixed == 0 || controller == 0 || mixed == controller {
		return Bundle{}, errors.New("invalid listener ports")
	}
	allowLan, bind, redir, tproxy, tunOn, err := compileListen(root["listen"], listenGiven, mixed, controller)
	if err != nil {
		return Bundle{}, err
	}
	providers, err := compileSourcesV2(root["sources"], mixed, controller, redir, tproxy, router, allowHTTP, privacyGuard)
	if err != nil {
		return Bundle{}, err
	}
	poolGroups, pools, err := compilePoolsV2(root["pools"], providers)
	if err != nil {
		return Bundle{}, err
	}
	_, groupsGiven := root["groups"]
	policies, groups, err := compilePolicyGroups(root["groups"], groupsGiven, pools)
	if err != nil {
		return Bundle{}, err
	}
	_, rulesGiven := root["ruleProviders"]
	behaviors, ruleProviders, err := compileRuleProviders(root["ruleProviders"], rulesGiven, allowHTTP, pools, groups)
	if err != nil {
		return Bundle{}, err
	}
	rules, err := compileRulesV2(root, pools, groups, behaviors, privacyGuard)
	if err != nil {
		return Bundle{}, err
	}
	dns, dnsPort, err := compileDNS(root["dns"], dnsGiven, behaviors)
	if err != nil {
		return Bundle{}, err
	}
	if conflict(mixed, controller, redir, tproxy, dnsPort) {
		return Bundle{}, errors.New("invalid listener ports")
	}
	if nodePortUsed(providers, dnsPort) {
		return Bundle{}, errors.New("invalid dns")
	}

	config := object{
		"mode": "rule", "log-level": "silent", "mixed-port": mixed, "allow-lan": allowLan, "bind-address": bind, "ipv6": false,
		"external-controller": "127.0.0.1:" + strconv.Itoa(controller), "secret": token,
		"redir-port": redir, "tproxy-port": tproxy, "tun": object{"enable": tunOn},
		"dns":             dns,
		"geo-auto-update": false, "geox-url": object{"geoip": "", "geosite": "", "mmdb": "", "asn": ""},
		"profile":         object{"store-selected": false, "store-fake-ip": false},
		"proxy-providers": providers,
		"proxy-groups":    append(shareLargePools(poolGroups, providers), policies...),
		"rules":           rules,
	}
	if len(ruleProviders) > 0 {
		config["rule-providers"] = ruleProviders
	}
	data, err := json.Marshal(config)
	if err != nil {
		return Bundle{}, errors.New("cannot encode core configuration")
	}
	return Bundle{Config: data, MixedPort: mixed, ControllerPort: controller}, nil
}

func compileListen(value any, given bool, mixed, controller int) (bool, string, int, int, bool, error) {
	if !given {
		return false, "127.0.0.1", 0, 0, false, nil
	}
	listen, ok := value.(object)
	if !ok || !listen.only("allowLan", "bindAddress", "redirPort", "tproxyPort", "tun") {
		return false, "", 0, 0, false, errors.New("invalid listener")
	}
	allow, ok := listen["allowLan"].(bool)
	bind, bindOK := listen["bindAddress"].(string)
	if !ok || !bindOK || (allow && bind != "*" && bind != "0.0.0.0") || (!allow && bind != "127.0.0.1") {
		return false, "", 0, 0, false, errors.New("invalid listener")
	}
	redir, tproxy := 0, 0
	if raw, set := listen["redirPort"]; set {
		if redir, ok = portOrZero(raw); !ok {
			return false, "", 0, 0, false, errors.New("invalid listener")
		}
	}
	if raw, set := listen["tproxyPort"]; set {
		if tproxy, ok = portOrZero(raw); !ok {
			return false, "", 0, 0, false, errors.New("invalid listener")
		}
	}
	tunOn := false
	if raw, set := listen["tun"]; set {
		if tunOn, ok = raw.(bool); !ok {
			return false, "", 0, 0, false, errors.New("invalid listener")
		}
	}
	if conflict(mixed, controller, redir, tproxy) {
		return false, "", 0, 0, false, errors.New("invalid listener")
	}
	return allow, bind, redir, tproxy, tunOn, nil
}

func compileSourcesV2(value any, mixed, controller, redir, tproxy int, router, allowHTTP, privacyGuard bool) (object, error) {
	sources, _ := value.([]any)
	if len(sources) == 0 || len(sources) > 64 {
		return nil, errors.New("invalid source count")
	}
	providers := make(object, len(sources))
	for i, v := range sources {
		source, _ := v.(object)
		id := source.text("id")
		key := "src:" + id
		if !idPattern.MatchString(id) || providers[key] != nil {
			return nil, fmt.Errorf("invalid source at index %d", i)
		}
		health := object{"enable": false}
		if router {
			health = object{
				"enable": true, "url": healthURL, "interval": 300, "timeout": 5000, "lazy": false, "expected-status": "204",
			}
		}
		switch source.text("type") {
		case "inline":
			nodes, _ := source["nodes"].([]any)
			if !source.only("id", "type", "nodes", "label", "userNamed") || !validSourceDisplay(source) || len(nodes) == 0 || len(nodes) > 256 {
				return nil, fmt.Errorf("invalid source at index %d", i)
			}
			payload := make([]object, 0, len(nodes))
			seen := map[string]bool{}
			for j, item := range nodes {
				n, _ := item.(object)
				var node object
				var ok bool
				if router {
					node, ok = compileRouterNode(n, id, mixed, controller)
				} else {
					node, ok = compileNode(n, id, mixed, controller)
				}
				if !ok || seen[n.text("name")] {
					return nil, fmt.Errorf("invalid node at source index %d node index %d", i, j)
				}
				if p, _ := node["port"].(int); p == redir || p == tproxy {
					return nil, fmt.Errorf("invalid node at source index %d node index %d", i, j)
				}
				seen[n.text("name")] = true
				payload = append(payload, node)
			}
			providers[key] = object{"type": "inline", "payload": payload, "health-check": health}
		case "http":
			interval, ok := ranged(source["interval"], minInterval, maxInterval)
			headers, headersOK := providerHeaders(source)
			if !source.only("id", "type", "url", "interval", "userAgent", "headers", "label", "userNamed") || !validSourceDisplay(source) || !ok || !headersOK || !subscriptionURL(source.text("url"), allowHTTP) {
				return nil, fmt.Errorf("invalid source at index %d", i)
			}
			provider := object{
				"type": "http", "url": source.text("url"), "interval": interval,
				"path": "providers/" + id + ".yaml", "health-check": health,
			}
			if len(headers) > 0 {
				provider["header"] = headers
			}
			if router && privacyGuard {
				provider["override"] = object{"udp": true}
			}
			providers[key] = provider
		default:
			return nil, fmt.Errorf("invalid source at index %d", i)
		}
	}
	return providers, nil
}

func validSourceDisplay(source object) bool {
	if raw, exists := source["userNamed"]; exists {
		if _, ok := raw.(bool); !ok {
			return false
		}
	}
	raw, exists := source["label"]
	if !exists {
		return true
	}
	label, ok := raw.(string)
	if !ok || strings.TrimSpace(label) != label || label == "" || strings.Contains(label, "://") || utf8.RuneCountInString(label) > 48 {
		return false
	}
	run := 0
	for _, r := range label {
		if r < 0x20 || r == 0x7f {
			return false
		}
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			run++
			if run >= 16 {
				return false
			}
		} else {
			run = 0
		}
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(" _-.()[]·", r) || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)) {
			return false
		}
	}
	return true
}

func providerHeaders(source object) (object, bool) {
	out := object{}
	if v, given := source["userAgent"]; given {
		ua, ok := v.(string)
		if !ok || !asciiText(ua, 128, true) || strings.TrimSpace(ua) != ua {
			return nil, false
		}
		out["User-Agent"] = []string{ua}
	}
	raw, given := source["headers"]
	if !given {
		return out, true
	}
	items, ok := raw.([]any)
	if !ok || len(items) > 4 {
		return nil, false
	}
	seen := map[string]bool{}
	if _, ok := out["User-Agent"]; ok {
		seen["user-agent"] = true
	}
	for _, item := range items {
		header, ok := item.(object)
		if !ok || !header.only("name", "value") {
			return nil, false
		}
		name, value := header.text("name"), ""
		rawValue, valueOK := header["value"].(string)
		value = rawValue
		if !valueOK || !headerName.MatchString(name) || deniedHeader(name) || seen[strings.ToLower(name)] || !asciiText(value, 256, true) || strings.TrimSpace(value) != value {
			return nil, false
		}
		seen[strings.ToLower(name)] = true
		out[name] = []string{value}
	}
	return out, true
}

func deniedHeader(name string) bool {
	switch strings.ToLower(name) {
	case "host", "cookie", "set-cookie", "content-length", "transfer-encoding", "connection",
		"proxy-connection", "upgrade", "trailer", "te", "keep-alive", "proxy-authorization",
		"content-encoding", "via", "forwarded", "x-forwarded-for", "x-forwarded-host", "user-agent":
		return true
	}
	return false
}

func compilePoolsV2(value any, providers object) ([]object, map[string]bool, error) {
	pools, _ := value.([]any)
	if len(pools) == 0 || len(pools) > 64 {
		return nil, nil, errors.New("invalid pool count")
	}
	known := map[string]bool{}
	groups := make([]object, 0, len(pools))
	for i, v := range pools {
		pool, _ := v.(object)
		id := pool.text("id")
		sources, _ := pool["sources"].([]any)
		if !idPattern.MatchString(id) || reservedPool(id) || known[id] || len(sources) == 0 || len(sources) > 64 {
			return nil, nil, fmt.Errorf("invalid pool at index %d", i)
		}
		switch pool.text("type") {
		case "select":
			if !pool.only("id", "type", "sources") {
				return nil, nil, fmt.Errorf("invalid pool at index %d", i)
			}
		case "url-test":
			if !pool.only("id", "type", "sources", "interval", "tolerance", "timeout", "url", "expectedStatus", "filter") {
				return nil, nil, fmt.Errorf("invalid pool at index %d", i)
			}
		default:
			return nil, nil, fmt.Errorf("invalid pool at index %d", i)
		}
		use := make([]string, 0, len(sources))
		for _, item := range sources {
			member, _ := item.(string)
			key := "src:" + member
			if providers[key] == nil || slices.Contains(use, key) {
				return nil, nil, fmt.Errorf("invalid membership at pool index %d", i)
			}
			use = append(use, key)
		}
		known[id] = true
		if pool.text("type") == "select" {
			groups = append(groups, object{"name": id, "type": "select", "use": use})
			continue
		}
		extra, ok := urlTestFields(pool)
		if !ok {
			return nil, nil, fmt.Errorf("invalid pool at index %d", i)
		}
		extra["name"], extra["type"], extra["use"] = id, "url-test", use
		if raw, given := pool["filter"]; given {
			filter, ok := raw.(string)
			if !ok || !poolFilter(filter) {
				return nil, nil, fmt.Errorf("invalid pool at index %d", i)
			}
			extra["filter"] = filter
		}
		groups = append(groups, extra)
	}
	return groups, known, nil
}

func urlTestFields(pool object) (object, bool) {
	interval, tolerance, timeout := 300, 0, 5000
	if v, given := pool["interval"]; given {
		n, ok := ranged(v, minInterval, maxInterval)
		if !ok {
			return nil, false
		}
		interval = n
	}
	if v, given := pool["tolerance"]; given {
		n, ok := ranged(v, 0, 5000)
		if !ok {
			return nil, false
		}
		tolerance = n
	}
	if v, given := pool["timeout"]; given {
		n, ok := ranged(v, 1000, 10000)
		if !ok {
			return nil, false
		}
		timeout = n
	}
	testURL := healthURL
	if v, given := pool["url"]; given {
		s, ok := v.(string)
		if !ok || s != healthURL {
			return nil, false
		}
	}
	if v, given := pool["expectedStatus"]; given {
		if integer(v) != 204 {
			return nil, false
		}
	}
	return object{
		"url": testURL, "interval": interval, "tolerance": tolerance, "timeout": timeout,
		"lazy": false, "expected-status": "204",
	}, true
}

func compilePolicyGroups(value any, given bool, pools map[string]bool) ([]object, map[string]bool, error) {
	known := map[string]bool{}
	if !given {
		return nil, known, nil
	}
	items, ok := value.([]any)
	if !ok || len(items) > 64 {
		return nil, nil, errors.New("invalid group count")
	}
	type pending struct {
		id      string
		proxies []string
	}
	parsed := make([]pending, 0, len(items))
	for i, v := range items {
		group, _ := v.(object)
		id := group.text("id")
		proxies, pok := stringsOf(group["proxies"])
		if !group.only("id", "type", "proxies") || group.text("type") != "select" || !idPattern.MatchString(id) || reservedPool(id) || pools[id] || known[id] || !pok || len(proxies) == 0 || len(proxies) > 64 {
			return nil, nil, fmt.Errorf("invalid group at index %d", i)
		}
		seen := map[string]bool{}
		for _, name := range proxies {
			if seen[name] || name == id {
				return nil, nil, fmt.Errorf("invalid group membership at index %d", i)
			}
			seen[name] = true
		}
		known[id] = true
		parsed = append(parsed, pending{id: id, proxies: proxies})
	}
	graph := make(map[string][]string, len(parsed))
	out := make([]object, 0, len(parsed))
	for i, group := range parsed {
		refs := []string{}
		for _, name := range group.proxies {
			if name != "DIRECT" && !pools[name] && !known[name] {
				return nil, nil, fmt.Errorf("invalid group membership at index %d", i)
			}
			if known[name] {
				refs = append(refs, name)
			}
		}
		graph[group.id] = refs
		out = append(out, object{"name": group.id, "type": "select", "proxies": group.proxies})
	}
	if cyclic(graph) {
		return nil, nil, errors.New("invalid group reference")
	}
	return out, known, nil
}

func cyclic(graph map[string][]string) bool {
	state := map[string]int{}
	var visit func(string) bool
	visit = func(id string) bool {
		switch state[id] {
		case 1:
			return true
		case 2:
			return false
		}
		state[id] = 1
		for _, next := range graph[id] {
			if visit(next) {
				return true
			}
		}
		state[id] = 2
		return false
	}
	for id := range graph {
		if visit(id) {
			return true
		}
	}
	return false
}

func compileRuleProviders(value any, given, allowHTTP bool, pools, groups map[string]bool) (map[string]string, object, error) {
	behaviors := map[string]string{}
	if !given {
		return behaviors, nil, nil
	}
	items, ok := value.([]any)
	if !ok || len(items) > 64 {
		return nil, nil, errors.New("invalid rule provider count")
	}
	out := object{}
	for i, v := range items {
		item, _ := v.(object)
		id := item.text("id")
		behavior, format := item.text("behavior"), item.text("format")
		_, dup := behaviors[id]
		if !item.only("id", "behavior", "format", "url", "interval", "proxy") || dup ||
			!idPattern.MatchString(id) || reservedPool(id) || pools[id] || groups[id] ||
			(behavior != "domain" && behavior != "ipcidr" && behavior != "classical") ||
			(format != "mrs" && format != "text") || (format == "mrs" && behavior == "classical") ||
			!subscriptionURL(item.text("url"), allowHTTP) {
			return nil, nil, fmt.Errorf("invalid rule provider at index %d", i)
		}
		interval, ok := ranged(item["interval"], minInterval, maxInterval)
		if !ok {
			return nil, nil, fmt.Errorf("invalid rule provider at index %d", i)
		}
		proxy := ""
		if raw, set := item["proxy"]; set {
			name, _ := raw.(string)
			if name != "DIRECT" && !pools[name] && !groups[name] {
				return nil, nil, fmt.Errorf("invalid rule provider at index %d", i)
			}
			proxy = name
		}
		ext := ".txt"
		if format == "mrs" {
			ext = ".mrs"
		}
		compiled := object{
			"type": "http", "behavior": behavior, "format": format, "url": item.text("url"),
			"path": "rules/" + id + ext, "interval": interval,
		}
		if proxy != "" {
			compiled["proxy"] = proxy
		}
		behaviors[id] = behavior
		out[id] = compiled
	}
	return behaviors, out, nil
}

func compileRulesV2(root object, pools, groups map[string]bool, behaviors map[string]string, privacyGuard bool) ([]string, error) {
	valid := func(s string) bool { return s == "DIRECT" || s == "REJECT" || pools[s] || groups[s] }
	input, ok := root["rules"].([]any)
	if _, given := root["rules"]; given && !ok {
		return nil, errors.New("invalid rules list")
	}
	rules := make([]string, 0, len(input)+1)
	leadingPrivate := true
	insertAt := 0
	for i, v := range input {
		rule, _ := v.(object)
		line, privateDirect, ok := compileRuleV2(rule, valid, behaviors)
		if !ok {
			return nil, fmt.Errorf("invalid rule at index %d", i)
		}
		rules = append(rules, line)
		if leadingPrivate && privateDirect {
			insertAt = len(rules)
		} else {
			leadingPrivate = false
		}
	}
	target := root.text("fallback")
	if !valid(target) {
		return nil, errors.New("invalid fallback target")
	}
	if privacyGuard {
		out := make([]string, 0, len(rules)+len(privacyGuardRules)+1)
		out = append(out, rules[:insertAt]...)
		out = append(out, privacyGuardRules...)
		out = append(out, rules[insertAt:]...)
		rules = out
	}
	return append(rules, "MATCH,"+target), nil
}

func compileRuleV2(rule object, valid func(string) bool, behaviors map[string]string) (string, bool, bool) {
	kind, value, target := rule.text("type"), rule.text("value"), rule.text("target")
	if !rule.only("type", "value", "target") || !valid(target) || strings.Contains(value, ",") {
		return "", false, false
	}
	switch kind {
	case "DOMAIN", "DOMAIN-SUFFIX":
		if domainName(value) {
			return kind + "," + value + "," + target, false, true
		}
	case "IP-CIDR", "IP-CIDR6":
		prefix, err := netip.ParsePrefix(value)
		addr := prefix.Addr()
		if err == nil && prefix.Masked() == prefix && (kind == "IP-CIDR" && addr.Is4() || kind == "IP-CIDR6" && addr.Is6() && !addr.Is4In6()) {
			return kind + "," + prefix.String() + "," + target + ",no-resolve", target == "DIRECT" && isPrivatePrefix(prefix), true
		}
	case "GEOIP":
		if geoCode.MatchString(value) {
			return "GEOIP," + value + "," + target, false, true
		}
	case "RULE-SET":
		behavior, ok := behaviors[value]
		if ok {
			line := "RULE-SET," + value + "," + target
			if behavior == "ipcidr" || behavior == "classical" {
				line += ",no-resolve"
			}
			return line, value == "rk-private" && target == "DIRECT", true
		}
	}
	return "", false, false
}

func isPrivatePrefix(prefix netip.Prefix) bool {
	for _, base := range privateDirectPrefixes {
		if base.Contains(prefix.Addr()) && prefix.Bits() >= base.Bits() {
			return true
		}
	}
	return false
}

func compileDNS(value any, given bool, behaviors map[string]string) (object, int, error) {
	disabled := object{"enable": false, "fallback-filter": object{"geoip": false}}
	if !given {
		return disabled, 0, nil
	}
	cfg, ok := value.(object)
	if !ok || !cfg.only("enable", "listen", "ipv6", "enhancedMode", "respectRules", "defaultNameserver", "proxyServerNameserver", "directNameserver", "nameserver", "nameserverPolicy") {
		return nil, 0, errors.New("invalid dns")
	}
	enable, ok := cfg["enable"].(bool)
	if !ok {
		return nil, 0, errors.New("invalid dns")
	}
	if !enable {
		if !cfg.only("enable") {
			return nil, 0, errors.New("invalid dns")
		}
		return disabled, 0, nil
	}
	listen := defaultDNSListen
	if raw, set := cfg["listen"]; set {
		text, _ := raw.(string)
		canon, _, listenOK := privateListen(text)
		if !listenOK {
			return nil, 0, errors.New("invalid dns")
		}
		listen = canon
	}
	_, dnsPort, ok := privateListen(listen)
	if !ok {
		return nil, 0, errors.New("invalid dns")
	}
	ipv6 := false
	if raw, set := cfg["ipv6"]; set {
		if ipv6, ok = raw.(bool); !ok {
			return nil, 0, errors.New("invalid dns")
		}
	}
	mode := "redir-host"
	if raw, set := cfg["enhancedMode"]; set {
		text, _ := raw.(string)
		if text != "redir-host" && text != "fake-ip" {
			return nil, 0, errors.New("invalid dns")
		}
		mode = text
	}
	respect := true
	respectSet := false
	if raw, set := cfg["respectRules"]; set {
		respectSet = true
		if respect, ok = raw.(bool); !ok {
			return nil, 0, errors.New("invalid dns")
		}
	}
	defaults, _, ok := dnsList(cfg["defaultNameserver"], true)
	if !ok {
		return nil, 0, errors.New("invalid dns")
	}
	names, domain, ok := dnsList(cfg["nameserver"], false)
	if !ok || (domain && len(defaults) == 0) {
		return nil, 0, errors.New("invalid dns")
	}
	var proxyNS, directNS []string
	if raw, set := cfg["proxyServerNameserver"]; set {
		if proxyNS, _, ok = dnsList(raw, false); !ok {
			return nil, 0, errors.New("invalid dns")
		}
	}
	if respect && len(proxyNS) == 0 {
		if respectSet {
			return nil, 0, errors.New("invalid dns")
		}
		proxyNS = append([]string(nil), defaults...)
	}
	if raw, set := cfg["directNameserver"]; set {
		if directNS, _, ok = dnsList(raw, false); !ok {
			return nil, 0, errors.New("invalid dns")
		}
	}
	var policy orderedJSON
	if raw, set := cfg["nameserverPolicy"]; set {
		if policy, ok = dnsPolicy(raw, behaviors); !ok {
			return nil, 0, errors.New("invalid dns")
		}
	}
	out := object{
		"enable": true, "listen": listen, "ipv6": ipv6, "enhanced-mode": mode, "respect-rules": respect,
		"default-nameserver": defaults, "nameserver": names, "fallback-filter": object{"geoip": false},
	}
	if mode == "fake-ip" {
		out["fake-ip-range"] = "198.18.0.1/16"
		out["fake-ip-filter-mode"] = "blacklist"
		out["fake-ip-filter"] = append([]string(nil), defaultFakeIPFilter...)
	}
	if proxyNS != nil {
		out["proxy-server-nameserver"] = proxyNS
	}
	if directNS != nil {
		out["direct-nameserver"] = directNS
	}
	if policy.keys != nil {
		out["nameserver-policy"] = policy
	}
	return out, dnsPort, nil
}

func dnsPolicy(value any, behaviors map[string]string) (orderedJSON, bool) {
	items, ok := value.([]any)
	if !ok || len(items) == 0 || len(items) > 24 {
		return orderedJSON{}, false
	}
	var policy orderedJSON
	seen := map[string]bool{}
	for _, item := range items {
		row, ok := item.(object)
		if !ok || !row.only("match", "servers") {
			return orderedJSON{}, false
		}
		match := row.text("match")
		servers, _, serversOK := dnsList(row["servers"], false)
		if seen[match] || !policyMatch(match, behaviors) || !serversOK {
			return orderedJSON{}, false
		}
		seen[match] = true
		policy.keys = append(policy.keys, match)
		policy.vals = append(policy.vals, servers)
	}
	return policy, true
}

func policyMatch(match string, behaviors map[string]string) bool {
	if len(match) > 272 || strings.Contains(match, ",") {
		return false
	}
	if rest, ok := strings.CutPrefix(match, "+."); ok {
		return domainName(rest)
	}
	name, ok := strings.CutPrefix(match, "rule-set:")
	if !ok {
		return false
	}
	behavior := behaviors[name]
	return behavior == "domain" || behavior == "classical"
}

func dnsList(value any, bootstrap bool) ([]string, bool, bool) {
	items, ok := value.([]any)
	if !ok || len(items) < 1 || len(items) > 4 {
		return nil, false, false
	}
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	domain := false
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			return nil, false, false
		}
		canon, isDomain, ok := dnsServer(text, bootstrap)
		if !ok || seen[canon] {
			return nil, false, false
		}
		seen[canon] = true
		domain = domain || isDomain
		out = append(out, canon)
	}
	return out, domain, true
}

func dnsServer(raw string, bootstrap bool) (string, bool, bool) {
	if !asciiText(raw, 288, false) || strings.Contains(raw, "#") || strings.Contains(raw, "\\") {
		return "", false, false
	}
	if !strings.Contains(raw, "://") {
		ip, err := netip.ParseAddr(raw)
		if err != nil || !ip.Is4() || ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() {
			return "", false, false
		}
		return "udp://" + ip.String() + ":53", false, true
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.User != nil || parsed.Fragment != "" || parsed.RawQuery != "" || parsed.Path != "" {
		return "", false, false
	}
	if parsed.Scheme != "udp" && parsed.Scheme != "tcp" && parsed.Scheme != "tls" {
		return "", false, false
	}
	if bootstrap && parsed.Scheme == "tls" {
		return "", false, false
	}
	portText := parsed.Port()
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 || len(portText) > 1 && portText[0] == '0' {
		return "", false, false
	}
	host := parsed.Hostname()
	ip, ipErr := netip.ParseAddr(host)
	if ipErr == nil {
		if ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() {
			return "", false, false
		}
		ip = ip.Unmap()
		if ip.Is4() {
			return parsed.Scheme + "://" + ip.String() + ":" + strconv.Itoa(port), false, true
		}
		return parsed.Scheme + "://[" + ip.String() + "]:" + strconv.Itoa(port), false, true
	}
	if parsed.Scheme != "tls" || !domainName(host) {
		return "", false, false
	}
	return "tls://" + host + ":" + strconv.Itoa(port), true, true
}

func subscriptionURL(raw string, allowHTTP bool) bool {
	if !asciiText(raw, 2048, false) || strings.Contains(raw, "\\") {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return false
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && allowHTTP) {
		return false
	}
	host := parsed.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		if ip.Zone() != "" || !ip.IsValid() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			return false
		}
	} else if !domainName(host) {
		return false
	}
	if portText := parsed.Port(); portText != "" {
		port, err := strconv.Atoi(portText)
		if err != nil || port < 1 || port > 65535 || len(portText) > 1 && portText[0] == '0' {
			return false
		}
	}
	return true
}

func privateListen(raw string) (string, int, bool) {
	if !asciiText(raw, 128, false) {
		return "", 0, false
	}
	host, portText, err := net.SplitHostPort(raw)
	if err != nil {
		return "", 0, false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" {
		return "", 0, false
	}
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsUnspecified() || ip.IsMulticast() || !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
		return "", 0, false
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 || len(portText) > 1 && portText[0] == '0' {
		return "", 0, false
	}
	if ip.Is4() {
		return ip.String() + ":" + strconv.Itoa(port), port, true
	}
	return "[" + ip.String() + "]:" + strconv.Itoa(port), port, true
}

func nodePortUsed(providers object, banned int) bool {
	if banned == 0 {
		return false
	}
	for _, value := range providers {
		payload, _ := value.(object)["payload"].([]object)
		for _, node := range payload {
			if p, _ := node["port"].(int); p == banned {
				return true
			}
		}
	}
	return false
}

func conflict(ports ...int) bool {
	seen := map[int]bool{}
	for _, port := range ports {
		if port == 0 {
			continue
		}
		if seen[port] {
			return true
		}
		seen[port] = true
	}
	return false
}

func portOrZero(value any) (int, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	parsed, err := strconv.ParseUint(string(number), 10, 16)
	if err != nil {
		return 0, false
	}
	return int(parsed), true
}

func ranged(value any, min, max int) (int, bool) {
	number := integer(value)
	if number < min || number > max {
		return 0, false
	}
	return number, true
}

func stringsOf(value any) ([]string, bool) {
	items, ok := value.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, len(items))
	for i, item := range items {
		text, ok := item.(string)
		if !ok {
			return nil, false
		}
		out[i] = text
	}
	return out, true
}

func asciiText(s string, max int, allowSpace bool) bool {
	if s == "" || len(s) > max {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c > 0x7e || c < 0x20 || (c == ' ' && !allowSpace) {
			return false
		}
	}
	return true
}

type orderedJSON struct {
	keys []string
	vals []any
}

func (o orderedJSON) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, key := range o.keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		encodedKey, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		encodedValue, err := json.Marshal(o.vals[i])
		if err != nil {
			return nil, err
		}
		buf.Write(encodedKey)
		buf.WriteByte(':')
		buf.Write(encodedValue)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

func poolFilter(filter string) bool {
	if filter == "" || len(filter) > 8192 || !utf8.ValidString(filter) {
		return false
	}
	for _, part := range strings.Split(filter, "`") {
		if part == "" || strings.ContainsFunc(part, func(r rune) bool { return r < 32 || r == 127 }) {
			return false
		}
		if _, err := regexp.Compile(part); err != nil {
			return false
		}
	}
	return true
}
