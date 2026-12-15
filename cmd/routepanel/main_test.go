//go:build !routepanel_trial

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

func TestServeRequiresOneCoreSource(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("standalone management is Linux-only")
	}
	for _, flags := range [][]string{
		{}, {"-core-gzip", "relative.gz"}, {"-core", "/core", "-core-gzip", "/core.gz"},
		{"-core-gzip", "/core.gz", "-core", "/core"}, {"-core-gzip", "", "-core", "/core"},
	} {
		args := []string{"serve", "-state", filepath.Join(t.TempDir(), "absent"), "-sha256", strings.Repeat("1", 64)}
		if code := run(t.Context(), append(args, flags...), "", io.Discard, io.Discard); code != 2 {
			t.Fatalf("ambiguous or missing core source %v returned %d", flags, code)
		}
	}
}

func TestColdStartTakesOnlyPrivateLocations(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("standalone management is Linux-only")
	}
	for _, flags := range [][]string{
		{}, {"-work", "relative"}, {"-work", "/ram", "-resume", "unconfirmed"},
		{"-work", "/ram", "-core-gzip", "/other.gz"}, {"-work", "/ram", "-sha256", strings.Repeat("1", 64)},
	} {
		args := []string{"cold-start", "-state", filepath.Join(t.TempDir(), "absent")}
		if code := run(t.Context(), append(args, flags...), "", io.Discard, io.Discard); code != 2 {
			t.Fatalf("invalid cold start flags %v returned %d", flags, code)
		}
	}
}

func TestLocalCollectorRequiresExplicitScope(t *testing.T) {
	t.Setenv("ROUTEPANEL_CORE_PID", "")
	for _, args := range [][]string{
		{"snapshot", "-mc2"}, {"dashboard", "-mc2"}, {"snapshot", "-mc2", "-active"},
		{"snapshot", "-active", "-port", "1", "-mc2"}, {"dashboard", "-mc2", "-port", "1", "-active"},
		{"device", "-mc2", "-active"}, {"device", "-local", "-active", "-port", "1"},
		{"snapshot", "-local"}, {"snapshot", "-local", "-active"}, {"dashboard", "-local", "-port", "1"},
		{"snapshot", "-local", "-active", "-port", "1"}, {"dashboard", "-local", "-active", "-port", "0"},
	} {
		var out, diag bytes.Buffer
		if run(t.Context(), args, "test-only", &out, &diag) != 2 || out.Len() != 0 || strings.Contains(diag.String(), "test-only") {
			t.Fatal("implicit or ambiguous controller", args)
		}
	}
	for _, args := range [][]string{{"snapshot", "--help"}, {"dashboard", "-h"}} {
		var out bytes.Buffer
		if run(t.Context(), args, "", &out, io.Discard) != 0 || strings.Contains(out.String(), "-mc2") || !strings.Contains(out.String(), "-local -active -port") || !strings.Contains(out.String(), "ROUTEPANEL_CORE_PID") {
			t.Fatal("missing foreground collector help")
		}
	}
}

type cancelOnWrite struct{ cancel context.CancelFunc }

func (w cancelOnWrite) Write(p []byte) (int, error) {
	w.cancel()
	return len(p), nil
}

func TestNoImplicitEndpointOrSecretOnCommandLine(t *testing.T) {
	for _, args := range [][]string{
		nil, {"snapshot"}, {"snapshot", "-port", "127.0.0.1:9090"}, {"snapshot", "-port", "0"},
		{"snapshot", "-port", "9090", "-token", "hidden-value"},
		{"snapshot", "-port", "9090", "-samples", "31"}, {"snapshot", "-port", "9090", "-samples", "0"},
		{"snapshot", "-port", "9090", "unexpected"}, {"apply", "-port", "9090"},
		{"dashboard", "-port", "0"}, {"dashboard", "-samples", "3"},
		{"dashboard", "-asus", "-port", "9090"}, {"dashboard", "-token", "hidden-value"},
	} {
		var out, diagnostic bytes.Buffer
		if code := run(t.Context(), args, "hidden-value", &out, &diagnostic); code != 2 || out.Len() != 0 || strings.Contains(diagnostic.String(), "hidden-value") {
			t.Fatal("settings were not rejected safely", code)
		}
	}
	var out bytes.Buffer
	if code := run(t.Context(), []string{"snapshot", "-port", "9090"}, "", &out, &out); code != 2 {
		t.Fatal("missing credential accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	out.Reset()
	if code := run(ctx, []string{"snapshot", "-port", "9090"}, "hidden-value", &out, &out); code != 130 || out.Len() != 0 {
		t.Fatal("canceled observation started")
	}
}

func TestSnapshotCommand(t *testing.T) {
	for _, tc := range []struct {
		mode, inventory string
		exit            int
	}{{"rule", "[]", 0}, {"rule", "null", 1}, {"unknown-device-value", "[]", 1}} {
		t.Run(tc.mode+"/"+tc.inventory, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Header.Get("Authorization") == "" {
					w.WriteHeader(401)
					fmt.Fprint(w, `{"message":"Unauthorized"}`)
					return
				}
				switch r.URL.Path {
				case "/version":
					fmt.Fprint(w, `{"meta":true,"version":"1.19.35"}`)
				case "/group":
					fmt.Fprint(w, `{"proxies":[]}`)
				case "/configs":
					fmt.Fprintf(w, `{"mode":%q}`, tc.mode)
				case "/providers/proxies":
					fmt.Fprintf(w, `{"providers":{"p":{"name":"p","type":"Proxy","vehicleType":"Inline","proxies":%s}}}`, tc.inventory)
				case "/providers/rules":
					fmt.Fprint(w, `{"providers":{}}`)
				case "/traffic":
					fmt.Fprintln(w, `{"up":0,"down":0,"upTotal":0,"downTotal":0}`)
				default:
					t.Error("unexpected endpoint")
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			u, _ := url.Parse(srv.URL)
			var out, diagnostic bytes.Buffer
			code := run(t.Context(), []string{"snapshot", "-port", u.Port()}, "fixture-value", &out, &diagnostic)
			if code != tc.exit || diagnostic.Len() != 0 || !json.Valid(out.Bytes()) || strings.Count(out.String(), "\n") != 1 {
				t.Fatal("invalid command output", code)
			}
			if strings.Contains(out.String(), "fixture-value") || strings.Contains(out.String(), "unknown-device-value") || !strings.Contains(out.String(), `"terminalPrivacy":"unknown"`) || !strings.Contains(out.String(), `"downloadBytesPerSecond":"0"`) {
				t.Fatal("incorrect or unsafe projection")
			}
			if (tc.inventory == "null") != strings.Contains(out.String(), `"reportedNodes":null`) {
				t.Fatal("unknown inventory and zero conflated")
			}
			out.Reset()
			code = run(t.Context(), []string{"dashboard", "-port", u.Port()}, "fixture-value", &out, &diagnostic)
			if code != tc.exit || diagnostic.Len() != 0 || !strings.HasPrefix(out.String(), "<!doctype html>") ||
				strings.Contains(out.String(), "fixture-value") || strings.Contains(out.String(), "unknown-device-value") ||
				!strings.Contains(out.String(), `"window":[{"at":`) || !strings.Contains(out.String(), `"uploadBytesPerSecond":"0"`) {
				t.Fatal("dashboard did not use the sanitized observation", code)
			}
		})
	}
}

func TestCancelWhileWaitingForResponse(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	var out bytes.Buffer
	if code := run(ctx, []string{"snapshot", "-port", u.Port()}, "test-only", &out, io.Discard); code != 130 || out.Len() != 0 {
		t.Fatal("cancellation while awaiting controller", code)
	}
}

func TestDashboardStopsBeforeRequestedSample(t *testing.T) {
	for _, tc := range []struct{ reason, message string }{
		{"denied", "控制器拒绝读取，采样已停止。未生成仪表盘。"},
		{"unprotected", "无法确认控制器的认证保护，采样已停止。未生成仪表盘。"},
		{"unsupported", "采样提前停止，未生成仪表盘。"},
		{"process_changed", "内核进程已变更，采样已停止。未生成仪表盘。"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			read := func(context.Context) domain.Snapshot {
				return domain.Snapshot{Controller: domain.Reading[string]{State: domain.Unavailable, Reason: tc.reason}}
			}
			var out, diagnostic bytes.Buffer
			code := collectSamples(t.Context(), read, 2, true, false, &out, &diagnostic)
			if code != 1 || out.Len() != 0 || diagnostic.String() != tc.message+"\n" {
				t.Fatalf("code %d, HTML bytes %d, diagnostic %q", code, out.Len(), diagnostic.String())
			}
		})
	}
}

func TestDashboardLosesProtectionAfterSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reads := 0
		read := func(context.Context) domain.Snapshot {
			reads++
			if reads == 1 {
				return domain.Snapshot{
					Controller: domain.Known("v1.19.35"), Mode: domain.Known("rule"),
					Groups: domain.Known([]domain.Group{}), Providers: domain.Known([]domain.Provider{}),
					Rules: domain.Known(domain.RuleStats{}), Traffic: domain.Known(domain.Traffic{}),
				}
			}
			return domain.Snapshot{Controller: domain.Reading[string]{State: domain.Unavailable, Reason: "unprotected"}}
		}
		var out, diagnostic bytes.Buffer
		code := collectSamples(t.Context(), read, 3, true, false, &out, &diagnostic)
		if reads != 2 || code != 1 || out.Len() != 0 || diagnostic.String() != "无法确认控制器的认证保护，采样已停止。未生成仪表盘。\n" {
			t.Fatalf("reads %d, code %d, HTML bytes %d, diagnostic %q", reads, code, out.Len(), diagnostic.String())
		}
	})
}

func TestCancelWhileWritingEarlyStopDiagnostic(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	read := func(context.Context) domain.Snapshot {
		return domain.Snapshot{Controller: domain.Reading[string]{State: domain.Unavailable, Reason: "denied"}}
	}
	var out, diagnostic bytes.Buffer
	code := collectSamples(ctx, read, 2, true, false, &out, io.MultiWriter(&diagnostic, cancelOnWrite{cancel}))
	if code != 130 || out.Len() != 0 || diagnostic.String() != "控制器拒绝读取，采样已停止。未生成仪表盘。\n" {
		t.Fatalf("code %d, HTML bytes %d, diagnostic %q", code, out.Len(), diagnostic.String())
	}
}

func TestDashboardWithoutController(t *testing.T) {
	var out, diagnostic bytes.Buffer
	if code := run(t.Context(), []string{"dashboard"}, "hidden-value", &out, &diagnostic); code != 0 ||
		diagnostic.Len() != 0 || strings.Contains(out.String(), "hidden-value") ||
		!strings.Contains(out.String(), `id="data">null</script>`) {
		t.Fatal("empty viewer requires no credentials or default device")
	}
}

func TestActiveOptIn(t *testing.T) {
	if os.Args[0] == "routepanel-cli-test-core" {
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			t.Fatal(err)
		}
		return
	}
	var out, diagnostic bytes.Buffer
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"message":"Unauthorized"}`)
			return
		}
		switch r.URL.Path {
		case "/version":
			fmt.Fprint(w, `{"meta":true,"version":"v1.19.35"}`)
		case "/configs":
			fmt.Fprint(w, `{"mode":"rule"}`)
		case "/providers/proxies", "/providers/rules":
			fmt.Fprint(w, `{"providers":{}}`)
		case "/group":
			fmt.Fprint(w, `{"proxies":[]}`)
		case "/connections":
			fmt.Fprint(w, `{"connections":null}`)
		case "/traffic":
			fmt.Fprintln(w, `{"down":12,"up":0,"upTotal":0,"downTotal":12}`)
		default:
			t.Errorf("unapproved endpoint %q", r.URL.Path)
		}
	}))
	defer srv.Close()
	addr, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port := addr.Port()
	for _, cmd := range []string{"snapshot", "dashboard"} {
		ctx, cancel := context.WithCancel(t.Context())
		code := run(ctx, []string{cmd, "-active", "-port", port}, "test-only", cancelOnWrite{cancel}, io.Discard)
		cancel()
		if code != 130 {
			t.Fatal("cancellation during final write lost", cmd, code)
		}
		out.Reset()
		if code := run(t.Context(), []string{cmd, "-active", "-port", port}, "test-only", &out, &diagnostic); code != 0 || !strings.Contains(out.String(), `"activeExits":{"state":"observed","value":{"total":0`) {
			t.Fatal(cmd, code)
		}
	}
	if runtime.GOOS != "linux" {
		return
	}
	// This disposable process stands in for the explicitly held local core.
	image, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "mihomo")
	if err := os.WriteFile(path, image, 0700); err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(t.Context(), path, "-test.run=^TestActiveOptIn$")
	child.Args[0] = "routepanel-cli-test-core"
	pipe, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { pipe.Close(); _ = child.Wait() }()
	t.Setenv("ROUTEPANEL_CORE_PID", strconv.Itoa(child.Process.Pid))
	for _, cmd := range []string{"snapshot", "dashboard"} {
		out.Reset()
		if code := run(t.Context(), []string{cmd, "-local", "-active", "-port", port}, "test-only", &out, &diagnostic); code != 0 || !strings.Contains(out.String(), `"bootId":"`) || !strings.Contains(out.String(), `"activeExits":{"state":"observed"`) {
			t.Fatalf("%s did not sample the explicitly held core, exit %d", cmd, code)
		}
	}
	for _, args := range [][]string{{"snapshot", "-mc2", "-active"}, {"dashboard", "-mc2", "-active", "-port", port}} {
		out.Reset()
		diagnostic.Reset()
		if run(t.Context(), args, "test-only", &out, &diagnostic) != 2 || out.Len() != 0 || diagnostic.String() != usage+"\n" {
			t.Fatal("old collector entry accepted or recognized", args)
		}
	}
	for _, bad := range []string{"", "1", "-1", "0" + strconv.Itoa(child.Process.Pid), "+" + strconv.Itoa(child.Process.Pid)} {
		t.Setenv("ROUTEPANEL_CORE_PID", bad)
		out.Reset()
		if code := run(t.Context(), []string{"snapshot", "-local", "-active", "-port", port}, "test-only", &out, &diagnostic); code != 2 || out.Len() != 0 {
			t.Fatalf("accepted invalid PID %q", bad)
		}
	}
	t.Setenv("ROUTEPANEL_CORE_PID", strconv.Itoa(child.Process.Pid))
	for _, address := range []string{"localhost:9090", "0.0.0.0:9090", "[::1]:9090", "192.0.2.1:9090", "192.168.1.1:8123", "169.254.1.2:8200", "127.0.0.1:0", "127.0.0.1:1/", "127.0.0.1:80?x=1"} {
		out.Reset()
		if code := run(t.Context(), []string{"snapshot", "-local", "-active", "-port", address}, "test-only", &out, &diagnostic); code != 2 || out.Len() != 0 {
			t.Fatalf("accepted host input %q", address)
		}
	}
}

func TestUnpairedCLIWillNotAuthorize(t *testing.T) {
	t.Setenv("ROUTEPANEL_VIEW_REQUEST", "12345678.1800000000."+strings.Repeat("0", 128))
	var output bytes.Buffer
	for _, action := range []string{"init-viewer", "prepare-viewer", "check-viewer", "remove-viewer"} {
		if got := run(t.Context(), []string{action}, "", &output, &output); got != 1 || output.Len() != 0 {
			t.Fatal("unpaired reader must decline without output", action, got)
		}
	}
}

func TestDeviceDistributionHasNoSamplingPath(t *testing.T) {
	var out bytes.Buffer
	if run(t.Context(), []string{"device"}, "test-only", &out, &out) != 0 || out.String() != "rp1.locked" {
		t.Error("distribution must refuse the device reader")
	}
	out.Reset()
	if run(t.Context(), []string{"device-page"}, "", &out, &out) != 0 || !strings.Contains(out.String(), "私有采样已关闭") {
		t.Error("trial page must explain the gate")
	}
	for _, forbidden := range []string{"<script", "<input", "fetch(", "routepanel_read.sh", "connect-src 'self'"} {
		if strings.Contains(out.String(), forbidden) {
			t.Error("active trial page", forbidden)
		}
	}
}
