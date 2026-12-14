package mihomo

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

const fixtureToken = "fixture-only-value"
const version = `{"meta":true,"version":"v1.19.35"}`
const groupList = `{"proxies":[
 {"name":"pool.private","type":"URLTest","all":["jp-private","west-private"],"now":"west-private"},
 {"name":"group.private","type":"Selector","all":["pool.private"],"now":"pool.private"},
 {"name":"second.private","type":"Fallback","all":["jp-private"],"now":"jp-private"}]}`
const sourceList = `{"providers":{
 "home.private":{"name":"home.private","type":"Proxy","vehicleType":"HTTP","proxies":[{"name":"jp-private","provider-name":"home.private"},{"name":"west-private","provider-name":"home.private"}],"testUrl":"https://secret.invalid/hidden","subscriptionInfo":{"Download":12345}},
 "other.private":{"name":"other.private","type":"Proxy","vehicleType":"File","proxies":[{"name":"jp-private","provider-name":"other.private"}]},
 "builtin":{"type":"Proxy","vehicleType":"Compatible","proxies":[{"name":"DIRECT"}]}}}`
const counters = `{"up":0,"down":123,"upTotal":9007199254740993,"downTotal":10000}`
const ruleList = `{"providers":{"rules.private":{"type":"Rule","ruleCount":128,"payload":["secret.invalid"]}}}`

func fixture(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Header.Get("Authorization") == "" {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"message":"Unauthorized"}`)
		return
	}
	switch r.URL.Path {
	case "/version":
		fmt.Fprint(w, version)
	case "/configs":
		fmt.Fprint(w, `{"mode":"rule","secret":"secret.invalid","external-controller":"192.0.2.1"}`)
	case "/providers/proxies":
		fmt.Fprint(w, sourceList)
	case "/group":
		fmt.Fprint(w, groupList)
	case "/providers/rules":
		fmt.Fprint(w, ruleList)
	case "/traffic":
		fmt.Fprintln(w, counters)
	default:
		http.NotFound(w, r)
	}
}

func local(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	client, err := New(port, fixtureToken)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestReadOnlyProjection(t *testing.T) {
	requests := make(chan string, 16)
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if r.Method != "GET" || r.URL.RawQuery != "" || r.Header.Get("Cookie") != "" || r.ContentLength != 0 || (auth != "Bearer "+fixtureToken && !(r.URL.Path == "/version" && auth == "")) {
			t.Error("unexpected request")
		}
		requests <- r.RequestURI
		fixture(w, r)
		if r.URL.Path == "/traffic" {
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}
	})
	s := client.Read(t.Context())
	want := []string{"/version", "/version", "/configs", "/group", "/providers/proxies", "/providers/rules", "/traffic"}
	var got []string
	for len(requests) > 0 {
		got = append(got, <-requests)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("routes %v", got)
	}
	if s.Controller.State != domain.Observed || *s.Controller.Value != "v1.19.35" || *s.Mode.Value != "rule" || s.AtMS <= 0 || s.BootID != "" || s.Source != "mihomo" {
		t.Fatal(s)
	}
	if s.Forwarding != domain.Unknown || s.Reachability != domain.Unknown || s.Privacy != domain.Unknown || s.MC2 != domain.Unknown || s.EffectiveExit != domain.Unknown {
		t.Fatal("inferred unobserved health or path")
	}
	if s.Traffic.State != domain.Observed || s.Traffic.Value.UploadBPS != 0 || s.Traffic.Value.DownloadBPS != 123 || s.Traffic.Value.UploadTotal != 9007199254740993 {
		t.Fatal(s.Traffic)
	}
	if s.Rules.State != domain.Observed || s.Rules.Value.Sets != 1 || s.Rules.Value.Entries != 128 {
		t.Fatal(s.Rules)
	}
	if s.Providers.State != domain.Observed || len(*s.Providers.Value) != 2 || s.Groups.State != domain.Observed || len(*s.Groups.Value) != 3 {
		t.Fatal(s)
	}
	g := map[string]domain.Group{}
	for _, group := range *s.Groups.Value {
		g[group.Kind] = group
	}
	if g["URLTest"].Members != 2 || g["URLTest"].Choice.State != domain.Observed || g["URLTest"].Choice.Value.ProviderID == "" || g["URLTest"].Choice.Value.NodeID == "" {
		t.Fatal(g)
	}
	if g["Selector"].Choice.Value.GroupID != g["URLTest"].ID || g["Fallback"].Choice.State != domain.Unknown || g["Fallback"].Choice.Value != nil {
		t.Fatal("nested or ambiguous choice", g)
	}
	matched := false
	for _, p := range *s.Providers.Value {
		if p.Nodes != nil && *p.Nodes == 2 && p.ID == g["URLTest"].Choice.Value.ProviderID {
			matched = true
		}
	}
	if !matched {
		t.Fatal("selected provider does not match source")
	}
	b, err := json.Marshal(s)
	if err != nil || !strings.Contains(string(b), `"9007199254740993"`) {
		t.Fatal("unsafe integer projection")
	}
	for _, raw := range []string{fixtureToken, "private", "secret.invalid", "192.0.2.1", "subscriptionInfo", ":12345"} {
		if strings.Contains(string(b), raw) {
			t.Error("raw input escaped")
		}
	}
}

func TestControllerBoundary(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		reason string
		calls  int
	}{
		{"open", 200, version, "unprotected", 1},
		{"blocked before authentication", 403, "", "denied", 1},
		{"redirect", 302, version, "redirect", 1},
		{"wrong service", 401, `{"message":"not the protocol"}`, "invalid", 1},
		{"denied", 403, "", "denied", 2},
		{"missing version", 200, "{}", "invalid", 2},
		{"wrong version", 200, `{"meta":true,"version":"v9.0.1"}`, "unsupported", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			c := local(t, func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				if n == 1 && tc.calls == 2 {
					fixture(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Location", "/unexpected")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			})
			s := c.Read(t.Context())
			if s.Controller.Reason != tc.reason || int(calls.Load()) != tc.calls || s.Traffic.Value != nil || s.Mode.Value != nil || s.Controller.Value != nil {
				t.Fatal(s, calls.Load())
			}
		})
	}
	for _, v := range []struct {
		p     int
		token string
	}{{0, fixtureToken}, {65536, fixtureToken}, {80, ""}, {80, "a\r\nbad"}, {80, " a"}, {80, strings.Repeat("a", 2049)}} {
		if c, err := New(v.p, v.token); err == nil || c != nil || strings.Contains(err.Error(), fixtureToken) {
			t.Error("accepted invalid settings or exposed secret")
		}
	}
}

func TestPartialEvidence(t *testing.T) {
	for _, data := range []string{"", "{}\n", counters, `{"up":0,"down":null,"upTotal":0,"downTotal":0}` + "\n", `{"up":-1,"down":0,"upTotal":0,"downTotal":0}` + "\n", strings.Repeat(" ", 4096) + counters + "\n", counters + " trailing\n"} {
		c := local(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/configs":
				fmt.Fprint(w, `{"mode":"other.private"}`)
			case "/group":
				fmt.Fprint(w, `{"proxies":[]}`)
			case "/providers/proxies":
				fmt.Fprint(w, `{"providers":{}}`)
			case "/providers/rules":
				w.WriteHeader(503)
				fmt.Fprint(w, "private")
			case "/traffic":
				fmt.Fprint(w, data)
			default:
				fixture(w, r)
			}
		})
		s := c.Read(t.Context())
		if s.Controller.State != domain.Observed || s.Groups.State != domain.Observed || len(*s.Groups.Value) != 0 || s.Providers.State != domain.Observed || s.Mode.State != domain.Unknown || s.Rules.State != domain.Unavailable || s.Traffic.State == domain.Observed || s.Traffic.Value != nil {
			t.Fatal(s)
		}
	}
}

func TestAbortPartialSnapshotOnLostAuthorization(t *testing.T) {
	var traffic atomic.Bool
	c := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/providers/rules" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/traffic" {
			traffic.Store(true)
		}
		fixture(w, r)
	})
	s := c.Read(t.Context())
	if traffic.Load() || s.Controller.Reason != "denied" || s.Mode.Value != nil || s.Providers.Value != nil || s.Groups.Value != nil || s.Traffic.Value != nil {
		t.Fatal(s)
	}
}

func TestMissingCollectionsAndLimits(t *testing.T) {
	c := local(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/configs":
			fmt.Fprint(w, `{"mode":"rule"}`+strings.Repeat(" ", 70000))
		case "/group":
			fmt.Fprint(w, `{"proxies":null}`)
		case "/providers/proxies":
			fmt.Fprint(w, `{"providers":{"x":{"type":"Proxy","vehicleType":"HTTP"}}}`)
		case "/providers/rules":
			fmt.Fprint(w, `{"providers":{"y":{"type":"Rule","ruleCount":-1}}}`)
		default:
			fixture(w, r)
		}
	})
	s := c.Read(t.Context())
	if s.Mode.Reason != "too_large" || s.Groups.State != domain.Unknown || s.Providers.Value != nil || s.Rules.Value != nil || s.Traffic.State != domain.Observed {
		t.Fatal(s)
	}
}

func TestDisconnectAndCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(fixture))
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	srv.Close()
	c, err := New(port, fixtureToken)
	if err != nil {
		t.Fatal(err)
	}
	s := c.Read(t.Context())
	if s.Controller.State != domain.Unavailable || s.Forwarding != domain.Unknown || s.Privacy != domain.Unknown {
		t.Fatal(s)
	}
	c = local(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if s = c.Read(ctx); s.Controller.Reason != "timeout" {
		t.Fatal(s)
	}
}

func TestSinglePeerForEachSnapshot(t *testing.T) {
	peers := make(chan string, 12)
	c := local(t, func(w http.ResponseWriter, r *http.Request) {
		peers <- r.RemoteAddr
		fixture(w, r)
	})
	s := c.Read(t.Context())
	if s.Traffic.State != domain.Observed {
		t.Fatal(s)
	}
	peer := <-peers
	for len(peers) > 0 {
		if <-peers != peer {
			t.Fatal("changed connection after controller challenge")
		}
	}

	var requests atomic.Int32
	c = local(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Connection", "close")
		fixture(w, r)
	})
	if f := c.Read(t.Context()); requests.Load() != 1 || f.Controller.State != domain.Unavailable || f.Traffic.Value != nil {
		t.Fatal("reconnected inside one snapshot", requests.Load(), f)
	}
}

func TestResponseBoundary(t *testing.T) {
	for _, bad := range []string{"huge-header", "not-json", "compressed", "trailing"} {
		t.Run(bad, func(t *testing.T) {
			var requests atomic.Int32
			c := local(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", "application/json")
				switch bad {
				case "huge-header":
					w.Header().Set("X-Noise", strings.Repeat("x", 20000))
				case "not-json":
					w.Header().Set("Content-Type", "text/html")
				case "compressed":
					w.Header().Set("Content-Encoding", "gzip")
				}
				w.WriteHeader(401)
				fmt.Fprint(w, `{"message":"Unauthorized"}`)
				if bad == "trailing" {
					fmt.Fprint(w, "{}")
				}
			})
			if f := c.Read(t.Context()); f.Controller.State == domain.Observed || requests.Load() != 1 {
				t.Fatal("accepted invalid challenge", requests.Load(), f)
			}
		})
	}
}

func TestStableGroupsAcrossMapOrder(t *testing.T) {
	c, err := New(1, fixtureToken)
	if err != nil {
		t.Fatal(err)
	}
	var data groupReply
	if err := json.Unmarshal([]byte(groupList), &data); err != nil {
		t.Fatal(err)
	}
	first := c.groups(data, nil)
	slices.Reverse(data.Proxies)
	next := c.groups(data, nil)
	for i, g := range *first.Value {
		if g.ID != (*next.Value)[i].ID {
			t.Fatal("group order drift")
		}
	}
}
