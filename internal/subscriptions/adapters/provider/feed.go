package provider

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/application"
	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/domain"
)

// Feed is private to the importer. Only ReadSubscription goes to the catalog.
// Displaying a label from an untrusted provider could disclose credentials.
type Feed struct {
	reading  downloaded
	nodes    []map[string]any
	excluded int
}

func (Feed) String() string   { return "[private subscription]" }
func (Feed) GoString() string { return "[private subscription]" }
func (f *Feed) Excluded() int { return f.excluded }

func (f *Feed) ReadSubscription(id domain.SourceID) (application.SourceReading, error) {
	return f.reading.ReadSubscription(id)
}

func (f *Feed) Protocol(i int) string {
	if i < 0 || i >= len(f.nodes) {
		return ""
	}
	return f.nodes[i]["type"].(string)
}

var queryPattern = regexp.MustCompile("^[a-zA-Z0-9._~-]+=[a-zA-Z0-9._~%+=/-]+$")
var subscriptionURL = regexp.MustCompile(`^https?://(` + feedHost + `|[0-9.]+)(:[1-9][0-9]{0,4})?` + feedPath)

func feedAddress(address string) bool {
	return strings.HasPrefix(address, "https://") && validFeedAddress(address, "443")
}

func validFeedAddress(address string, defaultPort string) bool {
	base, query, has := strings.Cut(address, "?")
	if !subscriptionURL.MatchString(base) {
		return false
	}
	u, err := url.Parse(base)
	if err != nil {
		return false
	}
	if port := u.Port(); port != "" && port != defaultPort && sharePort(port) < 1024 {
		return false
	}
	if addr, err := netip.ParseAddr(u.Hostname()); err == nil {
		if !allowedDestination(addr) {
			return false
		}
	} else if !publicName(u.Hostname()) {
		return false
	}
	if !has {
		return true
	}
	seen := make(map[string]bool)
	for part := range strings.SplitSeq(query, "&") {
		k, v, _ := strings.Cut(part, "=")
		value, err := url.PathUnescape(v)
		if !queryPattern.MatchString(part) || err != nil || seen[k] || len(seen) >= 32 || strings.IndexFunc(value, func(c rune) bool { return c < '!' || c > '~' }) >= 0 {
			return false
		}
		seen[k] = true
	}
	return true
}

// ResolveFeed selects one public IPv4 for an owner-requested preview.
// A literal requires no DNS. Only the caller can approve the transfer.
func ResolveFeed(ctx context.Context, address string) (netip.Addr, error) {
	ip, problem := ResolveFeedProblem(ctx, address)
	if problem != "" {
		return netip.Addr{}, application.ErrUnavailableCatalog
	}
	return ip, nil
}

// ResolveFeedProblem keeps the fixed failure category for the paired UI while
// preserving ResolveFeed's original error contract for existing callers.
func ResolveFeedProblem(ctx context.Context, address string) (netip.Addr, FeedProblem) {
	return resolveFeedProblem(ctx, address, feedAddress)
}

func resolveFeedProblem(ctx context.Context, address string, valid func(string) bool) (netip.Addr, FeedProblem) {
	if len(address) > 8192 || !valid(address) {
		return netip.Addr{}, FeedAddress
	}
	if ctx == nil || ctx.Err() != nil {
		return netip.Addr{}, FeedConnect
	}
	u, err := url.Parse(address)
	if err != nil {
		return netip.Addr{}, FeedAddress
	}
	for s := range strings.SplitSeq(u.Path, "/") {
		if s == "." || s == ".." {
			return netip.Addr{}, FeedAddress
		}
	}
	if addr, err := netip.ParseAddr(u.Hostname()); err == nil {
		return addr, ""
	}
	return lookupPublicIPv4(ctx, u.Hostname())
}

// FetchFeed reads one approved Clash/Mihomo subscription. The older Fetch
// endpoint intentionally remains limited to its credential-free JSON fixture.
func (a HTTPSApproval) FetchFeed(ctx context.Context, id domain.SourceID, address string) (*Feed, error) {
	return a.fetchFeed(ctx, id, address, httpsNetwork{dial: new(net.Dialer).DialContext})
}

func (a HTTPSApproval) fetchFeed(ctx context.Context, id domain.SourceID, address string, n httpsNetwork) (*Feed, error) {
	return a.receiveFeed(ctx, id, address, n, feedAddress)
}

func (a HTTPSApproval) receiveFeed(ctx context.Context, id domain.SourceID, address string, n httpsNetwork, valid func(string) bool) (*Feed, error) {
	var out *Feed
	problem := a.receive(ctx, id, address, n, valid, func(r application.SourceReading, raw []byte) FeedProblem {
		if r.ExpiresUnixMilli > 0 && r.ExpiresUnixMilli <= time.Now().UnixMilli() {
			return FeedExpired
		}
		out = parseDocument(id, raw)
		if out == nil {
			return FeedFormat
		}
		if len(out.nodes) == 0 {
			return FeedNoNodes
		}
		r.Catalog.Nodes = out.reading.Catalog.Nodes
		out.reading = downloaded(r)
		return ""
	})
	if problem != "" {
		if a.ReportFeedProblem != nil {
			a.ReportFeedProblem(problem)
		}
		return nil, application.ErrUnavailableCatalog
	}
	return out, nil
}

// ImportFeed opens user-supplied bytes without resolving or fetching a URL.
func ImportFeed(source application.SourceRevision, raw []byte) (*Feed, error) {
	if !sourceID.MatchString(string(source.Source)) || source.Revision == 0 {
		return nil, application.ErrUnavailableCatalog
	}
	f := parseFeed(source.Source, raw)
	if f == nil {
		return nil, application.ErrUnavailableCatalog
	}
	f.reading.Catalog.Source, f.reading.Catalog.Revision = source.Source, source.Revision
	f.reading.ContentSHA256 = sha256.Sum256(raw)
	f.reading.ObservedUnixMilli = time.Now().UnixMilli()
	return f, nil
}

func parseFeed(id domain.SourceID, raw []byte) *Feed {
	f := parseDocument(id, raw)
	if f == nil || len(f.nodes) == 0 {
		return nil
	}
	return f
}

func parseDocument(id domain.SourceID, raw []byte) *Feed {
	if len(raw) > MaxBytes || !utf8.Valid(raw) {
		return nil
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if !bytes.Contains(raw, []byte(":")) {
		raw = decode64(string(bytes.TrimSpace(raw)))
	}
	first, _, _ := bytes.Cut(bytes.TrimSpace(raw), []byte("\n"))
	if shareStart.Match(first) {
		return shareFeed(id, raw)
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var doc, extra yaml.Node
	if dec.Decode(&doc) != nil || len(doc.Content) != 1 || dec.Decode(&extra) != io.EOF {
		return nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode || root.ShortTag() != "!!map" || root.Anchor != "" || root.Style&yaml.TaggedStyle != 0 {
		return nil
	}
	var proxies *yaml.Node
	for i := 0; i < len(root.Content); i += 2 {
		k := root.Content[i]
		if k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str" || k.Anchor != "" || k.Value == "<<" {
			return nil
		}
		if k.Value == "proxies" {
			if proxies != nil {
				return nil
			}
			proxies = root.Content[i+1]
		}
	}
	if proxies == nil || proxies.Kind != yaml.SequenceNode || proxies.ShortTag() != "!!seq" || proxies.Anchor != "" || proxies.Style&yaml.TaggedStyle != 0 || len(proxies.Content) > 256 {
		return nil
	}
	f := new(Feed)
	seen := make(map[string]bool)
	for _, p := range proxies.Content {
		usable := true
		if !plainNode(p, 0, &usable) {
			return nil
		}
		if p.Kind != yaml.MappingNode {
			f.excluded++
			continue
		}
		name, validName := mappingName(p)
		if validName {
			if seen[name] {
				return nil
			}
			seen[name] = true
		}
		if !usable || !validName {
			f.excluded++
			continue
		}
		var m map[string]any
		if p.Decode(&m) != nil {
			return nil
		}
		f.add(id, name, m)
	}
	return f
}

func (f *Feed) add(id domain.SourceID, name string, m map[string]any) {
	if !normalize(m) {
		f.excluded++
		return
	}
	hash := sha256.Sum256([]byte(fmt.Sprintf("%q %q %q %q %d", id, name, m["type"], m["server"], m["port"])))
	f.reading.Catalog.Nodes = append(f.reading.Catalog.Nodes, domain.NodeID(fmt.Sprintf("%x", hash)))
	m["name"] = fmt.Sprintf("node-%d", len(f.nodes)+1)
	f.nodes = append(f.nodes, m)
}

// Decode only the selected nodes, never a full configuration or an alias graph.
// Structural hazards reject the whole document. A value that only makes this
// one node inapplicable (null, unsupported scalar type or non-canonical port)
// clears usable so the node is counted as excluded instead.
func plainNode(n *yaml.Node, depth int, usable *bool) bool {
	if depth > 3 || len(n.Content) > 64 || n.Anchor != "" || n.Style&yaml.TaggedStyle != 0 {
		return false
	}
	switch n.Kind {
	case yaml.MappingNode:
		keys := make(map[string]bool, len(n.Content)/2)
		for i, c := range n.Content {
			if i%2 == 0 {
				if c.Kind != yaml.ScalarNode || c.ShortTag() != "!!str" || c.Value == "<<" || keys[c.Value] {
					return false
				}
				keys[c.Value] = true
			}
			if !plainNode(c, depth+1, usable) {
				return false
			}
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value != "port" {
				continue
			}
			value := n.Content[i+1]
			number, err := strconv.ParseUint(value.Value, 10, 16)
			if value.Kind != yaml.ScalarNode || err != nil || strconv.FormatUint(number, 10) != value.Value {
				*usable = false
			}
		}
		return true
	case yaml.SequenceNode:
		for _, c := range n.Content {
			if !plainNode(c, depth+1, usable) {
				return false
			}
		}
		return true
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!bool", "!!str", "!!int":
			return true
		}
		*usable = false
		return true
	}
	return false
}

func mappingName(n *yaml.Node) (string, bool) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value != "name" {
			continue
		}
		value := n.Content[i+1]
		if value.Kind != yaml.ScalarNode || value.ShortTag() != "!!str" {
			return "", false
		}
		name := value.Value
		return name, name != "" && len(name) <= 256
	}
	return "", false
}

var hostname = regexp.MustCompile("^([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\\.)+[a-zA-Z]{2,63}$")

func publicName(host string) bool {
	host = strings.ToLower(host)
	return len(host) <= 253 && hostname.MatchString(host) && !strings.HasSuffix(host, ".local") && !strings.HasSuffix(host, ".localhost") && !strings.HasSuffix(host, ".home.arpa")
}

func normalize(m map[string]any) bool {
	kind, _ := m["type"].(string)
	server, _ := m["server"].(string)
	port, _ := m["port"].(int)
	if text, ok := m["port"].(string); ok {
		port = sharePort(text)
		m["port"] = port
	}
	if port < 1 || port > 65535 {
		return false
	}
	if addr, err := netip.ParseAddr(server); err == nil {
		if !allowedDestination(addr) {
			return false
		}
	} else if !publicName(server) {
		return false
	}
	if v, ok := m["skip-cert-verify"]; ok && v != false {
		return false
	}
	if v, ok := m["tls"]; ok && v != true {
		return false
	}
	if v, ok := m["udp"]; ok {
		if _, ok := v.(bool); !ok {
			return false
		}
	}
	delete(m, "udp")
	delete(m, "skip-cert-verify")
	switch kind {
	case "ss":
		if m["tls"] != nil || m["sni"] != nil || m["alpn"] != nil {
			return false
		}
		switch m["cipher"] {
		case "aes-128-gcm", "aes-256-gcm", "chacha20-ietf-poly1305":
		default:
			return false
		}
		fallthrough
	case "tuic", "hysteria2", "trojan":
		if pass, _ := m["password"].(string); pass == "" || len(pass) > 1024 || !utf8.ValidString(pass) || strings.IndexFunc(pass, unicode.IsControl) >= 0 {
			return false
		}
		if kind == "trojan" && m["network"] != nil && m["network"] != "tcp" {
			return false
		}
	case "vless", "vmess":
		if m["tls"] != true {
			return false
		}
		if v, ok := m["network"]; ok && v != "tcp" {
			return false
		}
		if v, ok := m["servername"]; ok {
			if _, dup := m["sni"]; dup {
				return false
			}
			m["sni"] = v
			delete(m, "servername")
		}
		if r, ok := m["reality-opts"]; ok {
			options, _ := r.(map[string]any)
			if kind != "vless" || len(options) != 2 || m["flow"] != "xtls-rprx-vision" || m["reality"] != nil {
				return false
			}
			if fp, ok := m["client-fingerprint"]; ok && fp != "chrome" {
				return false
			}
			key, k := options["public-key"].(string)
			short, s := options["short-id"].(string)
			if !k || !s {
				return false
			}
			m["reality"] = map[string]any{"publicKey": key, "shortId": short}
			delete(m, "reality-opts")
			delete(m, "client-fingerprint")
		} else if m["flow"] != nil || m["reality"] != nil {
			return false
		}
	default:
		return false
	}
	usesUUID := kind == "tuic" || kind == "vless" || kind == "vmess"
	if usesUUID {
		if u, _ := m["uuid"].(string); u == "" || !utf8.ValidString(u) || strings.IndexFunc(u, unicode.IsControl) >= 0 {
			return false
		}
	}
	for key := range m {
		switch key {
		case "name", "type", "server", "port", "sni", "tls", "alpn":
		case "password":
			if kind == "vless" || kind == "vmess" {
				return false
			}
		case "uuid":
			if !usesUUID {
				return false
			}
		case "network":
			if kind != "vless" && kind != "vmess" && kind != "trojan" {
				return false
			}
		case "flow", "reality":
			if kind != "vless" {
				return false
			}
		case "cipher":
			if kind != "vmess" && kind != "ss" {
				return false
			}
			if kind == "vmess" && m["cipher"] != "auto" && m["cipher"] != "aes-128-gcm" && m["cipher"] != "chacha20-poly1305" {
				return false
			}
		case "alterId":
			if kind != "vmess" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// PrivateNode binds just the selected server to one public IPv4. The owner
// must run the standalone compiler before accepting or installing this node.
func (f *Feed) PrivateNode(ctx context.Context, i int) ([]byte, error) {
	if f.Protocol(i) == "" || ctx == nil || ctx.Err() != nil {
		return nil, application.ErrUnavailableCatalog
	}
	host := f.nodes[i]["server"].(string)
	if ip, err := netip.ParseAddr(host); err == nil {
		return f.node(i, ip)
	}
	ip, err := publicIPv4(ctx, host)
	if err != nil {
		return nil, err
	}
	return f.node(i, ip)
}

func publicIPv4(ctx context.Context, host string) (netip.Addr, error) {
	ip, problem := lookupPublicIPv4(ctx, host)
	if problem != "" {
		return netip.Addr{}, application.ErrUnavailableCatalog
	}
	return ip, nil
}

func lookupPublicIPv4(ctx context.Context, host string) (netip.Addr, FeedProblem) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host+".")
	if err != nil || len(ips) == 0 || ctx.Err() != nil {
		return netip.Addr{}, FeedConnect
	}
	for _, ip := range ips {
		if !allowedDestination(ip.Unmap()) {
			return netip.Addr{}, FeedAddress
		}
	}
	return ips[0].Unmap(), ""
}

func (f *Feed) node(i int, ip netip.Addr) ([]byte, error) {
	if !allowedDestination(ip) {
		return nil, application.ErrUnavailableCatalog
	}
	m := maps.Clone(f.nodes[i])
	host := m["server"].(string)
	if _, err := netip.ParseAddr(host); err != nil && m["type"] != "ss" {
		if _, ok := m["sni"]; !ok {
			m["sni"] = host
		}
	}
	m["server"] = ip.String()
	return json.Marshal(m)
}
