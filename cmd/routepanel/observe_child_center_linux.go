//go:build routepanel_center && !routepanel_trial

package main

import (
	"context"
	"io"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/coreproc"
)

// The manager never samples a child kernel. Keep the callback fail-closed
// while allowing standalone builds to retain their full observation path.
func observeChild(context.Context, *coreproc.Process, int, string, int, bool, io.Writer) int {
	return 1
}
