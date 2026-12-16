package coreconfig

import (
	"encoding/base64"
	"encoding/hex"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var (
	dnsLabel    = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

func domainName(host string) bool {
	if len(host) == 0 || len(host) > 253 || strings.Trim(host, "0123456789.") == "" {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func validName(s string) bool {
	if s == "" || len(s) > 128 || strings.TrimSpace(s) != s || strings.ContainsAny(s, ",/\\\"'") {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

func credential(s string, max int) bool {
	return s != "" && len(s) <= max && strings.IndexFunc(s, unicode.IsControl) < 0
}

// The supported Reality profile is a single combination. Missing pieces must
// never turn it into an ordinary TLS connection.
func realityOptions(n object) (object, bool) {
	r, _ := n["reality"].(object)
	if !r.only("publicKey", "shortId") || n.text("flow") != "xtls-rprx-vision" || n.text("sni") == "" || n["alpn"] != nil {
		return nil, false
	}
	public := r.text("publicKey")
	key, err := base64.RawURLEncoding.Strict().DecodeString(public)
	if err != nil || len(public) != 43 || len(key) != 32 || [32]byte(key) == [32]byte{} {
		return nil, false
	}
	id, ok := r["shortId"].(string)
	if !ok || len(id) > 16 {
		return nil, false
	}
	if _, err := hex.DecodeString(id); err != nil {
		return nil, false
	}
	return object{"public-key": public, "short-id": id}, true
}

func compileNode(n object, source string, mixed, controller int) (object, bool) {
	name, kind, server := n.text("name"), n.text("type"), n.text("server")
	p := port(n["port"])
	ip, ipErr := netip.ParseAddr(server)
	if !validName(name) || p == 0 || !(ip.Is4() || ipErr != nil && domainName(server)) {
		return nil, false
	}
	loopback := ip.IsLoopback()
	if (loopback || strings.EqualFold(server, "localhost")) && (p == mixed || p == controller) {
		return nil, false
	}
	out := object{"name": "node:" + source + ":" + name, "type": kind, "server": server, "port": p}
	base := []string{"name", "type", "server", "port"}
	if kind == "ss" {
		cipher, pass := n.text("cipher"), n.text("password")
		if !n.only(append(base, "cipher", "password")...) || !credential(pass, 1024) ||
			!slices.Contains([]string{"aes-128-gcm", "aes-256-gcm", "chacha20-ietf-poly1305"}, cipher) {
			return nil, false
		}
		out["cipher"], out["password"] = cipher, pass
		return out, true
	}
	if kind == "http" || kind == "socks5" {
		if !loopback || !n.only(append(base, "username", "password")...) {
			return nil, false
		}
		_, userSet := n["username"]
		_, passSet := n["password"]
		if userSet || passSet {
			user, pass := n.text("username"), n.text("password")
			if !credential(user, 255) || !credential(pass, 255) || kind == "http" && strings.Contains(user, ":") {
				return nil, false
			}
			out["username"], out["password"] = user, pass
		}
		return out, true
	}

	allowed := append(base, "tls", "sni", "alpn")
	if v, given := n["tls"]; given && v != true {
		return nil, false
	}
	out["skip-cert-verify"] = false
	if _, given := n["sni"]; given {
		sni := n.text("sni")
		if !domainName(sni) {
			return nil, false
		}
		key := "sni"
		if kind == "vless" || kind == "vmess" {
			key = "servername"
		}
		out[key] = sni
	}
	if v, given := n["alpn"]; given {
		list, _ := v.([]any)
		if len(list) == 0 || len(list) > 2 {
			return nil, false
		}
		var alpn []string
		for _, item := range list {
			s, _ := item.(string)
			if kind == "tuic" || kind == "hysteria2" {
				if s != "h3" {
					return nil, false
				}
			} else if s != "h2" && s != "http/1.1" {
				return nil, false
			}
			if slices.Contains(alpn, s) {
				return nil, false
			}
			alpn = append(alpn, s)
		}
		out["alpn"] = alpn
	}
	switch kind {
	case "trojan":
		allowed = append(allowed, "password", "network")
		if v, given := n["network"]; given && v != "tcp" {
			return nil, false
		}
		out["network"] = "tcp"
	case "hysteria2":
		allowed = append(allowed, "password")
	case "tuic":
		allowed = append(allowed, "uuid", "password")
	case "vless", "vmess":
		allowed = append(allowed, "uuid", "network")
		if _, given := n["network"]; given && n.text("network") != "tcp" {
			return nil, false
		}
		out["network"], out["tls"] = "tcp", true
		if kind == "vless" && (n["flow"] != nil || n["reality"] != nil) {
			opts, ok := realityOptions(n)
			if !ok {
				return nil, false
			}
			allowed = append(allowed, "flow", "reality")
			out["flow"], out["reality-opts"], out["client-fingerprint"] = n["flow"], opts, "chrome"
		}
		if kind == "vmess" {
			allowed = append(allowed, "cipher", "alterId")
			cipher := "auto"
			if _, given := n["cipher"]; given {
				cipher = n.text("cipher")
				if !slices.Contains([]string{"auto", "aes-128-gcm", "chacha20-poly1305"}, cipher) {
					return nil, false
				}
			}
			if v, given := n["alterId"]; given && integer(v) != 0 {
				return nil, false
			}
			out["cipher"], out["alterId"] = cipher, 0
		}
	default:
		return nil, false
	}
	if !n.only(allowed...) {
		return nil, false
	}
	if kind == "hysteria2" || kind == "tuic" || kind == "trojan" {
		pass := n.text("password")
		if !credential(pass, 1024) {
			return nil, false
		}
		out["password"] = pass
	}
	if kind != "hysteria2" && kind != "trojan" {
		id := n.text("uuid")
		if !uuidPattern.MatchString(id) || id == "00000000-0000-0000-0000-000000000000" {
			return nil, false
		}
		out["uuid"] = id
	}
	return out, true
}
