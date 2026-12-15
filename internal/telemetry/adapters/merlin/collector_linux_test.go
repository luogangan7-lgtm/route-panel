//go:build !routepanel_trial

package merlin

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

// The fixture can exec a second image without changing its PID or start time.
func TestCollectorFixture(t *testing.T) {
	if os.Args[0] != "routepanel-test-core" {
		return
	}
	fmt.Println("ready")
	path, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err == io.EOF {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Fatal(syscall.Exec(strings.TrimSuffix(path, "\n"), os.Args, os.Environ()))
}

func collectorImage(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "mihomo")
	if err := os.WriteFile(path, data, 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

type coreFixture struct {
	cmd    *exec.Cmd
	input  io.WriteCloser
	output *bufio.Reader
}

func startCore(t *testing.T, path string, byFD bool) coreFixture {
	t.Helper()
	entry := path
	var extra []*os.File
	if byFD {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		extra = []*os.File{f}
		entry = "/proc/self/fd/3"
	}
	cmd := exec.CommandContext(t.Context(), entry, "-test.run=^TestCollectorFixture$")
	cmd.Args[0] = "routepanel-test-core"
	cmd.ExtraFiles = extra
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	c := coreFixture{cmd, in, bufio.NewReader(out)}
	c.ready(t)
	return c
}

func (c coreFixture) ready(t *testing.T) {
	t.Helper()
	if line, err := c.output.ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("child did not start: %q %v", line, err)
	}
}

func TestLocalCollectorPinnedLifetime(t *testing.T) {
	core := startCore(t, collectorImage(t), true).cmd
	stop := func() { _ = core.Process.Kill(); _ = core.Wait() }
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
	port := server.Listener.Addr().(*net.TCPAddr).Port
	for _, pid := range []int{0, -1, 1, os.Getpid()} {
		if _, err := LocalCollector(pid, port, "fixture"); err == nil {
			t.Fatal("invalid process")
		}
	}
	pid := core.Process.Pid
	if _, err := LocalCollector(pid, port, ""); err == nil || calls.Load() != 0 {
		t.Fatal("read without local settings")
	}
	read, err := LocalCollector(pid, port, "fixture")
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

func TestLocalCollectorRejectsUnrelatedImage(t *testing.T) {
	for _, name := range []string{"clash", "mihomo"} {
		t.Run(name, func(t *testing.T) {
			alias := filepath.Join(t.TempDir(), name)
			if err := os.Symlink("/proc/self/exe", alias); err != nil {
				t.Fatal(err)
			}
			c := startCore(t, alias, false)
			if _, err := LocalCollector(c.cmd.Process.Pid, 1, "fixture"); err == nil {
				t.Fatal("an executable alias or process name cannot establish core identity")
			}
		})
	}
}

func TestLocalCollectorRejectsExecReplacement(t *testing.T) {
	first, second := collectorImage(t), collectorImage(t)
	child := startCore(t, first, false)
	pid := child.cmd.Process.Pid
	before, err := coreInstance(pid)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer server.Close()
	read, err := LocalCollector(pid, server.Listener.Addr().(*net.TCPAddr).Port, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	replace := func(path string) {
		t.Helper()
		if _, err := fmt.Fprintln(child.input, path); err != nil {
			t.Fatal(err)
		}
		child.ready(t)
	}
	replace(second)
	after, err := coreInstance(pid)
	if err != nil || before.start != after.start || before.pid != after.pid || before == after {
		t.Fatalf("same-PID replacement not distinguished: %+v %+v %v", before, after, err)
	}
	if got := read(t.Context()); got.Controller.Reason != "process_changed" || got.BootID != "" {
		t.Fatal("accepted replacement image")
	}
	replace(first)
	if got := read(t.Context()); got.Controller.Reason != "process_changed" || calls.Load() != 0 {
		t.Fatal("revoked collector resumed or contacted a controller")
	}
}

func TestLocalCollectorRejectsStoppedZombieAndGone(t *testing.T) {
	child := startCore(t, collectorImage(t), false)
	pid := child.cmd.Process.Pid
	if err := child.cmd.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	var status syscall.WaitStatus
	if _, err := syscall.Wait4(pid, &status, syscall.WUNTRACED, nil); err != nil || !status.Stopped() {
		t.Fatal("child did not stop", err)
	}
	if _, err := coreInstance(pid); err == nil {
		t.Fatal("accepted stopped core")
	}
	if err := child.cmd.Process.Signal(syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	if err := child.input.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, child.output); err != nil {
		t.Fatal(err)
	}
	statPath := "/proc/" + strconv.Itoa(pid) + "/stat"
	deadline := time.Now().Add(time.Second)
	for {
		stat, err := os.ReadFile(statPath)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(stat), ") Z ") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child did not enter zombie state")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := coreInstance(pid); err == nil {
		t.Fatal("accepted zombie")
	}
	if err := child.cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := coreInstance(pid); err == nil {
		t.Fatal("accepted missing identity")
	}
}

func TestManagedCollectorAcceptsOnlyPinnedImage(t *testing.T) {
	path := collectorImage(t)
	want, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	child := startCore(t, path, true)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	pid := child.cmd.Process.Pid
	if _, err := ManagedCollector(pid, 19090, "fixture", want); err != nil {
		t.Fatal("verified unlinked image rejected")
	}
	other, err := os.Stat(collectorImage(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []os.FileInfo{nil, other} {
		if _, err := ManagedCollector(pid, 19090, "fixture", bad); err == nil {
			t.Fatal("wrong identity accepted")
		}
	}
	if _, err := LocalCollector(pid, 19090, "fixture"); err == nil {
		t.Fatal("unverified image accepted")
	}
}
