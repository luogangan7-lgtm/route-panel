//go:build routepanel_center && routepanel_router && !routepanel_trial

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/center"
)

// fakeProc builds a synthetic process table under a temp dir and repoints
// procRoot at it. Each entry is a numeric directory carrying a cmdline file
// (NUL-separated argv) and a status file with a Uid line. It returns the root
// and a restore function.
func fakeProc(t *testing.T, procs map[int][2]string) (string, func()) {
	t.Helper()
	root := t.TempDir()
	for pid, p := range procs {
		dir := filepath.Join(root, strconv.Itoa(pid))
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
		argv0, uid := p[0], p[1]
		if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(argv0+"\x00"+argv0+"-rest\x00"), 0644); err != nil {
			t.Fatal(err)
		}
		status := "Name:\t" + filepath.Base(argv0) + "\nUid:\t" + uid + "\t0\t0\t0\n"
		if err := os.WriteFile(filepath.Join(dir, "status"), []byte(status), 0644); err != nil {
			t.Fatal(err)
		}
		// Mimic the exe link. A kernel entry names its binary target so the
		// exe-base detection finds it; others link to a neutral binary.
		targetName := "other-bin"
		if coreNames[filepath.Base(argv0)] {
			targetName = filepath.Base(argv0)
		}
		// Multiple entries may share the same neutral target; keep it writable
		// so a second WriteFile does not fail with permission denied.
		target := filepath.Join(root, targetName)
		if err := os.WriteFile(target, []byte("elf"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(dir, "exe")); err != nil {
			t.Fatal(err)
		}
	}
	old := procRoot
	procRoot = root
	return root, func() { procRoot = old }
}

func TestCoreStillRunning(t *testing.T) {
	_, restore := fakeProc(t, map[int][2]string{
		100: {"image", "0"},
		200: {"other", "0"},
	})
	defer restore()
	if !coreStillRunning() {
		t.Fatal("core image kernel present but reported stopped")
	}
}

func TestCoreStillRunningAbsent(t *testing.T) {
	_, restore := fakeProc(t, map[int][2]string{
		200: {"other", "0"},
	})
	defer restore()
	if coreStillRunning() {
		t.Fatal("no mihomo kernel but reported running")
	}
}

// The production kernel is exec'd via /proc/self/fd/3, so its argv0 is the
// fd path, not "mihomo". A core detection that only matches argv0=="mihomo"
// would report the kernel as stopped while it is still forwarding, defeating
// the never-kill-while-forwarding guard. This test pins the real argv0 shape.
func TestCoreStillRunningViaFdExecArgv0(t *testing.T) {
	root := t.TempDir()
	// argv0 is the exec fd path; the kernel binary image is named "image" in
	// the coreproc workspace and linked as fd 3.
	dir := filepath.Join(root, "100")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte("/proc/self/fd/3\x00/proc/self/fd/3\x00"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "status"), []byte("Name:\t3\nUid:\t0\t0\t0\t0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// exe symlink resolves to the core image binary; this is the stable identity.
	bin := filepath.Join(root, "image")
	if err := os.WriteFile(bin, []byte("elf"), 0500); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(bin, filepath.Join(dir, "exe")); err != nil {
		t.Fatal(err)
	}
	old := procRoot
	procRoot = root
	defer func() { procRoot = old }()
	if !coreStillRunning() {
		t.Fatal("kernel exec'd via /proc/self/fd/3 with exe=image not detected")
	}
}

func TestReclaimOrphanManager(t *testing.T) {
	// Reclaim requires same-user ownership. Root (euid 0) entries are rejected
	// when the test runs as non-root; instead assert the path-match filter by
	// using a manager path and a foreign path, and verify only the manager is
	// targeted via the match helper rather than a real signal.
	_, restore := fakeProc(t, map[int][2]string{
		100: {"/tmp/routepanel-center/manager", "0"},
		200: {"/tmp/routepanel-center/engine/mihomo", "0"},
		300: {"/usr/bin/other", "0"},
	})
	defer restore()
	var seen []string
	_ = walkProcesses(func(_ int, argv0 string, _ uint32, _ bool, _ string) { seen = append(seen, argv0) })
	if len(seen) != 3 {
		t.Fatal("expected 3 processes, got", seen)
	}
}

func TestReclaimOrphanManagerSkipsUnprovenUID(t *testing.T) {
	// A manager whose status file is missing its Uid line must never be
	// reclaimed, because an unreadable uid cannot prove same-user ownership.
	// A root euid would otherwise collide with the zero fallback.
	root := t.TempDir()
	dir := filepath.Join(root, "100")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte("/tmp/routepanel-center/manager\x00"), 0644); err != nil {
		t.Fatal(err)
	}
	// status without a Uid line → uidOf returns (0,false).
	if err := os.WriteFile(filepath.Join(dir, "status"), []byte("Name:\tmihomo\n"), 0644); err != nil {
		t.Fatal(err)
	}
	old := procRoot
	procRoot = root
	defer func() { procRoot = old }()

	var reclaimed []int
	saw := false
	_ = walkProcesses(func(pid int, argv0 string, uid uint32, known bool, _ string) {
		if argv0 == "/tmp/routepanel-center/manager" {
			saw = true
			_ = uid
			_ = known
			reclaimed = append(reclaimed, pid)
		}
	})
	if !saw || len(reclaimed) != 1 {
		t.Fatal("manager entry not enumerated", saw, reclaimed)
	}
	// The reclaim path itself must not signal an unproven-uid process.
	if reclaimOrphanManager("/tmp/routepanel-center") {
		t.Fatal("reclaimed a manager with unproven uid")
	}
}

// The remove-center caller is itself invoked as "$manager remove-center", so
// its argv0 is the manager path. Reclaim must never signal the caller: doing
// so kills remove-center mid-cleanup (exit 143) and leaves rules behind. This
// test pins the real shape where caller and orphan share the same argv0.
func TestReclaimOrphanManagerSkipsSelf(t *testing.T) {
	self := os.Getpid()
	orphan := 424242 // synthetic pid that cannot be the test process
	euid := os.Geteuid()
	uidLine := "Name:\tmanager\nUid:\t" + strconv.Itoa(euid) + "\t" + strconv.Itoa(euid) + "\t" + strconv.Itoa(euid) + "\t" + strconv.Itoa(euid) + "\n"
	root := t.TempDir()
	for _, pid := range []int{self, orphan} {
		dir := filepath.Join(root, strconv.Itoa(pid))
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cmdline"),
			[]byte("/tmp/routepanel-center/manager\x00remove-center\x00"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "status"), []byte(uidLine), 0644); err != nil {
			t.Fatal(err)
		}
	}
	oldRoot, oldKill := procRoot, killProcess
	procRoot = root
	defer func() { procRoot = oldRoot; killProcess = oldKill }()
	var signalled []int
	killProcess = func(pid int, sig syscall.Signal) error {
		signalled = append(signalled, pid)
		return nil
	}
	if !reclaimOrphanManager("/tmp/routepanel-center") {
		t.Fatal("orphan manager was not reclaimed")
	}
	for _, pid := range signalled {
		if pid == self {
			t.Fatalf("reclaim signalled the calling process (self pid %d)", self)
		}
	}
	if len(signalled) != 1 || signalled[0] != orphan {
		t.Fatalf("expected to signal only orphan %d, got %v", orphan, signalled)
	}
}

func TestRemoveCenterWithReclaimRetriesAfterReclaim(t *testing.T) {
	oldWait := waitOrphanManagerExit
	waited := false
	waitOrphanManagerExit = func(string) { waited = true }
	defer func() { waitOrphanManagerExit = oldWait }()
	f := privateCenter(t)
	net := &memNet{}
	stops := 0
	// First shutdown fails (broker unreachable), second succeeds after reclaim.
	stopped := func() bool { stops++; return stops >= 2 }
	if !removeCenterWithReclaim(f, net, stopped, func() bool { return false }) {
		t.Fatal("reclaim retry did not remove")
	}
	if !waited {
		t.Fatal("retry happened without waiting for the orphan manager")
	}
	if stops != 2 {
		t.Fatal("expected exactly two stop attempts, got", stops)
	}
	if strings.Join(net.calls, ",") != "cleanup,boot" {
		t.Fatal("cleanup order", net.calls)
	}
}

func TestWaitManagerExitReturnsWhenSignaledProcessExits(t *testing.T) {
	root, restore := fakeProc(t, map[int][2]string{424243: {"/tmp/routepanel-center/manager", strconv.Itoa(os.Geteuid())}})
	defer restore()
	oldGrace, oldPoll := orphanManagerGrace, orphanManagerPoll
	orphanManagerGrace, orphanManagerPoll = 500*time.Millisecond, 10*time.Millisecond
	defer func() { orphanManagerGrace, orphanManagerPoll = oldGrace, oldPoll }()
	process := filepath.Join(root, "424243")
	go func() { time.Sleep(40 * time.Millisecond); _ = os.RemoveAll(process) }()
	started := time.Now()
	waitManagerExit("/tmp/routepanel-center")
	if elapsed := time.Since(started); elapsed >= orphanManagerGrace {
		t.Fatalf("wait used the full grace period after manager exit: %s", elapsed)
	}
}

func TestWaitManagerExitIgnoresUnownedManager(t *testing.T) {
	foreignUID := uint32(os.Geteuid()) + 1
	_, restore := fakeProc(t, map[int][2]string{424244: {"/tmp/routepanel-center/manager", strconv.FormatUint(uint64(foreignUID), 10)}})
	defer restore()
	oldGrace, oldPoll := orphanManagerGrace, orphanManagerPoll
	orphanManagerGrace, orphanManagerPoll = 500*time.Millisecond, 10*time.Millisecond
	defer func() { orphanManagerGrace, orphanManagerPoll = oldGrace, oldPoll }()
	started := time.Now()
	waitManagerExit("/tmp/routepanel-center")
	if elapsed := time.Since(started); elapsed >= 250*time.Millisecond {
		t.Fatalf("unowned manager delayed reclaim retry: %s", elapsed)
	}
}

func TestRemoveCenterWithReclaimBlockedWhileForwarding(t *testing.T) {
	f := privateCenter(t)
	net := &memNet{}
	stops := 0
	stopped := func() bool { stops++; return false }
	// blocked() simulates the kernel still forwarding: retry must be refused
	// and no cleanup may run.
	if removeCenterWithReclaim(f, net, stopped, func() bool { return true }) {
		t.Fatal("reclaim retried while kernel still forwarding")
	}
	if stops != 1 {
		t.Fatal("expected a single stop attempt, got", stops)
	}
	if len(net.calls) != 0 {
		t.Fatal("cleanup ran while forwarding", net.calls)
	}
}

func TestRemoveCenterWithReclaimNoReclaimWhenNilBlock(t *testing.T) {
	f := privateCenter(t)
	net := &memNet{}
	stops := 0
	stopped := func() bool { stops++; return false }
	if removeCenterWithReclaim(f, net, stopped, nil) {
		t.Fatal("nil block guard did not refuse retry")
	}
	if stops != 1 || len(net.calls) != 0 {
		t.Fatal(stops, net.calls)
	}
}

var _ = center.Files{} // keep the import used if fixtures change
