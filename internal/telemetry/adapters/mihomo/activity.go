package mihomo

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

type connection struct {
	Chains, ProviderChains  chain
	ID                      trackerUUID
	Start, Upload, Download json.RawMessage
}
type chain []string

func (c *chain) UnmarshalJSON(b []byte) error {
	// #10: an explicit "" identifies a configured node. JSON null is not "".
	*c = nil
	var links []*string
	if json.Unmarshal(b, &links) != nil {
		return nil
	}
	values := make(chain, len(links))
	for i, link := range links {
		if link == nil {
			return nil
		}
		values[i] = *link
	}
	*c = values
	return nil
}

type connectionList struct {
	present bool
	rows    []connection
	at      time.Time
}

func (l *connectionList) UnmarshalJSON(b []byte) error {
	// 1.19.35 encodes an empty list as null. A missing field is not evidence of zero.
	l.present = true
	if err := json.Unmarshal(b, &l.rows); err != nil {
		return err
	}
	l.at = time.Now()
	return nil
}

func (x *exchange) connections() (connectionList, string) {
	var r struct{ Connections connectionList }
	if why := x.get("/connections", true, 1<<20, &r); why != "" {
		return connectionList{}, why
	}
	if !r.Connections.present {
		return connectionList{}, "invalid"
	}
	if len(r.Connections.rows) > 4096 {
		return connectionList{}, "too_large"
	}
	return r.Connections, ""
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
			provider := ""
			if n.Provider != nil {
				provider = *n.Provider
			}
			if _, dup := out[k]; dup || provider != source {
				out[k] = member{}
				continue
			}
			out[k] = member{n.Type, pos}
		}
	}
	return out
}

func (c *Client) countExits(rows []connection, providers proxyReply, sample *counterSample) domain.Activity {
	result := domain.Activity{Total: len(rows), Nodes: []domain.ActiveNode{}}
	inventory := members(providers)
	nodes := map[pathKey]domain.ActiveNode{}
	var occurrences map[trackerUUID]int
	if sample != nil {
		occurrences = make(map[trackerUUID]int)
		for _, r := range rows {
			if r.ID != "" {
				occurrences[r.ID]++
			}
		}
	}
	for _, r := range rows {
		if len(r.Chains) == 0 || len(r.Chains) != len(r.ProviderChains) || r.Chains[0] == "" {
			result.Unresolved++
			result.UnresolvedReasons.IncompleteChain++
			continue
		}
		// Mihomo Chain.Last is index 0. Later entries are wrappers, not selectors to resolve now.
		k := pathKey{r.ProviderChains[0], r.Chains[0]}
		switch inventory[k].kind {
		case "":
			result.Unresolved++
			result.UnresolvedReasons.UnmatchedInventory++
		case "Direct":
			result.Direct++
		default:
			node := nodes[k]
			if node.Connections == 0 {
				if k.source != "" {
					node.ProviderID = c.id("provider", k.source)
				}
				node.NodeID = c.id("node", node.ProviderID, k.node)
				node.Index = inventory[k].index
			}
			node.Connections++
			nodes[k] = node
			if occurrences[r.ID] == 1 {
				if counter, ok := c.counter(r, node); ok {
					sample.records = append(sample.records, counter)
				}
			}
		}
	}
	for _, node := range nodes {
		result.Nodes = append(result.Nodes, node)
	}
	slices.SortFunc(result.Nodes, func(a, b domain.ActiveNode) int {
		if a.Connections != b.Connections {
			return b.Connections - a.Connections
		}
		return strings.Compare(a.NodeID, b.NodeID)
	})
	return result
}
