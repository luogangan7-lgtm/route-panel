package merlin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

func TestLocalCollectorPinnedLifetime(t *testing.T) {
	// The fake controller and the disposable process have separate lifetimes.
	// Killing just the process must end collection even if HTTP is still up.
	path := filepath.Join(t.TempDir(), "clash")
	if err := os.Symlink("/bin/sleep", path); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.CommandContext(t.Context(), path, "0").CombinedOutput(); err != nil {
		canonical := exec.CommandContext(t.Context(), path, "0")
		canonical.Args[0] = "sleep"
		t.Fatalf("temporary sleep alias: %v, %.120q, original argv[0]: %v", err, output, canonical.Run())
	}
	core := exec.CommandContext(t.Context(), path, "60")
	if err := core.Start(); err != nil {
		t.Fatal(err)
	}
	stop := func() { _ = core.Process.Kill(); _ = core.Wait() }
	defer func() {
		if core.ProcessState == nil {
			stop()
		}
	}()
	var calls atomic.Int32
	var terminate atomic.Bool
	gone := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"message":"Unauthorized"}`)
			return
		}
		switch r.URL.Path {
		case "/version":
			fmt.Fprint(w, `{"meta":true,"version":"1.19.35"}`)
		case "/traffic":
			fmt.Fprintln(w, `{"up":1,"down":2,"upTotal":3,"downTotal":4}`)
		case "/connections":
			if terminate.Load() {
				stop()
				close(gone)
			}
			fmt.Fprint(w, `{"connections":null}`)
		default:
			fmt.Fprint(w, `{"mode":"rule","providers":{},"proxies":[]}`)
		}
	}))
	defer server.Close()
	t.Setenv("ROUTEPANEL_MC2_ENDPOINT", strings.TrimPrefix(server.URL, "http://"))
	t.Setenv("ROUTEPANEL_LAN", "127.0.0.1")
	for _, pid := range []string{"", "01", "-1", "1", strconv.Itoa(os.Getpid())} {
		t.Setenv("ROUTEPANEL_MC2_PID", pid)
		if _, err := LocalCollector("fixture"); err == nil {
			t.Fatal("invalid process")
		}
	}
	t.Setenv("ROUTEPANEL_MC2_PID", strconv.Itoa(core.Process.Pid))
	// Only inspect the disposable test process when diagnosing a fixture mismatch.
	if _, err := coreInstance(strconv.Itoa(core.Process.Pid)); err != nil {
		comm, readErr := os.ReadFile(fmt.Sprintf("/proc/%d/comm", core.Process.Pid))
		stop()
		t.Fatalf("test child rejected: comm=%q readErr=%v exit=%d", strings.TrimSpace(string(comm)), readErr, core.ProcessState.ExitCode())
	}
	if _, err := LocalCollector(""); err == nil || calls.Load() != 0 {
		t.Fatal("read without local settings")
	}
	read, err := LocalCollector("fixture")
	if err != nil {
		t.Fatal(err)
	}
	first := read(t.Context())
	if first.Controller.State != domain.Observed || first.Active == nil || first.Active.Value == nil ||
		first.Traffic.Value == nil || first.Traffic.Value.DownloadBPS != 2 || len(first.BootID) != 24 ||
		read(t.Context()).BootID != first.BootID {
		t.Fatal("same process readings unavailable")
	}
	terminate.Store(true)
	lost := read(t.Context())
	select {
	case <-gone:
	default:
		t.Fatal("missing stop during observation")
	}
	before := calls.Load()
	for _, s := range []domain.Snapshot{lost, read(t.Context())} {
		if s.Controller.Reason != "process_changed" || s.BootID != "" || s.Active != nil || s.Traffic.Value != nil ||
			s.Collector != nil || s.Providers.Value != nil || s.EffectiveExit != domain.Unknown || s.AtMS == 0 || calls.Load() != before {
			t.Fatal("reused a stale core")
		}
	}
}
