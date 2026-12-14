package mihomo

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

// Decode just the chain fields. A connection ID, destination or device must
// never become part of a Frame or a diagnostic.
type connection struct{ Chains, ProviderChains []string }
type connectionList struct {
	present bool
	rows    []connection
}

func (l *connectionList) UnmarshalJSON(b []byte) error {
	// 1.19.35 encodes an empty list as null. A missing field is not evidence of zero.
	l.present = true
	return json.Unmarshal(b, &l.rows)
}

func (c *Client) activity(ctx context.Context, providers proxyReply, inventoryOK bool) domain.Reading[domain.Activity] {
	x, why := c.connect(ctx)
	if why != "" {
		return missing[domain.Activity](why)
	}
	defer x.close()
	var r struct{ Connections connectionList }
	if why = x.get("/connections", true, 1<<20, &r); why != "" {
		return missing[domain.Activity](why)
	}
	if !r.Connections.present {
		return missing[domain.Activity]("invalid")
	}
	rows := r.Connections.rows
	if len(rows) > 4096 {
		return missing[domain.Activity]("too_large")
	}
	if !inventoryOK {
		providers = proxyReply{}
	}
	return domain.Known(c.countExits(rows, providers))
}

type pathKey struct{ source, node string }
type member struct {
	kind  string
	index int
}

func members(data proxyReply) map[pathKey]member {
	out := make(map[pathKey]member)
	for name, p := range data.Providers {
		source := name
		if p.VehicleType == "Compatible" {
			// Compatible groups repeat their members. Only default describes static nodes.
			if name != "default" {
				continue
			}
			source = ""
		}
		pos := 0
		for _, n := range p.Proxies {
			switch n.Type {
			case "Direct":
			case "Shadowsocks", "ShadowsocksR", "Snell", "Socks5", "Http", "Vmess", "Vless", "Trojan", "Hysteria", "Hysteria2", "WireGuard", "Tuic", "Ssh", "Mieru", "AnyTLS", "Sudoku", "Masque", "TrustTunnel", "ShadowQuic", "OpenVPN", "Tailscale", "ZeroTier", "EasyTier", "GostRelay":
				pos++
			default:
				continue
			}
			k := pathKey{source, n.Name}
			if _, dup := out[k]; dup || n.Provider != source {
				out[k] = member{}
				continue
			}
			out[k] = member{n.Type, pos}
		}
	}
	return out
}

func (c *Client) countExits(rows []connection, providers proxyReply) domain.Activity {
	result := domain.Activity{Total: len(rows), Nodes: []domain.ActiveNode{}}
	inventory := members(providers)
	counts := map[pathKey]int{}
	for _, r := range rows {
		if len(r.Chains) == 0 || len(r.Chains) != len(r.ProviderChains) || r.Chains[0] == "" {
			result.Unresolved++
			continue
		}
		// Mihomo Chain.Last is index 0. Later entries are wrappers, not selectors to resolve now.
		k := pathKey{r.ProviderChains[0], r.Chains[0]}
		switch inventory[k].kind {
		case "":
			result.Unresolved++
		case "Direct":
			result.Direct++
		default:
			counts[k]++
		}
	}
	for k, n := range counts {
		var owner string
		if k.source != "" {
			owner = c.id("provider", k.source)
		}
		result.Nodes = append(result.Nodes, domain.ActiveNode{ProviderID: owner, NodeID: c.id("node", owner, k.node), Index: inventory[k].index, Connections: n})
	}
	slices.SortFunc(result.Nodes, func(a, b domain.ActiveNode) int {
		if a.Connections != b.Connections {
			return b.Connections - a.Connections
		}
		return strings.Compare(a.NodeID, b.NodeID)
	})
	return result
}
