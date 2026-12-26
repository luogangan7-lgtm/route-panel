package mihomo

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

const centerSentinel = "https://secret.invalid/hidden"
const centerNode = "jp-private"
const centerOther = "west-private"
const centerPassword = "secret.invalid-placeholder"

func centerFixture(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"message":"Unauthorized"}`)
		return
	}
	switch r.URL.Path {
	case "/version":
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, version)
	case "/configs":
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"mode":"rule","secret":%q,"external-controller":"192.0.2.1","url":%q}`, "secret.invalid", centerSentinel)
	case "/providers/proxies":
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"providers":{
			"src:home":{"name":"src:home","type":"Proxy","vehicleType":"HTTP","updatedAt":"2026-12-16T00:00:00Z","testUrl":%q,"subscriptionInfo":{"Upload":1,"Download":2},"proxies":[
				{"name":%q,"type":"ss","password":%q,"server":"192.0.2.9","extra":{"%s":{"alive":true}},"history":[{"time":"2026-12-16T00:00:01Z","delay":120}]},
				{"name":%q,"type":"ss","password":%q,"history":[{"time":"2026-12-16T00:00:02Z","delay":0}]}
			]},
			"src:feed":{"name":"src:feed","type":"Proxy","vehicleType":"Inline","proxies":null},
			"builtin":{"name":"builtin","type":"Proxy","vehicleType":"Compatible","proxies":[{"name":"DIRECT","type":"Direct"}]}
		}}`, centerSentinel, centerNode, centerPassword, centerSentinel, centerOther, centerPassword)
	case "/group":
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"proxies":[
			{"name":"manual","type":"Selector","now":%q,"all":[%q,%q,"DIRECT"]},
			{"name":"auto","type":"URLTest","now":%q,"all":[%q,%q]},
			{"name":"ENTRY","type":"Selector","now":"auto","all":["auto","manual","DIRECT"]},
			{"name":"pool:src:home","type":"Selector","now":%q,"all":[%q]}
		]}`, centerNode, centerNode, centerOther, centerOther, centerNode, centerOther, centerNode, centerNode)
	case "/traffic":
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintln(w, `{"up":10,"down":20,"upTotal":1,"downTotal":2}`)
	case "/connections":
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"downloadTotal":1,"uploadTotal":2,"connections":[{"metadata":{"host":%q,"destinationIP":"203.0.113.5"},"chains":[%q]},{"id":"2"}]}`, centerSentinel, centerNode)
	default:
		http.NotFound(w, r)
	}
}

func assertPrivate(t *testing.T, label string, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, needle := range []string{centerSentinel, centerNode, centerOther, centerPassword, "secret.invalid", "192.0.2.1", "203.0.113", "password", "gstatic", fixtureToken} {
		if strings.Contains(text, needle) {
			t.Fatalf("%s leaked %s in %s", label, needle, text)
		}
	}
}

func TestCenterRead(t *testing.T) {
	client := local(t, centerFixture)
	got := client.Center(t.Context())
	assertPrivate(t, "status", got)
	if got.State != domain.Observed || got.Version != "v1.19.35" || got.Mode == nil || got.Mode.Value != "rule" {
		t.Fatalf("mode %#v", got.Mode)
	}
	if got.Traffic == nil || got.Traffic.UploadBPS != 10 || got.Traffic.DownloadBPS != 20 {
		t.Fatalf("traffic %#v", got.Traffic)
	}
	if got.Connections == nil || got.Connections.Total == nil || *got.Connections.Total != 2 {
		t.Fatalf("connections %#v", got.Connections)
	}
	if got.Exit == nil || got.Exit.State != domain.Observed || got.Exit.Kind != "node" || got.Exit.Now != "home:1" || got.Exit.Group != "auto" {
		t.Fatalf("exit %#v", got.Exit)
	}
	var home, feed *domain.CenterProvider
	for i := range got.Providers.Items {
		switch got.Providers.Items[i].ID {
		case "home":
			home = &got.Providers.Items[i]
		case "feed":
			feed = &got.Providers.Items[i]
		}
	}
	if home == nil || home.Status != "ready" || home.Vehicle != "HTTP" || home.Nodes == nil || *home.Nodes != 2 || home.UpdatedMS != time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("home %#v", home)
	}
	if home.Health[0].ID != "home:0" || home.Health[0].DelayMS == nil || *home.Health[0].DelayMS != 120 || home.Health[0].CheckedMS == 0 {
		t.Fatalf("health %#v", home.Health)
	}
	if home.Health[1].ID != "home:1" || home.Health[1].DelayMS != nil {
		t.Fatalf("zero delay must stay unknown %#v", home.Health[1])
	}
	if feed == nil || feed.Status != "missing" || feed.Nodes != nil || feed.Health != nil {
		t.Fatalf("missing provider %#v", feed)
	}
	var entry domain.CenterGroup
	for _, g := range got.Groups.Items {
		if g.ID == "ENTRY" {
			entry = g
		}
		if strings.Contains(g.ID, "pool") || strings.Contains(g.ID, ":") {
			t.Fatalf("internal group published %s", g.ID)
		}
	}
	if entry.Now != "auto" || entry.NowState != domain.Observed || entry.Kind != "Selector" || entry.Members != 3 {
		t.Fatalf("entry %#v", entry)
	}
}

func TestCenterPartialAndClosed(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		client := local(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/providers/proxies" {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"providers":null,"testUrl":"`+centerSentinel+`"}`)
				return
			}
			if r.URL.Path == "/connections" {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{}`)
				return
			}
			centerFixture(w, r)
		})
		got := client.Center(t.Context())
		assertPrivate(t, "missing", got)
		if got.State != domain.Observed || got.Mode.Value != "rule" || got.Providers.State != domain.Unknown || got.Providers.Reason != "invalid" {
			t.Fatalf("providers %#v mode %#v", got.Providers, got.Mode)
		}
		if got.Connections.State == domain.Observed || got.Connections.Total != nil {
			t.Fatalf("missing connections became zero %#v", got.Connections)
		}
	})
	t.Run("null connections", func(t *testing.T) {
		client := local(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/connections" {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"connections":null}`)
				return
			}
			centerFixture(w, r)
		})
		got := client.Center(t.Context())
		if got.Connections == nil || got.Connections.Total == nil || *got.Connections.Total != 0 || got.Connections.State != domain.Observed {
			t.Fatalf("null list %#v", got.Connections)
		}
	})
	t.Run("http", func(t *testing.T) {
		client := local(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/connections" {
				w.Header().Set("Content-Type", "application/json")
				http.Error(w, centerSentinel, http.StatusInternalServerError)
				return
			}
			centerFixture(w, r)
		})
		got := client.Center(t.Context())
		assertPrivate(t, "http", got)
		if got.State != domain.Observed || got.Connections.Reason != "http_status" || got.Mode.Value != "rule" {
			t.Fatalf("partial http %#v", got.Connections)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		client := local(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/configs" && r.Header.Get("Authorization") != "" {
				<-r.Context().Done()
				return
			}
			centerFixture(w, r)
		})
		ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
		defer cancel()
		got := client.Center(ctx)
		assertPrivate(t, "timeout", got)
		if got.Version != "v1.19.35" || got.Mode == nil || got.Mode.State != domain.Unavailable || got.Mode.Reason != "timeout" || got.Mode.Value != "" {
			t.Fatalf("timeout looked successful %#v", got.Mode)
		}
		if got.Providers != nil && got.Providers.State == domain.Observed {
			t.Fatal("timed out provider list was observed")
		}
	})
	t.Run("too large", func(t *testing.T) {
		client := local(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/providers/proxies" && r.Header.Get("Authorization") != "" {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"providers":{"src:home":{"name":"src:home","type":"Proxy","vehicleType":"HTTP","leak":"`+centerSentinel+`","pad":"`)
				fmt.Fprint(w, strings.Repeat("x", 512<<10))
				fmt.Fprint(w, `"}}}`)
				return
			}
			centerFixture(w, r)
		})
		got := client.Center(t.Context())
		assertPrivate(t, "limit", got)
		if got.State != domain.Observed || got.Providers == nil || got.Providers.Reason != "too_large" || got.Providers.Items != nil {
			t.Fatalf("oversize %#v", got.Providers)
		}
	})
	t.Run("unsupported mode", func(t *testing.T) {
		client := local(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/configs" && r.Header.Get("Authorization") != "" {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"mode":"tun","secret":"secret.invalid"}`)
				return
			}
			centerFixture(w, r)
		})
		got := client.Center(t.Context())
		if got.Mode.State != domain.Unknown || got.Mode.Value != "" || got.Mode.Reason != "unsupported" {
			t.Fatalf("mode %#v", got.Mode)
		}
	})
}

func TestCenterActions(t *testing.T) {
	var mu sync.Mutex
	var hits []string
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, r.Method+" "+r.RequestURI)
		mu.Unlock()
		if r.URL.Path == "/traffic" && r.Header.Get("Authorization") != "" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"up":100,"down":26000,"upTotal":500,"downTotal":1000}`+"\n"+`{"up":100,"down":25000,"upTotal":600,"downTotal":26000}`+"\n")
			return
		}
		if r.URL.Path == "/proxies/jp-private/delay" {
			if r.URL.Query().Get("url") != centerProbe || r.URL.Query().Get("timeout") != "1500" {
				t.Errorf("probe %s", r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"delay":42,"url":%q,"name":%q}`, centerSentinel, centerNode)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/healthcheck") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodDelete && r.URL.Path == "/connections" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodPut {
			body, _ := io.ReadAll(io.LimitReader(r.Body, 2048))
			mu.Lock()
			hits = append(hits, "body:"+string(body))
			mu.Unlock()
			if strings.Contains(string(body), centerSentinel) {
				t.Error("action forwarded a URL")
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		centerFixture(w, r)
	})
	saved := memo(client)
	var tick int64
	base := time.Unix(1_700_000_000, 0)
	saved.now = func() time.Time {
		tick++
		return base.Add(time.Duration(tick) * time.Second)
	}
	measured := client.CenterAct(t.Context(), domain.CenterOp{Kind: "measure"})
	assertPrivate(t, "measure", measured)
	if measured.Code != "ok" || measured.Measure == nil {
		t.Fatal(measured)
	}
	m := measured.Measure
	if m.State != domain.Observed || m.DownloadBPS != 25000 || m.Bytes != 25000 || m.Millis != 1000 || m.Source != "controller" || m.AtMS != base.Add(4*time.Second).UnixMilli() || m.DelayMS == nil || *m.DelayMS != 120 {
		t.Fatalf("measure %#v", m)
	}
	mu.Lock()
	if len(hits) == 0 {
		t.Fatal("measure read nothing")
	}
	for _, hit := range hits {
		switch hit {
		case "GET /version", "GET /configs", "GET /providers/proxies", "GET /group", "GET /traffic", "GET /connections":
		default:
			t.Fatalf("measure touched %q", hit)
		}
	}
	before := len(hits)
	mu.Unlock()
	if res := client.CenterAct(t.Context(), domain.CenterOp{Kind: "delay", Node: centerSentinel}); res.Code != "rejected" {
		t.Fatal(res)
	}
	mu.Lock()
	if len(hits) != before {
		t.Fatal("invalid label dialed", hits)
	}
	mu.Unlock()
	delay := client.CenterAct(t.Context(), domain.CenterOp{Kind: "delay", Node: "home:0"})
	assertPrivate(t, "delay", delay)
	if delay.Code != "ok" || delay.DelayMS == nil || *delay.DelayMS != 42 {
		t.Fatalf("delay %#v", delay)
	}
	if res := client.CenterAct(t.Context(), domain.CenterOp{Kind: "delay", Provider: "home"}); res.Code != "ok" {
		t.Fatal(res)
	}
	if res := client.CenterAct(t.Context(), domain.CenterOp{Kind: "refresh", Provider: "home"}); res.Code != "ok" {
		t.Fatal(res)
	}
	slow := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/providers/proxies/") {
			time.Sleep(3 * time.Second)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		centerFixture(w, r)
	})
	if res := slow.CenterAct(t.Context(), domain.CenterOp{Kind: "refresh", Provider: "home"}); res.Code != "ok" {
		t.Fatalf("subscription refresh must outlast the short action budget %#v", res)
	}
	if res := client.CenterAct(t.Context(), domain.CenterOp{Kind: "refresh", Provider: "feed"}); res.Code != "rejected" {
		t.Fatal("inline refresh", res)
	}
	if res := client.CenterAct(t.Context(), domain.CenterOp{Kind: "select", Group: "manual", Node: "home:0"}); res.Code != "ok" {
		t.Fatal(res)
	}
	if res := client.CenterAct(t.Context(), domain.CenterOp{Kind: "select", Group: "ENTRY", Node: "nope"}); res.Code != "rejected" {
		t.Fatal(res)
	}
	if res := client.CenterAct(t.Context(), domain.CenterOp{Kind: "auto", Group: "ENTRY"}); res.Code != "ok" {
		t.Fatal(res)
	}
	if res := client.CenterAct(t.Context(), domain.CenterOp{Kind: "auto", Group: "manual"}); res.Code != "rejected" {
		t.Fatal("manual has no single automatic member", res)
	}
	mu.Lock()
	defer mu.Unlock()
	joined := strings.Join(hits, "\n")
	if !strings.Contains(joined, "GET /proxies/jp-private/delay?") || !strings.Contains(joined, "GET /providers/proxies/src:home/healthcheck") || !strings.Contains(joined, "PUT /providers/proxies/src:home") {
		t.Fatal(joined)
	}
	if !strings.Contains(joined, `"name":"auto"`) || !strings.Contains(joined, `"name":"`+centerNode+`"`) {
		t.Fatal("select target", joined)
	}
	if strings.Contains(joined, "PUT /proxies/"+centerSentinel) {
		t.Fatal("unlisted target was sent")
	}
	if !strings.Contains(joined, "DELETE /connections") {
		t.Fatalf("switch did not flush connections: %s", joined)
	}
}

func TestCenterSwitchFlushesConnections(t *testing.T) {
	t.Run("select and auto flush on keep-alive", func(t *testing.T) {
		var mu sync.Mutex
		var ops []string
		client := local(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "" && (r.Method == http.MethodPut || r.Method == http.MethodDelete) {
				mu.Lock()
				ops = append(ops, r.Method+" "+r.URL.Path)
				mu.Unlock()
				w.WriteHeader(http.StatusNoContent)
				return
			}
			centerFixture(w, r)
		})
		if res := client.CenterAct(t.Context(), domain.CenterOp{Kind: "select", Group: "manual", Node: "home:0"}); res.Code != "ok" {
			t.Fatalf("select failed: %#v", res)
		}
		if res := client.CenterAct(t.Context(), domain.CenterOp{Kind: "auto", Group: "ENTRY"}); res.Code != "ok" {
			t.Fatalf("auto failed: %#v", res)
		}
		mu.Lock()
		defer mu.Unlock()
		want := []string{"PUT /proxies/manual", "DELETE /connections", "PUT /proxies/ENTRY", "DELETE /connections"}
		if strings.Join(ops, ",") != strings.Join(want, ",") {
			t.Fatalf("ops = %v, want %v", ops, want)
		}
	})
	t.Run("flush opens fresh connection when PUT closes keep-alive", func(t *testing.T) {
		var mu sync.Mutex
		var ops []string
		client := local(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "" && r.Method == http.MethodPut {
				mu.Lock()
				ops = append(ops, r.Method+" "+r.URL.Path)
				mu.Unlock()
				w.Header().Set("Connection", "close")
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if r.Header.Get("Authorization") != "" && r.Method == http.MethodDelete && r.URL.Path == "/connections" {
				mu.Lock()
				ops = append(ops, r.Method+" "+r.URL.Path)
				mu.Unlock()
				w.WriteHeader(http.StatusNoContent)
				return
			}
			centerFixture(w, r)
		})
		if res := client.CenterAct(t.Context(), domain.CenterOp{Kind: "select", Group: "manual", Node: "home:0"}); res.Code != "ok" {
			t.Fatalf("select with closed keep-alive failed: %#v", res)
		}
		mu.Lock()
		defer mu.Unlock()
		want := []string{"PUT /proxies/manual", "DELETE /connections"}
		if strings.Join(ops, ",") != strings.Join(want, ",") {
			t.Fatalf("ops = %v, want %v", ops, want)
		}
	})
	t.Run("transient DELETE failure keeps switch ok", func(t *testing.T) {
		var flushed bool
		client := local(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "" && r.Method == http.MethodPut {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if r.Header.Get("Authorization") != "" && r.Method == http.MethodDelete && r.URL.Path == "/connections" {
				flushed = true
				http.Error(w, "busy", http.StatusInternalServerError)
				return
			}
			centerFixture(w, r)
		})
		if res := client.CenterAct(t.Context(), domain.CenterOp{Kind: "select", Group: "manual", Node: "home:0"}); res.Code != "ok" {
			t.Fatalf("switch should stay ok after PUT succeeded: %#v", res)
		}
		if !flushed {
			t.Fatal("DELETE /connections was not attempted")
		}
	})
	t.Run("failed PUT does not flush connections", func(t *testing.T) {
		var flushed bool
		client := local(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "" && r.Method == http.MethodPut {
				http.Error(w, "bad", http.StatusInternalServerError)
				return
			}
			if r.Method == http.MethodDelete {
				flushed = true
				w.WriteHeader(http.StatusNoContent)
				return
			}
			centerFixture(w, r)
		})
		if res := client.CenterAct(t.Context(), domain.CenterOp{Kind: "select", Group: "manual", Node: "home:0"}); res.Code != "http_status" {
			t.Fatalf("failed PUT got %#v", res)
		}
		if flushed {
			t.Fatal("DELETE /connections fired despite failed PUT")
		}
	})
}

func TestCenterAutoMultipleURLTestMembers(t *testing.T) {
	var mu sync.Mutex
	var ops []string
	var putBody string
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			centerFixture(w, r)
			return
		}
		if r.Method == http.MethodPut {
			body, _ := io.ReadAll(io.LimitReader(r.Body, 2048))
			mu.Lock()
			ops = append(ops, r.Method+" "+r.URL.Path)
			putBody = string(body)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodDelete {
			mu.Lock()
			ops = append(ops, r.Method+" "+r.URL.Path)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path == "/group" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"proxies":[
				{"name":"entry","type":"Selector","now":"pool","all":["auto-share","auto","pool"]},
				{"name":"auto-share","type":"URLTest","now":%q,"all":[%q]},
				{"name":"auto","type":"URLTest","now":%q,"all":[%q,%q]},
				{"name":"pool","type":"Selector","now":%q,"all":[%q,%q]}
			]}`, centerNode, centerNode, centerOther, centerNode, centerOther, centerNode, centerNode, centerOther)
			return
		}
		centerFixture(w, r)
	})
	res := client.CenterAct(t.Context(), domain.CenterOp{Kind: "auto", Group: "entry"})
	if res.Code != "ok" {
		t.Fatalf("auto with two URLTest members failed: %#v", res)
	}
	mu.Lock()
	defer mu.Unlock()
	if putBody != `{"name":"auto-share"}` {
		t.Fatalf("auto selected %s, want auto-share", putBody)
	}
	want := []string{"PUT /proxies/entry", "DELETE /connections"}
	if strings.Join(ops, ",") != strings.Join(want, ",") {
		t.Fatalf("ops = %v, want %v", ops, want)
	}
}

func TestCenterCompatibleGroupsDoNotHideEntryNow(t *testing.T) {
	t.Run("compatible group wrappers preserve entry NowState", func(t *testing.T) {
		client := local(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") == "" {
				centerFixture(w, r)
				return
			}
			switch r.URL.Path {
			case "/providers/proxies":
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"providers":{
					"src:share":{"name":"src:share","type":"Proxy","vehicleType":"Inline","proxies":[{"name":%q,"type":"Vless","provider-name":"src:share","history":[{"time":"2026-12-16T00:00:01Z","delay":80}]}]},
					"default":{"name":"default","type":"Proxy","vehicleType":"Compatible","proxies":[
						{"name":"DIRECT","type":"Direct","provider-name":""},
						{"name":"REJECT","type":"Reject","provider-name":""},
						{"name":"entry","type":"Selector","provider-name":""},
						{"name":"auto-share","type":"URLTest","provider-name":""},
						{"name":"auto","type":"URLTest","provider-name":""},
						{"name":"pool","type":"Selector","provider-name":""}
					]},
					"entry":{"name":"entry","type":"Proxy","vehicleType":"Compatible","proxies":[
						{"name":"auto-share","type":"URLTest","provider-name":""},
						{"name":"auto","type":"URLTest","provider-name":""},
						{"name":"pool","type":"Selector","provider-name":""}
					]}
				}}`, centerNode)
			case "/group":
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"proxies":[
					{"name":"entry","type":"Selector","now":"auto-share","all":["auto-share","auto","pool"]},
					{"name":"auto-share","type":"URLTest","now":%q,"all":[%q]},
					{"name":"auto","type":"URLTest","now":%q,"all":[%q]},
					{"name":"pool","type":"Selector","now":%q,"all":[%q]}
				]}`, centerNode, centerNode, centerNode, centerNode, centerNode, centerNode)
			default:
				centerFixture(w, r)
			}
		})
		got := client.Center(t.Context())
		assertPrivate(t, "compatible-entry", got)
		if got.Groups == nil || got.Groups.State != domain.Observed {
			t.Fatalf("groups %#v", got.Groups)
		}
		var entry *domain.CenterGroup
		for i := range got.Groups.Items {
			if got.Groups.Items[i].ID == "entry" {
				entry = &got.Groups.Items[i]
			}
		}
		if entry == nil || entry.Now != "auto-share" || entry.NowState != domain.Observed {
			t.Fatalf("entry group lost NowState due to Compatible wrappers: %#v", entry)
		}
	})
	t.Run("real node colliding with group name stays unknown", func(t *testing.T) {
		client := local(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") == "" {
				centerFixture(w, r)
				return
			}
			switch r.URL.Path {
			case "/providers/proxies":
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"providers":{
					"src:share":{"name":"src:share","type":"Proxy","vehicleType":"Inline","proxies":[{"name":"auto-share","type":"Vless","provider-name":"src:share"}]}
				}}`)
			case "/group":
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"proxies":[
					{"name":"entry","type":"Selector","now":"auto-share","all":["auto-share"]},
					{"name":"auto-share","type":"URLTest","now":"auto-share","all":["auto-share"]}
				]}`)
			default:
				centerFixture(w, r)
			}
		})
		got := client.Center(t.Context())
		for _, g := range got.Groups.Items {
			if g.ID == "entry" && g.NowState != domain.Unknown {
				t.Fatalf("colliding real node must stay unknown: %#v", g)
			}
		}
	})
}

func TestCenterExchangeRoundDeleteGuard(t *testing.T) {
	var mu sync.Mutex
	var deletes []string
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			mu.Lock()
			deletes = append(deletes, r.RequestURI)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		centerFixture(w, r)
	})
	session, why := client.connect(t.Context())
	if why != "" {
		t.Fatal(why)
	}
	defer session.close()
	for _, path := range []string{"/connections/123", "/proxies/manual", "/configs", "/connections?all=1", "/providers/proxies/src:home"} {
		if got := session.round(http.MethodDelete, path, true, 1024, nil, nil, roundOpts{emptyOK: true}); got != "invalid" {
			t.Fatalf("DELETE %s got %q, want invalid", path, got)
		}
	}
	if got := session.round(http.MethodPost, "/connections", true, 1024, nil, nil, roundOpts{emptyOK: true}); got != "invalid" {
		t.Fatalf("POST /connections got %q, want invalid", got)
	}
	if got := session.round(http.MethodDelete, "/connections", true, 1024, nil, nil, roundOpts{emptyOK: true}); got != "" {
		t.Fatalf("DELETE /connections got %q, want ok", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(deletes) != 1 || deletes[0] != "/connections" {
		t.Fatalf("unexpected DELETE requests: %v", deletes)
	}
}

func TestCenterDuplicateNodeNameResolvesInsideGroup(t *testing.T) {
	const shared = "dup-secret-node"
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			centerFixture(w, r)
			return
		}
		switch r.URL.Path {
		case "/providers/proxies":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"providers":{
				"src:home":{"name":"src:home","type":"Proxy","vehicleType":"HTTP","proxies":[{"name":%q,"type":"ss"},{"name":"home-only-secret","type":"ss"}]},
				"src:feed":{"name":"src:feed","type":"Proxy","vehicleType":"HTTP","proxies":[{"name":%q,"type":"ss"},{"name":"feed-only-secret","type":"ss"}]}
			}}`, shared, shared)
		case "/group":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"proxies":[
				{"name":"auto","type":"URLTest","now":%q,"all":[%q,"feed-only-secret"]},
				{"name":"ENTRY","type":"Selector","now":"auto","all":["auto","DIRECT"]},
				{"name":"GLOBAL","type":"Selector","now":"DIRECT","all":["DIRECT"]}
			]}`, shared, shared)
		default:
			centerFixture(w, r)
		}
	})
	got := client.Center(t.Context())
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), shared) || strings.Contains(string(raw), "feed-only-secret") || strings.Contains(string(raw), "home-only-secret") {
		t.Fatalf("raw node name leaked: %s", raw)
	}
	if got.Exit == nil || got.Exit.State != domain.Observed || got.Exit.Kind != "node" || got.Exit.Now != "feed:0" || got.Exit.Group != "auto" {
		t.Fatalf("duplicate name hid the group exit %#v", got.Exit)
	}
}

func TestCenterSharedNodeNamesPreferActivePool(t *testing.T) {
	const shared = "shared-secret-node"
	const peer = "peer-secret-node"
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			centerFixture(w, r)
			return
		}
		switch r.URL.Path {
		case "/providers/proxies":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"providers":{
				"src:home":{"name":"src:home","type":"Proxy","vehicleType":"HTTP","proxies":[{"name":%q,"type":"ss"},{"name":%q,"type":"ss"}]},
				"src:feed":{"name":"src:feed","type":"Proxy","vehicleType":"HTTP","proxies":[{"name":%q,"type":"ss"},{"name":%q,"type":"ss"}]}
			}}`, shared, peer, shared, peer)
		case "/group":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"proxies":[
				{"name":"auto","type":"URLTest","now":%q,"all":[%q,%q]},
				{"name":"ENTRY","type":"Selector","now":"auto","all":["auto","DIRECT"]},
				{"name":"GLOBAL","type":"Selector","now":"DIRECT","all":["DIRECT"]}
			]}`, shared, shared, peer)
		default:
			centerFixture(w, r)
		}
	})
	tied := client.Center(t.Context())
	if tied.Exit == nil || tied.Exit.Kind == "node" {
		t.Fatalf("shared names without an active pool should stay unresolved %#v", tied.Exit)
	}
	client.PreferProviders([]string{"feed"})
	got := client.Center(t.Context())
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), shared) || strings.Contains(string(raw), peer) {
		t.Fatalf("raw node name leaked: %s", raw)
	}
	if got.Exit == nil || got.Exit.State != domain.Observed || got.Exit.Kind != "node" || got.Exit.Now != "feed:0" || got.Exit.Group != "auto" {
		t.Fatalf("active pool did not break the shared-name tie %#v", got.Exit)
	}
}

func TestCenterSpacedNodeNameStaysSelectable(t *testing.T) {
	const spaced = "Hong Kong Secret"
	var put string
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			centerFixture(w, r)
			return
		}
		if r.Method == http.MethodDelete && r.URL.Path == "/connections" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodPut {
			body, _ := io.ReadAll(io.LimitReader(r.Body, 2048))
			put = r.URL.Path + " " + string(body)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		switch r.URL.Path {
		case "/providers/proxies":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"providers":{"src:home":{"name":"src:home","type":"Proxy","vehicleType":"HTTP","proxies":[{"name":%q,"type":"ss","history":[{"delay":42}]}]}}}`, spaced)
		case "/group":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"proxies":[{"name":"manual","type":"Selector","now":%q,"all":[%q,"DIRECT"]}]}`, spaced, spaced)
		default:
			centerFixture(w, r)
		}
	})
	got := client.Center(t.Context())
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), spaced) {
		t.Fatalf("spaced node name leaked: %s", raw)
	}
	if got.Providers == nil || len(got.Providers.Items) != 1 || got.Providers.Items[0].Nodes == nil || *got.Providers.Items[0].Nodes != 1 {
		t.Fatalf("spaced node dropped %#v", got.Providers)
	}
	if got.Exit == nil || got.Exit.Now != "home:0" || got.Exit.Kind != "node" {
		t.Fatalf("spaced exit %#v", got.Exit)
	}
	if res := client.CenterAct(t.Context(), domain.CenterOp{Kind: "select", Group: "manual", Node: "home:0"}); res.Code != "ok" {
		t.Fatalf("spaced select %#v", res)
	}
	if !strings.Contains(put, "/proxies/manual") || !strings.Contains(put, spaced) {
		t.Fatalf("select did not target spaced node %q", put)
	}
}

func TestCenterMeasureFailures(t *testing.T) {
	streamAt := func(body string) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/traffic" && r.Header.Get("Authorization") != "" {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, body)
				return
			}
			centerFixture(w, r)
		}
	}
	step := func(client *Client) time.Time {
		saved := memo(client)
		var tick int64
		base := time.Unix(1_700_000_000, 0)
		saved.now = func() time.Time {
			tick++
			return base.Add(time.Duration(tick) * time.Second)
		}
		return base
	}
	first := `{"up":1,"down":2,"upTotal":3,"downTotal":4}` + "\n"
	up := `{"up":1,"down":2,"upTotal":4,"downTotal":9}` + "\n"
	cases := []struct {
		name, body, code, reason string
		state                    domain.State
	}{
		{"closed after one line", first, "unavailable", "unavailable", domain.Unavailable},
		{"malformed second line", first + "not json\n", "invalid", "invalid", domain.Unknown},
		{"decreasing total", up + first, "invalid", "invalid", domain.Unknown},
		{"missing totals", `{"up":1,"down":2}` + "\n" + `{"up":1,"down":2}` + "\n", "invalid", "invalid", domain.Unknown},
		{"oversize line", strings.Repeat("x", 2048) + "\n", "too_large", "too_large", domain.Unknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := local(t, streamAt(tc.body))
			step(client)
			res := client.CenterAct(t.Context(), domain.CenterOp{Kind: "measure"})
			assertPrivate(t, tc.name, res)
			m := res.Measure
			if res.Code != tc.code || m == nil || m.State != tc.state || m.Reason != tc.reason || m.DownloadBPS != 0 || m.Bytes != 0 || m.Millis != 0 || m.Source != "" || m.AtMS != 0 || m.DelayMS != nil {
				t.Fatalf("%s: %#v", tc.name, res)
			}
		})
	}
	t.Run("canceled", func(t *testing.T) {
		var once sync.Once
		started := make(chan struct{})
		release := make(chan struct{})
		client := local(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/traffic" && r.Header.Get("Authorization") != "" {
				w.Header().Set("Content-Type", "application/json")
				once.Do(func() { close(started) })
				select {
				case <-release:
				case <-r.Context().Done():
				}
				return
			}
			centerFixture(w, r)
		})
		step(client)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan domain.CenterResult, 1)
		go func() { done <- client.CenterAct(ctx, domain.CenterOp{Kind: "measure"}) }()
		<-started
		cancel()
		res := <-done
		close(release)
		assertPrivate(t, "canceled", res)
		m := res.Measure
		if res.Code != "canceled" || m == nil || m.State != domain.Unavailable || m.Reason != "canceled" || m.DownloadBPS != 0 || m.Bytes != 0 || m.Millis != 0 || m.Source != "" || m.AtMS != 0 {
			t.Fatalf("canceled: %#v", res)
		}
	})
}

func TestCenterDelayTimeout(t *testing.T) {
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/proxies/jp-private/delay" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusGatewayTimeout)
			fmt.Fprintf(w, `{"message":%q}`, centerSentinel)
			return
		}
		centerFixture(w, r)
	})
	res := client.CenterAct(t.Context(), domain.CenterOp{Kind: "delay", Node: "home:0"})
	assertPrivate(t, "delay timeout", res)
	if res.Code != "timeout" || res.DelayMS != nil {
		t.Fatalf("%#v", res)
	}
}

func TestCenterCacheAndBusy(t *testing.T) {
	at := time.Unix(1_700_000_000, 0)
	hits := 0
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/configs" && r.Header.Get("Authorization") != "" {
			hits++
		}
		centerFixture(w, r)
	})
	saved := memo(client)
	saved.now = func() time.Time { return at }
	saved.hold = time.Second
	first := client.Center(t.Context())
	second := client.Center(t.Context())
	if first.AtMS != second.AtMS || hits != 1 {
		t.Fatalf("cache miss hits %d", hits)
	}
	at = at.Add(time.Second)
	third := client.Center(t.Context())
	if third.AtMS == 0 || hits != 2 {
		t.Fatalf("stale cache hits %d", hits)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	blocked := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/configs" && r.Header.Get("Authorization") != "" {
			once.Do(func() { close(started) })
			<-release
		}
		centerFixture(w, r)
	})
	done := make(chan domain.CenterStatus, 1)
	go func() { done <- blocked.Center(context.Background()) }()
	<-started
	quick, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	got := blocked.Center(quick)
	cancel()
	if got.Reason != "busy" {
		t.Fatalf("overlapped status waited: %#v", got)
	}
	close(release)
	<-done
}

func TestCenterLoopbackOnly(t *testing.T) {
	client := local(t, centerFixture)
	client.addr = "10.1.2.3:9"
	if _, why := client.connect(context.Background()); why != "invalid" {
		t.Fatal(why)
	}
}

// TestCenterSubscriptionQuota pins the sanitized quota projection from Mihomo's
// own subscriptionInfo. Only HTTP providers may report usage/expiry, unknown or
// invalid fields collapse to absent rather than fabricated zeros, and no raw
// subscription header, URL, or node name may enter the view.
func TestCenterSubscriptionQuota(t *testing.T) {
	const updated = "2026-12-16T00:00:00Z"
	cases := []struct {
		name, vehicle, info string
		wantUsed, wantTotal string
		wantExpires         int64
	}{
		{
			name: "valid http subscription info", vehicle: "HTTP",
			info:        `{"Upload":1073741824,"Download":2147483648,"Total":10737418240,"Expire":1893456000}`,
			wantUsed:    "3221225472",
			wantTotal:   "10737418240",
			wantExpires: 1893456000000,
		},
		{name: "all zero stays unknown", vehicle: "HTTP", info: `{"Upload":0,"Download":0,"Total":0,"Expire":0}`},
		{
			name: "fresh quota with zero used", vehicle: "HTTP",
			info:      `{"Upload":0,"Download":0,"Total":10737418240,"Expire":0}`,
			wantUsed:  "0",
			wantTotal: "10737418240",
		},
		{name: "negative rejected", vehicle: "HTTP", info: `{"Upload":-1,"Download":5,"Total":100,"Expire":1893456000}`},
		{name: "upload addition overflow rejected", vehicle: "HTTP", info: `{"Upload":18446744073709551615,"Download":1,"Total":100,"Expire":1893456000}`},
		{name: "expire millisecond overflow rejected", vehicle: "HTTP", info: `{"Upload":1,"Download":2,"Total":100,"Expire":9223372036854776}`},
		{name: "upload without download stays unknown", vehicle: "HTTP", info: `{"Upload":5,"Total":100}`},
		{name: "inline provider never reports quota", vehicle: "Inline",
			info: `{"Upload":1073741824,"Download":2147483648,"Total":10737418240,"Expire":1893456000}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := local(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/providers/proxies" && r.Header.Get("Authorization") != "" {
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprintf(w, `{"providers":{"src:home":{"name":"src:home","type":"Proxy","vehicleType":%q,"updatedAt":%q,"testUrl":%q,"subscriptionInfo":%s,"proxies":[{"name":%q,"type":"ss","password":%q}]}}}`,
						tc.vehicle, updated, centerSentinel, tc.info, centerNode, centerPassword)
					return
				}
				centerFixture(w, r)
			})
			got := client.Center(t.Context())
			assertPrivate(t, "quota", got)
			if got.Providers == nil || got.Providers.State != domain.Observed || len(got.Providers.Items) != 1 {
				t.Fatalf("providers %#v", got.Providers)
			}
			home := got.Providers.Items[0]
			if home.ID != "home" {
				t.Fatalf("provider id %q", home.ID)
			}
			if tc.wantUsed == "" {
				if home.Usage != nil || home.Expires != 0 {
					t.Fatalf("unknown quota must stay absent, got usage=%#v expires=%d", home.Usage, home.Expires)
				}
				return
			}
			if home.Usage == nil || home.Usage.UsedBytes == nil || home.Usage.TotalBytes == nil || strconv.FormatUint(*home.Usage.UsedBytes, 10) != tc.wantUsed || strconv.FormatUint(*home.Usage.TotalBytes, 10) != tc.wantTotal || home.Usage.ObservedMS != time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC).UnixMilli() {
				t.Fatalf("usage %#v", home.Usage)
			}
			if wire, err := json.Marshal(home.Usage); err != nil || !strings.Contains(string(wire), `"UsedBytes":"`+tc.wantUsed+`"`) {
				t.Fatalf("usage wire must encode byte counts as strings: %s %v", wire, err)
			}
			if home.Expires != tc.wantExpires {
				t.Fatalf("expires %d want %d", home.Expires, tc.wantExpires)
			}
			if tc.wantUsed == "0" {
				if wire, err := json.Marshal(home.Usage); err != nil || !strings.Contains(string(wire), `"UsedBytes":"0"`) || !strings.Contains(string(wire), `"TotalBytes":"10737418240"`) {
					t.Fatalf("zero used quota must serialize UsedBytes 0: %s %v", wire, err)
				}
			}
		})
	}
}

func TestCenterSubscriptionQuotaOmitsAbsentInfo(t *testing.T) {
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/providers/proxies" && r.Header.Get("Authorization") != "" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"providers":{"src:home":{"name":"src:home","type":"Proxy","vehicleType":"HTTP","updatedAt":%q,"testUrl":%q,"proxies":[{"name":%q,"type":"ss","password":%q}]}}}`,
				"2026-12-16T00:00:00Z", centerSentinel, centerNode, centerPassword)
			return
		}
		centerFixture(w, r)
	})
	got := client.Center(t.Context())
	assertPrivate(t, "absent-quota", got)
	if got.Providers == nil || len(got.Providers.Items) != 1 || got.Providers.Items[0].Usage != nil {
		t.Fatalf("absent subscriptionInfo fabricated usage: %#v", got.Providers)
	}
	wire, err := json.Marshal(got.Providers.Items[0])
	if err != nil || strings.Contains(string(wire), `"Usage"`) || strings.Contains(string(wire), `"UsedBytes"`) {
		t.Fatalf("absent usage serialized: %s %v", wire, err)
	}
}
