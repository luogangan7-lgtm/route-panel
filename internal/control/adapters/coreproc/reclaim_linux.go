//go:build routepanel_center

package coreproc

import (
	"os"
	"strings"
	"syscall"
)

// reclaimStale removes complete abandoned core-* workspaces inside a stage
// directory whose exclusive lock is held. Only directories owned by this user
// containing exactly config.yaml (0600) and image (0500) are removed; anything
// else is left untouched because ownership cannot be proven.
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
		if !info.IsDir() || info.Mode().Perm() != 0700 || !own || st.Uid != euid {
			child.Close()
			continue
		}
		files, err := os.ReadDir(fdPath(child))
		var config, image bool
		ok := err == nil
		for _, f := range files {
			if !ok {
				break
			}
			n := f.Name()
			fi, lerr := os.Lstat(fdPath(child) + "/" + n)
			if lerr != nil || !fi.Mode().IsRegular() {
				ok = false
				break
			}
			fst, _ := fi.Sys().(*syscall.Stat_t)
			if fst == nil || fst.Uid != euid {
				ok = false
				break
			}
			switch {
			case n == "config.yaml" && fi.Mode().Perm() == 0600 && !config:
				config = true
			case n == "image" && fi.Mode().Perm() == 0500 && !image:
				image = true
			default:
				ok = false
			}
		}
		if ok && config && image && len(files) == 2 {
			for _, n := range []string{"config.yaml", "image"} {
				if os.Remove(fdPath(child)+"/"+n) != nil {
					ok = false
				}
			}
		} else {
			ok = false
		}
		child.Close()
		if ok {
			os.Remove(fdPath(root) + "/" + name)
		}
	}
}
