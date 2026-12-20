//go:build routepanel_center

package coreproc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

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
	// Partial, empty or foreign contents cannot be proven to be ours and must stay.
	partial := filepath.Join(s.Dir, "core-partial")
	if os.Mkdir(partial, 0700) != nil || os.WriteFile(filepath.Join(partial, "image"), []byte("partial"), 0500) != nil {
		t.Fatal("partial workspace")
	}
	empty := filepath.Join(s.Dir, "core-empty")
	if os.Mkdir(empty, 0700) != nil {
		t.Fatal("empty workspace")
	}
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
	for _, path := range []string{partial, empty} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("unproven workspace removed: %v", err)
		}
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
