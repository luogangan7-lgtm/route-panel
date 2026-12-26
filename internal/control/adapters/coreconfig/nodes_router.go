//go:build routepanel_router

package coreconfig

// compileRouterNode keeps the shared version-1 compiler unchanged while
// enabling UDP forwarding defaults for router-mode nodes. Mihomo defaults
// ss/trojan/vless/vmess/anytls and socks5 to udp=false; router mode needs UDP
// enabled by default on proxy nodes while preserving explicit bool overrides
// and keeping loopback socks5 as explicit udp=true opt-in. Loopback profiles
// continue going through compileNode unchanged.
func compileRouterNode(n object, source string, mixed, controller int) (object, bool) {
	switch n.text("type") {
	case "socks5":
		v, given := n["udp"]
		if !given {
			return compileNode(n, source, mixed, controller)
		}
		allow, ok := v.(bool)
		if !ok || !allow {
			return nil, false
		}
		out, ok := compileNode(withoutKey(n, "udp"), source, mixed, controller)
		if !ok {
			return nil, false
		}
		out["udp"] = true
		return out, true
	case "ss", "trojan", "vless", "vmess":
		udp := true
		input := n
		if v, given := n["udp"]; given {
			allow, ok := v.(bool)
			if !ok {
				return nil, false
			}
			udp = allow
			input = withoutKey(n, "udp")
		}
		out, ok := compileNode(input, source, mixed, controller)
		if !ok {
			return nil, false
		}
		out["udp"] = udp
		return out, true
	case "anytls":
		out, ok := compileNode(n, source, mixed, controller)
		if !ok {
			return nil, false
		}
		if _, given := n["udp"]; !given {
			out["udp"] = true
		}
		return out, true
	default:
		return compileNode(n, source, mixed, controller)
	}
}

func withoutKey(n object, drop string) object {
	trimmed := make(object, len(n))
	for key, value := range n {
		if key != drop {
			trimmed[key] = value
		}
	}
	return trimmed
}
