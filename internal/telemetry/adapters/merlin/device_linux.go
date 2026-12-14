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

const grantRoot = "/tmp/var/wwwext"
const trialState = "/tmp/routepanel-live"

func validRoot() bool {
	var fs syscall.Statfs_t
	link, err := os.Readlink("/www/user")
	dir, statErr := os.Lstat(grantRoot)
	return err == nil && link == grantRoot && statErr == nil && dir.IsDir() && syscall.Statfs(grantRoot, &fs) == nil && fs.Type == 0x01021994 // TMPFS_MAGIC
}

// The parent shell keeps this directory descriptor open. The kernel releases
// its lock even if the installer is killed before an EXIT trap can run.
func LockInstall() bool {
	dir, err := os.Stat("/koolshare")
	fd, ferr := os.Stdin.Stat()
	return err == nil && ferr == nil && dir.IsDir() && os.SameFile(dir, fd) &&
		validRoot() && viewerKey != "" && syscall.Flock(0, syscall.LOCK_EX|syscall.LOCK_NB) == nil
}

func InitPage() bool {
	if !validRoot() || viewerKey == "" {
		return false
	}
	return installGrant(grantRoot, trialState, time.Now().Unix()) == nil
}

func RemovePage() bool {
	return validRoot() && removeGrant(grantRoot, trialState) == nil
}

func PrepareViewer() bool {
	now := time.Now().Unix()
	if _, err := checkSignature(viewerKey, os.Getenv("ROUTEPANEL_VIEW_REQUEST"), now, "prepare", ""); err != nil || !validRoot() {
		return false
	}
	_, err := grantPage(grantRoot, trialState, now, "prepare")
	return err == nil
}

func deviceTicket(now int64) (int64, error) {
	if !validRoot() {
		return 0, errViewer
	}
	page, err := grantPage(grantRoot, trialState, now, "read")
	if err != nil {
		return 0, errViewer
	}
	return checkViewer(viewerKey, os.Getenv("ROUTEPANEL_VIEW_REQUEST"), now, page)
}

// The shell checks before reading MC2 settings. Reply rechecks before using
// the controller or returning a cached frame.
func CheckViewer() bool {
	_, err := deviceTicket(time.Now().Unix())
	return err == nil
}

// Reply is for the fixed, same-device software-center method. The client cannot
// supply a URL, port, PID, config file or any arguments for the controller.
func Reply(ctx context.Context, token string) string {
	now := time.Now()
	ticket, err := deviceTicket(now.Unix())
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
