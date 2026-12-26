package provider

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/domain"
)

var shareStart = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9+.-]*://")

// Decode one envelope. A VMess or Shadowsocks user record may independently
// have its own Base64 fields, but the document is never parsed recursively.
func decode64(text string) []byte {
	enc := base64.StdEncoding
	if strings.ContainsAny(text, "-_") {
		enc = base64.URLEncoding
	}
	if !strings.HasSuffix(text, "=") {
		enc = enc.WithPadding(base64.NoPadding)
	}
	b, err := enc.Strict().DecodeString(text)
	if err != nil || !utf8.Valid(b) {
		return nil
	}
	return bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
}

func shareFeed(id domain.SourceID, raw []byte) *Feed {
	f := new(Feed)
	seen := make(map[[32]byte]bool)
	for line := range strings.SplitSeq(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if len(line) > 8192 || len(seen) >= 256 || !shareStart.MatchString(line) {
			return nil
		}
		link, _, _ := strings.Cut(line, "#")
		// The optional display label is not a unique node identity.
		key := sha256.Sum256([]byte(link))
		if seen[key] {
			return nil
		}
		seen[key] = true
		f.add(id, string(key[:]), parseShare(link))
	}
	return f
}

func sharePort(value string) int {
	n, err := strconv.ParseUint(value, 10, 16)
	if err != nil || strconv.FormatUint(n, 10) != value {
		return 0
	}
	return int(n)
}

func parseShare(link string) map[string]any {
	scheme, body, _ := strings.Cut(link, "://")
	kind := strings.ToLower(scheme)
	if kind == "vmess" && !strings.Contains(body, "@") {
		return vmessRecord(decode64(body))
	}
	if kind == "ss" && !strings.Contains(body, "@") {
		// Older exports encode the entire userinfo and endpoint together.
		decoded := string(decode64(body))
		at := strings.LastIndexByte(decoded, '@')
		if at < 0 {
			return nil
		}
		server, port, err := net.SplitHostPort(decoded[at+1:])
		if err != nil {
			return nil
		}
		return ssRecord(decoded[:at], server, sharePort(port))
	}
	u, err := url.Parse(link)
	if err != nil || u.User == nil || u.User.Username() == "" || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || u.Path != "" && u.Path != "/" || u.RawPath != "" {
		return nil
	}
	host, port := u.Hostname(), sharePort(u.Port())
	user := u.User.Username()
	pass, hasPass := u.User.Password()
	params, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil
	}
	q := make(map[string]string, len(params))
	for k, list := range params {
		if len(list) != 1 || !utf8.ValidString(list[0]) || strings.IndexFunc(list[0], unicode.IsControl) >= 0 {
			return nil
		}
		q[k] = list[0]
	}
	if kind == "ss" {
		if len(q) != 0 {
			return nil
		}
		if hasPass {
			return ssRecord(user+":"+pass, host, port)
		}
		return ssRecord(string(decode64(user)), host, port)
	}
	if kind == "hy2" {
		kind = "hysteria2"
	}
	m := map[string]any{"type": kind, "server": host, "port": port}
	if hasPass && kind != "tuic" && kind != "hysteria2" && kind != "anytls" {
		return nil
	}
	switch kind {
	case "hysteria2":
		if u.Port() == "" {
			m["port"] = 443
		}
		if hasPass {
			user += ":" + pass
		}
		m["password"] = user
	case "anytls":
		if u.Port() == "" {
			m["port"] = 443
		}
		password := user
		if hasPass {
			password = pass
		}
		m["password"] = password
	case "tuic":
		m["uuid"], m["password"] = user, pass
	case "trojan":
		m["password"] = user
	case "vless", "vmess":
		m["uuid"], m["tls"] = user, true
		if kind == "vless" && q["security"] == "reality" {
			if q["flow"] != "xtls-rprx-vision" || q["sni"] == "" || q["pbk"] == "" {
				return nil
			}
			sid, ok := q["sid"]
			if !ok {
				return nil
			}
			m["flow"] = q["flow"]
			m["reality-opts"] = map[string]any{"public-key": q["pbk"], "short-id": sid}
			if fp, ok := q["fp"]; ok {
				m["client-fingerprint"] = fp
			}
			for _, k := range []string{"flow", "pbk", "sid", "fp", "security"} {
				delete(q, k)
			}
		} else if q["security"] != "tls" && !(kind == "vmess" && q["security"] == "none" && q["type"] == "ws") {
			return nil
		}
	default:
		return nil
	}
	for k, v := range q {
		switch k {
		case "sni":
			if !publicName(v) {
				return nil
			}
			m["sni"] = v
		case "alpn":
			if v != "" {
				m["alpn"] = strings.Split(v, ",")
			}
		case "allowInsecure", "insecure", "skip-cert-verify":
			if v != "0" && v != "false" {
				return nil
			}
		case "security":
			if v == "none" && kind == "vmess" && q["type"] == "ws" {
				m["tls"] = false
			} else if v != "tls" {
				return nil
			}
		case "type":
			if (v != "tcp" && v != "ws") || (v == "ws" && kind != "vless" && kind != "vmess") || kind == "tuic" || kind == "hysteria2" {
				return nil
			}
			m["network"] = v
		case "path", "host":
			if (kind != "vless" && kind != "vmess") || q["type"] != "ws" {
				return nil
			}
		case "encryption":
			if kind == "vmess" {
				m["cipher"] = v
			} else if kind != "vless" || v != "none" {
				return nil
			}
		case "headerType":
			if v != "none" {
				return nil
			}
		default:
			return nil
		}
	}
	if kind == "vless" || kind == "vmess" {
		if q["type"] == "ws" {
			path, ok := q["path"]
			if !ok || !wsPath.MatchString(path) {
				return nil
			}
			options := map[string]any{"path": path}
			if host, ok := q["host"]; ok {
				if !publicName(host) {
					return nil
				}
				options["headers"] = map[string]any{"Host": host}
			}
			m["ws-opts"] = options
		} else if q["path"] != "" || q["host"] != "" {
			return nil
		}
	}
	return m
}

func ssRecord(credentials, server string, port int) map[string]any {
	cipher, pass, ok := strings.Cut(credentials, ":")
	if !ok {
		return nil
	}
	return map[string]any{"type": "ss", "server": server, "port": port, "cipher": cipher, "password": pass}
}

// v2rayN exports a flat record. Reject duplicate names before conversion.
func vmessRecord(data []byte) map[string]any {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if v, err := d.Token(); err != nil || v != json.Delim('{') {
		return nil
	}
	fields := map[string]string{}
	for d.More() {
		k, err := d.Token()
		key, ok := k.(string)
		if err != nil || !ok {
			return nil
		}
		if _, dup := fields[key]; dup {
			return nil
		}
		value, err := d.Token()
		if err != nil {
			return nil
		}
		switch v := value.(type) {
		case string:
			fields[key] = v
		case json.Number:
			if key != "port" && key != "v" && key != "aid" {
				return nil
			}
			fields[key] = v.String()
		case bool:
			if key != "tls" || v {
				return nil
			}
			fields[key] = "false"
		default:
			return nil
		}
	}
	if end, err := d.Token(); err != nil || end != json.Delim('}') {
		return nil
	}
	network, tls := fields["net"], fields["tls"]
	if _, err := d.Token(); err != io.EOF || network != "tcp" && network != "ws" ||
		network == "tcp" && tls != "tls" || network == "ws" && tls != "tls" && tls != "" && tls != "false" {
		return nil
	}
	m := map[string]any{"type": "vmess", "server": fields["add"], "port": sharePort(fields["port"]), "uuid": fields["id"], "network": network, "tls": tls == "tls"}
	if network == "ws" {
		path := fields["path"]
		if !wsPath.MatchString(path) {
			return nil
		}
		options := map[string]any{"path": path}
		if host := fields["host"]; host != "" {
			if !publicName(host) {
				return nil
			}
			options["headers"] = map[string]any{"Host": host}
		}
		m["ws-opts"] = options
	}
	for key, v := range fields {
		switch key {
		case "ps", "add", "port", "id", "net", "tls":
		case "v":
			if v != "2" {
				return nil
			}
		case "aid":
			if v != "0" {
				return nil
			}
		case "type":
			if v != "" && v != "none" {
				return nil
			}
		case "host", "path":
			if network != "ws" && v != "" {
				return nil
			}
		case "fp":
			if v != "" {
				return nil
			}
		case "sni":
			if v != "" {
				m["sni"] = v
			}
		case "scy":
			if v != "" {
				m["cipher"] = v
			}
		case "alpn":
			if v != "" {
				m["alpn"] = strings.Split(v, ",")
			}
		default:
			return nil
		}
	}
	return m
}
