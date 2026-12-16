package coreconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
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
	errJSON      = errors.New("invalid profile JSON")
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
	seen := make(map[string]bool, len(providers))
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
			if !seen[src] {
				seen[src] = true
				payload, payloadOK := providers[src].(object)["payload"].([]object)
				if payloadOK {
					for _, node := range payload {
						name := node.text("name")
						escaped := strings.Count(name, "<") + strings.Count(name, ">") + strings.Count(name, "&")
						sizes[src] += len(name) + 3 + 5*escaped
					}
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
	shared := make([]object, 0, 2*len(providers)+len(groups))
	sharedSources := make(map[string]bool, len(providers))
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
			if !sharedSources[src] {
				sharedSources[src] = true
				shared = append(shared,
					object{"name": "pool:" + src, "type": "select", "hidden": true, "use": []string{src}},
					object{"name": use[i], "type": "select", "hidden": true, "proxies": []string{"pool:" + src}},
				)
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
