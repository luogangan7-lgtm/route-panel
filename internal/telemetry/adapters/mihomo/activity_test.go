package mihomo

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

const activeInventory = `{"providers":{
 "src-a":{"name":"src-a","type":"Proxy","vehicleType":"HTTP","proxies":[{"name":"private-node","provider-name":"src-a","type":"Http"}]},
 "src-b":{"name":"src-b","type":"Proxy","vehicleType":"Inline","proxies":[{"name":"private-node","provider-name":"src-b","type":"Http"}]},
 "default":{"name":"default","type":"Proxy","vehicleType":"Compatible","proxies":[{"name":"DIRECT","type":"Direct"},{"name":"private-static","type":"Trojan"},{"name":"private-pool","type":"Selector"}]},
 "pool":{"type":"Proxy","vehicleType":"Compatible","proxies":[{"name":"private-static","type":"Trojan"}]}}}`

const activeRow = `{"connections":[{"chains":["private-node","private-pool"],"providerChains":["src-a",""]}]}`

func checkUnresolvedReasons(t *testing.T, a *domain.Activity, incomplete, unmatched int) {
	t.Helper()
	data, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct{ UnresolvedReasons json.RawMessage }
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	if a.Unresolved != incomplete+unmatched {
		t.Fatalf("unresolved = %d, want %d + %d", a.Unresolved, incomplete, unmatched)
	}
	if a.Unresolved == 0 {
		if wire.UnresolvedReasons != nil {
			t.Fatal("unexpected reasons without unknown exits")
		}
		return
	}
	var counts map[string]json.RawMessage
	if json.Unmarshal(wire.UnresolvedReasons, &counts) != nil || len(counts) != 2 ||
		string(counts["incompleteChain"]) != fmt.Sprint(incomplete) || string(counts["unmatchedInventory"]) != fmt.Sprint(unmatched) {
		t.Fatalf("unresolvedReasons = %s, want incompleteChain=%d unmatchedInventory=%d", wire.UnresolvedReasons, incomplete, unmatched)
	}
}

func activeFixture(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/connections":
		fmt.Fprint(w, activeRow)
	case "/providers/proxies":
		fmt.Fprint(w, activeInventory)
	default:
		fixture(w, r)
	}
}

func TestActiveIndependentReadings(t *testing.T) {
	for _, tc := range []struct {
		blocked                 string
		rate, count, identified bool
	}{
		{"/configs", true, true, true},
		{"/group", true, true, true},
		{"/providers/rules", true, true, true},
		{"/providers/proxies", true, true, false},
		{"/traffic", false, true, true},
		{"/connections", true, false, false},
	} {
		t.Run(tc.blocked, func(t *testing.T) {
			t.Parallel()
			var blocked atomic.Bool
			c := local(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tc.blocked {
					blocked.Store(true)
					<-r.Context().Done()
					return
				}
				activeFixture(w, r)
			})
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			s := c.ReadActive(ctx)
			if tc.blocked == "/connections" && (s.Providers.Value == nil || len(*s.Providers.Value) != 2) {
				t.Fatal("blocked connections erased independent provider inventory", s.Providers)
			}
			if !blocked.Load() || (s.Traffic.Value != nil) != tc.rate ||
				(s.Active != nil && s.Active.Value != nil) != tc.count ||
				(s.EffectiveExit == domain.Observed) != tc.identified {
				t.Fatalf("blocked %s: traffic=%v activity=%v effective=%v", tc.blocked, s.Traffic.State, s.Active, s.EffectiveExit)
			}
			if tc.count && (s.Active.Value.Total != 1 || tc.identified && len(s.Active.Value.Nodes) != 1 || !tc.identified && s.Active.Value.Unresolved != 1) {
				t.Fatal(s.Active.Value)
			}
			if tc.blocked == "/providers/proxies" {
				checkUnresolvedReasons(t, s.Active.Value, 0, 1)
			} else if tc.identified {
				checkUnresolvedReasons(t, s.Active.Value, 0, 0)
			}
		})
	}
}

func TestActiveDropsAllLanesOnDenial(t *testing.T) {
	for _, path := range []string{"/traffic", "/connections", "/providers/proxies", "/configs", "/group", "/providers/rules"} {
		t.Run(path, func(t *testing.T) {
			c := local(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == path {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				activeFixture(w, r)
			})
			s := c.ReadActive(t.Context())
			if s.Controller.Reason != "denied" || s.Traffic.Value != nil || s.Active != nil || s.Providers.Value != nil || s.Mode.Value != nil || s.EffectiveExit != domain.Unknown {
				t.Fatal("partial result on revoked authorization")
			}
		})
	}
}

func TestActiveRequiresEachVersion(t *testing.T) {
	for _, failAt := range []int32{2, 3} {
		t.Run(fmt.Sprintf("handshake-%d", failAt), func(t *testing.T) {
			var versions atomic.Int32
			healthy := make(chan string, 2)
			c := local(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/version":
					if r.Header.Get("Authorization") != "" && versions.Add(1) == failAt {
						// Let the other lane return valid data before this handshake fails.
						select {
						case path := <-healthy:
							t.Log("independent response", path)
						case <-r.Context().Done():
							t.Error("missing independent response")
							return
						}
						w.Header().Set("Content-Type", "application/json")
						fmt.Fprint(w, `{"meta":true}`)
						return
					}
				case "/traffic", "/connections":
					activeFixture(w, r)
					healthy <- r.URL.Path
					return
				}
				activeFixture(w, r)
			})
			s := c.ReadActive(t.Context())
			if versions.Load() != 3 || s.Controller.Reason != "invalid" || s.Active != nil ||
				s.Traffic.Value != nil || s.Providers.Value != nil || s.Mode.Value != nil {
				t.Fatalf("incomplete handshake kept a partial frame: controller=%s rate=%s activity=%t", s.Controller.State, s.Traffic.State, s.Active != nil)
			}
		})
	}
}

func TestProviderChainNeedsExplicitString(t *testing.T) {
	for _, invalid := range []string{"null", "false", "7", "{}"} {
		t.Run(invalid, func(t *testing.T) {
			c := local(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/connections" {
					activeFixture(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"connections":[
					{"chains":["private-static"],"providerChains":[""]},
					{"chains":["DIRECT"],"providerChains":[""]},
					{"chains":["private-static"],"providerChains":[%[1]s]},
					{"chains":["DIRECT"],"providerChains":[%[1]s]},
					{"chains":["private-node","private-pool"],"providerChains":["src-a",%[1]s]},
					{"chains":["private-node",%[1]s],"providerChains":["src-a",""]}
				]}`, invalid)
			})
			s := c.ReadActive(t.Context())
			if s.Active == nil || s.Active.Value == nil {
				t.Fatal("a bad link erased other connections")
			}
			a := s.Active.Value
			if a.Total != 6 || a.Direct != 1 || a.Unresolved != 4 || len(a.Nodes) != 1 || a.Nodes[0].ProviderID != "" || a.Nodes[0].Connections != 1 {
				t.Fatalf("misclassified connections: %+v", a)
			}
			checkUnresolvedReasons(t, a, 4, 0)
		})
	}
}

func TestOversizedGroupCannotEraseActiveOrTraffic(t *testing.T) {
	c := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/group" {
			activeFixture(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, strings.Repeat(" ", 300<<10))
	})
	s := c.ReadActive(t.Context())
	if s.Groups.Reason != "too_large" || s.Traffic.Value == nil || s.Traffic.Value.DownloadBPS != 123 || s.EffectiveExit != domain.Observed || s.Active == nil || s.Active.Value == nil || len(s.Active.Value.Nodes) != 1 {
		t.Fatal("independent measurements lost after transport closed", s)
	}
	if s := c.Read(t.Context()); s.Groups.Reason != "too_large" || s.Traffic.Value == nil || s.Traffic.Value.DownloadBPS != 123 || s.Active != nil {
		t.Fatal("ordinary snapshot lost its rate after transport limit", s.Traffic)
	}
}

func TestOversizedClosingGroupReauthenticatesForTrafficOnly(t *testing.T) {
	for _, denied := range []bool{false, true} {
		t.Run(fmt.Sprintf("denied=%v", denied), func(t *testing.T) {
			var challenges, traffic atomic.Int32
			c := local(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/group":
					w.Header().Set("Content-Type", "application/json")
					w.Header().Set("Connection", "close")
					fmt.Fprint(w, strings.Repeat(" ", (256<<10)+1))
					return
				case "/version":
					if r.Header.Get("Authorization") == "" {
						challenges.Add(1)
					} else if challenges.Load() == 2 && denied {
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
				case "/traffic":
					traffic.Add(1)
				case "/configs":
					if challenges.Load() != 1 {
						t.Error("repeated an earlier endpoint")
					}
				default:
					t.Error("unexpected request after the group closed")
				}
				fixture(w, r)
			})
			s := c.Read(t.Context())
			if challenges.Load() != 2 {
				t.Fatalf("expected one fresh challenge, total %d", challenges.Load())
			}
			if denied {
				if traffic.Load() != 0 || s.Controller.Reason != "denied" || s.Mode.Value != nil || s.Traffic.Value != nil {
					t.Fatal("denial did not discard the whole snapshot")
				}
			} else if traffic.Load() != 1 || s.Groups.Reason != "too_large" || s.Traffic.Value == nil || s.Traffic.Value.DownloadBPS != 123 {
				t.Fatal("independent rate lost after oversized response with Connection: close")
			}
		})
	}
}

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
	checkUnresolvedReasons(t, x, 3, 2)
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
		{"clipped", "{\"connections\":[]" + strings.Repeat(" ", (1<<20)+(32<<10)) + "}", 200, domain.Unavailable},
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
			if s.Providers.Value == nil || len(*s.Providers.Value) != 2 {
				t.Fatal("connection failure erased independent provider inventory", s.Providers)
			}
			if tc.state == domain.Observed && (s.Active.Value.Total != 0 || s.Active.Value.Nodes == nil) {
				t.Fatal("empty vs missing")
			}
		})
	}
}
