package application

import (
	"slices"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

type Point struct {
	AtMS    int64
	Traffic *domain.Traffic
}

type Frame struct {
	domain.Snapshot
	Delta    *domain.Delta   `json:"delta,omitempty"`
	Switches []domain.Switch `json:"observedChanges,omitempty"`
	Window   []Point         `json:"-"`
}

type Observer struct {
	Read     func() domain.Snapshot
	previous domain.Snapshot
	window   []Point
}

func (o *Observer) Next() Frame {
	s := o.Read()
	f := Frame{Snapshot: s}
	if s.Controller.State != domain.Observed {
		o.previous = domain.Snapshot{}
		o.window = nil
		return f
	}
	prev := o.previous
	if s.StartsWindow(prev) {
		o.window = nil
	}
	f.Delta, f.Switches = domain.Changes(prev, s)
	o.previous = s
	for len(o.window) > 0 && (len(o.window) >= 30 || s.AtMS-o.window[0].AtMS >= 60000) {
		o.window = o.window[1:]
	}
	o.window = append(o.window, Point{AtMS: s.AtMS, Traffic: s.Traffic.Value})
	f.Window = slices.Clone(o.window)
	return f
}
