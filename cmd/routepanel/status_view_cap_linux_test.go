//go:build routepanel_center && routepanel_router && !routepanel_trial

package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

func TestPanelViewBytesCappedAt256Nodes(t *testing.T) {
	makeView := func(n int) panelView {
		health := make([]domain.CenterHealth, n)
		members := make([]int, n)
		for i := range health {
			health[i] = domain.CenterHealth{ID: fmt.Sprintf("feed:%d", i), Label: "sixteen-char-lbl", Protocol: "hysteria2", CheckedMS: 1700000000000 + int64(i)}
			members[i] = i
		}
		count := n
		return panelView{Code: "ok", Known: true, Running: true, Ready: true,
			Router:  &routerPublic{Applied: true, NodeGroups: []routerNodeGroup{{Source: "feed", Index: 0, Label: "group", Members: members}}},
			Observe: &domain.CenterStatus{Exit: &domain.CenterExit{Now: fmt.Sprintf("feed:%d", n-1)}, Providers: &domain.CenterProviders{Items: []domain.CenterProvider{{ID: "feed", Status: "ok", Nodes: &count, Health: health}}}},
			Events:  make([]domain.CenterEvent, 32)}
	}
	v := makeView(256)
	raw := viewBytes(v)
	if len(raw) > 16384 {
		t.Fatalf("view is %d bytes", len(raw))
	}
	if n := base64.RawURLEncoding.EncodedLen(len(raw)); n > 32768 {
		t.Fatalf("encoded view is %d bytes", n)
	}
	var decoded panelView
	if json.Unmarshal(raw, &decoded) != nil {
		t.Fatal("view is not valid JSON")
	}
	found := false
	for _, p := range decoded.Observe.Providers.Items {
		for _, h := range p.Health {
			if h.ID == "feed:255" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("active exit node was trimmed")
	}
	small := makeView(40)
	want, _ := json.Marshal(small)
	if got := viewBytes(small); !reflect.DeepEqual(got, want) {
		t.Fatal("small view changed on fast path")
	}
}
