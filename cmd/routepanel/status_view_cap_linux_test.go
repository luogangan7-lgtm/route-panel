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

func TestPanelViewBytesFallbackClearsKnown(t *testing.T) {
	raw := marshalPanelFallback(panelView{Known: true, Running: true, Ready: true, Revision: 9, Operation: "status"})
	var got panelView
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Code != "view_too_large" || got.Known {
		t.Fatalf("fallback must be unknown and fail-closed: %+v", got)
	}
}

func TestPanelViewBytesPreservesUnmeasuredActiveExit(t *testing.T) {
	v := makeCappedPanelView(256)
	for i := range v.Observe.Providers.Items[0].Health {
		if i == 255 {
			v.Observe.Providers.Items[0].Health[i].DelayMS = nil
			continue
		}
		delay := i + 1
		v.Observe.Providers.Items[0].Health[i].DelayMS = &delay
	}
	raw := viewBytes(v)
	if len(raw) > 16384 {
		t.Fatalf("view is %d bytes", len(raw))
	}
	var got panelView
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for _, p := range got.Observe.Providers.Items {
		for _, h := range p.Health {
			if h.ID == "feed:255" {
				return
			}
		}
	}
	t.Fatal("unmeasured active exit node was trimmed")
}

func TestPanelViewBytesKeepsHealthWithoutProviderExitMatch(t *testing.T) {
	for _, exit := range []string{"", "auto"} {
		v := makeCappedPanelView(256)
		v.Observe.Exit.Now = exit
		raw := viewBytes(v)
		if len(raw) > 16384 {
			t.Fatalf("exit %q view is %d bytes", exit, len(raw))
		}
		var got panelView
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, p := range got.Observe.Providers.Items {
			n += len(p.Health)
		}
		if n == 0 {
			t.Fatalf("exit %q unexpectedly removed all provider health", exit)
		}
	}
}

func TestPanelViewBytesDropsOptionalGroupsBeforeHealth(t *testing.T) {
	v := makeCappedPanelView(256)
	v.Observe.Exit.Now = ""
	v.Router.NodeGroups = make([]routerNodeGroup, 128)
	for i := range v.Router.NodeGroups {
		members := make([]int, 256)
		for j := range members {
			members[j] = j
		}
		v.Router.NodeGroups[i] = routerNodeGroup{Source: "feed", Index: i, Label: fmt.Sprintf("group-%d", i), Members: members}
	}
	raw := viewBytes(v)
	if len(raw) > 16384 {
		t.Fatalf("view is %d bytes", len(raw))
	}
	var got panelView
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	retained := 0
	for _, p := range got.Observe.Providers.Items {
		retained += len(p.Health)
	}
	if retained <= 1 {
		t.Fatalf("optional group members crowded out visible health: kept %d nodes", retained)
	}
	for _, group := range got.Router.NodeGroups {
		if len(group.Members) != 0 {
			t.Fatal("oversized node group members were retained")
		}
	}
}

func makeCappedPanelView(n int) panelView {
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
