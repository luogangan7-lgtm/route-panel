//go:build routepanel_center && !routepanel_trial

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/center"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/standalone"
)

func TestPanelFirewallRestoreRetriesWhenAppliedPanelMissing(t *testing.T) {
	root := t.TempDir()
	home, run := filepath.Join(root, "home"), filepath.Join(root, "run")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(run, 0700); err != nil {
		t.Fatal(err)
	}
	f := center.Files{Home: home, Run: run}
	if err := f.StageRouter("", center.RouterRecord{Change: "generation", Applied: true, Profile: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if firewallRestoreMissingPanel(f, standalone.Reply{LastChange: "generation"}, nil) {
		t.Fatal("applied router with missing panel must retry")
	}
	if !firewallRestoreMissingPanel(f, standalone.Reply{}, nil) {
		t.Fatal("idle service should remain stopped")
	}
	if firewallRestoreMissingPanel(f, standalone.Reply{}, os.ErrPermission) {
		t.Fatal("unreadable status must fail closed")
	}
	if err := f.SetRouterApplied("generation", false); err != nil {
		t.Fatal(err)
	}
	if !firewallRestoreMissingPanel(f, standalone.Reply{LastChange: "generation"}, nil) {
		t.Fatal("stopped router should not restart")
	}
}

func TestPanelBootRestoreRejectsUnreadableState(t *testing.T) {
	oldWait, oldPoll := bootInspectWait, bootInspectPoll
	bootInspectWait, bootInspectPoll = 40*time.Millisecond, 10*time.Millisecond
	defer func() { bootInspectWait, bootInspectPoll = oldWait, oldPoll }()
	root := t.TempDir()
	f := center.Files{Home: root + "/missing", Run: root + "/run"}
	if bootRestore(f) {
		t.Fatal("unreadable saved state must not count as a finished restore")
	}
}

func TestPanelBootNoteUsesFixedTokensAndCapsLog(t *testing.T) {
	home := t.TempDir()
	f := center.Files{Home: home}
	bootNote(f, "cache-restore-failed")
	path := filepath.Join(home, "boot.log")
	body, err := os.ReadFile(path)
	if err != nil || string(body) != "cache-restore-failed\n" {
		t.Fatalf("boot note = %q, %v", body, err)
	}
	bootNote(f, "https://secret.invalid")
	body, _ = os.ReadFile(path)
	if string(body) != "cache-restore-failed\n" {
		t.Fatalf("unlisted token was logged: %q", body)
	}
	if err := os.WriteFile(path, make([]byte, 4097), 0600); err != nil {
		t.Fatal(err)
	}
	bootNote(f, "restore-failed")
	body, err = os.ReadFile(path)
	if err != nil || string(body) != "restore-failed\n" {
		t.Fatalf("oversized boot log was not reset: %d bytes, %v", len(body), err)
	}
}

func TestPanelListenPreparesBrokerAfterReboot(t *testing.T) {
	root := t.TempDir()
	home, run := filepath.Join(root, "home"), filepath.Join(root, "run")
	if os.Mkdir(home, 0700) != nil || os.Mkdir(run, 0700) != nil {
		t.Fatal("dirs")
	}
	f := center.Files{Home: home, Run: run}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- listenPanel(ctx, f) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Lstat(filepath.Join(run, "broker", "control.sock")); err == nil {
			cancel()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("panel did not stop")
			}
			return
		}
		select {
		case err := <-done:
			t.Fatal("panel exited before the broker existed", err)
		default:
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	t.Fatal("panel never listened")
}
