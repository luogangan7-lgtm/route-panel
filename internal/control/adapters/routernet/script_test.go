//go:build linux || darwin

package routernet

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func bootTree(t *testing.T) (string, string) {
	t.Helper()
	root := realTempDir(t)
	dir := filepath.Join(root, "jffs", "scripts")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	return root, filepath.Join(dir, "services-start")
}

func TestFirewallHookPreservesBytes(t *testing.T) {
	root, _ := bootTree(t)
	path := filepath.Join(root, "jffs", "scripts", "firewall-start")
	original := []byte("echo keep-fw\n")
	if err := os.WriteFile(path, original, 0755); err != nil {
		t.Fatal(err)
	}
	if err := InstallFirewallHook(root, false); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.HasPrefix(got, original) || bytes.Count(got, []byte(firewallBegin)) != 1 || !bytes.Contains(got, []byte(firewallBlock)) {
		t.Fatalf("%q %v", got, err)
	}
	if err := InstallFirewallHook(root, false); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(path); bytes.Count(again, []byte(firewallBegin)) != 1 {
		t.Fatal("duplicate firewall hook")
	}
	if err := UninstallFirewallHook(root, false); err != nil {
		t.Fatal(err)
	}
	restored, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(restored, original) {
		t.Fatalf("restore %q %v", restored, err)
	}
}

func TestFirewallHookCreatesMissingScript(t *testing.T) {
	root, _ := bootTree(t)
	path := filepath.Join(root, "jffs", "scripts", "firewall-start")
	if err := InstallFirewallHook(root, false); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(got, []byte(firewallBlock)) {
		t.Fatalf("%q %v", got, err)
	}
	if err := UninstallFirewallHook(root, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("created firewall-start remained", err)
	}
}

func TestBootPreservesBytes(t *testing.T) {
	root, path := bootTree(t)
	original := []byte("echo keep")
	if err := os.WriteFile(path, original, 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	if err := InstallBootHook(root, false); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(got, original) || bytes.Count(got, []byte(bootBegin)) != 1 || !bytes.Contains(got, []byte(bootBlock)) {
		t.Fatalf("%q", got)
	}
	backup, err := os.ReadFile(path + ".routepanel-bytes")
	if err != nil || !bytes.Equal(backup, original) {
		t.Fatalf("backup %q %v", backup, err)
	}
	again, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := InstallBootHook(root, false); err != nil {
		t.Fatal(err)
	}
	if got, err = os.ReadFile(path); err != nil || !bytes.Equal(got, again) {
		t.Fatal("install was not idempotent")
	}
	if err := os.WriteFile(path, append(append([]byte{}, again...), []byte("# extra\n")...), 0640); err != nil {
		t.Fatal(err)
	}
	if err := UninstallBootHook(root, false); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if got, err = os.ReadFile(path); err != nil || !bytes.HasSuffix(got, []byte("# extra\n")) {
		t.Fatal("diverged file was rewritten")
	}
	if err := os.WriteFile(path, again, 0640); err != nil {
		t.Fatal(err)
	}
	if err := UninstallBootHook(root, false); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(path)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("restored %q %v", got, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0640 {
		t.Fatalf("mode %v %v", info, err)
	}
	if _, err := os.Stat(path + ".routepanel-bytes"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("backup remained")
	}
}

func TestBootCreateAndRemove(t *testing.T) {
	root, path := bootTree(t)
	if err := InstallBootHook(root, false); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != bootBlock {
		t.Fatalf("%q %v", got, err)
	}
	if err := UninstallBootHook(root, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created file was not removed")
	}
	if err := UninstallBootHook(root, false); err != nil {
		t.Fatal(err)
	}
}

func TestBootRejectsAncestorSymlink(t *testing.T) {
	base := realTempDir(t)
	real := filepath.Join(base, "real", "scripts")
	if err := os.MkdirAll(real, 0755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(real, "services-start")
	original := []byte("echo keep\n")
	if err := os.WriteFile(script, original, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(base, "jffs")); err != nil {
		t.Fatal(err)
	}
	if err := InstallBootHook(base, false); err == nil {
		t.Fatal("followed an ancestor symlink")
	}
	got, err := os.ReadFile(script)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("script %q %v", got, err)
	}
	leaf := realTempDir(t)
	jffs := filepath.Join(leaf, "jffs")
	if err := os.Mkdir(jffs, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(jffs, "scripts")); err != nil {
		t.Fatal(err)
	}
	if err := InstallBootHook(leaf, false); err == nil {
		t.Fatal("followed scripts symlink")
	}
	if err := os.Remove(filepath.Join(jffs, "scripts")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jffs, "scripts"), []byte("nope"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := InstallBootHook(leaf, false); err == nil {
		t.Fatal("opened a file as scripts")
	}
}

func TestBootRejectsRootSymlink(t *testing.T) {
	base := realTempDir(t)
	real := filepath.Join(base, "real")
	dir := filepath.Join(real, "jffs", "scripts")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "services-start")
	original := []byte("echo keep\n")
	if err := os.WriteFile(script, original, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(base, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := InstallBootHook(filepath.Join(base, "alias"), false); err == nil {
		t.Fatal("followed a symlink in the boot root")
	}
	got, err := os.ReadFile(script)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("script %q %v", got, err)
	}
}

func TestBootRejectsLiveRoot(t *testing.T) {
	if err := InstallBootHook("/", false); !errors.Is(err, ErrUnknown) {
		t.Fatal(err)
	}
	if err := InstallBootHook("/jffs", false); !errors.Is(err, ErrUnknown) {
		t.Fatal(err)
	}
	if err := UninstallBootHook("/jffs/scripts", false); !errors.Is(err, ErrUnknown) {
		t.Fatal(err)
	}
}

func TestBootReadOnlyAndSymlink(t *testing.T) {
	root, path := bootTree(t)
	original := []byte("#!/bin/sh\necho keep\n")
	if err := os.WriteFile(path, original, 0755); err != nil {
		t.Fatal(err)
	}
	// A directory where the backup file must be created fails for root and for a normal user.
	if err := os.Mkdir(path+".routepanel-bytes", 0755); err != nil {
		t.Fatal(err)
	}
	if err := InstallBootHook(root, false); err == nil {
		t.Fatal("replaced the script without a byte backup")
	}
	got, readErr := os.ReadFile(path)
	if readErr != nil || !bytes.Equal(got, original) {
		t.Fatalf("original changed %q %v", got, readErr)
	}
	info, statErr := os.Stat(path + ".routepanel-bytes")
	if statErr != nil || !info.IsDir() {
		t.Fatal("backup path was replaced")
	}
	other := filepath.Join(filepath.Dir(path), "other")
	if err := os.WriteFile(other, []byte("other"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, path); err != nil {
		t.Fatal(err)
	}
	if err := InstallBootHook(root, false); err == nil {
		t.Fatal("followed symlink")
	}
	got, err := os.ReadFile(other)
	if err != nil || string(got) != "other" {
		t.Fatal(got, err)
	}
}
