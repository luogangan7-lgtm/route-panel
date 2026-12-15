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
	f.ExitWindow = nil
	if s.Controller.State != domain.Observed {
		o.previous = domain.Snapshot{}
		o.window = nil
		return f
	}
	for len(o.window) > 0 && (len(o.window) >= 30 || s.AtMS-o.window[0].AtMS >= 60000) {
		o.window = o.window[1:]
	}
	if s.StartsWindow(o.previous) || countersRolledBack(o.window, s.Traffic.Value) {
		o.window = nil
	} else {
		f.Delta, f.Switches = domain.Changes(o.previous, s)
		if s.BootID != "" {
			f.ExitWindow = s.ExitWindow
		}
	}
	o.previous = s
	o.window = append(o.window, Point{AtMS: s.AtMS, Traffic: s.Traffic.Value})
	f.Window = slices.Clone(o.window)
	return f
}

func countersRolledBack(window []Point, current *domain.Traffic) bool {
	if current == nil {
		return false
	}
	for _, p := range slices.Backward(window) {
		if prev := p.Traffic; prev != nil {
			return current.UploadTotal < prev.UploadTotal || current.DownloadTotal < prev.DownloadTotal
		}
	}
	return false
}
