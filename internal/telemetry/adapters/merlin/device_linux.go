package merlin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/mihomo"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

// Reply is for the fixed, same-device software-center method. The client cannot
// supply a URL, port, PID, config file or any arguments for the controller.
func Reply(ctx context.Context, token string) string {
	now := time.Now()
	ticket, err := checkViewer(viewerKey, os.Getenv("ROUTEPANEL_VIEW_REQUEST"), now.Unix())
	if err != nil {
		return "rp1.viewer"
	}
	pid := os.Getenv("ROUTEPANEL_MC2_PID")
	id, err := strconv.Atoi(pid)
	if err != nil || id < 2 || strconv.Itoa(id) != pid || token == "" {
		return "rp1.offline"
	}
	instance := func() (string, error) {
		b, err := os.ReadFile("/proc/" + pid + "/stat")
		fields := strings.Fields(string(b))
		if err != nil || len(fields) < 22 || fields[1] != "(clash)" || fields[2] == "Z" {
			return "", errDevice
		}
		return pid + "-" + fields[21], nil
	}
	s, err := sample("/tmp/routepanel-live", now.UnixMilli(), ticket, instance, func(seed [32]byte) (domain.Snapshot, error) {
		client, err := mihomo.NewDevice(os.Getenv("ROUTEPANEL_MC2_ENDPOINT"), os.Getenv("ROUTEPANEL_LAN"), token, seed)
		if err != nil {
			return domain.Snapshot{}, errDevice
		}
		frame := client.ReadActive(ctx)
		var u syscall.Rusage
		if syscall.Getrusage(syscall.RUSAGE_SELF, &u) == nil && u.Maxrss > 0 {
			frame.Collector = &domain.Usage{PeakRSSKiB: int64(u.Maxrss), CPUUs: (u.Utime.Nano() + u.Stime.Nano()) / 1000}
		}
		return frame, nil
	})
	if errors.Is(err, ErrBusy) {
		return "rp1.busy"
	}
	if errors.Is(err, errViewer) {
		return "rp1.viewer"
	}
	if err != nil {
		return "rp1.offline"
	}
	switch s.Controller.Reason {
	case "denied", "unprotected":
		return "rp1.denied"
	case "unsupported":
		return "rp1.version"
	}
	b, err := json.Marshal(s)
	if err != nil || len(b) > 23<<10 {
		return "rp1.limit"
	}
	return "rp1." + base64.StdEncoding.EncodeToString(b)
}
