// Package mihomo reads already authorized measurement snapshots without probing.
package mihomo

import (
	"bytes"
	"encoding/json"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/luogangan7-lgtm/route-panel/internal/measurement/application"
)

// Binding maps an approved native node and exact test URL to redacted identities.
// Conditions and path evidence must describe the measurement, not the later read.
type Binding struct {
	Provider, Proxy, TargetURL string
	Node                       application.LatencyNode
	Conditions                 application.LatencyConditions
	PathVerified               bool
}

var errHistory = errors.New("invalid latency snapshot or binding")

type key struct{ provider, proxy string }

// ReadLatency projects one /providers/proxies response in requested order.
// Only a target-specific success supplies milliseconds. CompareLatency applies
// the caller's window, path and condition checks.
func ReadLatency(data []byte, bindings []Binding) ([]application.LatencyObservation, error) {
	var root, providers object
	if len(data) > 512<<10 || !utf8.Valid(data) || json.Unmarshal(data, &root) != nil || json.Unmarshal(root["providers"], &providers) != nil {
		return nil, errHistory
	}
	wanted := make(map[string]bool)
	seen := make(map[key]bool)
	targets := make(map[string]string)
	for _, b := range bindings {
		k := key{b.Provider, b.Proxy}
		if k.provider == "" || k.proxy == "" || b.TargetURL == "" || seen[k] {
			return nil, errHistory
		}
		if previous, ok := targets[b.Conditions.TargetID]; ok && previous != b.TargetURL {
			return nil, errHistory
		}
		targets[b.Conditions.TargetID] = b.TargetURL
		seen[k] = true
		wanted[b.Provider] = true
	}
	nodes := make(map[key]object)
	for provider := range wanted {
		raw, ok := providers[provider]
		if !ok {
			continue
		}
		var source object
		var rows []object
		if json.Unmarshal(raw, &source) != nil || source.text("name") != provider || source.text("type") != "Proxy" || json.Unmarshal(source["proxies"], &rows) != nil {
			return nil, errHistory
		}
		switch source.text("vehicleType") {
		case "Inline", "File", "HTTP":
		default:
			return nil, errHistory
		}
		for _, row := range rows {
			k := key{provider, row.text("name")}
			if k.proxy == "" || nodes[k] != nil || row.text("provider-name") != provider {
				return nil, errHistory
			}
			nodes[k] = row
		}
	}
	out := make([]application.LatencyObservation, len(bindings))
	for i, b := range bindings {
		row := nodes[key{b.Provider, b.Proxy}]
		obs := application.LatencyObservation{
			Node: b.Node, Conditions: b.Conditions, PathVerified: b.PathVerified,
			Outcome: application.LatencyUnknown,
		}
		if err := latest(row["extra"], b.TargetURL, &obs); err != nil {
			return nil, err
		}
		out[i] = obs
	}
	return out, nil
}

func latest(raw json.RawMessage, url string, obs *application.LatencyObservation) error {
	var targets, state object
	if len(raw) == 0 {
		return nil
	}
	if json.Unmarshal(raw, &targets) != nil {
		return errHistory
	}
	target, ok := targets[url]
	if !ok {
		return nil
	}
	var history []object
	var alive *bool
	if json.Unmarshal(target, &state) != nil || json.Unmarshal(state["alive"], &alive) != nil || alive == nil || json.Unmarshal(state["history"], &history) != nil {
		return errHistory
	}
	if len(history) == 0 {
		return nil
	}
	last := history[len(history)-1]
	stamp, err := time.Parse(time.RFC3339Nano, last.text("time"))
	var delay *uint16
	if err != nil || json.Unmarshal(last["delay"], &delay) != nil || delay == nil {
		return errHistory
	}
	obs.ObservedUnixMilli = stamp.UnixMilli()
	// A zero also covers connection errors and unexpected response status.
	if *alive && *delay > 0 {
		obs.Outcome = application.LatencyMeasured
		obs.Milliseconds = int64(*delay)
	}
	return nil
}

// Duplicate or case-folded fields must not silently replace identity or timing.
type object map[string]json.RawMessage

func (o *object) UnmarshalJSON(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return errHistory
	}
	fields := make(object)
	for d.More() {
		token, err := d.Token()
		name, ok := token.(string)
		var raw json.RawMessage
		if err != nil || !ok || fields[name] != nil || d.Decode(&raw) != nil {
			return errHistory
		}
		fields[name] = raw
	}
	*o = fields
	return nil
}

func (o object) text(field string) string {
	var s string
	if json.Unmarshal(o[field], &s) != nil {
		return ""
	}
	return s
}
