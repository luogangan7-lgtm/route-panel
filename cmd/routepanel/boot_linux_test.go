//go:build routepanel_center && !routepanel_trial

package main

import (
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
