package coreconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Bundle.Config contains credentials and must stay private to the core supervisor.
type Bundle struct {
	Config                    []byte
	MixedPort, ControllerPort int
}

const maxProfileBytes = 256 << 10

var (
	tokenPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	idPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	geoCode      = regexp.MustCompile(`^[A-Z]{2}$`)
	headerName   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,31}$`)
	errJSON      = errors.New("invalid profile JSON")
)

const (
	healthURL        = "https://www.gstatic.com/generate_204"
	minInterval      = 300
	maxInterval      = 86400
	defaultDNSListen = "127.0.0.1:23453"
)

// Compile validates an owned profile and returns a private Mihomo configuration.
// Version 1 stays loopback-only. Version 2 adds explicit provider, group, rule and router fields.
func Compile(profile []byte, token string) (Bundle, error) {
	if !tokenPattern.MatchString(token) {
		return Bundle{}, errors.New("invalid controller token")
	}
	root, err := decodeProfile(profile)
	if err != nil {
		return Bundle{}, err
	}
	switch integer(root["version"]) {
	case 1:
		return compileV1(root, token)
	case 2:
		return compileV2(root, token)
	default:
		return Bundle{}, errors.New("invalid profile header")
	}
}

func decodeProfile(profile []byte) (object, error) {
	if len(profile) > maxProfileBytes || !utf8.Valid(profile) {
		return nil, errJSON
	}
	d := json.NewDecoder(bytes.NewReader(profile))
	d.UseNumber()
	value, err := readValue(d, 0)
	if err != nil {
		return nil, errJSON
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, errJSON
	}
	root, _ := value.(object)
	return root, nil
}

func compileV1(root object, token string) (Bundle, error) {
	if !root.only("version", "mixedPort", "controllerPort", "sources", "pools", "rules", "fallback") || integer(root["version"]) != 1 {
		return Bundle{}, errors.New("invalid profile header")
	}
	mixed, controller := port(root["mixedPort"]), port(root["controllerPort"])
	if mixed == 0 || controller == 0 || mixed == controller {
		return Bundle{}, errors.New("invalid listener ports")
	}
	providers, err := compileSources(root["sources"], mixed, controller)
	if err != nil {
		return Bundle{}, err
	}
	groups, pools, err := compilePools(root["pools"], providers)
	if err != nil {
		return Bundle{}, err
	}
	rules, err := compileRules(root, pools)
	if err != nil {
		return Bundle{}, err
	}

	config := object{
		"mode": "rule", "log-level": "silent", "mixed-port": mixed, "allow-lan": false, "bind-address": "127.0.0.1", "ipv6": false,
		"external-controller": "127.0.0.1:" + strconv.Itoa(controller), "secret": token,
		"redir-port": 0, "tproxy-port": 0, "tun": object{"enable": false},
		"dns":             object{"enable": false, "fallback-filter": object{"geoip": false}},
		"geo-auto-update": false, "geox-url": object{"geoip": "", "geosite": "", "mmdb": "", "asn": ""},
		"profile":         object{"store-selected": false, "store-fake-ip": false},
		"proxy-providers": providers, "proxy-groups": groups, "rules": rules,
	}
	data, err := json.Marshal(config)
	if err != nil {
		return Bundle{}, errors.New("cannot encode core configuration")
	}
	return Bundle{Config: data, MixedPort: mixed, ControllerPort: controller}, nil
}

type object map[string]any

func (o object) only(keys ...string) bool {
	if o == nil {
		return false
	}
	for k := range o {
		if !slices.Contains(keys, k) {
			return false
		}
	}
	return true
}

func (o object) text(key string) string {
	s, _ := o[key].(string)
	return s
}

// Token decoding keeps duplicate keys observable before a map can overwrite them.
func readValue(d *json.Decoder, depth int) (any, error) {
	if depth > 7 {
		return nil, errJSON
	}
	t, err := d.Token()
	if err != nil || t == nil {
		return nil, errJSON
	}
	switch t {
	case json.Delim('{'):
		o := object{}
		for d.More() {
			key, err := d.Token()
			k, ok := key.(string)
			if err != nil || !ok || len(o) >= 24 {
				return nil, errJSON
			}
			if _, dup := o[k]; dup {
				return nil, errJSON
			}
			o[k], err = readValue(d, depth+1)
			if err != nil {
				return nil, err
			}
		}
		if end, err := d.Token(); err != nil || end != json.Delim('}') {
			return nil, errJSON
		}
		return o, nil
	case json.Delim('['):
		var a []any
		for d.More() {
			if len(a) >= 4096 {
				return nil, errJSON
			}
			item, err := readValue(d, depth+1)
			if err != nil {
				return nil, err
			}
			a = append(a, item)
		}
		if end, err := d.Token(); err != nil || end != json.Delim(']') {
			return nil, errJSON
		}
		return a, nil
	default:
		if s, ok := t.(string); ok && strings.ContainsRune(s, utf8.RuneError) {
			return nil, errJSON
		}
		return t, nil
	}
}

func integer(v any) int {
	n, ok := v.(json.Number)
	if !ok {
		return -1
	}
	i, err := strconv.ParseUint(string(n), 10, 31)
	if err != nil {
		return -1
	}
	return int(i)
}

func port(v any) int {
	n := integer(v)
	if n < 1 || n > 65535 {
		return 0
	}
	return n
}

func compileSources(value any, mixed, controller int) (object, error) {
	sources, _ := value.([]any)
	if len(sources) == 0 || len(sources) > 64 {
		return nil, errors.New("invalid source count")
	}
	providers := make(object, len(sources))
	for i, v := range sources {
		source, _ := v.(object)
		id := source.text("id")
		key := "src:" + id
		nodes, _ := source["nodes"].([]any)
		if !source.only("id", "nodes") || !idPattern.MatchString(id) || providers[key] != nil || len(nodes) == 0 || len(nodes) > 256 {
			return nil, fmt.Errorf("invalid source at index %d", i)
		}
		payload := make([]object, 0, len(nodes))
		seen := make(map[string]bool, len(nodes))
		for j, v := range nodes {
			n, _ := v.(object)
			node, ok := compileNode(n, id, mixed, controller)
			name := n.text("name")
			if !ok || seen[name] {
				return nil, fmt.Errorf("invalid node at source index %d node index %d", i, j)
			}
			seen[name] = true
			payload = append(payload, node)
		}
		providers[key] = object{"type": "inline", "payload": payload, "health-check": object{"enable": false}}
	}
	return providers, nil
}

func compilePools(value any, providers object) ([]object, map[string]bool, error) {
	pools, _ := value.([]any)
	if len(pools) == 0 || len(pools) > 64 {
		return nil, nil, errors.New("invalid pool count")
	}
	known := make(map[string]bool, len(pools))
	groups := make([]object, 0, len(pools))
	for i, v := range pools {
		pool, _ := v.(object)
		id := pool.text("id")
		sources, _ := pool["sources"].([]any)
		if !pool.only("id", "sources") || !idPattern.MatchString(id) || reservedPool(id) || known[id] || len(sources) == 0 || len(sources) > len(providers) {
			return nil, nil, fmt.Errorf("invalid pool at index %d", i)
		}
		use := make([]string, 0, len(sources))
		for _, v := range sources {
			member, _ := v.(string)
			key := "src:" + member
			if providers[key] == nil || slices.Contains(use, key) {
				return nil, nil, fmt.Errorf("invalid membership at pool index %d", i)
			}
			use = append(use, key)
		}
		known[id] = true
		groups = append(groups, object{"name": id, "type": "select", "use": use})
	}
	return shareLargePools(groups, providers), known, nil
}

// Each selector repeats its entire member list in Mihomo's /group response.
func shareLargePools(groups []object, providers object) []object {
	if len(groups) == 1 {
		return groups
	}
	// Reserve 1 KiB per selector (including GLOBAL) for metadata and the current choice.
	remaining := (256 << 10) - (len(groups)+1)*1024
	sizes := make(map[string]int, len(providers))
	repeated := false
	for _, g := range groups {
		if g.text("type") != "select" {
			continue
		}
		use, ok := g["use"].([]string)
		if !ok {
			continue
		}
		for _, src := range use {
			if sizes[src] == 0 {
				payload, payloadOK := providers[src].(object)["payload"].([]object)
				if !payloadOK {
					continue
				}
				for _, node := range payload {
					name := node.text("name")
					escaped := strings.Count(name, "<") + strings.Count(name, ">") + strings.Count(name, "&")
					sizes[src] += len(name) + 3 + 5*escaped
				}
			} else {
				repeated = true
			}
			remaining -= sizes[src]
		}
	}
	if !repeated || remaining >= 0 {
		return groups
	}

	// A one-member reference keeps /providers/proxies from repeating the leaf's payload too.
	shared := make([]object, 0, 2*len(sizes)+len(groups))
	for _, g := range groups {
		if g.text("type") != "select" {
			continue
		}
		use, ok := g["use"].([]string)
		if !ok {
			continue
		}
		for i, src := range use {
			use[i] = "ref:" + src
			if sizes[src] != 0 {
				shared = append(shared,
					object{"name": "pool:" + src, "type": "select", "hidden": true, "use": []string{src}},
					object{"name": use[i], "type": "select", "hidden": true, "proxies": []string{"pool:" + src}},
				)
				delete(sizes, src)
			}
		}
		g["proxies"] = use
		delete(g, "use")
	}
	return append(shared, groups...)
}

func reservedPool(s string) bool {
	switch strings.ToUpper(s) {
	case "DIRECT", "REJECT", "REJECT-DROP", "PASS", "COMPATIBLE", "GLOBAL", "DNS", "MATCH":
		return true
	}
	return false
}

func compileRules(root object, pools map[string]bool) ([]string, error) {
	validTarget := func(s string) bool { return s == "DIRECT" || s == "REJECT" || pools[s] }
	input, ok := root["rules"].([]any)
	if _, given := root["rules"]; given && !ok {
		return nil, errors.New("invalid rules list")
	}
	rules := make([]string, 0, len(input)+1)
	for i, v := range input {
		r, _ := v.(object)
		kind, value, target := r.text("type"), r.text("value"), r.text("target")
		if !r.only("type", "value", "target") || !validTarget(target) {
			return nil, fmt.Errorf("invalid rule at index %d", i)
		}
		switch kind {
		case "DOMAIN", "DOMAIN-SUFFIX":
			if domainName(value) {
				rules = append(rules, kind+","+value+","+target)
				continue
			}
		case "IP-CIDR":
			prefix, err := netip.ParsePrefix(value)
			if err == nil && prefix.Masked() == prefix {
				rules = append(rules, kind+","+prefix.String()+","+target+",no-resolve")
				continue
			}
		}
		return nil, fmt.Errorf("invalid rule at index %d", i)
	}
	target := root.text("fallback")
	if !validTarget(target) {
		return nil, errors.New("invalid fallback target")
	}
	return append(rules, "MATCH,"+target), nil
}

func compileV2(root object, token string) (Bundle, error) {
	if !root.only("version", "mode", "mixedPort", "controllerPort", "allowInsecureHTTP", "sources", "pools", "groups", "rules", "ruleProviders", "fallback", "listen", "dns") || integer(root["version"]) != 2 {
		return Bundle{}, errors.New("invalid profile header")
	}
	mode := root.text("mode")
	if mode != "loopback" && mode != "router" {
		return Bundle{}, errors.New("invalid profile header")
	}
	router := mode == "router"
	_, listenGiven := root["listen"]
	_, dnsGiven := root["dns"]
	if !router && (listenGiven || dnsGiven) {
		return Bundle{}, errors.New("router settings require router mode")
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
	providers, err := compileSourcesV2(root["sources"], mixed, controller, redir, tproxy, router, allowHTTP)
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
	rules, err := compileRulesV2(root, pools, groups, behaviors)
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

func compileSourcesV2(value any, mixed, controller, redir, tproxy int, router, allowHTTP bool) (object, error) {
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
			if !source.only("id", "type", "nodes") || len(nodes) == 0 || len(nodes) > 256 {
				return nil, fmt.Errorf("invalid source at index %d", i)
			}
			payload := make([]object, 0, len(nodes))
			seen := map[string]bool{}
			for j, item := range nodes {
				n, _ := item.(object)
				node, ok := compileNode(n, id, mixed, controller)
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
			if !source.only("id", "type", "url", "interval", "userAgent", "headers") || !ok || !headersOK || !subscriptionURL(source.text("url"), allowHTTP) {
				return nil, fmt.Errorf("invalid source at index %d", i)
			}
			provider := object{
				"type": "http", "url": source.text("url"), "interval": interval,
				"path": "providers/" + id + ".yaml", "health-check": health,
			}
			if len(headers) > 0 {
				provider["header"] = headers
			}
			providers[key] = provider
		default:
			return nil, fmt.Errorf("invalid source at index %d", i)
		}
	}
	return providers, nil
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
			if !pool.only("id", "type", "sources", "interval", "tolerance", "timeout", "url", "expectedStatus") {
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

func compileRulesV2(root object, pools, groups map[string]bool, behaviors map[string]string) ([]string, error) {
	valid := func(s string) bool { return s == "DIRECT" || s == "REJECT" || pools[s] || groups[s] }
	input, ok := root["rules"].([]any)
	if _, given := root["rules"]; given && !ok {
		return nil, errors.New("invalid rules list")
	}
	rules := make([]string, 0, len(input)+1)
	for i, v := range input {
		rule, _ := v.(object)
		kind, value, target := rule.text("type"), rule.text("value"), rule.text("target")
		if !rule.only("type", "value", "target") || !valid(target) || strings.Contains(value, ",") {
			return nil, fmt.Errorf("invalid rule at index %d", i)
		}
		switch kind {
		case "DOMAIN", "DOMAIN-SUFFIX":
			if domainName(value) {
				rules = append(rules, kind+","+value+","+target)
				continue
			}
		case "IP-CIDR", "IP-CIDR6":
			prefix, err := netip.ParsePrefix(value)
			addr := prefix.Addr()
			if err == nil && prefix.Masked() == prefix && (kind == "IP-CIDR" && addr.Is4() || kind == "IP-CIDR6" && addr.Is6() && !addr.Is4In6()) {
				rules = append(rules, kind+","+prefix.String()+","+target+",no-resolve")
				continue
			}
		case "GEOIP":
			if geoCode.MatchString(value) {
				rules = append(rules, "GEOIP,"+value+","+target)
				continue
			}
		case "RULE-SET":
			behavior, ok := behaviors[value]
			if ok {
				line := "RULE-SET," + value + "," + target
				if behavior == "ipcidr" || behavior == "classical" {
					line += ",no-resolve"
				}
				rules = append(rules, line)
				continue
			}
		}
		return nil, fmt.Errorf("invalid rule at index %d", i)
	}
	target := root.text("fallback")
	if !valid(target) {
		return nil, errors.New("invalid fallback target")
	}
	return append(rules, "MATCH,"+target), nil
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
	respect := false
	if raw, set := cfg["respectRules"]; set {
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
		return nil, 0, errors.New("invalid dns")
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
