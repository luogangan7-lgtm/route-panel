//go:build routepanel_router

package coreconfig

// compileRouterNode keeps the shared version-1 compiler unchanged and adds the
// router-mode-only UDP opt-in for explicit loopback SOCKS5 nodes. Mihomo
// defaults SOCKS5 nodes to UDP off, so router mode cannot forward LAN UDP
// through them without this flag. Loopback profiles and other node types keep
// rejecting the field because they still go through compileNode unchanged.
func compileRouterNode(n object, source string, mixed, controller int) (object, bool) {
	v, given := n["udp"]
	if !given || n.text("type") != "socks5" {
		return compileNode(n, source, mixed, controller)
	}
	allow, ok := v.(bool)
	if !ok || !allow {
		return nil, false
	}
	trimmed := object{}
	for key, value := range n {
		if key != "udp" {
			trimmed[key] = value
		}
	}
	out, ok := compileNode(trimmed, source, mixed, controller)
	if !ok {
		return nil, false
	}
	out["udp"] = true
	return out, true
}
