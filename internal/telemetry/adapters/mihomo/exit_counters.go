package mihomo

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

type counterSample struct {
	records []domain.ConnectionCounter
	at      time.Time
}

type trackerUUID string

var uuidV4 = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func (id *trackerUUID) UnmarshalJSON(data []byte) error {
	*id = ""
	var s string
	if json.Unmarshal(data, &s) == nil && uuidV4.MatchString(s) {
		*id = trackerUUID(strings.ToLower(s))
	}
	return nil
}

// Go's RFC3339 parser also accepts single-digit hours, comma fractions and out-of-range offsets.
var trackerStart = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

func (c *Client) counter(r connection, node domain.ActiveNode) (domain.ConnectionCounter, bool) {
	var start string
	if json.Unmarshal(r.Start, &start) != nil || !trackerStart.MatchString(start) {
		return domain.ConnectionCounter{}, false
	}
	_, timeErr := time.Parse(time.RFC3339Nano, start)
	up, upErr := strconv.ParseInt(string(r.Upload), 10, 64)
	down, downErr := strconv.ParseInt(string(r.Download), 10, 64)
	if timeErr != nil || upErr != nil || downErr != nil || up < 0 || down < 0 {
		return domain.ConnectionCounter{}, false
	}
	return domain.ConnectionCounter{
		ID: c.id("connection", string(r.ID)), Start: c.id("connection-start", start),
		ProviderID: node.ProviderID, NodeID: node.NodeID, Upload: uint64(up), Download: uint64(down),
	}, true
}
