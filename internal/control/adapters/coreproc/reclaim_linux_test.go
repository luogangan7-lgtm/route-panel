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
	if err := os.WriteFile(filepath.Join(stale, "cache.db"), []byte("cache"), 0644); err != nil || os.Chmod(filepath.Join(stale, "cache.db"), 0644) != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stale, workspaceMarker), []byte(markerContent), 0600); err != nil || os.Chmod(filepath.Join(stale, workspaceMarker), 0600) != nil {
		t.Fatal(err)
	}
	// A workspace-shaped directory without the ownership marker cannot be proven ours and must stay.
	unmarked := filepath.Join(s.Dir, "core-unmarked")
	if os.Mkdir(unmarked, 0700) != nil || os.WriteFile(filepath.Join(unmarked, "config.yaml"), []byte("unmarked"), 0600) != nil {
		t.Fatal("unmarked workspace")
	}
	// A wrong marker, foreign files, empty directories and symlinks also stay.
	foreign := filepath.Join(s.Dir, "core-foreign")
	if os.Mkdir(foreign, 0700) != nil || os.Chmod(foreign, 0700) != nil {
		t.Fatal("foreign workspace")
	}
	if os.WriteFile(filepath.Join(foreign, workspaceMarker), []byte("other"), 0600) != nil {
		t.Fatal("foreign marker")
	}
	kept := filepath.Join(foreign, "keep.txt")
	if os.WriteFile(kept, []byte("keep"), 0600) != nil {
		t.Fatal("keep file")
	}
	empty := filepath.Join(s.Dir, "core-empty")
	if os.Mkdir(empty, 0700) != nil {
		t.Fatal("empty workspace")
	}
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
	for _, path := range []string{unmarked, foreign, empty} {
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
