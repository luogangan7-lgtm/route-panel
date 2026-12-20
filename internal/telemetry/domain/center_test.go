package domain

import "testing"

func TestCenterOpSyntax(t *testing.T) {
	ok := []CenterOp{
		{Kind: "delay", Node: "home:0"},
		{Kind: "delay", Provider: "feed"},
		{Kind: "delay", Provider: "p0"},
		{Kind: "refresh", Provider: "feed"},
		{Kind: "select", Group: "ENTRY", Node: "home:1"},
		{Kind: "select", Group: "ENTRY", Node: "DIRECT"},
		{Kind: "select", Group: "ENTRY", Node: "auto"},
		{Kind: "auto", Group: "ENTRY"},
		{Kind: "measure"},
	}
	for _, op := range ok {
		if !op.Valid() {
			t.Fatalf("rejected %+v", op)
		}
	}
	bad := []CenterOp{
		{Kind: "delay", Node: "home:0", Provider: "feed"},
		{Kind: "delay", Node: "https://secret.invalid/a"},
		{Kind: "delay", Node: "../x"},
		{Kind: "delay", Provider: "feed:0"},
		{Kind: "refresh", Provider: "https://secret.invalid"},
		{Kind: "refresh", Provider: "p:0"},
		{Kind: "select", Group: "ENTRY", Node: "home:256"},
		{Kind: "select", Group: "has space", Node: "DIRECT"},
		{Kind: "select", Group: "ENTRY", Node: "node name"},
		{Kind: "auto", Group: "ENTRY", Node: "home:0"},
		{Kind: "measure", Provider: "feed"},
		{Kind: "exec", Node: "home:0"},
		{Kind: "delay", Node: "home:0:1"},
	}
	for _, op := range bad {
		if op.Valid() {
			t.Fatalf("accepted %+v", op)
		}
	}
}

func TestEventCodeFiltersRawText(t *testing.T) {
	if code, ok := EventCode("apply", "applied"); !ok || code != "apply" {
		t.Fatal(code, ok)
	}
	if code, ok := EventCode("rollback", "preview"); !ok || code != "rollback" {
		t.Fatal("rollback preview", code, ok)
	}
	if code, ok := EventCode("preview", "preview"); !ok || code != "preview" {
		t.Fatal("preview", code, ok)
	}
	if code, ok := EventCode("router_apply", "network_failed"); !ok || code != "network" {
		t.Fatal(code, ok)
	}
	if code, ok := EventCode("observe_delay", "delay_ok"); !ok || code != "delay" {
		t.Fatal(code, ok)
	}
	if code, ok := EventCode("observe_measure", "unavailable"); ok || code != "" {
		t.Fatal("measure recorded", code, ok)
	}
	for _, raw := range []string{"https://secret.invalid/path", "node-private", "dial tcp", ""} {
		if code, ok := EventCode("apply", raw); ok || code != "" {
			t.Fatalf("stored %q as %s", raw, code)
		}
	}
	if !KnownEvent("fail") || KnownEvent("https://secret.invalid") {
		t.Fatal("event vocabulary")
	}
	if NotMeasured().State != Unavailable || NotMeasured().Reason != "not_measured" || NotMeasured().Value != nil {
		t.Fatal("measurement must stay unavailable")
	}
}
