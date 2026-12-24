//go:build routepanel_center && routepanel_router && !routepanel_trial

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/standalone"
)

const wiredStatusBound = 2 * time.Second

type blockingWiredNet struct {
	memNet
	delay time.Duration
}

func (n *blockingWiredNet) Wired(ctx context.Context) bool {
	timer := time.NewTimer(n.delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

type stallStatusEngine struct {
	*memEngine
	stall time.Duration
}

func (m *stallStatusEngine) Do(r standalone.Request) (standalone.Reply, error) {
	if r.Action == "status" {
		time.Sleep(m.stall)
	}
	return m.memEngine.Do(r)
}

func appliedRouterPanel(t *testing.T, eng *memEngine, net networkLifecycle) *panel {
	t.Helper()
	p := testPanel(t, eng, net)
	doc := richRouter("https://127.0.0.1/sub?token=SENTINEL-URL-DO-NOT-USE", false, false)
	confirm := previewRouter(t, p, doc, false, 0)
	if code := p.execute(panelCommand{Action: "router_apply", Confirm: confirm, Revision: 0}); code != "applied" {
		t.Fatal(code)
	}
	return p
}

func TestPanelStatusReturnsWhenWiredProbeBlocks(t *testing.T) {
	eng := &memEngine{}
	p := appliedRouterPanel(t, eng, &memNet{})
	p.network = &blockingWiredNet{delay: wiredStatusBound + 3*time.Second}
	s := service{p: p, code: "idle"}
	start := time.Now()
	out, quit := s.request([]byte(`{"Action":"status"}`))
	elapsed := time.Since(start)
	if quit {
		t.Fatal("status quit the panel")
	}
	if elapsed > wiredStatusBound+time.Second {
		t.Fatalf("status waited %s for a blocked Wired probe", elapsed)
	}
	var seen panelView
	if json.Unmarshal(out, &seen) != nil || !seen.Known {
		t.Fatalf("status did not return a known view: %s", out)
	}
	if seen.SavedWired || seen.Router != nil && seen.Router.Wired {
		t.Fatal("timed out Wired probe must keep the existing false result")
	}
	assertClean(t, "wired timeout view", string(out))
}

func TestPanelStatusReturnsWhenManagerStatusExceedsBudget(t *testing.T) {
	eng := &memEngine{}
	p := testPanel(t, eng, &memNet{})
	p.engine = (&stallStatusEngine{memEngine: eng, stall: panelRequestBudget + 5*time.Second}).Do
	s := service{p: p, code: "idle"}
	done := make(chan []byte, 1)
	start := time.Now()
	go func() {
		out, _ := s.request([]byte(`{"Action":"status"}`))
		done <- out
	}()
	select {
	case out := <-done:
		elapsed := time.Since(start)
		if elapsed > panelRequestBudget+2*time.Second {
			t.Fatalf("status returned after %s", elapsed)
		}
		var seen panelView
		if json.Unmarshal(out, &seen) != nil || seen.Code != "unknown" || seen.Known {
			t.Fatalf("slow manager status must return unknown: %s", out)
		}
	case <-time.After(panelRequestBudget + 2*time.Second):
		t.Fatal("manager status hung past the software-center request budget")
	}
}

func loaderText(t *testing.T) string {
	t.Helper()
	path := filepath.Join("..", "..", "scripts", "merlin", "center-loader.sh")
	if raw, err := os.ReadFile(path); err == nil && string(raw) != embeddedCenterLoader {
		t.Fatal("embedded center-loader.sh is stale")
	}
	if embeddedCenterLoader == "" || !strings.Contains(embeddedCenterLoader, "digest_is()") {
		t.Fatal("embedded center-loader.sh is missing")
	}
	return embeddedCenterLoader
}

func extractDigestIs(t *testing.T, text string) string {
	t.Helper()
	start := strings.Index(text, "    digest_is() {")
	if start < 0 {
		t.Fatal("digest_is missing")
	}
	rest := text[start:]
	end := strings.Index(rest, "\n    }\n")
	if end < 0 {
		t.Fatal("digest_is end missing")
	}
	return rest[:end+len("\n    }\n")]
}

func runDigestIs(t *testing.T, digestIs, file, want, pathEnv string) (int, time.Duration, string) {
	t.Helper()
	script := "set -efu\nwork=" + filepath.Dir(file) + "\nhash_limit=8\n" + digestIs + "\ndigest_is \"$1\" \"$2\"\n"
	cmd := exec.Command("sh", "-c", script, "digest", file, want)
	cmd.Dir = filepath.Dir(file)
	if pathEnv != "" {
		cmd.Env = append(os.Environ(), "PATH="+pathEnv)
	}
	start := time.Now()
	out, err := cmd.CombinedOutput()
	elapsed := time.Since(start)
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatal(err)
		}
	}
	return code, elapsed, string(out)
}

func TestPanelPrepareCenterRejectsHashMismatch(t *testing.T) {
	digestIs := extractDigestIs(t, loaderText(t))
	dir := t.TempDir()
	file := filepath.Join(dir, "manager")
	if err := os.WriteFile(file, []byte("manager-bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	sum, err := exec.Command("sha256sum", file).Output()
	if err != nil {
		sum, err = exec.Command("shasum", "-a", "256", file).Output()
		if err != nil {
			t.Fatal(err)
		}
	}
	good := strings.Fields(string(sum))[0]
	if code, _, out := runDigestIs(t, digestIs, file, good, ""); code != 0 {
		t.Fatalf("matching hash rejected: %d %s", code, out)
	}
	if code, _, _ := runDigestIs(t, digestIs, file, strings.Repeat("0", 64), ""); code == 0 {
		t.Fatal("prepare_center accepted a manager whose hash does not match")
	}
}

func TestPanelPrepareCenterHashTimeoutFails(t *testing.T) {
	digestIs := extractDigestIs(t, loaderText(t))
	dir := t.TempDir()
	file := filepath.Join(dir, "manager")
	if err := os.WriteFile(file, []byte("manager-bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	stub := "#!/bin/sh\nsleep 12\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "sha256sum"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "openssl"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	pathEnv := bin + string(os.PathListSeparator) + os.Getenv("PATH")
	code, elapsed, _ := runDigestIs(t, digestIs, file, strings.Repeat("a", 64), pathEnv)
	if elapsed > 10*time.Second {
		t.Fatalf("hashing hung for %s", elapsed)
	}
	if code == 0 {
		t.Fatal("hung hash must fail closed")
	}
}
