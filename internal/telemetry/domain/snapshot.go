package domain

type State string

const (
	Observed    State = "observed"
	Unknown     State = "unknown"
	Unavailable State = "unavailable"
)

type Reading[T any] struct {
	State  State  `json:"state"`
	Reason string `json:"reason,omitempty"`
	Value  *T     `json:"value,omitempty"`
}

func Known[T any](v T) Reading[T] { return Reading[T]{State: Observed, Value: &v} }

type Snapshot struct {
	Source        string              `json:"source"`
	AtMS          int64               `json:"evidenceAtMs"`
	BootID        string              `json:"bootId,omitempty"`
	Controller    Reading[string]     `json:"controllerVersion"`
	Mode          Reading[string]     `json:"mode"`
	Groups        Reading[[]Group]    `json:"groups"`
	Providers     Reading[[]Provider] `json:"proxyProviders"`
	Rules         Reading[RuleStats]  `json:"ruleProviders"`
	Traffic       Reading[Traffic]    `json:"kernelTraffic"`
	MC2           State               `json:"mc2Management"`
	Forwarding    State               `json:"forwarding"`
	EffectiveExit State               `json:"effectiveExit"`
	Reachability  State               `json:"internetReachability"`
	Privacy       State               `json:"terminalPrivacy"`
}

type Provider struct {
	ID    string `json:"id"`
	Nodes int    `json:"reportedNodes"`
}

type Group struct {
	ID      string          `json:"id"`
	Kind    string          `json:"kind"`
	Members int             `json:"reportedMembers"`
	Choice  Reading[Choice] `json:"reportedSelection"`
}

type Choice struct {
	GroupID    string `json:"groupId,omitempty"`
	ProviderID string `json:"providerId,omitempty"`
	NodeID     string `json:"nodeId,omitempty"`
}

type RuleStats struct {
	Sets    int    `json:"sets"`
	Entries uint64 `json:"reportedEntries,string"`
}

type Traffic struct {
	UploadBPS     uint64 `json:"uploadBytesPerSecond,string"`
	DownloadBPS   uint64 `json:"downloadBytesPerSecond,string"`
	UploadTotal   uint64 `json:"uploadTotalBytes,string"`
	DownloadTotal uint64 `json:"downloadTotalBytes,string"`
}
