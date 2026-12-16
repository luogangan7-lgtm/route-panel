package standalone

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/coreproc"
)

const socketName = "control.sock"

var errLocal = errors.New("local manager unavailable")

type Observe func(context.Context, *coreproc.Process, int, string, int, bool, io.Writer) int

type message struct {
	Result *Reply `json:",omitempty"`
	Output []byte `json:",omitempty"`
}

type stream struct{ enc *json.Encoder }

func (s stream) Write(p []byte) (int, error) {
	if err := s.enc.Encode(message{Output: p}); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Each observer owns a fresh sampling history and stays attached to just one child.
func (m *manager) observe(ctx context.Context, r Request, out io.Writer, watch Observe) Reply {
	m.Lock()
	if watch == nil || m.closed || !m.live() || !m.sameState() {
		result := m.reply("unavailable")
		m.Unlock()
		return result
	}
	p, port, token := m.proc, m.controller, m.token
	m.observers++
	m.Unlock()
	code := watch(ctx, p, port, token, r.Samples, r.HTML, out)
	m.Lock()
	defer m.Unlock()
	m.observers--
	m.releaseAfterIdle()
	if code != 0 || m.proc != p || !m.live() {
		return m.reply("incomplete")
	}
	return m.reply("observed")
}

// One bounded request per private Unix connection. No HTTP service, redirects,
// automatic retries, or request-controlled paths on the manager.
func (m *manager) handle(c net.Conn, cancel context.CancelFunc, watch Observe) {
	defer c.Close()
	onCancel := context.AfterFunc(m.ctx, func() { c.Close() })
	defer onCancel()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	const limit = 2 * profileLimit
	wire := bufio.NewReader(io.LimitReader(c, limit+1))
	raw, err := wire.ReadBytes('\n')
	if err != nil && err != io.EOF || len(raw) > limit {
		return
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var r Request
	if dec.Decode(&r) != nil || dec.Decode(new(any)) != io.EOF || len(r.Profile) > profileLimit {
		return
	}
	c.SetWriteDeadline(time.Now().Add(2*time.Minute + 30*35*time.Second))
	enc := json.NewEncoder(c)
	var reply Reply
	switch {
	case r.Action == "observe" && len(r.Profile) == 0 && r.Confirm == "" && r.Samples >= 1 && r.Samples <= 30:
		// Observers leave the request side open after the newline. EOF
		// cancels just this observer even before the first HTML response.
		if err != nil || wire.Buffered() != 0 || c.SetReadDeadline(time.Time{}) != nil {
			return
		}
		ctx, stop := context.WithCancel(m.ctx)
		defer stop()
		go func() {
			_, _ = wire.ReadByte()
			stop()
		}()
		reply = m.observe(ctx, r, stream{enc}, watch)
	case r.Samples == 0 && !r.HTML:
		if _, err := wire.ReadByte(); err != io.EOF {
			return
		}
		reply = m.run(r)
	default:
		return
	}
	_ = enc.Encode(message{Result: &reply})
	if reply.Status == "stopped" || reply.Status == "readback_required" || r.Action == "stop" && reply.Status == "stop_failed" {
		cancel()
	}
}

func controlSocket(dir string) (*net.UnixListener, func(), error) {
	addr := &net.UnixAddr{Name: filepath.Join(dir, socketName), Net: "unix"}
	if f, err := os.Lstat(addr.Name); err == nil {
		// A crash between bind (umask 077) and chmod can leave a 0700 socket.
		st := f.Sys().(*syscall.Stat_t)
		if (f.Mode() != os.ModeSocket|0600 && f.Mode() != os.ModeSocket|0700) ||
			st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 {
			return nil, nil, errLocal
		}
		// After a crash only reclaim a refused, unchanged private socket.
		c, err := net.DialTimeout("unix", addr.Name, time.Second)
		if err == nil {
			c.Close()
			return nil, nil, errLocal
		}
		again, statErr := os.Lstat(addr.Name)
		if !errors.Is(err, syscall.ECONNREFUSED) || statErr != nil || !os.SameFile(f, again) ||
			again.Mode() != f.Mode() || again.Sys().(*syscall.Stat_t).Uid != st.Uid ||
			again.Sys().(*syscall.Stat_t).Nlink != 1 || os.Remove(addr.Name) != nil {
			return nil, nil, errLocal
		}
	} else if !os.IsNotExist(err) {
		return nil, nil, errLocal
	}
	l, err := net.ListenUnix("unix", addr)
	if err != nil {
		return nil, nil, errLocal
	}
	l.SetUnlinkOnClose(false)
	owned, err := os.Lstat(addr.Name)
	cleanup := func() {
		l.Close()
		if cur, e := os.Lstat(addr.Name); e == nil && os.SameFile(owned, cur) {
			os.Remove(addr.Name)
		}
	}
	if err != nil || os.Chmod(addr.Name, 0600) != nil {
		cleanup()
		return nil, nil, errLocal
	}
	return l, cleanup, nil
}

func sameUser(c *net.UnixConn) bool {
	raw, err := c.SyscallConn()
	if err != nil {
		return false
	}
	var ok bool
	err = raw.Control(func(fd uintptr) {
		cred, e := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		ok = e == nil && cred.Uid == uint32(os.Geteuid())
	})
	return err == nil && ok
}

// ListenLocal reserves a second, private directory for the software-center
// command channel. It has no access to the manager's listening socket.
func ListenLocal(dir string) (*net.UnixListener, func(), error) {
	lock, err := acquire(dir)
	if err != nil {
		return nil, nil, err
	}
	l, cleanup, err := controlSocket(dir)
	if err != nil {
		lock.Close()
		return nil, nil, err
	}
	return l, func() { cleanup(); lock.Close() }, nil
}

// LocalOwner verifies the kernel-reported peer, never a field in a request.
func LocalOwner(c *net.UnixConn) bool { return sameUser(c) }

func Serve(parent context.Context, dir, work string, source coreproc.Source, resume string, watch Observe) error {
	return serve(parent, dir, work, source, resume, watch, nil)
}

func serve(parent context.Context, dir, work string, source coreproc.Source, resume string, watch Observe, cold *coldRelease) error {
	lock, err := acquire(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	if work == "" {
		work = dir
	}
	if work != dir {
		for _, path := range stagePaths(work) {
			if dir == path || strings.HasPrefix(dir, path+"/") {
				return errState
			}
		}
		stage, err := acquire(work)
		if err != nil {
			return err
		}
		defer stage.Close()
	}
	if cold != nil {
		if err := cold.prepare(parent, dir, work, source); err != nil {
			return err
		}
	}
	if resume != "" && lock.Sync() != nil {
		return errState
	}
	l, cleanup, err := controlSocket(dir)
	if err != nil {
		return err
	}
	defer cleanup()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	m, err := openManager(ctx, dir, work, source, resume)
	if err != nil {
		return err
	}
	if resume != "" {
		// Startup may take time or fail. Clear only the exact intent we restored.
		_, id, err := inspect(dir, source.SHA256)
		if err != nil || id != resume || ctx.Err() != nil || m.saved.Revision != 0 && !m.live() ||
			clearPending(lock) != nil {
			return errors.Join(errState, m.stop())
		}
	}
	if m.saved.Revision != 0 {
		m.Lock()
		m.releaseAfterIdle()
		m.Unlock()
	}
	context.AfterFunc(ctx, func() { l.Close() })
	var wg sync.WaitGroup
	for {
		c, err := l.AcceptUnix()
		if err != nil {
			if ctx.Err() == nil {
				cancel()
				wg.Wait()
				m.stop()
				return errLocal
			}
			break
		}
		if !sameUser(c) {
			c.Close()
			continue
		}
		wg.Go(func() { m.handle(c, cancel, watch) })
	}
	wg.Wait()
	return errors.Join(m.failure, m.stop())
}

func DialLocal(ctx context.Context, dir string) (*net.UnixConn, error) {
	if !privateHome(dir) {
		return nil, errLocal
	}
	path := filepath.Join(dir, socketName)
	info, err := os.Lstat(path)
	if err != nil || info.Mode() != os.ModeSocket|0600 {
		return nil, errLocal
	}
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return nil, errLocal
	}
	if !sameUser(c.(*net.UnixConn)) {
		c.Close()
		return nil, errLocal
	}
	return c.(*net.UnixConn), nil
}

func Call(ctx context.Context, dir string, r Request, profilePath string, out io.Writer) (Reply, error) {
	if profilePath != "" {
		if !privateHome(dir) {
			return Reply{}, errLocal
		}
		data, err := readPrivate(profilePath, profileLimit)
		if err != nil {
			return Reply{}, errors.New("invalid private profile")
		}
		r.Profile = data
	}
	c, err := DialLocal(ctx, dir)
	if err != nil {
		return Reply{}, err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	c.SetDeadline(time.Now().Add(2*time.Minute + time.Duration(r.Samples)*35*time.Second))
	if json.NewEncoder(c).Encode(r) != nil || r.Action != "observe" && c.CloseWrite() != nil {
		return Reply{}, errLocal
	}
	d := json.NewDecoder(c)
	for {
		var msg message
		if d.Decode(&msg) != nil {
			return Reply{}, errLocal
		}
		if msg.Result != nil {
			return *msg.Result, nil
		}
		if r.Action != "observe" || len(msg.Output) == 0 {
			return Reply{}, errLocal
		}
		if n, err := out.Write(msg.Output); err != nil || n != len(msg.Output) {
			return Reply{}, errLocal
		}
	}
}
