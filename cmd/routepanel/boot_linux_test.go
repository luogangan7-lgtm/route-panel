//go:build routepanel_center && !routepanel_trial

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/center"
)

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
