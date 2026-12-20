//go:build !routepanel_center

package coreproc

import "os"

// Standalone builds leave abandoned workspaces untouched: only software center
// builds reclaim them, keeping the upgrade budget for the portable package.
func reclaimStale(*os.File) {}

func markWorkspace(*os.File) error { return nil }
