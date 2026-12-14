package mihomo

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

func TestPartialProviderInventory(t *testing.T) {
	const inventory = `{"providers":{
		"a":{"type":"Proxy","vehicleType":"HTTP","name":"a","proxies":[{"name":"shared","provider-name":"a","type":"Http"},{"name":"unique","provider-name":"a","type":"Http"}]},
		"b":{"type":"Proxy","vehicleType":"File","name":"b","proxies":[{"name":"shared","provider-name":"b","type":"Http"}]},
		"empty":{"type":"Proxy","vehicleType":"Inline","name":"empty","proxies":[]},
		"missing":{"type":"Proxy","vehicleType":"HTTP","name":"missing"},
		"null":{"type":"Proxy","vehicleType":"File","name":"null","proxies":null},
		"default":{"type":"Proxy","vehicleType":"Compatible","proxies":[{"name":"DIRECT","type":"Direct"}]}
	}}`
	c := local(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/providers/proxies":
			fmt.Fprint(w, inventory)
		case "/group":
			fmt.Fprint(w, `{"proxies":[
				{"name":"pool","type":"Selector","now":"unique","all":["unique"]},
				{"name":"parent","type":"Selector","now":"pool","all":["pool"]}
			]}`)
		case "/connections":
			fmt.Fprint(w, `{"connections":[
				{"chains":["shared"],"providerChains":["a"]},
				{"chains":["shared"],"providerChains":["b"]},
				{"chains":["shared"],"providerChains":["missing"]},
				{"chains":["shared"],"providerChains":["null"]},
				{"chains":["DIRECT"],"providerChains":[""]}
			]}`)
		default:
			fixture(w, r)
		}
	})
	s := c.ReadActive(t.Context())
	if s.Providers.State != domain.Observed || s.Providers.Value == nil {
		t.Fatalf("valid provider identities lost: %v", s.Providers)
	}
	wantCounts := map[string]string{
		c.id("provider", "a"): "2", c.id("provider", "b"): "1", c.id("provider", "empty"): "0",
		c.id("provider", "missing"): "null", c.id("provider", "null"): "null",
	}
	if len(*s.Providers.Value) != len(wantCounts) {
		t.Fatalf("provider count = %d, want %d", len(*s.Providers.Value), len(wantCounts))
	}
	for _, p := range *s.Providers.Value {
		b, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		var wire struct {
			Nodes json.RawMessage `json:"reportedNodes"`
		}
		if err := json.Unmarshal(b, &wire); err != nil {
			t.Fatal(err)
		}
		if want, ok := wantCounts[p.ID]; !ok || string(wire.Nodes) != want {
			t.Fatalf("unexpected provider %s, reportedNodes = %s", p.ID, wire.Nodes)
		}
		delete(wantCounts, p.ID)
	}
	if s.Groups.Value == nil || len(*s.Groups.Value) != 2 {
		t.Fatal(s.Groups)
	}
	for _, group := range *s.Groups.Value {
		if choice := group.Choice; choice.State != domain.Unknown || choice.Value != nil {
			t.Fatalf("selection guessed from incomplete inventory: %v", choice)
		}
	}
	if s.Active == nil || s.Active.State != domain.Observed || s.Active.Value == nil {
		t.Fatal(s.Active)
	}
	active := s.Active.Value
	if active.Total != 5 || active.Unresolved != 2 || active.Direct != 1 || len(active.Nodes) != 2 {
		t.Fatalf("unexpected activity: %+v", active)
	}
	checkUnresolvedReasons(t, active, 0, 2)
	got := map[string]domain.ActiveNode{}
	for _, n := range active.Nodes {
		got[n.ProviderID] = n
	}
	for _, source := range []string{"a", "b"} {
		id := c.id("provider", source)
		want := domain.ActiveNode{ProviderID: id, NodeID: c.id("node", id, "shared"), Index: 1, Connections: 1}
		if got[id] != want {
			t.Fatalf("source %s got %+v, want %+v", source, got[id], want)
		}
	}
}

func TestIncompleteCompatibleAndInvalidProviders(t *testing.T) {
	for _, tc := range []struct {
		name, provider, reason string
	}{
		{"compatible", `{"type":"Proxy","vehicleType":"Compatible","proxies":null}`, ""},
		{"wrong name", `{"name":"different","type":"Proxy","vehicleType":"Inline","proxies":null}`, "invalid"},
		{"wrong type", `{"name":"extra","type":"Rule","vehicleType":"File","proxies":null}`, "invalid"},
		{"unsupported vehicle", `{"name":"extra","type":"Proxy","vehicleType":"other","proxies":[]}`, "unsupported"},
		{"unsupported without inventory", `{"name":"extra","type":"Proxy","vehicleType":"other","proxies":null}`, "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var data proxyReply
			err := json.Unmarshal([]byte(`{"providers":{"ok":{"name":"ok","type":"Proxy","vehicleType":"HTTP","proxies":[{"name":"n","provider-name":"ok"}]},"extra":`+tc.provider+`}}`), &data)
			if err != nil {
				t.Fatal(err)
			}
			c := &Client{}
			s, owners := c.providers(data)
			if tc.reason != "" {
				if s.State != domain.Unknown || s.Reason != tc.reason || s.Value != nil || owners != nil {
					t.Fatalf("invalid provider accepted: %v", s)
				}
				return
			}
			if s.State != domain.Observed || s.Value == nil || len(*s.Value) != 1 || (*s.Value)[0].ID != c.id("provider", "ok") || owners["n"] != "" {
				t.Fatalf("incomplete compatible inventory: %v, owners %v", s, owners)
			}
		})
	}
}
