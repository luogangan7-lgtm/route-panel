//go:build !routepanel_trial

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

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
		mode string
		exit int
	}{{"rule", 0}, {"unknown-device-value", 1}} {
		t.Run(tc.mode, func(t *testing.T) {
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
				case "/providers/proxies", "/providers/rules":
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

func TestDashboardWithoutController(t *testing.T) {
	var out, diagnostic bytes.Buffer
	if code := run(t.Context(), []string{"dashboard"}, "hidden-value", &out, &diagnostic); code != 0 ||
		diagnostic.Len() != 0 || strings.Contains(out.String(), "hidden-value") ||
		!strings.Contains(out.String(), `id="data">null</script>`) {
		t.Fatal("empty viewer requires no credentials or default device")
	}
}

func TestActiveOptIn(t *testing.T) {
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
		out.Reset()
		if code := run(t.Context(), []string{cmd, "-active", "-port", port}, "test-only", &out, &diagnostic); code != 0 || !strings.Contains(out.String(), `"activeExits":{"state":"observed","value":{"total":0`) {
			t.Fatal(cmd, code)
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
