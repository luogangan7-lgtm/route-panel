package coreproc

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	checkTimeout = 15 * time.Second
	readyTimeout = 10 * time.Second
	termGrace    = time.Second
)

var (
	errPrivate = errors.New("core requires an existing private 0700 directory")
	errImage   = errors.New("core executable snapshot failed")
	errConfig  = errors.New("private core configuration unavailable or changed")
	errExit    = errors.New("core process exited unexpectedly")
	errSockets = errors.New("core socket ownership unverified")
)

type workspace struct {
	lock, run, image *os.File
	path             string
	configDigest     [sha256.Size]byte
	configSize       int64
}

// Check runs the core's configuration validator without binding or probing ports.
func Check(ctx context.Context, s Spec) error {
	w, err := prepare(ctx, s)
	if err != nil {
		return err
	}
	return errors.Join(w.check(ctx), w.close())
}

// Start revalidates the supplied image and configuration, then proves local readiness.
func Start(ctx context.Context, s Spec) (*Process, error) {
	return StartAfter(ctx, s, nil)
}

// StartAfter completes the private image and configuration checks before
// asking the owner to release the previous listener. It executes the same image.
func StartAfter(ctx context.Context, s Spec, handover func() error) (*Process, error) {
	if ctx == nil {
		return nil, errors.New("missing core context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.ControllerPort < 1 || s.ControllerPort > 65535 || s.MixedPort < 1 || s.MixedPort > 65535 || s.ControllerPort == s.MixedPort {
		return nil, errors.New("invalid core ports")
	}
	if s.Token == "" || strings.IndexFunc(s.Token, func(r rune) bool { return r < 0x21 || r > 0x7e }) >= 0 {
		return nil, errors.New("invalid controller token")
	}
	if handover == nil {
		if err := portsFree(s); err != nil {
			return nil, err
		}
	}
	w, err := prepare(ctx, s)
	if err != nil {
		return nil, err
	}
	if err := w.check(ctx); err != nil {
		return nil, errors.Join(err, w.close())
	}
	if handover != nil {
		if err := handover(); err != nil {
			return nil, errors.Join(err, w.close())
		}
	}
	if err := portsFree(s); err != nil {
		return nil, errors.Join(err, w.close())
	}
	p, proc, err := w.launch(ctx)
	if err != nil {
		return nil, errors.Join(err, w.close())
	}
	// The wait goroutine owns the workspace from successful exec until exit.
	if proc == nil {
		return nil, errors.Join(errSockets, p.Stop())
	}
	defer proc.Close()
	if err := ready(ctx, s, p, proc); err != nil {
		return nil, errors.Join(err, p.Stop())
	}
	p.image, err = os.Stat(fdPath(proc) + "/exe")
	if err != nil || !p.image.Mode().IsRegular() {
		return nil, errors.Join(errImage, p.Stop())
	}
	return p, nil
}

func portsFree(s Spec) error {
	for _, port := range []int{s.ControllerPort, s.MixedPort} {
		for _, host := range []string{"127.0.0.1", "::1"} {
			network := "tcp4"
			if host == "::1" {
				network = "tcp6"
			}
			l, err := net.Listen(network, net.JoinHostPort(host, strconv.Itoa(port)))
			if host == "::1" && (errors.Is(err, syscall.EAFNOSUPPORT) || errors.Is(err, syscall.EADDRNOTAVAIL) || errors.Is(err, syscall.EPROTONOSUPPORT)) {
				continue
			}
			if err != nil {
				return errors.New("core loopback port unavailable")
			}
			if l.Close() != nil {
				return errors.New("core port reservation release failed")
			}
		}
	}
	return nil
}

func fdPath(f *os.File) string { return "/proc/self/fd/" + strconv.FormatUint(uint64(f.Fd()), 10) }

// Open each supplied component without following links, including during a rename.
func openPath(path string, flags int) (*os.File, error) {
	if !filepath.IsAbs(path) || strings.Contains("/"+path+"/", "/../") {
		return nil, errors.New("an absolute core path without parent traversal is required")
	}
	const directory = syscall.O_RDONLY | syscall.O_DIRECTORY
	current, err := os.Open("/")
	if err != nil {
		return nil, err
	}
	parts := strings.Split(strings.TrimPrefix(filepath.Clean(path), "/"), "/")
	for i, part := range parts {
		if part == "" {
			break
		}
		mode := directory
		if i == len(parts)-1 {
			mode = flags
		}
		fd, err := syscall.Openat(int(current.Fd()), part, mode|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		current.Close()
		if err != nil {
			return nil, err
		}
		current = os.NewFile(uintptr(fd), part)
	}
	return current, nil
}

func prepare(ctx context.Context, s Spec) (*workspace, error) {
	if ctx == nil || !filepath.IsAbs(s.Binary) || s.Dir == "" || len(s.Config) == 0 {
		return nil, errors.New("invalid core staging input")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := filepath.Abs(s.Dir)
	if err != nil {
		return nil, errPrivate
	}
	root, err := openPath(dir, syscall.O_RDONLY|syscall.O_DIRECTORY)
	if err != nil {
		return nil, errPrivate
	}
	info, err := root.Stat()
	if err != nil || info.Mode() != os.ModeDir|0700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		root.Close()
		return nil, errPrivate
	}
	if err := syscall.Flock(int(root.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		root.Close()
		return nil, errors.New("core work directory lock unavailable")
	}
	// The stage lock is held: any core-* workspace left here belongs to a dead run.
	reclaimStale(root)
	w := &workspace{lock: root, configDigest: sha256.Sum256(s.Config), configSize: int64(len(s.Config))}
	w.path, err = os.MkdirTemp(fdPath(root), "core-")
	if err == nil {
		w.run, err = os.OpenFile(w.path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	}
	if err != nil {
		return nil, errors.Join(errPrivate, w.close())
	}
	w.image, err = snapshot(s, fdPath(w.run))
	if err == nil {
		err = writeConfig(fdPath(w.run), s.Config)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return nil, errors.Join(err, w.close())
	}
	return w, nil
}

// reclaimStale removes abandoned core-* workspaces inside a stage directory
// whose exclusive lock is already held. Only directories and regular files with
// the exact private layout written by prepare are removed; anything else is
// left untouched because ownership cannot be proven.
func reclaimStale(root *os.File) {
	entries, err := os.ReadDir(fdPath(root))
	if err != nil {
		return
	}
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
		st, ok := infoSys(info)
		if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || !ok || st.Uid != uint32(os.Geteuid()) {
			child.Close()
			continue
		}
		reclaimed := reclaimWorkspace(child)
		child.Close()
		if reclaimed {
			removeWorkspaceAt(int(root.Fd()), name)
		}
	}
}

func infoSys(info os.FileInfo) (*syscall.Stat_t, bool) {
	if info == nil {
		return nil, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return st, ok
}

func reclaimWorkspace(child *os.File) bool {
	entries, err := os.ReadDir(fdPath(child))
	if err != nil {
		return false
	}
	for _, entry := range entries {
		name := entry.Name()
		if name != "config.yaml" && name != "image" {
			return false
		}
		info, err := os.Lstat(fdPath(child) + "/" + name)
		st, ok := infoSys(info)
		if err != nil || !info.Mode().IsRegular() || !ok || st.Uid != uint32(os.Geteuid()) {
			return false
		}
		if (name == "config.yaml" && info.Mode().Perm() != 0600) || (name == "image" && info.Mode().Perm() != 0500) {
			return false
		}
	}
	for _, entry := range entries {
		if os.Remove(fdPath(child) + "/" + entry.Name()) != nil {
			return false
		}
	}
	return true
}

func removeWorkspaceAt(dirfd int, name string) bool {
	ptr, err := syscall.BytePtrFromString(name)
	if err != nil {
		return false
	}
	const atRemoveDir = 0x200
	_, _, errno := syscall.Syscall(syscall.SYS_UNLINKAT, uintptr(dirfd), uintptr(unsafe.Pointer(ptr)), atRemoveDir)
	return errno == 0
}

func snapshot(s Spec, dir string) (*os.File, error) {
	src, err := openPath(s.Binary, syscall.O_RDONLY|syscall.O_NONBLOCK)
	if err != nil {
		return nil, errors.New("core executable path unavailable")
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("core executable must be a regular file")
	}
	uid := info.Sys().(*syscall.Stat_t).Uid
	if (uid != 0 && uid != uint32(os.Geteuid())) || info.Mode().Perm()&0022 != 0 {
		return nil, errors.New("unsafe core executable permissions")
	}
	if s.Gzip != nil {
		return s.Gzip.open(src, info.Size(), dir, s.SHA256)
	}
	if info.Mode().Perm()&0111 == 0 || syscall.Access(fdPath(src), 1) != nil {
		return nil, errors.New("unsafe core executable permissions")
	}
	return copyImage(src, info.Size(), dir, s.SHA256)
}

const maxImage = 64 << 20

// The archive must still match on every check and handover. Each workspace
// owns a separate read-only descriptor, never a second copy of the image.
func (g *GzipImage) open(src *os.File, size int64, dir string, pin [32]byte) (*os.File, error) {
	const maxArchive = 32 << 20
	if size <= 0 || size > maxArchive {
		return nil, errImage
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	packed := sha256.New()
	input := &io.LimitedReader{R: src, N: size + 1}
	if g.file != nil {
		n, err := io.Copy(packed, input)
		if err != nil || n != size || !bytes.Equal(packed.Sum(nil), g.packed[:]) {
			return nil, errImage
		}
		image := sha256.New()
		n, err = io.Copy(image, io.NewSectionReader(g.file, 0, maxImage+1))
		if err != nil || n == 0 || n > maxImage || !bytes.Equal(image.Sum(nil), pin[:]) {
			return nil, errImage
		}
	} else {
		compressed := io.TeeReader(input, packed)
		z, err := gzip.NewReader(compressed)
		if err != nil {
			return nil, errImage
		}
		image, err := copyImage(z, -1, dir, pin)
		closeErr := z.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil || input.N != 1 {
			image.Close()
			return nil, errImage
		}
		g.file = image
		copy(g.packed[:], packed.Sum(nil))
	}
	return os.Open(fdPath(g.file))
}

func copyImage(src io.Reader, size int64, dir string, pin [32]byte) (*os.File, error) {
	name := filepath.Join(dir, "image")
	dst, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0500)
	if err != nil {
		return nil, errImage
	}
	// Unlink the new image before writing, then reopen the same inode read-only for exec.
	if os.Remove(name) != nil || dst.Chmod(0500) != nil {
		dst.Close()
		return nil, errImage
	}
	image, err := os.Open(fdPath(dst))
	if err != nil {
		dst.Close()
		return nil, errImage
	}
	h := sha256.New()
	out := io.MultiWriter(dst, h)
	var copyErr error
	if size >= 0 {
		_, copyErr = io.CopyN(out, src, size)
	} else {
		var n int64
		n, copyErr = io.Copy(out, io.LimitReader(src, maxImage+1))
		if n == 0 || n > maxImage {
			copyErr = errImage
		}
	}
	closeErr := dst.Close()
	if copyErr != nil || closeErr != nil {
		image.Close()
		return nil, errImage
	}
	if !bytes.Equal(h.Sum(nil), pin[:]) {
		image.Close()
		return nil, errors.New("core executable SHA-256 mismatch")
	}
	return image, nil
}

func writeConfig(dir string, config []byte) error {
	file, err := os.OpenFile(filepath.Join(dir, "config.yaml"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errConfig
	}
	writeErr := file.Chmod(0600)
	if writeErr == nil {
		_, writeErr = file.Write(config)
	}
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		return errConfig
	}
	return nil
}

func (w *workspace) command(ctx context.Context, validation bool) *exec.Cmd {
	// ExtraFiles gives the child stable paths even if the original binary or directory moves.
	const childDir = "/proc/self/fd/4"
	args := []string{"-d", childDir, "-f", childDir + "/config.yaml"}
	if validation {
		args = append([]string{"-t"}, args...)
	}
	cmd := exec.CommandContext(ctx, "/proc/self/fd/3", args...)
	cmd.ExtraFiles = []*os.File{w.image, w.run}
	cmd.Dir = fdPath(w.run)
	cmd.Env = []string{}
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = termGrace
	return cmd
}

func (w *workspace) check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	// Linux ties PDEATHSIG to the creating thread. Keep it until this child is reaped.
	runtime.LockOSThread()
	err := w.command(ctx, true).Run()
	runtime.UnlockOSThread()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return errors.New("core configuration check failed")
	}

	fd, err := syscall.Openat(int(w.run.Fd()), "config.yaml", syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return errConfig
	}
	f := os.NewFile(uintptr(fd), "config.yaml")
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Mode() != 0600 || info.Size() != w.configSize {
		return errConfig
	}
	h := sha256.New()
	if _, err := io.CopyN(h, f, w.configSize); err != nil || !bytes.Equal(h.Sum(nil), w.configDigest[:]) {
		return errConfig
	}
	return nil
}

func (w *workspace) launch(ctx context.Context) (*Process, *os.File, error) {
	life, cancel := context.WithCancel(ctx)
	cmd := w.command(life, false)
	p := &Process{done: make(chan struct{}), cancel: cancel}
	started := make(chan *os.File, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := cmd.Start(); err != nil {
			close(started)
			return
		}
		p.pid = cmd.Process.Pid
		// Pin procfs before Wait can reap the child and its numeric PID can be reused.
		proc, _ := os.Open("/proc/" + strconv.Itoa(p.pid))
		started <- proc
		if err := cmd.Wait(); err != nil && !errors.Is(err, life.Err()) {
			expectedSignal := false
			if life.Err() != nil && cmd.ProcessState != nil {
				sig := cmd.ProcessState.Sys().(syscall.WaitStatus).Signal()
				expectedSignal = sig == syscall.SIGTERM || sig == syscall.SIGKILL
			}
			if !expectedSignal {
				p.err = errExit
			}
		}
		p.err = errors.Join(p.err, w.close())
		cancel()
		close(p.done)
	}()
	proc, ok := <-started
	if !ok {
		cancel()
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		return nil, nil, errors.New("core process launch failed")
	}
	return p, proc, nil
}

func (w *workspace) close() error {
	var failures []error
	if w.image != nil && w.image.Close() != nil {
		failures = append(failures, errImage)
	}
	if w.run != nil {
		// Children of this pinned directory belong to this run. Never descend through a replaced name.
		dir := fdPath(w.run)
		entries, err := os.ReadDir(dir)
		if err != nil {
			failures = append(failures, errors.New("core private directory unreadable at cleanup"))
		}
		for _, entry := range entries {
			if os.RemoveAll(filepath.Join(dir, entry.Name())) != nil {
				failures = append(failures, errors.New("core private state removal failed"))
			}
		}
		held, statErr := w.run.Stat()
		named, nameErr := os.Lstat(w.path)
		if statErr != nil || nameErr != nil || !os.SameFile(held, named) || syscall.Rmdir(w.path) != nil {
			failures = append(failures, errors.New("core work directory changed or could not be removed"))
		}
		if w.run.Close() != nil {
			failures = append(failures, errPrivate)
		}
	} else if w.path != "" {
		failures = append(failures, errors.New("core work directory could not be identified for cleanup"))
	}
	if w.lock.Close() != nil {
		failures = append(failures, errors.New("core work directory release failed"))
	}
	return errors.Join(failures...)
}

type tcpSocket struct{ local, peer, state string }

func endpoint(port int) string {
	return fmt.Sprintf("%08X:%04X", binary.NativeEndian.Uint32([]byte{127, 0, 0, 1}), port)
}

// The net table covers the whole namespace. A unique tuple must also have a live fd in this child.
func ownsSockets(ctx context.Context, proc *os.File, sockets []tcpSocket) (bool, error) {
	return ownsTable(ctx, proc, "tcp", sockets)
}

func ownsTable(ctx context.Context, proc *os.File, name string, sockets []tcpSocket) (bool, error) {
	root := fdPath(proc)
	table, err := os.Open(filepath.Join(root, "net", name))
	if err != nil {
		return false, errSockets
	}
	defer table.Close()
	inodes := make(map[tcpSocket]string, len(sockets))
	for _, s := range sockets {
		inodes[s] = ""
	}
	scan := bufio.NewScanner(table)
	scan.Scan() // kernel header
	for scan.Scan() {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		fields := strings.Fields(scan.Text())
		if len(fields) < 10 {
			return false, errSockets
		}
		key := tcpSocket{fields[1], fields[2], fields[3]}
		if inode, want := inodes[key]; want {
			if inode != "" || fields[9] == "0" {
				return false, nil
			}
			inodes[key] = "socket:[" + fields[9] + "]"
		}
	}
	if scan.Err() != nil {
		return false, errSockets
	}
	missing := make(map[string]bool, len(inodes))
	for _, inode := range inodes {
		if inode == "" {
			return false, nil
		}
		missing[inode] = true
	}
	fds, err := os.ReadDir(filepath.Join(root, "fd"))
	if err != nil {
		return false, errSockets
	}
	for _, fd := range fds {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		target, err := os.Readlink(filepath.Join(root, "fd", fd.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, errSockets
		}
		delete(missing, target)
		if len(missing) == 0 {
			return true, nil
		}
	}
	return false, nil
}

func waitOwned(ctx context.Context, p *Process, proc *os.File, sockets []tcpSocket) error {
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		owned, err := ownsSockets(ctx, proc, sockets)
		if err != nil {
			return err
		}
		if owned {
			return ctx.Err()
		}
		select {
		case <-p.done:
			return errExit
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

// The mixed listener is loopback-only for local profiles, but router profiles
// set allow-lan and bind "*" so the kernel binds the IPv4 wildcard or the
// dual-stack IPv6 wildcard instead. All three must be proven owned by the child.
func ownsMixed(ctx context.Context, proc *os.File, port int) (bool, error) {
	hexPort := fmt.Sprintf("%04X", port)
	v6Any := "00000000000000000000000000000000"
	candidates := []struct {
		table string
		key   tcpSocket
	}{
		{"tcp", tcpSocket{endpoint(port), "00000000:0000", "0A"}},
		{"tcp", tcpSocket{"00000000:" + hexPort, "00000000:0000", "0A"}},
		{"tcp6", tcpSocket{v6Any + ":" + hexPort, v6Any + ":0000", "0A"}},
	}
	for _, c := range candidates {
		ok, err := ownsTable(ctx, proc, c.table, []tcpSocket{c.key})
		if err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

func waitMixed(ctx context.Context, p *Process, proc *os.File, port int) error {
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		owned, err := ownsMixed(ctx, proc, port)
		if err != nil {
			return err
		}
		if owned {
			return ctx.Err()
		}
		select {
		case <-p.done:
			return errExit
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func ready(ctx context.Context, s Spec, p *Process, proc *os.File) error {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	controller := []tcpSocket{{endpoint(s.ControllerPort), "00000000:0000", "0A"}}
	if err := waitOwned(ctx, p, proc, controller); err != nil {
		return err
	}
	if err := waitMixed(ctx, p, proc, s.MixedPort); err != nil {
		return err
	}
	for _, token := range []string{"", s.Token} {
		if err := probeVersion(ctx, p, proc, s.ControllerPort, token); err != nil {
			return err
		}
	}
	if ok, err := ownsSockets(ctx, proc, controller); err != nil || !ok {
		return errSockets
	}
	if ok, err := ownsMixed(ctx, proc, s.MixedPort); err != nil || !ok {
		return errSockets
	}
	select {
	case <-p.done:
		return errExit
	default:
		return ctx.Err()
	}
}

func probeVersion(ctx context.Context, p *Process, proc *os.File, port int, token string) error {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp4", addr)
	if err != nil {
		return errors.New("controller connection failed")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	// Only send credentials over the exact connection accepted by this child.
	peer := endpoint(conn.LocalAddr().(*net.TCPAddr).Port)
	if err := waitOwned(ctx, p, proc, []tcpSocket{{endpoint(port), peer, "01"}}); err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/version", nil)
	if err != nil {
		return errors.New("controller probe unavailable")
	}
	req.Close = true
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if req.Write(conn) != nil {
		return errors.New("controller request failed")
	}
	wire := &io.LimitedReader{R: conn, N: 8193}
	response, err := http.ReadResponse(bufio.NewReader(wire), req)
	if err != nil {
		return errors.New("invalid controller response")
	}
	defer func() { conn.Close(); response.Body.Close() }()
	if token == "" {
		if response.StatusCode != http.StatusUnauthorized && response.StatusCode != http.StatusForbidden {
			return errors.New("controller did not reject anonymous access")
		}
		return nil
	}
	if response.StatusCode != http.StatusOK {
		return errors.New("controller rejected authentication")
	}
	const limit = 4096
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	var version struct{ Version string }
	if err != nil || wire.N == 0 || len(body) > limit || json.Unmarshal(body, &version) != nil || strings.TrimSpace(version.Version) == "" {
		return errors.New("invalid authenticated controller version")
	}
	return nil
}
