package merlin

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

func TestLocalCollectorPinnedLifetime(t *testing.T) {
	// Run our own child. Some coreutils builds refuse a renamed sleep.
	if filepath.Base(os.Args[0]) == "clash" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	// The fake controller and the disposable process have separate lifetimes.
	// Killing just the process must end collection even if HTTP is still up.
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "clash")
	if err := os.Symlink(executable, path); err != nil {
		t.Fatal(err)
	}
	core := exec.CommandContext(t.Context(), path, "-test.run=^TestLocalCollectorPinnedLifetime$")
	if _, err := core.StdinPipe(); err != nil {
		t.Fatal(err)
	}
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
	var reading atomic.Int32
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
		case "/providers/proxies":
			fmt.Fprint(w, `{"providers":{"p":{"name":"p","type":"Proxy","vehicleType":"HTTP","proxies":[{"name":"n","provider-name":"p","type":"Http"}]}}}`)
		case "/connections":
			if terminate.Load() {
				stop()
				close(gone)
			}
			switch n := reading.Load(); n {
			case 0:
				fmt.Fprint(w, `{"connections":null}`)
			case 3:
				fmt.Fprint(w, `{}`)
			case 5:
				w.WriteHeader(http.StatusUnauthorized)
			default:
				// Keep back-to-back test reads in distinct millisecond windows.
				time.Sleep(3 * time.Millisecond)
				fmt.Fprintf(w, `{"connections":[{"id":"00000000-7777-4444-8aaa-000000000001","start":"2026-01-02T03:04:05Z","chains":["n"],"providerChains":["p"],"download":%d,"upload":10}]}`, n*120)
			}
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
	for n := int32(1); n <= 7; n++ {
		reading.Store(n)
		frame := read(t.Context())
		if n == 5 {
			if frame.Controller.Reason != "denied" || frame.Active != nil || frame.ExitWindow != nil || frame.Traffic.Value != nil {
				t.Fatal("denied read kept a private measurement")
			}
			continue
		}
		if frame.Traffic.Value == nil || frame.Traffic.Value.DownloadBPS != 2 || frame.BootID != first.BootID {
			t.Fatalf("read %d lost independent telemetry", n)
		}
		window := frame.ExitWindow
		if n == 2 || n == 7 {
			if window == nil || len(window.Nodes) != 1 || window.ElapsedMS < 1 || window.PreviousUnmatched != 0 {
				t.Fatalf("read %d missing comparable connection: %+v", n, window)
			}
			if window.ReadAtMS <= 0 || window.ReadAtMS > frame.AtMS {
				t.Fatalf("missing connection list timestamp on read %d", n)
			}
			want := domain.NodeTransfer{NodeID: frame.Active.Value.Nodes[0].NodeID, Matched: 1, Moving: 1, Download: 120}
			if window.Nodes[0] != want {
				t.Fatalf("wrong node or bytes on read %d: %+v", n, window.Nodes)
			}
		} else if n == 1 {
			if window != nil && len(window.Nodes) != 0 {
				t.Fatal("new connection credited with its lifetime counters")
			}
		} else if window != nil {
			t.Fatalf("read %d crossed a gap or denial", n)
		}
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
			s.Collector != nil || s.ExitWindow != nil || s.Providers.Value != nil || s.EffectiveExit != domain.Unknown || s.AtMS == 0 || calls.Load() != before {
			t.Fatal("reused a stale core")
		}
	}
}
