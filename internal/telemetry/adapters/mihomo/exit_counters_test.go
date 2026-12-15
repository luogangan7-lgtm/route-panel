package mihomo

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

const counterStart = "2026-01-02T03:04:05.987654321Z"

func counterID(n int) string { return fmt.Sprintf("abcdef12-3456-4789-abcd-%012x", n) }

func counterRow(n int, node, provider string) map[string]any {
	return map[string]any{
		"id": counterID(n), "start": counterStart, "upload": 0, "download": int64(math.MaxInt64),
		"chains": []string{node}, "providerChains": []string{provider},
		"metadata": map[string]string{"host": "counter.invalid", "sourceIP": "192.0.2.99", "processPath": "/private/example"},
	}
}

func counterPayload(t *testing.T, rows []map[string]any) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"connections": rows})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestReadActiveCountersSameRound(t *testing.T) {
	configured := counterRow(2, "private-static", "")
	configured["upload"], configured["download"] = int64(9007199254740993), 0
	payload := counterPayload(t, []map[string]any{
		counterRow(1, "private-node", "src-a"), configured,
		counterRow(3, "DIRECT", ""), counterRow(4, "not-in-inventory", "src-a"),
	})
	paths := make(chan string, 32)
	connectionClosed := make(chan time.Time, 1)
	c := local(t, func(w http.ResponseWriter, r *http.Request) {
		paths <- r.URL.Path
		switch r.URL.Path {
		case "/connections":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			fmt.Fprint(w, payload)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			connectionClosed <- time.Now()
		case "/providers/rules":
			select {
			case at := <-connectionClosed:
				connectionClosed <- at
			case <-r.Context().Done():
				return
			}
			activeFixture(w, r)
		default:
			activeFixture(w, r)
		}
	})
	before := time.Now()
	s, records, at := c.ReadActiveCounters(t.Context())
	if at.Before(before) || at == at.Round(0) {
		t.Fatal("missing monotonic connection observation")
	}
	select {
	case closedAt := <-connectionClosed:
		if at.After(closedAt) {
			t.Fatal("sample was stamped after the connections lane closed")
		}
	default:
		t.Fatal("missing independent connection read")
	}
	wantPaths := map[string]int{"/version": 6, "/connections": 1, "/providers/proxies": 1, "/providers/rules": 1, "/configs": 1, "/group": 1, "/traffic": 1}
	gotPaths := map[string]int{}
	for len(paths) > 0 {
		gotPaths[<-paths]++
	}
	if !maps.Equal(gotPaths, wantPaths) {
		t.Fatalf("unexpected requests: %v", gotPaths)
	}
	if s.Active == nil || s.Active.Value == nil || s.Active.Value.Total != 4 || s.Active.Value.Direct != 1 ||
		s.Active.Value.Unresolved != 1 || len(s.Active.Value.Nodes) != 2 || s.Traffic.Value == nil || s.Traffic.Value.DownloadBPS != 123 {
		t.Fatal("original activity or traffic changed")
	}
	if len(records) != 2 {
		t.Fatalf("got %d counters for two confirmed proxies", len(records))
	}
	for i, tc := range []struct {
		provider, node   string
		upload, download uint64
	}{{c.id("provider", "src-a"), "private-node", 0, math.MaxInt64}, {"", "private-static", 9007199254740993, 0}} {
		want := domain.ConnectionCounter{
			ID: c.id("connection", counterID(i+1)), Start: c.id("connection-start", counterStart),
			ProviderID: tc.provider, NodeID: c.id("node", tc.provider, tc.node), Upload: tc.upload, Download: tc.download,
		}
		if !slices.Contains(records, want) || !slices.ContainsFunc(s.Active.Value.Nodes, func(n domain.ActiveNode) bool {
			return n.ProviderID == want.ProviderID && n.NodeID == want.NodeID
		}) {
			t.Fatal("counter projection disagrees with salted identity, exact bytes or activity")
		}
	}
	frame, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{counterID(1), counterStart, "counter.invalid", "192.0.2.99", "/private/example", "src-a", "private-node", "private-static"} {
		if strings.Contains(string(frame)+fmt.Sprint(records), raw) {
			t.Fatal("unprojected connection field")
		}
	}
	for _, record := range records {
		if strings.Contains(string(frame), record.ID) || strings.Contains(string(frame), record.Start) {
			t.Fatal("snapshot contains per-connection correlation")
		}
	}
}

func TestReadActiveCountersRejectsBadRowsIndividually(t *testing.T) {
	var rows []map[string]any
	for _, field := range []string{"id", "start", "upload", "download"} {
		for _, bad := range []any{"missing", nil, true, []string{"bad"}, "123", -1, 1.5, json.Number("9223372036854775808")} {
			row := counterRow(len(rows)+1, "private-node", "src-a")
			if bad == "missing" {
				delete(row, field)
			} else {
				row[field] = bad
			}
			rows = append(rows, row)
		}
	}
	for _, bad := range []string{"abcdef12-3456-1789-abcd-000000000001", "abcdef12-3456-4789-1bcd-000000000001"} {
		row := counterRow(len(rows)+1, "private-node", "src-a")
		row["id"] = bad
		rows = append(rows, row)
	}
	for _, bad := range []string{"yesterday", "2026-02-30T03:04:05Z", "2026-01-02T3:04:05Z", "2026-01-02T03:04:05+24:00"} {
		row := counterRow(len(rows)+1, "private-node", "src-a")
		row["start"] = bad
		rows = append(rows, row)
	}
	for i, peer := range []map[string]any{
		counterRow(100, "DIRECT", ""), counterRow(101, "absent", "src-a"),
		counterRow(102, "private-static", ""), counterRow(103, "private-node", "src-b"),
	} {
		if i == 2 {
			peer["upload"] = nil
		}
		peer["id"] = strings.ToUpper(counterID(100 + i))
		valid := counterRow(100+i, "private-node", "src-a")
		if i%2 == 0 {
			rows = append(rows, valid, peer)
		} else {
			rows = append(rows, peer, valid)
		}
	}
	rows = append(rows, counterRow(200, "private-node", "src-a"))
	payload := counterPayload(t, rows)
	c := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/connections" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, payload)
			return
		}
		activeFixture(w, r)
	})
	s, records, at := c.ReadActiveCounters(t.Context())
	if len(records) != 1 || records[0].ID != c.id("connection", counterID(200)) || at.IsZero() {
		t.Fatalf("wanted only the independently valid counter, retained %d", len(records))
	}
	if s.Active == nil || s.Active.Value == nil || s.Traffic.Value == nil || s.Traffic.Value.DownloadBPS != 123 {
		t.Fatal("bad counter fields erased independent readings")
	}
	a := s.Active.Value
	if a.Total != len(rows) || a.Direct != 1 || a.Unresolved != 1 || len(a.Nodes) != 3 || a.Nodes[0].Connections != len(rows)-4 {
		t.Fatal("bad counter fields changed exit attribution")
	}
	for _, ordinary := range []domain.Snapshot{c.ReadActive(t.Context()), c.Read(t.Context())} {
		frame, err := json.Marshal(ordinary)
		if err != nil || ordinary.ExitWindow != nil || strings.Contains(string(frame), records[0].ID) || strings.Contains(string(frame), records[0].Start) {
			t.Fatal("ordinary snapshot exposed connection correlation")
		}
	}
	_, next, nextAt := c.ReadActiveCounters(t.Context())
	if !slices.Equal(next, records) || !nextAt.After(at) {
		t.Fatal("a new frame lost its own observations")
	}
}

func TestReadActiveCountersFailure(t *testing.T) {
	payload := counterPayload(t, []map[string]any{counterRow(1, "private-node", "src-a")})
	for _, tc := range []struct {
		path   string
		status int
	}{{"/version", 403}, {"/connections", 401}, {"/providers/rules", 403}, {"/traffic", 401}, {"/connections", 503}, {"/connections", 200}} {
		t.Run(fmt.Sprintf("%s/%d", tc.path, tc.status), func(t *testing.T) {
			c := local(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tc.path {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.status)
					fmt.Fprint(w, "{}")
					return
				}
				if r.URL.Path == "/connections" {
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprint(w, payload)
					return
				}
				activeFixture(w, r)
			})
			s, records, at := c.ReadActiveCounters(t.Context())
			if records != nil || !at.IsZero() {
				t.Fatal("released counters or timestamp on denial or invalid connections")
			}
			if tc.status == 403 || tc.status == 401 {
				if s.Controller.Reason != "denied" || s.Active != nil || s.Traffic.Value != nil {
					t.Fatal("released a snapshot after authorization failed")
				}
			} else if s.Traffic.Value == nil || s.Traffic.Value.DownloadBPS != 123 || s.Active == nil || s.Active.Value != nil {
				t.Fatal("connections failure contaminated independent traffic")
			}
		})
	}
}
