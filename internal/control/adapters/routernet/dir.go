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

// OpenTree walks an absolute directory from the filesystem root, then each
// part under it. os.OpenRoot is used only for "/". Every later component is
// opened from its parent directory handle and refused when it is a symlink,
// not a directory, or replaced between the check and the open.
func OpenTree(root string, parts ...string) (*os.Root, error) {
	current, err := openFromRoot(root)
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

// openSlash opens "/" itself. That path has no ancestor that can be replaced.
func openSlash() (*os.Root, error) {
	r, err := os.OpenRoot("/")
	if err != nil {
		return nil, errTree
	}
	return r, nil
}

// openFromRoot cleans path and descends each component from "/".
// ".", "..", and empty components are refused. The filesystem root is openSlash.
func openFromRoot(path string) (*os.Root, error) {
	if path == "" {
		return nil, errTree
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, errTree
	}
	abs = filepath.Clean(abs)
	current, err := openSlash()
	if err != nil {
		return nil, err
	}
	if abs == "/" {
		return current, nil
	}
	if len(abs) < 2 || abs[0] != '/' {
		current.Close()
		return nil, errTree
	}
	for _, name := range strings.Split(abs[1:], "/") {
		if !singleElem(name) {
			current.Close()
			return nil, errTree
		}
		next, err := descend(current, name)
		current.Close()
		if err != nil {
			return nil, err
		}
		current = next
	}
	return current, nil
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
