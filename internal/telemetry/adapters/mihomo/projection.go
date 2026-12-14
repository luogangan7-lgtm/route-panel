package mihomo

import (
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"slices"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

type proxyReply struct {
	Providers map[string]struct {
		Name, Type, VehicleType string
		Proxies                 []struct {
			Name, Type string
			Provider   string `json:"provider-name"`
		}
	}
}
type groupReply struct {
	Proxies []struct {
		Name, Type, Now string
		All             []string
	}
}
type ruleReply struct {
	Providers map[string]struct {
		Type      string
		RuleCount *int64
	}
}
type trafficReply struct{ Up, Down, UpTotal, DownTotal *int64 }

func (c *Client) id(parts ...string) string {
	b, _ := json.Marshal(parts)
	mac := hmac.New(sha256.New, c.salt[:])
	mac.Write(b)
	return hex.EncodeToString(mac.Sum(nil)[:12])
}

func (c *Client) providers(data proxyReply) (domain.Reading[[]domain.Provider], map[string]string) {
	if data.Providers == nil {
		return missing[[]domain.Provider]("invalid"), nil
	}
	out := make([]domain.Provider, 0, len(data.Providers))
	owners := make(map[string]string)
	complete := true
	for name, p := range data.Providers {
		if name == "" || p.Type != "Proxy" {
			return missing[[]domain.Provider]("invalid"), nil
		}
		if p.Proxies == nil {
			complete = false
		}
		id := ""
		switch p.VehicleType {
		case "Compatible":
		case "File", "HTTP", "Inline":
			if p.Name != name {
				return missing[[]domain.Provider]("invalid"), nil
			}
			id = c.id("provider", name)
			provider := domain.Provider{ID: id}
			if p.Proxies != nil {
				provider.Nodes = new(len(p.Proxies))
			}
			out = append(out, provider)
		default:
			if p.Proxies == nil {
				return missing[[]domain.Provider]("invalid"), nil
			}
			return missing[[]domain.Provider]("unsupported"), nil
		}
		for _, node := range p.Proxies {
			if node.Name == "" {
				return missing[[]domain.Provider]("invalid"), nil
			}
			if _, seen := owners[node.Name]; seen || node.Provider != name {
				owners[node.Name] = ""
			} else {
				owners[node.Name] = id
			}
		}
	}
	if !complete {
		// A missing list may repeat any visible node name, including a group's name.
		for name := range owners {
			owners[name] = ""
		}
	}
	slices.SortFunc(out, func(a, b domain.Provider) int { return cmp.Compare(a.ID, b.ID) })
	return domain.Known(out), owners
}

func (c *Client) groups(data groupReply, owners map[string]string) domain.Reading[[]domain.Group] {
	if data.Proxies == nil {
		return missing[[]domain.Group]("invalid")
	}
	ids := make(map[string]string, len(data.Proxies))
	for _, p := range data.Proxies {
		if p.Name == "" || ids[p.Name] != "" || p.All == nil || slices.Contains(p.All, "") {
			return missing[[]domain.Group]("invalid")
		}
		switch p.Type {
		case "Selector", "Fallback", "URLTest", "LoadBalance":
		default:
			return missing[[]domain.Group]("unsupported")
		}
		ids[p.Name] = c.id("group", p.Name)
	}
	out := make([]domain.Group, 0, len(ids))
	for _, p := range data.Proxies {
		selection := missing[domain.Choice]("unresolved")
		if p.Now != "" && p.Type != "LoadBalance" && p.Name != p.Now {
			count := 0
			for _, item := range p.All {
				if item == p.Now {
					count++
				}
			}
			owner, exists := owners[p.Now]
			child := ids[p.Now]
			switch {
			case count > 1 || exists && (owner == "" || child != ""):
				selection = missing[domain.Choice]("ambiguous")
			case count == 1 && child != "":
				selection = domain.Known(domain.Choice{GroupID: child})
			case count == 1 && owner != "":
				selection = domain.Known(domain.Choice{ProviderID: owner, NodeID: c.id("node", owner, p.Now)})
			}
		}
		out = append(out, domain.Group{ID: ids[p.Name], Kind: p.Type, Members: len(p.All), Choice: selection})
	}
	slices.SortFunc(out, func(a, b domain.Group) int { return cmp.Compare(a.ID, b.ID) })
	return domain.Known(out)
}

func (d ruleReply) stats() domain.Reading[domain.RuleStats] {
	if d.Providers == nil {
		return missing[domain.RuleStats]("invalid")
	}
	result := domain.RuleStats{Sets: len(d.Providers)}
	for name, r := range d.Providers {
		if name == "" || r.Type != "Rule" || r.RuleCount == nil || *r.RuleCount < 0 || uint64(*r.RuleCount) > math.MaxUint64-result.Entries {
			return missing[domain.RuleStats]("invalid")
		}
		result.Entries += uint64(*r.RuleCount)
	}
	return domain.Known(result)
}

func (d trafficReply) reading() domain.Reading[domain.Traffic] {
	for _, v := range []*int64{d.Up, d.Down, d.UpTotal, d.DownTotal} {
		if v == nil || *v < 0 {
			return missing[domain.Traffic]("invalid")
		}
	}
	return domain.Known(domain.Traffic{
		UploadBPS: uint64(*d.Up), DownloadBPS: uint64(*d.Down),
		UploadTotal: uint64(*d.UpTotal), DownloadTotal: uint64(*d.DownTotal),
	})
}
