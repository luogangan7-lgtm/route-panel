package coreproc

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const fixtureToken = "disposable.test.token"

type fixture struct {
	Controller, Mixed            int
	Token, Mode, Report, Replace string
}

func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "-t", "-d":
			os.Exit(runFixture(os.Args[1:]))
		case "fixture-parent":
			os.Exit(runFixtureParent(os.Args[2]))
		}
	}
	os.Exit(m.Run())
}

func announce(dir, event string) {
	if err := os.WriteFile(filepath.Join(dir, event), []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		os.Exit(90)
	}
}

func runFixture(args []string) int {
	validate := args[0] == "-t"
	if validate {
		args = args[1:]
	}
	if len(args) != 4 || args[0] != "-d" || args[2] != "-f" {
		return 31
	}
	dir, err := os.Stat(args[1])
	cwd, cwdErr := os.Stat(".")
	file, fileErr := os.Stat(args[3])
	fileDir, parentErr := os.Stat(filepath.Dir(args[3]))
	if err != nil || cwdErr != nil || fileErr != nil || parentErr != nil || !os.SameFile(dir, cwd) || !os.SameFile(dir, fileDir) ||
		dir.Mode().Perm() != 0700 || !file.Mode().IsRegular() || file.Mode().Perm() != 0600 {
		return 32
	}
	data, err := os.ReadFile(args[3])
	var f fixture
	if err != nil || json.Unmarshal(data, &f) != nil || len(os.Environ()) != 0 || strings.Contains(strings.Join(os.Args, " "), f.Token) {
		return 33
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	if validate {
		announce(f.Report, "validated")
		switch f.Mode {
		case "invalid":
			fmt.Fprintln(os.Stderr, "private fixture diagnostic", f.Token)
			return 34
		case "changed-config":
			if os.WriteFile(args[3], []byte("changed by validator"), 0600) != nil {
				return 43
			}
			return 0
		case "stuck-check":
			signal.Ignore(syscall.SIGTERM)
			for {
				time.Sleep(time.Hour)
			}
		}
		if f.Replace != "" {
			// Overwrite the source inode between validation and execution.
			if err := os.WriteFile(f.Replace, []byte("changed source"), 0700); err != nil {
				return 35
			}
		}
		if err := os.WriteFile("checked", []byte(digest), 0600); err != nil {
			return 36
		}
		return 0
	}
	previous, err := os.ReadFile("checked")
	if err != nil || string(previous) != digest {
		return 37
	}
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGUSR1)
	if f.Mode != "foreign-mixed" {
		var l net.Listener
		switch f.Mode {
		case "wildcard-mixed":
			l, err = net.Listen("tcp6", fmt.Sprintf("[::]:%d", f.Mixed))
		case "wildcard4-mixed":
			l, err = net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", f.Mixed))
		default:
			l, err = net.Listen("tcp4", local(f.Mixed))
		}
		if err != nil {
			return 38
		}
		defer l.Close()
	}
	if f.Mode != "foreign-controller" {
		l, err := net.Listen("tcp4", local(f.Controller))
		if err != nil {
			return 39
		}
		defer l.Close()
		go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.URL.Path != "/version" || r.URL.RawQuery != "" {
				http.Error(w, "unknown request", 404)
				return
			}
			if r.Header.Get("Authorization") == "" {
				announce(f.Report, "anonymous")
				if f.Mode != "open" {
					w.WriteHeader(401)
				}
				return
			}
			announce(f.Report, "authenticated")
			if f.Mode == "bad-token" || r.Header.Get("Authorization") != "Bearer "+f.Token {
				w.WriteHeader(403)
				return
			}
			switch f.Mode {
			case "bad-json":
				io.WriteString(w, "{")
			case "oversize":
				io.WriteString(w, strings.Repeat(" ", 5000)+`{"version":"fixture"}`)
			default:
				io.WriteString(w, `{"meta":true,"version":"fixture"}`)
			}
		}))
	}
	announce(f.Report, "running")
	for sig := range signals {
		if sig == syscall.SIGUSR1 {
			return 42
		}
		announce(f.Report, "term")
		if f.Mode != "ignore-term" {
			return 0
		}
	}
	return 0
}

func local(port int) string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) }

func privateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func fixtureSpec(t *testing.T, mode string) (Spec, fixture) {
	t.Helper()
	first, err := net.Listen("tcp4", local(0))
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := net.Listen("tcp4", local(0))
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	fh, err := os.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	h := sha256.New()
	if _, err := io.Copy(h, fh); err != nil {
		t.Fatal(err)
	}
	f := fixture{Controller: first.Addr().(*net.TCPAddr).Port, Mixed: second.Addr().(*net.TCPAddr).Port, Token: fixtureToken, Mode: mode, Report: privateDir(t)}
	s := Spec{Source: Source{Binary: exe}, Dir: privateDir(t), ControllerPort: f.Controller, MixedPort: f.Mixed, Token: f.Token}
	copy(s.SHA256[:], h.Sum(nil))
	s.Config, err = json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	return s, f
}

func startFixture(t *testing.T, ctx context.Context, s Spec) *Process {
	t.Helper()
	p, err := Start(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Stop() })
	return p
}

func assertDir(t *testing.T, dir string, expected ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != strings.Join(expected, ",") {
		t.Fatalf("private directory entries %v, want %v", names, expected)
	}
}

func reportedPID(t *testing.T, dir, event string) int {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(filepath.Join(dir, event))
		if err == nil {
			if pid, err := strconv.Atoi(string(data)); err == nil && pid > 1 {
				return pid
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("fixture did not report %s", event)
	return 0
}

func assertReaped(t *testing.T, pid int) {
	t.Helper()
	if _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("child %d still present after synchronous wait", pid)
	}
}

func TestLifecycleAndIndependentCheck(t *testing.T) {
	s, f := fixtureSpec(t, "")
	t.Setenv("COREPROC_CALLER_SECRET", "only-for-the-test")
	if err := os.WriteFile(filepath.Join(s.Dir, "sibling"), []byte("retain"), 0600); err != nil {
		t.Fatal(err)
	}
	p := startFixture(t, context.Background(), s)
	if p.PID() != reportedPID(t, f.Report, "running") || p.Err() != nil {
		t.Fatal("wrong live child")
	}
	reportedPID(t, f.Report, "anonymous")
	reportedPID(t, f.Report, "authenticated")
	if err := Check(context.Background(), s); err == nil {
		t.Fatal("same directory accepted while running")
	}
	other, contender := fixtureSpec(t, "")
	other.Dir = s.Dir
	if second, err := Start(context.Background(), other); err == nil {
		second.Stop()
		t.Fatal("same directory accepted with different ports")
	}
	assertDir(t, contender.Report)
	check := s
	check.Dir = privateDir(t)
	if err := Check(context.Background(), check); err != nil {
		t.Fatalf("independent validation with occupied ports: %v", err)
	}
	assertDir(t, check.Dir)
	if other, err := Start(context.Background(), check); err == nil {
		other.Stop()
		t.Fatal("occupied ports accepted")
	}
	if err := syscall.Kill(p.PID(), 0); err != nil {
		t.Fatal("existing instance was lost")
	}
	results := make(chan error, 4)
	for i := 0; i < 4; i++ {
		go func() { results <- p.Stop() }()
	}
	for i := 0; i < 4; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	<-p.Done()
	assertReaped(t, p.PID())
	reportedPID(t, f.Report, "term")
	assertDir(t, s.Dir, "sibling")
	if p.Err() != nil {
		t.Fatal(p.Err())
	}
	if err := Check(context.Background(), s); err != nil {
		t.Fatalf("lock retained: %v", err)
	}
}

// Router profiles set allow-lan with bind "*"; the real kernel then binds the
// mixed port on the wildcard instead of 127.0.0.1. Readiness must still prove
// that exact listener belongs to the child, never accept another owner.
func TestWildcardMixedReadiness(t *testing.T) {
	for _, mode := range []string{"wildcard-mixed", "wildcard4-mixed"} {
		t.Run(mode, func(t *testing.T) {
			s, f := fixtureSpec(t, mode)
			p := startFixture(t, context.Background(), s)
			if p.PID() != reportedPID(t, f.Report, "running") || p.Err() != nil {
				t.Fatal("wrong live child")
			}
			reportedPID(t, f.Report, "anonymous")
			reportedPID(t, f.Report, "authenticated")
			if err := p.Stop(); err != nil {
				t.Fatal(err)
			}
			assertReaped(t, p.PID())
			assertDir(t, s.Dir)
			if p.Err() != nil {
				t.Fatal(p.Err())
			}
		})
	}
}

func TestForeignListeners(t *testing.T) {
	for _, mode := range []string{"foreign-mixed", "foreign-controller"} {
		t.Run(mode, func(t *testing.T) {
			s, f := fixtureSpec(t, mode)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			type result struct {
				p   *Process
				err error
			}
			done := make(chan result, 1)
			go func() { p, err := Start(ctx, s); done <- result{p, err} }()
			pid := reportedPID(t, f.Report, "running")
			port := f.Mixed
			if mode == "foreign-controller" {
				port = f.Controller
			}
			foreign, err := net.Listen("tcp4", local(port))
			if err != nil {
				t.Fatal(err)
			}
			defer foreign.Close()
			bearer := make(chan struct{}, 1)
			if mode == "foreign-controller" {
				server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Authorization") == "" {
						w.WriteHeader(401)
						return
					}
					select {
					case bearer <- struct{}{}:
					default:
					}
					io.WriteString(w, `{"version":"fixture"}`)
				})}
				go server.Serve(foreign)
				defer server.Close()
			}
			got := <-done
			if got.p != nil {
				_ = got.p.Stop()
			}
			if got.err == nil || got.p != nil {
				t.Fatal("accepted a listener owned by a different process")
			}
			select {
			case <-bearer:
				t.Fatal("sent bearer to the foreign controller")
			default:
			}
			assertReaped(t, pid)
			assertDir(t, s.Dir)
			c, err := net.DialTimeout("tcp4", local(port), time.Second)
			if err != nil {
				t.Fatal("changed foreign listener")
			}
			c.Close()
		})
	}
}

func TestPeerProofBeforeBearer(t *testing.T) {
	s, _ := fixtureSpec(t, "")
	p := startFixture(t, context.Background(), s)
	proc, err := os.Open("/proc/" + strconv.Itoa(p.PID()))
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Close()
	foreign, err := net.Listen("tcp4", local(0))
	if err != nil {
		t.Fatal(err)
	}
	defer foreign.Close()
	bytesRead := make(chan int, 1)
	go func() {
		c, err := foreign.Accept()
		if err != nil {
			bytesRead <- -1
			return
		}
		defer c.Close()
		var b [1]byte
		n, _ := c.Read(b[:])
		bytesRead <- n
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	err = probeVersion(ctx, p, proc, foreign.Addr().(*net.TCPAddr).Port, s.Token)
	if err == nil {
		t.Fatal("accepted an unrelated connected peer")
	}
	select {
	case n := <-bytesRead:
		if n != 0 {
			t.Fatal("sent request bytes before verifying the connected peer")
		}
	case <-time.After(time.Second):
		t.Fatal("foreign connection was not opened and closed")
	}
}

func TestOccupiedPortsBeforeExec(t *testing.T) {
	for _, role := range []string{"controller", "mixed"} {
		t.Run(role, func(t *testing.T) {
			s, f := fixtureSpec(t, "")
			port := s.ControllerPort
			if role == "mixed" {
				port = s.MixedPort
			}
			incumbent, err := net.Listen("tcp4", local(port))
			if err != nil {
				t.Fatal(err)
			}
			defer incumbent.Close()
			if p, err := Start(context.Background(), s); err == nil {
				p.Stop()
				t.Fatal("accepted occupied port")
			}
			assertDir(t, f.Report)
			assertDir(t, s.Dir)
			c, err := net.DialTimeout("tcp4", local(port), time.Second)
			if err != nil {
				t.Fatal("lost occupied listener")
			}
			c.Close()
		})
	}
}

func TestCheckCancellationAndConfigRevalidation(t *testing.T) {
	s, f := fixtureSpec(t, "stuck-check")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- Check(ctx, s) }()
	pid := reportedPID(t, f.Report, "validated")
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("validation cancellation: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("canceled validator did not terminate")
	}
	assertReaped(t, pid)
	assertDir(t, s.Dir)
	f.Mode = ""
	s.Config, _ = json.Marshal(f)
	if err := Check(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"invalid", "changed-config"} {
		f.Mode = mode
		s.Config, _ = json.Marshal(f)
		if p, err := Start(context.Background(), s); err == nil {
			p.Stop()
			t.Fatal("admitted a rejected or changed configuration after Check")
		}
		assertDir(t, s.Dir)
	}
	assertDir(t, f.Report, "validated")
}

func TestReadinessFailures(t *testing.T) {
	for _, mode := range []string{"open", "bad-token", "bad-json", "oversize"} {
		t.Run(mode, func(t *testing.T) {
			s, f := fixtureSpec(t, mode)
			p, err := Start(context.Background(), s)
			if p != nil {
				p.Stop()
			}
			if p != nil || err == nil || strings.Contains(err.Error(), f.Token) {
				t.Fatal("unsafe controller accepted or error leaked input")
			}
			assertReaped(t, reportedPID(t, f.Report, "running"))
			assertDir(t, s.Dir)
		})
	}
}

func TestBinarySnapshotAndChecks(t *testing.T) {
	s, f := fixtureSpec(t, "")
	source := filepath.Join(privateDir(t), "kernel")
	data, err := os.ReadFile(s.Binary)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(source, data, 0700); err != nil {
		t.Fatal(err)
	}
	s.Binary = source
	f.Replace = source
	s.Config, _ = json.Marshal(f)
	p := startFixture(t, context.Background(), s)
	if err := p.Stop(); err != nil {
		t.Fatal(err)
	}
	changed, err := os.ReadFile(source)
	if err != nil || string(changed) != "changed source" {
		t.Fatal("source change not exercised")
	}
	if err := Check(context.Background(), s); err == nil {
		t.Fatal("Check reused a stale binary digest")
	}
	if p, err := Start(context.Background(), s); err == nil {
		p.Stop()
		t.Fatal("Start reused a stale binary digest")
	}
	assertDir(t, s.Dir)
}

func TestInvalidInputsAndValidationCleanup(t *testing.T) {
	s, f := fixtureSpec(t, "invalid")
	if err := Check(context.Background(), s); err == nil || strings.Contains(err.Error(), f.Token) || strings.Contains(err.Error(), "private fixture diagnostic") {
		t.Fatal("validation result or diagnostics escaped")
	}
	assertReaped(t, reportedPID(t, f.Report, "validated"))
	if _, err := os.Stat(filepath.Join(f.Report, "running")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Check started a service")
	}
	assertDir(t, s.Dir)
	if err := os.Remove(filepath.Join(f.Report, "validated")); err != nil {
		t.Fatal(err)
	}
	badFile := filepath.Join(privateDir(t), "candidate")
	if err := os.WriteFile(badFile, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(privateDir(t), "link")
	if err := os.Symlink(s.Binary, link); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(privateDir(t), "fifo")
	if err := syscall.Mkfifo(fifo, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(privateDir(t), "alias")
	if err := os.Symlink(filepath.Dir(s.Binary), alias); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"relative", link, filepath.Join(alias, filepath.Base(s.Binary)), fifo, s.Dir, badFile} {
		attempt := s
		attempt.Binary = name
		if err := Check(context.Background(), attempt); err == nil {
			t.Fatal("accepted invalid binary")
		}
	}
	for _, perm := range []os.FileMode{0770, 0702, 0600} {
		if err := os.Chmod(badFile, perm); err != nil {
			t.Fatal(err)
		}
		attempt := s
		attempt.Binary = badFile
		attempt.SHA256 = sha256.Sum256([]byte("fixture"))
		if err := Check(context.Background(), attempt); err == nil || !strings.Contains(err.Error(), "permissions") {
			t.Fatalf("unsafe source mode %o: %v", perm, err)
		}
	}
	for _, mode := range []os.FileMode{0750, os.ModeSticky | 0700} {
		if err := os.Chmod(s.Dir, mode); err != nil {
			t.Fatal(err)
		}
		if err := Check(context.Background(), s); err == nil {
			t.Fatal("nonprivate directory accepted")
		}
	}
	if _, err := os.Stat(filepath.Join(f.Report, "validated")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("validator ran on rejected inputs")
	}
	assertDir(t, s.Dir)
}

func TestCancelEscalationAndUnexpectedExit(t *testing.T) {
	s, f := fixtureSpec(t, "ignore-term")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := startFixture(t, ctx, s)
	cancel()
	select {
	case <-p.Done():
	case <-time.After(4 * time.Second):
		t.Fatal("TERM-resistant child survived cancellation")
	}
	if err := p.Stop(); err != nil {
		t.Fatal(err)
	}
	reportedPID(t, f.Report, "term")
	assertReaped(t, p.PID())
	assertDir(t, s.Dir)
	s, _ = fixtureSpec(t, "")
	p = startFixture(t, context.Background(), s)
	if err := syscall.Kill(p.PID(), syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.Done():
	case <-time.After(4 * time.Second):
		t.Fatal("child exit not observed")
	}
	if p.Err() == nil || p.Stop() != p.Err() {
		t.Fatal("unexpected exit lost or unstable")
	}
	assertDir(t, s.Dir)
}

func TestStaleWorkspaceReclaim(t *testing.T) {
	s, _ := fixtureSpec(t, "")
	stale := filepath.Join(s.Dir, "core-stale")
	if os.Mkdir(stale, 0700) != nil || os.Chmod(stale, 0700) != nil {
		t.Fatal("stale workspace")
	}
	if err := os.WriteFile(filepath.Join(stale, "config.yaml"), []byte(`{"secret":"stale"}`), 0600); err != nil || os.Chmod(filepath.Join(stale, "config.yaml"), 0600) != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stale, "image"), []byte("stale image"), 0500); err != nil || os.Chmod(filepath.Join(stale, "image"), 0500) != nil {
		t.Fatal(err)
	}
	// A directory with unexpected contents cannot be proven to be ours and must stay.
	foreign := filepath.Join(s.Dir, "core-foreign")
	if os.Mkdir(foreign, 0700) != nil || os.Chmod(foreign, 0700) != nil {
		t.Fatal("foreign workspace")
	}
	kept := filepath.Join(foreign, "keep.txt")
	if os.WriteFile(kept, []byte("keep"), 0600) != nil {
		t.Fatal("keep file")
	}
	// A symlinked name must not be followed or removed.
	outside := privateDir(t)
	target := filepath.Join(outside, "target")
	if os.WriteFile(target, []byte("outside"), 0600) != nil {
		t.Fatal("outside file")
	}
	link := filepath.Join(s.Dir, "core-link")
	if os.Symlink(outside, link) != nil {
		t.Fatal("symlink")
	}
	p := startFixture(t, context.Background(), s)
	if _, err := os.Lstat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale workspace kept: %v", err)
	}
	if b, err := os.ReadFile(kept); err != nil || string(b) != "keep" {
		t.Fatal("removed unproven workspace")
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "outside" {
		t.Fatal("touched symlink target")
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatal("removed symlink entry")
	}
	if p.PID() <= 1 {
		t.Fatal("fixture not running")
	}
}

func TestCleanupPreservesReplacement(t *testing.T) {
	s, _ := fixtureSpec(t, "")
	p := startFixture(t, context.Background(), s)
	run, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", p.PID()))
	if err != nil || filepath.Dir(run) != s.Dir {
		t.Fatal("unexpected child cwd")
	}
	moved := filepath.Join(s.Dir, "moved")
	if err = os.Rename(run, moved); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(run, 0700); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(run, "foreign")
	if err = os.WriteFile(foreign, []byte("retain"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(run, filepath.Join(moved, "link-to-replacement")); err != nil {
		t.Fatal(err)
	}
	if err = p.Stop(); err == nil {
		t.Fatal("replaced directory reported clean")
	}
	if b, err := os.ReadFile(foreign); err != nil || string(b) != "retain" {
		t.Fatal("removed replacement directory")
	}
	assertDir(t, moved)
	if err = Check(context.Background(), s); err != nil {
		t.Fatalf("cleanup failure kept directory locked: %v", err)
	}
}

func runFixtureParent(path string) int {
	data, err := os.ReadFile(path)
	var s Spec
	if err != nil || json.Unmarshal(data, &s) != nil {
		return 51
	}
	var f fixture
	if json.Unmarshal(s.Config, &f) != nil {
		return 52
	}
	if f.Mode == "stuck-check" {
		_ = Check(context.Background(), s)
		return 53
	}
	p, err := Start(context.Background(), s)
	if err != nil {
		return 54
	}
	announce(f.Report, "parent-ready")
	<-p.Done()
	return 55
}

func TestParentDeathKillsOwnedChildren(t *testing.T) {
	// Adopt only fixture orphans so the test can verify their kernel exit status.
	const setChildSubreaper = 36
	if _, _, errno := syscall.Syscall6(syscall.SYS_PRCTL, setChildSubreaper, 1, 0, 0, 0, 0); errno != 0 {
		t.Fatal(errno)
	}
	t.Cleanup(func() { syscall.Syscall6(syscall.SYS_PRCTL, setChildSubreaper, 0, 0, 0, 0, 0) })
	for _, mode := range []string{"serve", "stuck-check"} {
		t.Run(mode, func(t *testing.T) {
			s, f := fixtureSpec(t, mode)
			data, _ := json.Marshal(s)
			path := filepath.Join(privateDir(t), "spec")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			parent := exec.Command(s.Binary, "fixture-parent", path)
			if err := parent.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { parent.Process.Kill(); parent.Wait() }()
			event := "running"
			if mode == "stuck-check" {
				event = "validated"
			} else {
				reportedPID(t, f.Report, "parent-ready")
			}
			pid := reportedPID(t, f.Report, event)
			if err := parent.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			parent.Wait()
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				var status syscall.WaitStatus
				n, err := syscall.Wait4(pid, &status, syscall.WNOHANG, nil)
				if err != nil {
					t.Fatal(err)
				}
				if n == pid {
					if !status.Signaled() || status.Signal() != syscall.SIGKILL {
						t.Fatal("missing parent-death signal")
					}
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatal("owned child survived parent death")
		})
	}
}

func TestStartAfterValidatesBeforeHandover(t *testing.T) {
	s, _ := fixtureSpec(t, "")
	count := 0
	release := func() error { count++; return context.Canceled }
	bad := s
	bad.SHA256[0] ^= 1
	if p, err := StartAfter(t.Context(), bad, release); p != nil || err == nil || count != 0 {
		t.Fatal("released before pin verification")
	}
	if p, err := StartAfter(t.Context(), s, release); p != nil || !errors.Is(err, context.Canceled) || count != 1 {
		t.Fatal("ignored rejected handover")
	}
	p := startFixture(t, t.Context(), s)
	live, err := os.Stat(fmt.Sprintf("/proc/%d/exe", p.PID()))
	if err != nil || p.Image() == nil || !os.SameFile(live, p.Image()) {
		t.Fatal("readiness image mismatch")
	}
}

// A running core and a candidate have separate configurations but share only
// the verified executable. Reopening the source is still mandatory.
func TestGzipSharedImage(t *testing.T) {
	s, _ := fixtureSpec(t, "")
	input, err := os.ReadFile(s.Binary)
	if err != nil {
		t.Fatal(err)
	}
	var packed bytes.Buffer
	z := gzip.NewWriter(&packed)
	if _, err := z.Write(input); err != nil || z.Close() != nil {
		t.Fatal("cannot compress test executable")
	}
	s.Binary = filepath.Join(privateDir(t), "core.gz")
	write := func(b []byte) {
		t.Helper()
		if err := os.WriteFile(s.Binary, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	s.Gzip = new(GzipImage)
	defer s.Gzip.Close()
	if Check(t.Context(), s) == nil {
		t.Fatal("missing source accepted")
	}
	write(packed.Bytes()[:packed.Len()-1])
	if Check(t.Context(), s) == nil {
		t.Fatal("truncated gzip accepted")
	}
	write(packed.Bytes())
	bad := s
	bad.SHA256[0] ^= 1
	if Check(t.Context(), bad) == nil {
		t.Fatal("wrong uncompressed digest accepted")
	}
	p := startFixture(t, t.Context(), s)
	other := s
	other.Dir = privateDir(t)
	w, err := prepare(t.Context(), other)
	if err != nil {
		t.Fatal(err)
	}
	info, err := w.image.Stat()
	if err != nil || !os.SameFile(info, p.Image()) {
		t.Fatal("candidate copied the active executable")
	}
	if err := w.check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := w.close(); err != nil {
		t.Fatal(err)
	}
	bad.Dir = other.Dir
	if Check(t.Context(), bad) == nil {
		t.Fatal("cached image ignored changed pin")
	}
	if os.Chmod(s.Binary, 0666) != nil || Check(t.Context(), other) == nil || os.Chmod(s.Binary, 0600) != nil {
		t.Fatal("archive permission check missing")
	}
	write(packed.Bytes()[:packed.Len()-1])
	stopped := false
	if _, err := StartAfter(t.Context(), other, func() error {
		stopped = true
		return p.Stop()
	}); err == nil || stopped {
		t.Fatal("changed archive handed over active ports")
	}
	if err := syscall.Kill(p.PID(), 0); err != nil {
		t.Fatal("previous instance lost")
	}
	write(packed.Bytes())
	next, err := StartAfter(t.Context(), other, p.Stop)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(p.Image(), next.Image()) {
		t.Error("second generation replaced the verified image")
	}
	if err := next.Stop(); err != nil {
		t.Fatal(err)
	}
	// Inject a different cached image while leaving the archive intact.
	corrupt := filepath.Join(privateDir(t), "changed")
	input[0] ^= 1
	if err := os.WriteFile(corrupt, input, 0500); err != nil {
		t.Fatal(err)
	}
	if err := s.Gzip.file.Close(); err != nil {
		t.Fatal(err)
	}
	if s.Gzip.file, err = os.Open(corrupt); err != nil {
		t.Fatal(err)
	}
	if w, err := prepare(t.Context(), other); err == nil {
		w.close()
		t.Fatal("reused a changed private executable")
	}
	assertDir(t, s.Dir)
	assertDir(t, other.Dir)
}
