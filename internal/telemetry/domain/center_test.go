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
	if code, ok := EventCode("observe_measure", "measured"); !ok || code != "measure" {
		t.Fatal(code, ok)
	}
	if code, ok := EventCode("observe_measure", "timeout"); !ok || code != "fail" {
		t.Fatal("measure timeout event", code, ok)
	}
	if code, ok := EventCode("observe_measure", "canceled"); ok || code != "" {
		t.Fatal("measure cancel recorded", code, ok)
	}
	for _, raw := range []string{"https://secret.invalid/path", "node-private", "dial tcp", ""} {
		if code, ok := EventCode("apply", raw); ok || code != "" {
			t.Fatalf("stored %q as %s", raw, code)
		}
	}
	if !KnownEvent("fail") || !KnownEvent("measure") || KnownEvent("https://secret.invalid") {
		t.Fatal("event vocabulary")
	}
	if NotMeasured().State != Unavailable || NotMeasured().Reason != "not_measured" || NotMeasured().Value != nil {
		t.Fatal("measurement must stay unavailable")
	}
}

func TestEventCodeKeepsShareAndSourceFailures(t *testing.T) {
	if got, ok := EventCode("router_share_add", "share_invalid"); !ok || got != "share_invalid" {
		t.Fatalf("share_invalid = %q, %v", got, ok)
	}
	if got, ok := EventCode("router_source_add", "source_failed"); !ok || got != "source_failed" {
		t.Fatalf("source_failed = %q, %v", got, ok)
	}
	if got, ok := EventCode("router_source_add", "router_source"); !ok || got != "router_source" {
		t.Fatalf("router_source = %q, %v", got, ok)
	}
}

func TestCenterUsageKeepsObservedZeroUsedBytes(t *testing.T) {
	used, total := uint64(0), uint64(10737418240)
	usage := CenterUsage{UsedBytes: &used, TotalBytes: &total, ObservedMS: 1}
	if usage.UsedBytes == nil || *usage.UsedBytes != 0 || usage.TotalBytes == nil || *usage.TotalBytes != 10737418240 {
		t.Fatalf("observed zero used quota = %#v", usage)
	}
	if (CenterProvider{ID: "home", Status: "ready"}).Usage != nil {
		t.Fatal("absent usage was fabricated")
	}
}

func TestEventCodePreservesSpecificSafeSubscriptionFailures(t *testing.T) {
	codes := []string{"share_invalid", "router_source", "feed_address", "feed_connect", "feed_certificate", "feed_redirect", "feed_denied", "feed_status", "feed_size", "feed_incomplete", "feed_encoding", "feed_usage", "feed_expired", "feed_format", "feed_nodes", "source_failed"}
	for _, want := range codes {
		if got, ok := EventCode("router_source_add", want); !ok || got != want {
			t.Errorf("EventCode(%q) = %q, %v; want same code", want, got, ok)
		}
		if !KnownEvent(want) {
			t.Errorf("KnownEvent(%q) = false", want)
		}
	}
	for _, raw := range []string{"https://fixture.invalid/?token=x", "node@fixture.invalid"} {
		if got, ok := EventCode("router_source_add", raw); ok || got != "" {
			t.Errorf("EventCode stored raw value %q as %q", raw, got)
		}
	}
}

func TestMeasuredBounds(t *testing.T) {
	delay := 42
	got := Measured(25000, 1000, &delay, MeasureSource, 1700000000000)
	if got.State != Observed || got.DownloadBPS != 25000 || got.Bytes != 25000 || got.Millis != 1000 || got.DelayMS == nil || *got.DelayMS != 42 || got.Source != "controller" || got.AtMS != 1700000000000 {
		t.Fatalf("measured %#v", got)
	}
	zero := Measured(0, 1000, nil, MeasureSource, 1)
	if zero.State != Observed || zero.DownloadBPS != 0 || zero.DelayMS != nil {
		t.Fatalf("zero traffic is an observation %#v", zero)
	}
	badDelay := 60001
	clipped := Measured(10, 5, &badDelay, MeasureSource, 1)
	if clipped.State != Observed || clipped.DelayMS != nil {
		t.Fatalf("out of range delay must be dropped %#v", clipped)
	}
	for _, bad := range []Measure{
		Measured(1, 0, nil, MeasureSource, 1),
		Measured(1, -1, nil, MeasureSource, 1),
		Measured(1, 60001, nil, MeasureSource, 1),
		Measured(1, 1000, nil, "https://secret.invalid", 1),
		Measured(1, 1000, nil, "", 1),
		Measured(1, 1000, nil, MeasureSource, 0),
		Measured(uint64(1)<<33+1, 1000, nil, MeasureSource, 1),
	} {
		if bad.State != Unknown || bad.Reason != "invalid" || bad.DownloadBPS != 0 || bad.Bytes != 0 || bad.Millis != 0 {
			t.Fatalf("accepted invalid sample %#v", bad)
		}
	}
	for _, tc := range []struct {
		reason string
		state  State
	}{
		{"canceled", Unavailable},
		{"timeout", Unavailable},
		{"unavailable", Unavailable},
		{"busy", Unavailable},
		{"denied", Unknown},
		{"invalid", Unknown},
	} {
		f := MeasureFailure(tc.reason)
		if f.State != tc.state || f.Reason != tc.reason || f.DownloadBPS != 0 || f.Bytes != 0 || f.Millis != 0 || f.DelayMS != nil || f.Source != "" || f.AtMS != 0 {
			t.Fatalf("failure %#v", f)
		}
	}
}
