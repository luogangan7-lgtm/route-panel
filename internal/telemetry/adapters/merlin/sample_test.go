package merlin

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

func TestShareOnlyFreshSameProcess(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "runtime")
	var first [32]byte
	var calls int
	now := time.Now().UnixMilli()
	boot := "21-450"
	running := func() (string, error) { return boot, nil }
	read := func(seed [32]byte) (domain.Snapshot, error) {
		calls++
		if calls == 1 {
			first = seed
		}
		if calls == 2 && seed != first {
			t.Fatal("unstable node IDs")
		}
		if calls == 3 && seed == first {
			t.Fatal("IDs shared across restarts")
		}
		return domain.Snapshot{AtMS: now, Source: "mihomo", Controller: domain.Known("v1.19.35")}, nil
	}
	get := func() string {
		s, err := sample(dir, now, now, running, read)
		if err != nil {
			t.Fatal(err)
		}
		if len(s.BootID) != 24 || strings.Contains(s.BootID, boot) || s.AtMS > now {
			t.Fatal("not an opaque boot label")
		}
		return s.BootID
	}
	a := get()
	now += 700
	if a != get() || calls != 1 {
		t.Fatal("two viewers polled twice")
	}
	now += 1800
	if a != get() || calls != 2 {
		t.Fatal("stale cache or changed identity")
	}
	boot = "21-451"
	if get() == a || calls != 3 {
		t.Fatal("stale cache after restart")
	}
	now -= 500
	get()
	if calls != 4 {
		t.Fatal("backward clock")
	}
	now += 3000
	_, err := sample(dir, now, now, running, func(s [32]byte) (domain.Snapshot, error) {
		boot = "22-555"
		return read(s)
	})
	if err == nil {
		t.Fatal("collector spliced across device restarts")
	}
}

func TestPrivateDirectoryAndBusy(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "reader")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	identity := func() (string, error) { return "1-2", nil }
	read := func(_ [32]byte) (domain.Snapshot, error) { t.Fatal("unexpected access"); return domain.Snapshot{}, nil }
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := sample(dir, 1, 11, identity, read); err == nil {
		t.Fatal("unsafe permissions")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	_, err := sample(dir, 1, 11, identity, func(_ [32]byte) (domain.Snapshot, error) {
		if _, err := sample(dir, 2, 22, identity, read); !errors.Is(err, ErrBusy) {
			t.Fatal("concurrent poll must not race", err)
		}
		return domain.Snapshot{}, errors.New("unavailable")
	})
	if err == nil {
		t.Fatal("measurement failed")
	}
}
