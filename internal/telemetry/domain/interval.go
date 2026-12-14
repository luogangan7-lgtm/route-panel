package domain

type Delta struct {
	FromMS   int64  `json:"fromMs"`
	Upload   uint64 `json:"uploadBytes,string"`
	Download uint64 `json:"downloadBytes,string"`
}

type Switch struct {
	GroupID string `json:"groupId"`
	Before  Choice `json:"before"`
	After   Choice `json:"after"`
}

func (s Snapshot) Stale(atMS int64) bool {
	return s.AtMS <= 0 || atMS < s.AtMS || atMS-s.AtMS > 6000
}

func (s Snapshot) StartsWindow(prev Snapshot) bool {
	if prev.Controller.State != Observed || s.Controller.State != Observed || prev.Source != s.Source || prev.BootID != s.BootID || s.AtMS == prev.AtMS || prev.Stale(s.AtMS) {
		return true
	}
	a, b := prev.Traffic.Value, s.Traffic.Value
	return a != nil && b != nil && (b.UploadTotal < a.UploadTotal || b.DownloadTotal < a.DownloadTotal)
}

func Changes(prev, next Snapshot) (*Delta, []Switch) {
	if prev.BootID == "" || next.StartsWindow(prev) || prev.Traffic.State != Observed || next.Traffic.State != Observed {
		return nil, nil
	}
	a, b := prev.Traffic.Value, next.Traffic.Value
	delta := &Delta{FromMS: prev.AtMS, Upload: b.UploadTotal - a.UploadTotal, Download: b.DownloadTotal - a.DownloadTotal}
	if prev.Groups.State != Observed || next.Groups.State != Observed {
		return delta, nil
	}
	old := make(map[string]Choice)
	for _, g := range *prev.Groups.Value {
		if g.Choice.State == Observed && g.Choice.Value.NodeID != "" && g.Choice.Value.ProviderID != "" {
			old[g.ID] = *g.Choice.Value
		}
	}
	var changes []Switch
	for _, g := range *next.Groups.Value {
		before, ok := old[g.ID]
		if !ok || g.Choice.State != Observed {
			continue
		}
		after := *g.Choice.Value
		if after.NodeID != "" && after.ProviderID != "" && before != after {
			changes = append(changes, Switch{GroupID: g.ID, Before: before, After: after})
		}
	}
	return delta, changes
}
