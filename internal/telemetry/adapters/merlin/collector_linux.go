//go:build !routepanel_trial

package merlin

import (
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/mihomo"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

type coreIdentity struct {
	pid                  int
	start, device, inode uint64
}

func coreInstance(pid int) (coreIdentity, error) { return heldInstance(pid, nil) }

func heldInstance(pid int, expected os.FileInfo) (coreIdentity, error) {
	if pid < 2 {
		return coreIdentity{}, errDevice
	}
	id := strconv.Itoa(pid)
	// Hold the proc directory across both reads so PID reuse cannot mix processes.
	proc, err := os.Open("/proc/" + id)
	if err != nil {
		return coreIdentity{}, errDevice
	}
	defer proc.Close()
	dir := "/proc/self/fd/" + strconv.FormatUint(uint64(proc.Fd()), 10)
	data, err := os.ReadFile(dir + "/stat")
	if err != nil {
		return coreIdentity{}, errDevice
	}
	stat, ok := strings.CutPrefix(string(data), id+" (")
	end := strings.LastIndex(stat, ") ")
	if !ok || end < 0 {
		return coreIdentity{}, errDevice
	}
	fields := strings.Fields(stat[end+2:])
	if len(fields) < 20 || len(fields[0]) != 1 || !strings.Contains("RSDI", fields[0]) {
		return coreIdentity{}, errDevice
	}
	start, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil || start == 0 {
		return coreIdentity{}, errDevice
	}

	// A descriptor pins the image while reading its resolved name and inode,
	// including when the child itself used /proc/self/fd/N for exec.
	image, err := os.Open(dir + "/exe")
	if err != nil {
		return coreIdentity{}, errDevice
	}
	defer image.Close()
	if expected != nil {
		got, err := image.Stat()
		if err != nil || !os.SameFile(got, expected) {
			return coreIdentity{}, errDevice
		}
	} else {
		path, err := os.Readlink("/proc/self/fd/" + strconv.FormatUint(uint64(image.Fd()), 10))
		if err != nil || !filepath.IsAbs(path) || filepath.Base(path) != "mihomo" {
			return coreIdentity{}, errDevice
		}
	}
	var st syscall.Stat_t
	if syscall.Fstat(int(image.Fd()), &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Ino == 0 {
		return coreIdentity{}, errDevice
	}
	return coreIdentity{pid: pid, start: start, device: uint64(st.Dev), inode: st.Ino}, nil
}

func withUsage(frame domain.Snapshot) domain.Snapshot {
	var u syscall.Rusage
	if frame.Controller.State == domain.Observed && syscall.Getrusage(syscall.RUSAGE_SELF, &u) == nil && u.Maxrss > 0 {
		frame.Collector = &domain.Usage{PeakRSSKiB: int64(u.Maxrss), CPUUs: (u.Utime.Nano() + u.Stime.Nano()) / 1000}
	}
	return frame
}

type exitHistory struct {
	frame    domain.Snapshot
	at       time.Time
	counters []domain.ConnectionCounter
	proxies  int
}

func (h *exitHistory) update(s *domain.Snapshot, rows []domain.ConnectionCounter, at time.Time) {
	if s.BootID == "" || s.Active == nil || s.Active.State != domain.Observed || at.IsZero() || at.UnixMilli() > s.AtMS {
		*h = exitHistory{}
		return
	}
	// #71: use the interval between connection reads, not the slower of three lanes.
	if !s.StartsWindow(h.frame) && at.UnixMilli() > h.at.UnixMilli() {
		s.ExitWindow = domain.CompareExits(h.counters, rows, h.proxies, at.Sub(h.at).Milliseconds())
		if s.ExitWindow != nil {
			s.ExitWindow.ReadAtMS = at.UnixMilli()
		}
	}
	a := s.Active.Value
	*h = exitHistory{
		frame: domain.Snapshot{Source: s.Source, AtMS: s.AtMS, BootID: s.BootID, Controller: s.Controller, Traffic: s.Traffic},
		at:    at, counters: rows, proxies: a.Total - a.Direct - a.Unresolved,
	}
}

// LocalCollector samples the explicitly held process and its authorized loopback port.
// The caller supplies the PID/port pairing from its child or the local administrator.
func LocalCollector(pid, port int, token string) (func(context.Context) domain.Snapshot, error) {
	return collector(pid, port, token, nil)
}

// ManagedCollector pins the image observed at readiness. Private executable
// snapshots have no directory entry after launch.
func ManagedCollector(pid, port int, token string, expected os.FileInfo) (func(context.Context) domain.Snapshot, error) {
	if expected == nil {
		return nil, errDevice
	}
	return collector(pid, port, token, expected)
}

func collector(pid, port int, token string, expected os.FileInfo) (func(context.Context) domain.Snapshot, error) {
	start, err := heldInstance(pid, expected)
	if err != nil {
		return nil, err
	}
	var seed [32]byte
	rand.Read(seed[:])
	client, err := mihomo.NewDevice(port, token, seed)
	if err != nil {
		return nil, err
	}
	boot := bootLabel(seed)
	var mu sync.Mutex
	var previous exitHistory
	var revoked bool
	sameCore := func() bool {
		if !revoked {
			current, err := heldInstance(pid, expected)
			if err != nil || current != start {
				revoked = true
				previous = exitHistory{}
			}
		}
		return !revoked
	}
	return func(ctx context.Context) domain.Snapshot {
		mu.Lock()
		defer mu.Unlock()
		if !sameCore() {
			return mihomo.ProcessChanged()
		}
		s, rows, at := client.ReadActiveCounters(ctx)
		if !sameCore() {
			return mihomo.ProcessChanged()
		}
		if s.Controller.State == domain.Observed {
			s.BootID = boot
		}
		if ctx.Err() != nil {
			previous = exitHistory{}
		} else {
			previous.update(&s, rows, at)
		}
		return withUsage(s)
	}, nil
}
