//go:build !linux

package merlin

import (
	"context"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

func LocalCollector(int, int, string) (func(context.Context) domain.Snapshot, error) {
	return nil, errDevice
}

func InitPage() bool      { return false }
func LockInstall() bool   { return false }
func RemovePage() bool    { return false }
func PrepareViewer() bool { return false }
func CheckViewer() bool   { return false }

func Reply(context.Context, string) string { return "rp1.locked" }
