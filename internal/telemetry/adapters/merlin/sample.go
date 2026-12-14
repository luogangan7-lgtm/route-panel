// Package merlin handles short, on-demand software-center requests.
package merlin

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"syscall"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

var ErrBusy = errors.New("sample in progress")
var errDevice = errors.New("device unavailable")

// Keep 2 KiB for the process, salt and 64 used tickets. Never truncate counts
// or leave references to providers that no longer fit.
func fitFrame(s *domain.Snapshot) error {
	for {
		b, err := json.Marshal(s)
		if err != nil || len(b) <= 22<<10 {
			return err
		}
		switch {
		case s.Groups.Value != nil && len(*s.Groups.Value) > 0:
			s.Groups = domain.Reading[[]domain.Group]{State: domain.Unavailable, Reason: "too_large"}
		case s.Active != nil && s.Active.Value != nil && len(s.Active.Value.Nodes) > 0:
			s.Active = &domain.Reading[domain.Activity]{State: domain.Unavailable, Reason: "too_large"}
			s.EffectiveExit = domain.Unknown
		case s.Providers.Value != nil && len(*s.Providers.Value) > 0:
			s.Providers = domain.Reading[[]domain.Provider]{State: domain.Unavailable, Reason: "too_large"}
		default:
			return errDevice
		}
	}
}

type state struct {
	Process string
	Salt    [32]byte
	Frame   domain.Snapshot
	Used    []int64
}

func bootLabel(seed [32]byte) string {
	sum := sha256.Sum256(seed[:])
	return hex.EncodeToString(sum[:12])
}

// Software-center RPCs run in separate processes. One private tmpfs file
// shares a single redacted frame and a random ID namespace for this core.
func sample(dir string, now, ticket int64, running func() (string, error), read func([32]byte) (domain.Snapshot, error)) (domain.Snapshot, error) {
	var zero domain.Snapshot
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return zero, errDevice
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0700 || int(st.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return zero, errDevice
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return zero, errDevice
	}
	defer root.Close()
	f, err := root.OpenFile("frame", os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return zero, errDevice
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return zero, ErrBusy
		}
		return zero, errDevice
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Sys().(*syscall.Stat_t).Nlink != 1 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return zero, errDevice
	}
	id, err := running()
	if err != nil || id == "" {
		return zero, errDevice
	}
	var s state
	const maxFrame = 24 << 10
	b, err := io.ReadAll(io.LimitReader(f, maxFrame+1))
	if err != nil {
		return zero, errDevice
	}
	if len(b) > maxFrame || len(b) != 0 && json.Unmarshal(b, &s) != nil {
		// A torn frame can also lose used tickets. The newest accepted proof
		// may have been skew seconds ahead and remain valid for another skew.
		if now/1000 <= info.ModTime().Unix()+2*skew {
			return zero, errDevice
		}
		s = state{}
	}
	// Consume once under the frame lock, including cache hits and core restarts.
	s.Used = slices.DeleteFunc(s.Used, func(n int64) bool { return n/idsPerSecond < now/1000-skew })
	if slices.Contains(s.Used, ticket) || len(s.Used) >= 64 {
		return zero, errViewer
	}
	s.Used = append(s.Used, ticket)
	if s.Process != id || s.Salt == [32]byte{} {
		s = state{Process: id, Used: s.Used}
		rand.Read(s.Salt[:])
	}
	if age := now - s.Frame.AtMS; s.Frame.AtMS <= 0 || age < 0 || age >= 2000 {
		s.Frame, err = read(s.Salt)
		if err != nil {
			return zero, errDevice
		}
	}
	if after, err := running(); err != nil || after != id {
		return zero, errDevice
	}
	s.Frame.BootID = bootLabel(s.Salt)
	if err := fitFrame(&s.Frame); err != nil {
		return zero, errDevice
	}
	b, err = json.Marshal(s)
	if err != nil || len(b) > maxFrame {
		return zero, errDevice
	}
	if _, err = f.WriteAt(b, 0); err != nil || f.Truncate(int64(len(b))) != nil {
		return zero, errDevice
	}
	return s.Frame, nil
}
