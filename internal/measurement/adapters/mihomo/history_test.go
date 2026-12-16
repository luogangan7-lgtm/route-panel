package mihomo_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/measurement/adapters/mihomo"
	"github.com/luogangan7-lgtm/route-panel/internal/measurement/application"
)

const target = "https://delay.example/private"
const snapshot = `{"providers":{
 "home-private":{"type":"Proxy","vehicleType":"Inline","name":"home-private","proxies":[
  {"name":"same-name","provider-name":"home-private","alive":true,
   "history":[{"time":"2026-12-14T13:07:09.289185674Z","delay":1}],
   "extra":{
    "https://other.example/":{"alive":true,"history":[{"time":"2026-12-14T13:07:09.289185674Z","delay":1}]},
    "https://delay.example/private":{"alive":true,"history":[{"time":"2026-12-14T13:07:07.552201423Z","delay":256}]}
   }}
 ]},
 "travel-private":{"type":"Proxy","vehicleType":"HTTP","name":"travel-private","proxies":[
  {"name":"same-name","provider-name":"travel-private","alive":false,
   "extra":{"https://delay.example/private":{"alive":true,"history":[
   {"time":"2026-12-14T13:07:07.325355673Z","delay":35},
   {"time":"2026-12-14T14:07:09.29244609+01:00","delay":6}]}}}
 ]}
}}`

func fixture() (application.LatencyWindow, []mihomo.Binding) {
	c := application.LatencyConditions{ExecutionPoint: "test", TargetID: "target", Handshake: "head", TestProfileID: "a", PathContextID: "batch"}
	bindings := []mihomo.Binding{
		{Provider: "home-private", Proxy: "same-name", TargetURL: target, Node: application.LatencyNode{SourceID: "s1", NodeID: "node-1"}, Conditions: c, PathVerified: true},
		{Provider: "travel-private", Proxy: "same-name", TargetURL: target, Node: application.LatencyNode{SourceID: "s2", NodeID: "node-1"}, Conditions: c, PathVerified: true},
	}
	return application.LatencyWindow{Conditions: c, StartUnixMilli: 1797253629289, EndUnixMilli: 1797253629390}, bindings
}

func TestLatencyUsesOriginalTargetTime(t *testing.T) {
	w, bindings := fixture()
	got, err := mihomo.ReadLatency([]byte(snapshot), bindings)
	if err != nil || len(got) != 2 {
		t.Fatal(err, got)
	}
	if got[0].ObservedUnixMilli != 1797253627552 || got[0].Milliseconds != 256 || got[1].ObservedUnixMilli != 1797253629292 || got[1].Milliseconds != 6 {
		t.Fatal("replaced the source timestamp or mixed targets", got)
	}
	for i, row := range got {
		if row.Node != bindings[i].Node || row.Conditions != w.Conditions || !row.PathVerified || row.Outcome != application.LatencyMeasured {
			t.Fatal("lost observation identity", row)
		}
	}
	result := application.CompareLatency(w, got)
	if !slices.Equal(result.Ranked, got[1:]) || !slices.Equal(result.Incomparable, got[:1]) || strings.Contains(fmt.Sprint(result), "private") || strings.Contains(fmt.Sprint(result), "same-name") {
		t.Fatal("stale, foreign or private result", result)
	}
	w.StartUnixMilli = got[0].ObservedUnixMilli
	if ranked := application.CompareLatency(w, got).Ranked; !slices.Equal(ranked, []application.LatencyObservation{got[1], got[0]}) {
		t.Fatal("comparable order", ranked)
	}
}

func TestLatencyDoesNotInferTimeoutOrBorrowSuccess(t *testing.T) {
	w, b := fixture()
	checks := b[1:]
	for _, change := range []func(*mihomo.Binding){
		func(p *mihomo.Binding) { p.PathVerified = false },
		func(p *mihomo.Binding) { p.Conditions.Handshake = "different" },
		func(p *mihomo.Binding) { p.TargetURL = "https://absent.example/" },
		func(p *mihomo.Binding) { p.Proxy = "not-listed" },
	} {
		input := slices.Clone(checks)
		change(&input[0])
		got, err := mihomo.ReadLatency([]byte(snapshot), input)
		result := application.CompareLatency(w, got)
		if err != nil || len(result.Incomparable) != 1 || len(result.Ranked) != 0 {
			t.Fatal("missing or different evidence ranked", got, err)
		}
	}
	for _, raw := range []string{
		strings.Replace(snapshot, `"delay":6`, `"delay":0`, 1),
		strings.Replace(snapshot, `"extra":{"https://delay.example/private":{"alive":true`, `"extra":{"https://delay.example/private":{"alive":false`, 1),
	} {
		got, err := mihomo.ReadLatency([]byte(raw), checks)
		result := application.CompareLatency(w, got)
		if err != nil || len(result.Incomparable) != 1 || len(result.Timeouts)+len(result.Ranked) != 0 ||
			got[0].Outcome != application.LatencyUnknown || got[0].ObservedUnixMilli != 1797253629292 || got[0].Milliseconds != 0 {
			t.Fatal("a failed observation was timed out or reused an older value", result, err)
		}
	}
}

func TestRejectsAmbiguousOrMalformedLatency(t *testing.T) {
	_, b := fixture()
	if got, err := mihomo.ReadLatency([]byte(snapshot), []mihomo.Binding{b[0], b[0]}); err == nil || len(got) != 0 {
		t.Fatal("reused native identity", got, err)
	}
	for name, raw := range map[string]string{
		"truncated":        snapshot[:len(snapshot)-2],
		"extra document":   snapshot + "{}",
		"oversize":         snapshot + strings.Repeat(" ", 512<<10),
		"duplicate delay":  strings.Replace(snapshot, `"delay":6`, `"delay":6,"delay":1`, 1),
		"overflow":         strings.Replace(snapshot, `"delay":6`, `"delay":65536`, 1),
		"unparseable time": strings.Replace(snapshot, "2026-12-14T14:07:09.29244609+01:00", "not-a-time", 1),
		"owner mismatch":   strings.Replace(snapshot, `"provider-name":"travel-private"`, `"provider-name":"home-private"`, 1),
		"duplicate node":   strings.Replace(snapshot, `"name":"travel-private","proxies":[`, `"name":"travel-private","proxies":[{"name":"same-name","provider-name":"travel-private"},`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := mihomo.ReadLatency([]byte(raw), b)
			if err == nil || len(got) != 0 || strings.Contains(err.Error(), "private") {
				t.Fatal("ambiguous result exposed a partial batch", err, got)
			}
		})
	}
}

func TestRejectsConflictingTargetsForOneID(t *testing.T) {
	_, b := fixture()
	b[0].TargetURL = "https://other.example/"
	if got, err := mihomo.ReadLatency([]byte(snapshot), b); err == nil || len(got) != 0 {
		t.Fatal("one target ID admitted two different URLs")
	}
}

func TestNoTargetHistoryLeavesTimeUnknown(t *testing.T) {
	w, b := fixture()
	b[0].TargetURL = "https://missing.example/"
	got, err := mihomo.ReadLatency([]byte(snapshot), b[:1])
	if err != nil || len(got) != 1 || got[0].Outcome != application.LatencyUnknown || got[0].ObservedUnixMilli != 0 || got[0].Milliseconds != 0 ||
		len(application.CompareLatency(w, got).Incomparable) != 1 {
		t.Fatal("general history replaced missing target evidence", got, err)
	}
}
