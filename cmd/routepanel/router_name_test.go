//go:build routepanel_center && routepanel_router && !routepanel_trial

package main

import (
	"encoding/json"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/adapters/provider"
)

func TestRouterSourceNamePersistsAndRenames(t *testing.T) {
	eng, net := &memEngine{}, &memNet{}
	p := testPanel(t, eng, net)
	confirm := previewRouter(t, p, richRouter("https://127.0.0.1/sub?token=SENTINEL-NAME", false, false), false, 0)
	if got := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); got != "applied" {
		t.Fatal(got)
	}
	if got := p.execute(panelCommand{Action: "router_source_add", SourceID: "named", SourceName: "  Office East  ", SourceURL: "https://extra.example/sub", SourceInterval: 3600, SourcePools: []string{"manual"}, Revision: 1}); got != "preview" {
		t.Fatal(got)
	}
	view := p.view("preview")
	if view.Router == nil || view.Router.Sources[len(view.Router.Sources)-1].Label != "Office East" || view.Preview == nil || view.Preview.SuggestedName != "Office East" {
		t.Fatalf("preview did not expose display name consistently: %#v", view)
	}
	if p.router == nil || p.router.summary.Sources[len(p.router.summary.Sources)-1].Label != "Office East" || !p.router.summary.Sources[len(p.router.summary.Sources)-1].UserNamed {
		t.Fatalf("source display missing: %#v", p.router)
	}
	confirm = p.router.confirm
	if got := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 1}); got != "applied" {
		t.Fatal(got)
	}
	if got := p.execute(panelCommand{Action: "router_source_rename", SourceID: "named", SourceName: "Renamed East", Revision: 2}); got != "preview" {
		t.Fatal(got)
	}
	got := p.router.summary.Sources[len(p.router.summary.Sources)-1]
	if got.ID != "named" || got.Label != "Renamed East" || !got.UserNamed {
		t.Fatalf("rename changed ID or missed label: %#v", got)
	}
	confirm = p.router.confirm
	if got := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 2}); got != "applied" {
		t.Fatal(got)
	}
	rec, err := p.files.Router(eng.change)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Sources []map[string]any `json:"sources"`
		Pools   []struct {
			Sources []string `json:"sources"`
		} `json:"pools"`
	}
	if err := json.Unmarshal(rec.Profile, &doc); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, src := range doc.Sources {
		if src["id"] == "named" {
			found = src["label"] == "Renamed East" && src["userNamed"] == true
		}
	}
	if !found || len(doc.Pools) == 0 {
		t.Fatalf("saved rename or pool reference missing: %s", rec.Profile)
	}
	for _, sourceID := range doc.Pools[0].Sources {
		if sourceID == "named" {
			return
		}
	}
	t.Fatal("rename broke pool reference")
}

func TestRouterSourceRenameRejectsUnsafeName(t *testing.T) {
	for _, label := range []string{"https://bad.example", "abcdefghijklmnop", "line\nfeed", ""} {
		if got := provider.SanitizeLabel(label); got != "" {
			t.Errorf("unsafe label %q accepted as %q", label, got)
		}
	}
	id, label := autoSourceName(`attachment; filename="Tokyo East.yaml"`, "https://unused.example/sub")
	if id == "" || label != "Tokyo East" {
		t.Fatalf("content-disposition suggestion = (%q, %q)", id, label)
	}
	if _, label = autoSourceName("", "https://tokyo.example/sub?token=private"); label != "tokyo.example" {
		t.Fatalf("hostname fallback = %q", label)
	}
	if got, code := summarize([]byte(`{"sources":[{"id":"sub-1234","type":"http","label":"Tokyo East","userNamed":false}],"pools":[{"id":"manual","type":"select","sources":["sub-1234"]}],"fallback":"manual"}`)); code != "" || got.Sources[0].Label != "Tokyo East" || got.Sources[0].UserNamed {
		t.Fatalf("auto label did not survive summary: %#v %s", got, code)
	}
	eng, net := &memEngine{}, &memNet{}
	p := testPanel(t, eng, net)
	confirm := previewRouter(t, p, richRouter("https://127.0.0.1/sub", false, false), false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	if code := p.execute(panelCommand{Action: "router_source_rename", SourceID: "feed", SourceName: "https://bad.example", Revision: 1}); code != "router_source" {
		t.Fatalf("unsafe rename: %s", code)
	}
}
