package merlin

import (
	"context"
	"os"
	"syscall"
	"time"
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

func CheckViewer() bool {
	_, err := deviceTicket(time.Now().Unix())
	return err == nil
}

func Reply(context.Context, string) string { return "rp1.locked" }
