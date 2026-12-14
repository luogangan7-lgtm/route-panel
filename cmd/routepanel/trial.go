//go:build routepanel_trial

package main

import (
	"os"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/merlin"
)

// Keep the sampler, controller credentials and desktop CLI out of this binary.
func main() {
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "sync-install":
			if err := os.Stdin.Sync(); err == nil {
				return
			}
		case "check-stage":
			if st, err := os.Stdin.Stat(); err == nil && merlin.PrivateDirectory(st) {
				return
			}
		case "lock-install":
			if merlin.LockInstall() {
				return
			}
		case "init-viewer":
			if merlin.InitPage() {
				return
			}
		case "remove-viewer":
			if merlin.RemovePage() {
				return
			}
		}
	}
	os.Exit(1)
}
