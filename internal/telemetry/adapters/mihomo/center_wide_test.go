//go:build routepanel_center

package mihomo

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

// TestCenterTrafficStreamFrame reproduces a real Mihomo /traffic stream: a new
// connection waits about one second for the first pushed sample. The status
// read budget must cover that frame, otherwise traffic and connections stay
// permanently unavailable on a real core even though every other field reads.
func TestCenterTrafficStreamFrame(t *testing.T) {
	client := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/traffic" && r.Header.Get("Authorization") != "" {
			time.Sleep(1100 * time.Millisecond)
		}
		centerFixture(w, r)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got := client.CenterWide(ctx)
	if got.Traffic == nil || got.Traffic.State != domain.Observed || got.Traffic.DownloadBPS != 20 {
		t.Fatalf("traffic lost to stream frame: %#v", got.Traffic)
	}
	if got.Connections == nil || got.Connections.State != domain.Observed {
		t.Fatalf("connections lost to stream frame budget: %#v", got.Connections)
	}
}
