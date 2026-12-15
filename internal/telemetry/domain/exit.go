package domain

// ConnectionCounter is short-lived correlation data, never part of a snapshot.
type ConnectionCounter struct {
	ID, Start, ProviderID, NodeID string `json:"-"`
	Upload, Download              uint64 `json:"-"`
}

type ExitWindow struct {
	ReadAtMS          int64          `json:"readAtMs"`
	ElapsedMS         int64          `json:"elapsedMs"`
	PreviousUnmatched int            `json:"previousUnmatched"`
	Nodes             []NodeTransfer `json:"nodes"`
}

type NodeTransfer struct {
	NodeID   string `json:"nodeId"`
	Matched  int    `json:"matched"`
	Moving   int    `json:"moving"`
	Upload   uint64 `json:"uploadBytes,string"`
	Download uint64 `json:"downloadBytes,string"`
}
