//go:build routepanel_center

package coreproc

import (
	"os"
	"strings"
	"syscall"
)

const (
	workspaceMarker = ".routepanel-workspace"
	markerContent   = "routepanel core workspace\n"
)

// markWorkspace records ownership inside a workspace created by prepare. Only
// directories carrying this regular 0600 same-user marker can be reclaimed.
func markWorkspace(run *os.File) error {
	f, err := os.OpenFile(fdPath(run)+"/"+workspaceMarker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errPrivate
	}
	_, writeErr := f.WriteString(markerContent)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		return errPrivate
	}
	return nil
}

// reclaimStale removes abandoned core-* workspaces inside a stage directory
// whose exclusive lock is held. Ownership requires a 0700 same-user directory
// opened without following links and an expected 0600 same-user marker file;
// anything else is left untouched because ownership cannot be proven.
func reclaimStale(root *os.File) {
	entries, err := os.ReadDir(fdPath(root))
	if err != nil {
		return
	}
	euid := uint32(os.Geteuid())
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "core-") || len(name) == len("core-") {
			continue
		}
		fd, err := syscall.Openat(int(root.Fd()), name, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		if err != nil {
			continue
		}
		child := os.NewFile(uintptr(fd), name)
		info, err := child.Stat()
		if err != nil {
			child.Close()
			continue
		}
		st, own := info.Sys().(*syscall.Stat_t)
		mfd, merr := syscall.Openat(fd, workspaceMarker, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		var mst syscall.Stat_t
		var ok bool
		if err == nil && info.IsDir() && info.Mode().Perm() == 0700 && own && st.Uid == euid && merr == nil {
			var buf [64]byte
			n, rerr := syscall.Read(mfd, buf[:])
			ok = syscall.Fstat(mfd, &mst) == nil && mst.Mode == syscall.S_IFREG|0600 && mst.Uid == euid && rerr == nil && n >= 0 && string(buf[:n]) == markerContent
		}
		if merr == nil {
			syscall.Close(mfd)
		}
		if ok {
			// close removes only entries inside the pinned directory, verifies the name still refers to it, then rmdirs.
			_ = (&workspace{run: child, path: fdPath(root) + "/" + name}).close()
			continue
		}
		child.Close()
	}
}
