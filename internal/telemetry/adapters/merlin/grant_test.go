package merlin

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstalledGrantLifecycle(t *testing.T) {
	const now int64 = 1800000000
	web := t.TempDir()
	state := filepath.Join(t.TempDir(), "state")
	if err := installGrant(web, state, now); err != nil {
		t.Fatal(err)
	}
	if _, err := grantPage(web, "", now, "read"); !errors.Is(err, errViewer) {
		t.Fatal("standalone page accepted two links", err)
	}
	page, err := grantPage(web, state, now, "read")
	if err != nil || !validGrant(strings.TrimSpace(page), now) {
		t.Fatal("read installed page", err)
	}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	const request = "12345678.1800000000"
	message := "RoutePanel.v2.sample." + request + "." + strings.TrimSpace(page)
	proof := request + "." + hex.EncodeToString(ed25519.Sign(priv, []byte(message)))
	key := hex.EncodeToString(pub)
	if _, err := checkViewer(key, proof, now, page); err != nil {
		t.Fatal("signed read", err)
	}
	if value, err := grantPage(web, state, now+5, "prepare"); err != nil || value != "" {
		t.Fatal("prepare installed page", err)
	}
	rotated, err := grantPage(web, state, now+5, "read")
	lines := strings.Fields(rotated)
	if err != nil || len(lines) != 2 || !validGrant(lines[0], now+5) || lines[1]+"\n" != page {
		t.Fatal("challenge rotation", err)
	}
	if _, err := checkViewer(key, proof, now+9, rotated); err != nil {
		t.Fatal("previous challenge rejected during overlap", err)
	}
	if _, err := checkViewer(key, proof, now+10, rotated); !errors.Is(err, errViewer) {
		t.Fatal("expired challenge authorized a signed read", err)
	}
	if err := removeGrant(web, state); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"prepare", "read"} {
		if _, err := grantPage(web, state, now+10, op); !errors.Is(err, errViewer) {
			t.Fatal("access after removal", op, err)
		}
	}
	for _, path := range []string{filepath.Join(web, grantName), state} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("grant residue", path, err)
		}
	}
}

func TestInstalledGrantRejectsDamagedFiles(t *testing.T) {
	const now int64 = 1800000000
	for _, damage := range []string{"extra-link", "foreign-pair", "missing-anchor", "anchor-symlink", "state-symlink", "state-mode", "page-mode", "empty", "truncated"} {
		t.Run(damage, func(t *testing.T) {
			web := t.TempDir()
			state := filepath.Join(t.TempDir(), "state")
			page, anchor := filepath.Join(web, grantName), filepath.Join(state, grantName)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(installGrant(web, state, now))
			before, err := os.ReadFile(page)
			must(err)
			switch damage {
			case "extra-link":
				must(os.Link(page, page+".extra"))
			case "foreign-pair":
				must(os.Rename(page, page+".old"))
				must(os.WriteFile(page, before, 0600))
				must(os.Link(page, page+".extra"))
			case "missing-anchor":
				must(os.Remove(anchor))
			case "anchor-symlink":
				must(os.Rename(anchor, anchor+".old"))
				must(os.Symlink(page, anchor))
			case "state-symlink":
				must(os.Rename(state, state+".old"))
				must(os.Symlink(state+".old", state))
			case "state-mode":
				must(os.Chmod(state, 0755))
			case "page-mode":
				must(os.Chmod(page, 0644))
			case "empty", "truncated":
				before = nil
				if damage == "truncated" {
					before = []byte("rp2.torn")
				}
				must(os.WriteFile(page, before, 0600))
			}
			for _, op := range []string{"read", "prepare"} {
				if _, err := grantPage(web, state, now+5, op); !errors.Is(err, errViewer) {
					t.Fatalf("%s accepted %s: %v", op, damage, err)
				}
			}
			after, err := os.ReadFile(page)
			must(err)
			if !bytes.Equal(before, after) {
				t.Fatal("rejected prepare modified the page")
			}
		})
	}
}
