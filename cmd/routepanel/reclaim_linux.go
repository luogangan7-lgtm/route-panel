//go:build routepanel_center && !routepanel_trial

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// procRoot is the process table root. It is a package variable so tests can
// point it at a synthetic directory; production reads the real /proc.
var procRoot = "/proc"

// killProcess signals a process. It is a package variable so tests can observe
// exactly which pids a reclaim targets without sending real signals.
var killProcess = syscall.Kill

var orphanManagerGrace = 750 * time.Millisecond
var orphanManagerPoll = 25 * time.Millisecond
var waitOrphanManagerExit = waitManagerExit

// coreName is the forwarding kernel binary. Its absence is the safety
// precondition for reclaiming an orphan manager: never kill a manager while
// the kernel it supervises may still be forwarding family traffic.
// coreproc extracts the kernel image to a file literally named "image" and
// execs it via /proc/self/fd/3, so argv0 is the fd path (NOT "mihomo"); the
// stable identity is the exe link basename. Accept both the coreproc worker
// name and the upstream binary name so an on-device kernel is never missed.
var coreNames = map[string]bool{"image": true, "mihomo": true}

// cmdlineOf reads a process command line without following links. A non-regular
// or unreadable file is simply not matched.
func cmdlineOf(pid int) string {
	path := filepath.Join(procRoot, strconv.Itoa(pid), "cmdline")
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

// exeBaseOf returns the basename of /proc/<pid>/exe's link target. Unlike
// argv0, the exe link is not controlled by the caller and survives the fd-based
// exec used by coreproc, so it is a trustworthy kernel identity signal.
func exeBaseOf(pid int) string {
	target, err := os.Readlink(filepath.Join(procRoot, strconv.Itoa(pid), "exe"))
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

// coreStillRunning reports whether any live process still runs the forwarding
// kernel. It matches the exe link basename (image/mihomo) rather than argv0:
// the kernel is exec'd through /proc/self/fd/3 so argv0 is the fd path and an
// argv0-only check would falsely report "stopped" while traffic is forwarded.
func coreStillRunning() bool {
	found := false
	_ = walkProcesses(func(_ int, _ string, _ uint32, _ bool, exeBase string) {
		if coreNames[exeBase] {
			found = true
		}
	})
	return found
}

// reclaimOrphanManager sends SIGTERM to every process whose argv0 resolves to
// the manager binary under runDir. Ownership is proven by the exact argv0 path
// plus a same-user /proc entry; an unreadable uid is treated as unproven and
// never reclaimed, so a read failure can never be mistaken for root ownership.
func reclaimOrphanManager(runDir string) bool {
	manager := filepath.Join(runDir, "manager")
	// The caller is invoked as "$manager remove-center", so its argv0 is the
	// manager path too. Never signal ourselves: that would abort remove-center
	// mid-cleanup (exit 143) and leave routing rules behind.
	self := os.Getpid()
	reclaimed := false
	_ = walkProcesses(func(pid int, argv0 string, uid uint32, known bool, _ string) {
		if pid == self {
			return
		}
		if argv0 == manager && known && uid == uint32(os.Geteuid()) {
			if err := killProcess(pid, syscall.SIGTERM); err == nil {
				reclaimed = true
			}
		}
	})
	return reclaimed
}

func waitManagerExit(runDir string) {
	manager := filepath.Join(runDir, "manager")
	deadline := time.Now().Add(orphanManagerGrace)
	for {
		found := false
		_ = walkProcesses(func(pid int, argv0 string, uid uint32, known bool, _ string) {
			if pid != os.Getpid() && argv0 == manager && known && uid == uint32(os.Geteuid()) {
				found = true
			}
		})
		if !found || !time.Now().Before(deadline) {
			return
		}
		time.Sleep(orphanManagerPoll)
	}
}

// walkProcesses enumerates numeric /proc entries and hands each to fn with its
// argv0 (first NUL-separated field), owning uid, whether the uid was read, and
// the exe link basename (a stable identity signal unaffected by argv0).
// Malformed entries are skipped; a missing uid is reported with known=false so
// ownership can never be silently assumed.
func walkProcesses(fn func(pid int, argv0 string, uid uint32, known bool, exeBase string)) error {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		raw := cmdlineOf(pid)
		if raw == "" {
			continue
		}
		argv0, _, _ := strings.Cut(raw, "\x00")
		if argv0 == "" {
			continue
		}
		uid, known := uidOf(pid)
		fn(pid, argv0, uid, known, exeBaseOf(pid))
	}
	return nil
}

// uidOf reads the Uid line of /proc/<pid>/status. The second return is false
// when the uid could not be read, so callers that require same-user ownership
// reject the entry instead of comparing against an assumed zero.
func uidOf(pid int) (uint32, bool) {
	path := filepath.Join(procRoot, strconv.Itoa(pid), "status")
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "Uid:") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				return 0, false
			}
			v, err := strconv.ParseUint(fields[1], 10, 32)
			if err != nil {
				return 0, false
			}
			return uint32(v), true
		}
	}
	return 0, false
}
