package domain

import "strings"

// CenterStatus is the software-center read model. It carries fixed labels
// and counters only. Callers must not add raw controller names, URLs, or errors.
type CenterStatus struct {
	State       State              `json:"State"`
	Reason      string             `json:"Reason,omitempty"`
	AtMS        int64              `json:"AtMS,omitempty"`
	Version     string             `json:"Version,omitempty"`
	PID         int                `json:"PID,omitempty"`
	Mode        *CenterField       `json:"Mode,omitempty"`
	Traffic     *CenterTraffic     `json:"Traffic,omitempty"`
	Connections *CenterConnections `json:"Connections,omitempty"`
	Groups      *CenterGroups      `json:"Groups,omitempty"`
	Providers   *CenterProviders   `json:"Providers,omitempty"`
	Exit        *CenterExit        `json:"Exit,omitempty"`
}

type CenterField struct {
	State  State  `json:"State"`
	Reason string `json:"Reason,omitempty"`
	Value  string `json:"Value,omitempty"`
}

type CenterTraffic struct {
	State       State  `json:"State"`
	Reason      string `json:"Reason,omitempty"`
	UploadBPS   uint64 `json:"UploadBPS,string"`
	DownloadBPS uint64 `json:"DownloadBPS,string"`
}

type CenterConnections struct {
	State  State  `json:"State"`
	Reason string `json:"Reason,omitempty"`
	Total  *int   `json:"Total,omitempty"`
}

type CenterGroups struct {
	State  State         `json:"State"`
	Reason string        `json:"Reason,omitempty"`
	Items  []CenterGroup `json:"Items,omitempty"`
}

type CenterGroup struct {
	ID       string `json:"ID"`
	Kind     string `json:"Kind"`
	Members  int    `json:"Members"`
	Now      string `json:"Now,omitempty"`
	NowState State  `json:"NowState"`
}

type CenterProviders struct {
	State  State            `json:"State"`
	Reason string           `json:"Reason,omitempty"`
	Items  []CenterProvider `json:"Items,omitempty"`
}

type CenterProvider struct {
	ID        string         `json:"ID"`
	Vehicle   string         `json:"Vehicle,omitempty"`
	Status    string         `json:"Status"`
	Nodes     *int           `json:"Nodes,omitempty"`
	UpdatedMS int64          `json:"UpdatedMS,omitempty"`
	Usage     *CenterUsage   `json:"Usage,omitempty"`
	Expires   int64          `json:"Expires,omitempty"`
	Health    []CenterHealth `json:"Health,omitempty"`
}

// CenterUsage is the sanitized subscription quota projected from the core's
// HTTP provider. Both byte counts are optional: an omitted field means unknown,
// never zero. It never carries a URL, node name, or credential.
type CenterUsage struct {
	UsedBytes  uint64 `json:"UsedBytes,string,omitempty"`
	TotalBytes uint64 `json:"TotalBytes,string,omitempty"`
	ObservedMS int64  `json:"ObservedMS,omitempty"`
}

type CenterHealth struct {
	ID        string `json:"ID"`
	Label     string `json:"Label,omitempty"`
	Protocol  string `json:"Protocol,omitempty"`
	DelayMS   *int   `json:"DelayMS,omitempty"`
	CheckedMS int64  `json:"CheckedMS,omitempty"`
}

type CenterExit struct {
	State State  `json:"State"`
	Group string `json:"Group,omitempty"`
	Now   string `json:"Now,omitempty"`
	Kind  string `json:"Kind,omitempty"`
}

// CenterEvent is one fixed-code record. At is Unix milliseconds.
type CenterEvent struct {
	At   int64  `json:"At"`
	Code string `json:"Code"`
}

// CenterOp is a whitelisted controller action. Labels are safe ids, never URLs or node names.
type CenterOp struct {
	Kind, Group, Node, Provider string
}

// CenterResult is a fixed outcome. Reason is a short class, never a controller body.
type CenterResult struct {
	Code, Reason string
	DelayMS      *int
	Measure      *Measure
}

// Measure is one bounded, read-only throughput sample from the loopback
// controller's traffic counters plus the freshest known health delay.
// It never originates external traffic, never changes forwarding, and carries
// fixed labels only (no URLs, node names, or controller bodies).
type Measure struct {
	State       State  `json:"State"`
	Reason      string `json:"Reason,omitempty"`
	DownloadBPS uint64 `json:"DownloadBPS,string"`
	Bytes       uint64 `json:"Bytes,string"`
	Millis      int64  `json:"Millis"`
	DelayMS     *int   `json:"DelayMS,omitempty"`
	Source      string `json:"Source,omitempty"`
	AtMS        int64  `json:"AtMS,omitempty"`
}

const (
	measureMaxBytes  = uint64(1) << 33
	measureMaxMillis = int64(60000)
	MeasureSource    = "controller"
)

// Measured validates a bounded sample and derives whole bytes per second.
// Invalid dimensions collapse to unknown; nothing is fabricated.
func Measured(bytes uint64, millis int64, delayMS *int, source string, atMS int64) Measure {
	if millis <= 0 || millis > measureMaxMillis || bytes > measureMaxBytes || atMS <= 0 || !sourceLabel(source) {
		return Measure{State: Unknown, Reason: "invalid"}
	}
	if delayMS != nil && (*delayMS < 0 || *delayMS > 60000) {
		delayMS = nil
	}
	return Measure{
		State:       Observed,
		DownloadBPS: bytes * 1000 / uint64(millis),
		Bytes:       bytes,
		Millis:      millis,
		DelayMS:     delayMS,
		Source:      source,
		AtMS:        atMS,
	}
}

// MeasureFailure reports a fixed failure class without any measured values.
func MeasureFailure(reason string) Measure {
	state := Unknown
	if reason == "canceled" || reason == "timeout" || reason == "unavailable" || reason == "busy" {
		state = Unavailable
	}
	return Measure{State: state, Reason: reason}
}

// Bandwidth is the unimplemented transfer measurement. This card does not fill it.
type Bandwidth struct {
	Bytes  int `json:"Bytes"`
	Millis int `json:"Millis"`
}

const EventLimit = 32

// NotMeasured is the speed-test seam. No bytes are transferred.
func NotMeasured() Reading[Bandwidth] {
	return Reading[Bandwidth]{State: Unavailable, Reason: "not_measured"}
}

func (op CenterOp) Valid() bool {
	switch op.Kind {
	case "delay":
		return op.Group == "" && exactlyOne(op.Node != "", op.Provider != "") &&
			(op.Node == "" || nodeLabel(op.Node)) && (op.Provider == "" || providerLabel(op.Provider))
	case "refresh":
		return op.Group == "" && op.Node == "" && providerLabel(op.Provider)
	case "select":
		return op.Provider == "" && groupLabel(op.Group) && memberLabel(op.Node)
	case "auto":
		return op.Provider == "" && op.Node == "" && groupLabel(op.Group)
	case "measure":
		return op.Group == "" && op.Node == "" && op.Provider == ""
	default:
		return false
	}
}

func exactlyOne(a, b bool) bool { return a != b }

func sourceLabel(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case i > 0 && (r == '_' || r == '.' || r == '-'):
		default:
			return false
		}
	}
	return true
}

func numeric(s string, max int) bool {
	if s == "" || len(s) > 3 || (len(s) > 1 && s[0] == '0') {
		return false
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
	}
	return n <= max
}

func providerLabel(s string) bool { return sourceLabel(s) }

func groupLabel(s string) bool { return sourceLabel(s) }

func nodeLabel(s string) bool {
	id, index, ok := strings.Cut(s, ":")
	if !ok || strings.Contains(index, ":") {
		return false
	}
	return providerLabel(id) && numeric(index, 255)
}

func memberLabel(s string) bool {
	return s == "DIRECT" || s == "REJECT" || nodeLabel(s) || groupLabel(s)
}

// KnownEvent reports whether code is one of the stored ring values.
func KnownEvent(code string) bool {
	switch code {
	case "start", "stop", "preview", "apply", "fail", "rollback", "network", "cancel", "delay", "refresh", "select", "auto", "measure",
		"share_invalid", "router_source", "feed_address", "feed_connect", "feed_certificate", "feed_redirect", "feed_denied", "feed_status", "feed_size", "feed_incomplete", "feed_encoding", "feed_usage", "feed_expired", "feed_format", "feed_nodes", "source_failed":
		return true
	default:
		return false
	}
}

// EventCode maps a panel result onto the ring. Unknown or raw text is dropped.
func EventCode(action, result string) (string, bool) {
	switch action {
	case "observe_delay":
		if result == "delay_ok" {
			return "delay", true
		}
	case "observe_refresh":
		if result == "refreshed" {
			return "refresh", true
		}
	case "observe_select":
		if result == "selected" {
			return "select", true
		}
	case "observe_auto":
		if result == "auto_ok" {
			return "auto", true
		}
	case "observe_measure":
		if result == "measured" {
			return "measure", true
		}
	}
	if strings.HasPrefix(action, "observe_") {
		switch result {
		case "timeout", "unavailable", "rejected", "http_status", "denied", "too_large", "invalid", "conflict", "busy":
			return "fail", true
		default:
			return "", false
		}
	}
	switch result {
	case "share_invalid", "router_source", "feed_address", "feed_connect", "feed_certificate", "feed_redirect", "feed_denied", "feed_status", "feed_size", "feed_incomplete", "feed_encoding", "feed_usage", "feed_expired", "feed_format", "feed_nodes", "source_failed":
		return result, true
	}
	switch result {
	case "preview":
		if action == "rollback" || action == "router_rollback" {
			return "rollback", true
		}
		return "preview", true
	case "applied":
		return "apply", true
	case "started", "recovered":
		return "start", true
	case "stopped":
		return "stop", true
	case "restored":
		return "rollback", true
	case "canceled":
		return "cancel", true
	case "network_failed", "network_unavailable", "network_conflict":
		return "network", true
	case "", "unchanged":
		return "", false
	case "expired", "conflict", "engine_failed", "engine_memory", "precondition_failed", "save_failed", "source_failed", "check_failed", "unknown",
		"http_denied", "start_first", "start_failed", "node_failed", "unsupported",
		"router_rejected", "router_source", "router_node", "router_pool", "router_group",
		"router_provider", "router_rule", "router_fallback", "router_dns", "router_listen":
		return "fail", true
	default:
		return "", false
	}
}
