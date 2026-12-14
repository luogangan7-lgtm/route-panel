package mihomo

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

const activeInventory = `{"providers":{
 "src-a":{"name":"src-a","type":"Proxy","vehicleType":"HTTP","proxies":[{"name":"private-node","provider-name":"src-a","type":"Http"}]},
 "src-b":{"name":"src-b","type":"Proxy","vehicleType":"Inline","proxies":[{"name":"private-node","provider-name":"src-b","type":"Http"}]},
 "default":{"name":"default","type":"Proxy","vehicleType":"Compatible","proxies":[{"name":"DIRECT","type":"Direct"},{"name":"private-static","type":"Trojan"},{"name":"private-pool","type":"Selector"}]},
 "pool":{"type":"Proxy","vehicleType":"Compatible","proxies":[{"name":"private-static","type":"Trojan"}]}}}`

func TestActiveConnectionsBySource(t *testing.T) {
	const rows = `{"connections":[
 {"chains":["private-node","private-pool","outer"],"providerChains":["src-a","",""],"metadata":{"host":"sensitive.invalid","sourceIP":"192.0.2.11"},"id":"connection-private"},
 {"chains":["private-node"],"providerChains":["src-a"]},
 {"chains":["private-node"],"providerChains":["src-b"]},
 {"chains":["private-static"],"providerChains":[""]},
 {"chains":["DIRECT"],"providerChains":[""]},
 {"chains":["private-node"]},
 {"chains":["private-pool"],"providerChains":[""]},
 {"chains":["private-node","wrong"],"providerChains":["src-b"]},
 {"chains":["absent"],"providerChains":["src-a"]},
 {"chains":[],"providerChains":[]}
 ]}`
	var calls atomic.Int32
	c := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.RawQuery != "" {
			t.Error("unexpected operation")
		}
		if r.Header.Get("Authorization") == "" {
			fixture(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/connections":
			calls.Add(1)
			fmt.Fprint(w, rows)
		case "/providers/proxies":
			fmt.Fprint(w, activeInventory)
		default:
			fixture(w, r)
		}
	})
	s := c.ReadActive(t.Context())
	if s.Traffic.State != domain.Observed || s.Active == nil || s.Active.State != domain.Observed || s.EffectiveExit != domain.Observed {
		t.Fatal("missing evidence")
	}
	x := s.Active.Value
	if x.Total != 10 || x.Direct != 1 || x.Unresolved != 5 || len(x.Nodes) != 3 {
		t.Fatal(x)
	}
	var a, b, static bool
	for _, n := range x.Nodes {
		if len(n.NodeID) != 24 || n.Index != 1 {
			t.Fatal(n)
		}
		switch n.ProviderID {
		case c.id("provider", "src-a"):
			a = n.Connections == 2 && n.NodeID == c.id("node", n.ProviderID, "private-node")
		case c.id("provider", "src-b"):
			b = n.Connections == 1 && n.NodeID == c.id("node", n.ProviderID, "private-node")
		case "":
			static = n.Connections == 1
		}
	}
	if !a || !b || !static {
		t.Fatal("merged two providers or invented a provider for static nodes")
	}
	data, _ := json.Marshal(s)
	for _, word := range []string{"sensitive", "192.0.2", "private", "src-a", "src-b", "metadata", fixtureToken, "chains"} {
		if strings.Contains(string(data), word) {
			t.Fatal("unprojected data")
		}
	}
	if s := c.Read(t.Context()); s.Active != nil || calls.Load() != 1 {
		t.Fatal("default sampling must not read connections")
	}
}

func TestConnectionFailureIndependentOfTraffic(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		state      domain.State
	}{
		{"empty", "{\"connections\":null}", 200, domain.Observed},
		{"array", "{\"connections\":[]}", 200, domain.Observed},
		{"missing", "{}", 200, domain.Unknown},
		{"incomplete", "{", 200, domain.Unknown},
		{"oversize", strings.Repeat("x", (1<<20)+1), 200, domain.Unavailable},
		{"gone", "", 503, domain.Unavailable},
		{"denied", "", 401, domain.Unavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := local(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/connections" {
					fixture(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			})
			s := c.ReadActive(t.Context())
			if tc.status == 401 {
				if s.Controller.Reason != "denied" || s.Traffic.Value != nil || s.Active != nil {
					t.Fatal("data survived denial")
				}
				return
			}
			if s.Active == nil || s.Active.State != tc.state || s.Traffic.State != domain.Observed || s.EffectiveExit != domain.Unknown {
				t.Fatal(s)
			}
			if tc.state == domain.Observed && (s.Active.Value.Total != 0 || s.Active.Value.Nodes == nil) {
				t.Fatal("empty vs missing")
			}
		})
	}
}
