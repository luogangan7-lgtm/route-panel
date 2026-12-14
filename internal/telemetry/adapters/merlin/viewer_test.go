package merlin

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

func TestViewerOnlyCannotSample(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	const request = "12345678.1800000000"
	proof := request + "." + hex.EncodeToString(ed25519.Sign(priv, []byte("RoutePanel.v1.sample."+request)))
	if _, err := checkViewer(hex.EncodeToString(pub), proof, 1800000000, ""); !errors.Is(err, errViewer) {
		t.Fatal("a viewer signature alone authorized a sample")
	}
}

func TestViewerSignatureBindsSampleAndTime(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	key := hex.EncodeToString(pub)
	const now int64 = 1800000000
	const request = "12345678.1800000000"
	const line = "rp2.1800000000.5d4d233418982d66a460f84f700c1ee9"
	sign := func(message string) string {
		return request + "." + hex.EncodeToString(ed25519.Sign(priv, []byte(message)))
	}
	proof := sign("RoutePanel.v2.sample." + request + "." + line)
	ticket, err := checkViewer(key, proof, now, line)
	if err != nil || ticket != now*100000000+12345678 {
		t.Fatal("valid request")
	}
	for _, bad := range []struct {
		k, p string
		sec  int64
	}{
		{"", proof, now}, {key, "", now}, {key, "xx", now}, {key, proof[:len(proof)-1], now},
		{key, proof, now + 11}, {key, proof, now - 11},
		{key, "2" + proof[1:], now}, {key, strings.Replace(proof, "1800000000", "1800000001", 1), now},
		{strings.Repeat("0", 64), proof, now}, {key, request + "." + strings.Repeat("!", 128), now},
		{key, sign("RoutePanel.v2.prepare." + request), now},
		{key, sign("RoutePanel.v2.sample." + request), now},
		{key, sign("RoutePanel.v1.sample." + request), now},
		{key, sign("RoutePanel.v2.other." + request + "." + line), now},
	} {
		if _, err := checkViewer(bad.k, bad.p, bad.sec, line); !errors.Is(err, errViewer) {
			t.Fatal("invalid proof accepted")
		}
	}
	if _, err := checkSignature(key, sign("RoutePanel.v2.prepare."+request), now, "prepare", ""); err != nil {
		t.Fatal("valid preparation failed")
	}
	if _, err := checkSignature(key, proof, now, "prepare", ""); err == nil {
		t.Fatal("sample authorized preparation")
	}
	for _, page := range []string{"", "<html>login</html>", line[:20], line[:46] + "5"} {
		if _, err := checkViewer(key, proof, now, page); err == nil {
			t.Fatal("valid signature accepted without its protected challenge")
		}
	}
}

func TestProtectedPageLifetimeAndOwnership(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, grantName)
	now := int64(1800000000)
	page := func(action string) string {
		t.Helper()
		resp, err := grantPage(dir, "", now, action)
		if err != nil || action != "read" && resp != "" {
			t.Fatal("grant unavailable or returned outside protected page", action, err)
		}
		return resp
	}
	page("init")
	if _, err := grantPage(dir, "", now, "init"); err == nil {
		t.Fatal("installed over existing file")
	}
	one := strings.TrimSpace(page("read"))
	if !validGrant(one, now) || validGrant(one, now-1) || validGrant(one, now+10) {
		t.Fatal("challenge lifetime")
	}
	now += 4
	page("prepare")
	if strings.TrimSpace(page("read")) != one {
		t.Fatal("changed too early")
	}
	now++
	page("prepare")
	lines := strings.Fields(page("read"))
	if len(lines) != 2 || !validGrant(lines[0], now) || lines[0][15:] == one[15:] || lines[1] != one {
		t.Fatal("concurrent rotation")
	}
	now += 5
	page("prepare")
	if strings.Contains(page("read"), one) {
		t.Fatal("old grant still present")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := grantPage(dir, "", now, "prepare"); err == nil {
		t.Fatal("a delayed prepare recreated an uninstalled page")
	}
	page("init")
	if !validGrant(strings.TrimSpace(page("read")), now) {
		t.Fatal("no challenge after reboot")
	}
	if err := os.Rename(path, path+".other"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(grantName+".other", path); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"read", "init", "prepare"} {
		if _, err := grantPage(dir, "", now, op); err == nil {
			t.Fatal("followed a link", op)
		}
	}
}

func TestUsedProofCannotReadSharedFrame(t *testing.T) {
	dir := t.TempDir() + "/rp"
	now := int64(1800000000)
	a := now*100000000 + 12345678
	id := "11-123"
	get := func(ticket int64) error {
		_, err := sample(dir, now*1000, ticket, func() (string, error) { return id, nil }, func([32]byte) (domain.Snapshot, error) {
			return domain.Snapshot{AtMS: now * 1000}, nil
		})
		return err
	}
	if get(a) != nil || get(a+1) != nil {
		t.Fatal("fresh proofs must work")
	}
	if !errors.Is(get(a), errViewer) {
		t.Fatal("replayed proof returned a cached value")
	}
	id = "22-567"
	if !errors.Is(get(a+1), errViewer) {
		t.Fatal("restart lost replay protection")
	}
	for n := int64(1); n < 100; n++ {
		now++
		if err := get(now*100000000 + 12345678); err != nil {
			t.Fatal("expired requests never removed", err)
		}
	}
}

func TestTrialCleanupUsesFileIdentity(t *testing.T) {
	for _, damage := range []string{"empty", "truncated", "missing", "replacement", "symlink", "anchor-removed", "reboot"} {
		t.Run(damage, func(t *testing.T) {
			dir := t.TempDir()
			state := filepath.Join(dir, "state")
			page := filepath.Join(dir, grantName)
			anchor := filepath.Join(state, grantName)
			if err := installGrant(dir, state, 1800000000); err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(page); err != nil || !validGrant(strings.TrimSpace(string(b)), 1800000000) {
				t.Fatal("missing challenge")
			}
			switch damage {
			case "empty", "truncated":
				b := []byte("rp2.torn")
				if damage == "empty" {
					b = nil
				}
				if err := os.WriteFile(page, b, 0600); err != nil {
					t.Fatal(err)
				}
			default:
				if err := os.Remove(page); err != nil {
					t.Fatal(err)
				}
				switch damage {
				case "replacement", "symlink":
					var err error
					if damage == "symlink" {
						err = os.Symlink(anchor, page)
					} else {
						err = os.WriteFile(page, []byte("foreign"), 0600)
					}
					if err != nil {
						t.Fatal(err)
					}
					if removeGrant(dir, state) == nil {
						t.Fatal("foreign page accepted")
					}
					if _, err := os.Lstat(page); err != nil {
						t.Fatal("foreign page removed")
					}
					if err := os.Remove(page); err != nil {
						t.Fatal(err)
					}
				case "anchor-removed", "reboot":
					if err := os.Remove(anchor); err != nil {
						t.Fatal(err)
					}
					if damage == "reboot" {
						if err := os.Remove(state); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			if err := removeGrant(dir, state); err != nil {
				t.Fatal(err)
			}
			for _, p := range []string{page, state} {
				if _, err := os.Lstat(p); !os.IsNotExist(err) {
					t.Fatal("trial residue", p)
				}
			}
		})
	}
}

func TestTrialPublishCollision(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	page := filepath.Join(dir, grantName)
	if err := os.WriteFile(page, []byte("foreign"), 0600); err != nil {
		t.Fatal(err)
	}
	if installGrant(dir, state, 1800000000) == nil {
		t.Fatal("overwrote existing page")
	}
	if _, err := os.Lstat(state); !os.IsNotExist(err) {
		t.Fatal("partial install")
	}
	if removeGrant(dir, state) == nil {
		t.Fatal("orphaned foreign page accepted")
	}
	if b, err := os.ReadFile(page); err != nil || string(b) != "foreign" {
		t.Fatal("changed foreign page")
	}
}

func TestTrialKeepsUnidentifiedState(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(state, "foreign")
	if err := os.WriteFile(foreign, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if removeGrant(dir, state) == nil {
		t.Fatal("accepted an unrelated directory entry")
	}
	if b, err := os.ReadFile(foreign); err != nil || string(b) != "keep" {
		t.Fatal("unrelated state lost")
	}
}
