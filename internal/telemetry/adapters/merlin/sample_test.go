package merlin

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

func TestOversizeSummaryRetainsRate(t *testing.T) {
	for _, field := range []string{"connections", "groups", "providers"} {
		t.Run(field, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "reader")
			now := int64(1800000000000)
			current := func() (string, error) { return "21-450", nil }
			calls := 0
			read := func([32]byte) (domain.Snapshot, error) {
				calls++
				nodes := []domain.ActiveNode{}
				groups := []domain.Group{}
				providers := []domain.Provider{}
				for i := 1; i <= 512; i++ {
					id := fmt.Sprintf("%024x", i)
					switch field {
					case "connections":
						nodes = append(nodes, domain.ActiveNode{Index: i, NodeID: id, Connections: 1})
					case "groups":
						groups = append(groups, domain.Group{ID: id, Kind: "Selector", Members: 1})
					case "providers":
						providers = append(providers, domain.Provider{ID: id, Nodes: new(1)})
					}
				}
				active := domain.Known(domain.Activity{Total: len(nodes), Nodes: nodes})
				exit := domain.Unknown
				if len(nodes) > 0 {
					exit = domain.Observed
				}
				return domain.Snapshot{Source: "mihomo", AtMS: now, Controller: domain.Known("v1.19.35"), EffectiveExit: exit,
					Traffic: domain.Known(domain.Traffic{DownloadBPS: 1234}), Active: &active,
					Groups: domain.Known(groups), Providers: domain.Known(providers)}, nil
			}
			for n := int64(1); n <= 2; n++ {
				s, err := sample(dir, now, now*100000+n, current, read)
				if err != nil || s.Traffic.Value == nil || s.Traffic.Value.DownloadBPS != 1234 || calls != 1 {
					t.Fatalf("independent rate lost or unshareable: %v", err)
				}
				b, err := json.Marshal(s)
				if err != nil || len(b) > 23<<10 || s.Active == nil {
					t.Fatal("unusable device frame")
				}
				if field == "connections" && (s.Active.Value != nil || s.Active.Reason != "too_large" || s.EffectiveExit != domain.Unknown) {
					t.Fatal("oversize activity must not appear complete")
				}
				if field == "groups" && (s.Groups.Reason != "too_large" || s.Active.Value == nil) {
					t.Fatal("large group list discarded activity")
				}
				if field == "providers" && s.Providers.Reason != "too_large" {
					t.Fatal("oversize providers must be marked")
				}
			}
		})
	}
}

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

func TestTornCacheWaitsOutValidProofs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "reader")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "frame")
	if err := os.WriteFile(file, []byte(`{"Used":[`), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	get := func(offset int64) error {
		now := info.ModTime().Unix() + offset
		_, err := sample(dir, now*1000, now*idsPerSecond+12345678, func() (string, error) { return "1-2", nil },
			func(_ [32]byte) (domain.Snapshot, error) {
				count++
				return domain.Snapshot{AtMS: now * 1000}, nil
			})
		return err
	}
	if !errors.Is(get(2*skew), errDevice) || count != 0 {
		t.Fatal("possible replay after corrupt write")
	}
	if get(2*skew+1) != nil || get(2*skew+2) != nil || count != 1 {
		t.Fatal("corrupt cache did not recover and share")
	}
}
