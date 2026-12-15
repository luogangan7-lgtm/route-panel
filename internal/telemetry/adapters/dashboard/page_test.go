package dashboard

import (
	"bytes"
	"strings"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/application"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

func TestDeviceEvidence(t *testing.T) {
	input := `{"model":"RT-AX82U","firmware":"3004.388.10_2","samples":[{"at":4000,"rx":0,"tx":7.25,"cpu":[0,3,99],"used":256,"free":256,"total":512}],"plugin":{"version":"1.3.1.A32","core":"v1.19.35","at":6000,"before":1000,"sameStart":true,"running":true,"guard":false},"terminal":{"at":7000,"domestic":true,"overseas":true}}`
	for _, tc := range []struct {
		old, change string
	}{
		{"", ""},
		{`"rx":0`, `"rx":null`},
		{`"tx":7.25`, `"tx":null`},
		{`"tx":7.25`, `"tx":-1`},
		{`"rx":0,`, ""},
		{`"guard":false`, `"guard":null`},
		{`[0,3,99]`, `[0,3,101]`},
		{`"before":1000`, `"before":6000`},
		{"RT-AX82U", "private-address"},
		{"3004.388.10_2", "3004.388.99_1"},
		{"1.3.1.A32", "</script><script>private-address"},
		{`"at":4000`, `"key":"private-address","at":4000`},
		{`"at":4000`, `"at":-1`},
		{"}}", "}}{}"},
		{"}}", "}}" + strings.Repeat(" ", 65536)},
	} {
		var out bytes.Buffer
		err := Router(&out, strings.NewReader(strings.Replace(input, tc.old, tc.change, 1)))
		if tc.old == "" {
			if err != nil || !strings.Contains(out.String(), `"tx":7.25`) || !strings.Contains(out.String(), "网络总览") {
				t.Fatal("valid UI observation lost", err)
			}
		} else if err == nil || out.Len() != 0 {
			t.Error("invalid evidence accepted", tc.old)
		}
	}
}

func TestRenderWindow(t *testing.T) {
	var out bytes.Buffer
	f := application.Frame{Snapshot: domain.Snapshot{Source: "mihomo", AtMS: 3000}, Window: []application.Point{
		{AtMS: 1000, Traffic: &domain.Traffic{DownloadTotal: 1 << 60}},
		{AtMS: 3000},
	}}
	if err := Kernel(&out, f); err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{`"downloadTotalBytes":"1152921504606846976"`, `"at":3000,"traffic":null`, `default-src 'none'`, `script-src 'sha256-`} {
		if !strings.Contains(out.String(), marker) {
			t.Error("missing", marker)
		}
	}
}

func TestPrivateViewIsSeparate(t *testing.T) {
	var view, trial, device, local bytes.Buffer
	if TailnetPage(&view) != nil || TrialPage(&trial) != nil || DevicePage(&device) != nil || Empty(&local) != nil {
		t.Fatal("render")
	}
	if !strings.Contains(view.String(), "connect-src 'self'") || !strings.Contains(view.String(), `"tailnet":true`) {
		t.Fatal("missing private view")
	}
	for _, out := range []string{trial.String(), device.String(), local.String()} {
		if strings.Contains(out, `"tailnet":true`) {
			t.Fatal("private reads enabled on an existing entry")
		}
	}
	if !strings.Contains(trial.String(), "私有采样已关闭") || strings.Contains(trial.String(), "<script") {
		t.Fatal("trial must remain static")
	}
}

func TestMerlinPageOnly(t *testing.T) {
	var live, offline bytes.Buffer
	if DevicePage(&live) != nil || Empty(&offline) != nil || !strings.HasPrefix(live.String(), "\ufeff") {
		t.Fatal("render")
	}
	for _, m := range []string{"connect-src 'self'", "routepanel_read.sh", "/Module_routepanel.asp", `"live":true`, `credentials: "same-origin"`, `redirect: "error"`, `fetch("/_api/"`, `"Ed25519",false,["sign"]`, "RoutePanel.v2.sample.", "RoutePanel.v2.prepare.", "/user/routepanel-check.asp", "选择查看凭证", "await signedIn("} {
		if !strings.Contains(live.String(), m) || strings.Contains(offline.String(), m) {
			t.Error("firmware-only behavior", m)
		}
	}
	for _, m := range []string{"Authorization", "localStorage", "sessionStorage", "document.cookie", "http://127.", "merlinclash_set", "/connections", "/_temp/"} {
		if strings.Contains(live.String(), m) {
			t.Error("raw controller access or persistence", m)
		}
	}
}
