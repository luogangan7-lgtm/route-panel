//go:build !routepanel_center && !routepanel_trial

package main

import (
	"context"
	"io"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/coreproc"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/merlin"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/mihomo"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

func observeChild(ctx context.Context, p *coreproc.Process, port int, token string, n int, html bool, out io.Writer) int {
	read, err := merlin.ManagedCollector(p.PID(), port, token, p.Image())
	if err != nil {
		return 1
	}
	return collectSamples(ctx, func(ctx context.Context) domain.Snapshot {
		select {
		case <-p.Done():
			return mihomo.ProcessChanged()
		default:
		}
		s := read(ctx)
		select {
		case <-p.Done():
			return mihomo.ProcessChanged()
		default:
			return s
		}
	}, n, html, true, out, io.Discard)
}
