//go:build linux || darwin

package routernet

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// errTree is a fixed refusal for a missing, linked, or non-directory component.
// It carries no path, so a caller can map it without echoing filesystem layout.
var errTree = errors.New("untrusted directory")

// OpenTree opens root and then each part underneath it.
// root itself may sit behind an ancestor symlink (macOS temp dirs under /var).
// Every part is opened from the parent directory handle. A symlink, file, or
// a component that changes between the check and the open is refused.
// Live storage passes root "/" so jffs and its parents cannot be links.
func OpenTree(root string, parts ...string) (*os.Root, error) {
	current, err := openOne(root)
	if err != nil {
		return nil, err
	}
	for _, part := range parts {
		next, err := descend(current, part)
		current.Close()
		if err != nil {
			return nil, err
		}
		current = next
	}
	return current, nil
}

// EnsureDir makes name a real directory inside parent and sets perm on that
// directory handle. name is one path element. Symlinks are not followed.
func EnsureDir(parent *os.Root, name string, perm os.FileMode) error {
	if parent == nil || !singleElem(name) || perm&^os.FileMode(0o777) != 0 {
		return errTree
	}
	info, err := parent.Lstat(name)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := parent.Mkdir(name, perm); err != nil {
			return errTree
		}
	case err != nil:
		return errTree
	default:
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errTree
		}
	}
	child, err := descend(parent, name)
	if err != nil {
		return err
	}
	defer child.Close()
	if err := child.Chmod(".", perm); err != nil {
		return errTree
	}
	opened, err := child.Lstat(".")
	if err != nil || opened.Mode() != os.ModeDir|perm {
		return errTree
	}
	return nil
}

func openOne(path string) (*os.Root, error) {
	if path == "" {
		return nil, errTree
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, errTree
	}
	abs = filepath.Clean(abs)
	info, err := os.Lstat(abs)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errTree
	}
	r, err := os.OpenRoot(abs)
	if err != nil {
		return nil, errTree
	}
	opened, err := r.Lstat(".")
	if err != nil || !sameRealDir(info, opened) {
		r.Close()
		return nil, errTree
	}
	return r, nil
}

func descend(parent *os.Root, name string) (*os.Root, error) {
	if !singleElem(name) {
		return nil, errTree
	}
	info, err := parent.Lstat(name)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errTree
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, errTree
	}
	opened, err := child.Lstat(".")
	if err != nil || !sameRealDir(info, opened) {
		child.Close()
		return nil, errTree
	}
	return child, nil
}

func sameRealDir(before, opened os.FileInfo) bool {
	if before == nil || opened == nil || !before.IsDir() || !opened.IsDir() {
		return false
	}
	if before.Mode()&os.ModeSymlink != 0 || opened.Mode()&os.ModeSymlink != 0 {
		return false
	}
	return os.SameFile(before, opened)
}

func singleElem(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsRune(name, '/') && !strings.ContainsRune(name, os.PathSeparator)
}
