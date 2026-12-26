//go:build routepanel_center && !routepanel_trial

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/center"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/standalone"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/merlin"
)

var localFiles = center.Files{Home: "/jffs/routepanel-center", Run: "/tmp/routepanel-center"}

func main() {
	syscall.Umask(0077)
	syscall.CloseOnExec(9)
	if !command(os.Args[1:]) {
		os.Exit(1)
	}
}

var requestID = regexp.MustCompile("^[0-9]{8}$")

// panelRequestBudget bounds one software-center call on both sides of the
// broker socket. observe_measure needs a 6s controller window plus a 2s
// status read on each side of the action; the old 4s deadline cut the reply
// off and rpcPanel turned a successful measurement into "unknown".
// observe_refresh waits for the provider download: a live subscription was
// still updating after the page had already shown a timeout, and one recheck
// landed at 15s.
const panelRequestBudget = 35 * time.Second

// Use the software center's loopback callback directly. A lost reply must
// never redirect, retry the command or produce a second, conflicting result.
func postPanelReply(tr http.RoundTripper, id, answer string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", "http://127.0.0.1:3030/_resp/"+id, strings.NewReader(answer))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := tr.RoundTrip(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusOK
}

var dispatchPanel = sendPanel

// rpcPanel runs one fixed software-center method call. Before Direct, a
// busy shared lock, unreadable input or oversized packet all prove nothing ran:
// send the same fixed rejection once and touch no draft. After Direct starts,
// whatever happened is unknown; never execute a second time.
func rpcPanel(f center.Files, verb, id string, input io.Reader, lock func() bool, reply func(id, answer string) bool) bool {
	if !requestID.MatchString(id) || reply == nil {
		return false
	}
	b, err := io.ReadAll(io.LimitReader(input, 16385))
	if err != nil || len(b) > 16384 || lock == nil || !lock() {
		return reply(id, "rp2.locked")
	}
	resp, err := f.Direct(verb, string(b), func(body []byte) []byte {
		if f.Prepare() == nil {
			if out := dispatchPanel(f, body); len(out) > 0 {
				return out
			}
		}
		return viewBytes(panelView{Code: "unknown"})
	})
	if err != nil || resp == "" {
		resp = "locked"
	}
	return reply(id, "rp2."+resp)
}

func command(args []string) bool {
	f := localFiles
	if len(args) == 3 && args[0] == "rpc" && requestID.MatchString(args[2]) {
		tr := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 4096}
		return rpcPanel(f, args[1], args[2], os.Stdin, func() bool { return koolshareLock(false) },
			func(id, answer string) bool { return postPanelReply(tr, id, answer) })
	}
	if len(args) != 1 {
		return false
	}
	switch args[0] {
	case "sync-install":
		return os.Stdin.Sync() == nil
	case "check-stage":
		st, err := os.Stdin.Stat()
		return err == nil && merlin.PrivateDirectory(st)
	case "lock-install":
		return koolshareLock(true)
	case "init-center":
		if err := os.Mkdir(f.Home, 0700); err != nil && !os.IsExist(err) {
			return false
		}
		return f.Prepare() == nil
	case "remove-center":
		return commandRemove(f)
	case "panel":
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return listenPanel(ctx, f) == nil
	case "boot-restore":
		return bootRestore(f)
	case "firewall-restore":
		return firewallRestore(f)
	}
	return false
}

// Descriptor 9 lives in the invoking shell until publication/removal finishes.
// It must not pass through to a long-lived manager.
func koolshareLock(exclusive bool) bool {
	var fs syscall.Statfs_t
	root, err := os.Stat("/koolshare")
	var held syscall.Stat_t
	if err != nil || !root.IsDir() || syscall.Fstat(9, &held) != nil {
		return false
	}
	st := root.Sys().(*syscall.Stat_t)
	if held.Dev != st.Dev || held.Ino != st.Ino {
		return false
	}
	link, err := os.Readlink("/www/user")
	if err != nil || link != "/tmp/var/wwwext" || syscall.Statfs(link, &fs) != nil || fs.Type != 0x01021994 {
		return false
	}
	op := syscall.LOCK_SH
	if exclusive {
		op = syscall.LOCK_EX
	}
	return syscall.Flock(9, op|syscall.LOCK_NB) == nil
}

func broker(f center.Files) string { return filepath.Join(f.Run, "broker") }

// Retry only the connection, never a command whose outcome is unknown.
func sendPanel(f center.Files, body []byte) []byte {
	ctx, cancel := context.WithTimeout(context.Background(), panelRequestBudget)
	defer cancel()
	end, _ := ctx.Deadline()
	c, err := standalone.DialLocal(ctx, broker(f))
	if err != nil {
		self, err := os.Executable()
		if err != nil {
			return nil
		}
		cmd := exec.Command(self, "panel")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "GOMAXPROCS=2", "GODEBUG=disablethp=1", "HOME=" + f.Run, "TMPDIR=" + f.Run}
		if cmd.Start() != nil {
			return nil
		}
		cmd.Process.Release()
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		for c == nil {
			select {
			case <-ctx.Done():
				return nil
			case <-tick.C:
				c, _ = standalone.DialLocal(ctx, broker(f))
			}
		}
	}
	defer c.Close()
	if c.SetDeadline(end) != nil {
		return nil
	}
	if _, err := c.Write(body); err != nil || c.CloseWrite() != nil {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(c, 16385))
	if err != nil || len(b) > 16384 {
		return nil
	}
	return b
}

var operationID = regexp.MustCompile("^[a-f0-9]{32}$")

type service struct {
	p        *panel
	job      chan string
	op, code string
	digest   [32]byte
	upload   upload
}

func (s *service) collect() {
	select {
	case s.code = <-s.job:
		s.job = nil
	default:
	}
}

func (s *service) request(raw []byte) ([]byte, bool) {
	s.collect()
	if s.upload.data != nil && !time.Now().Before(s.upload.deadline) {
		s.upload = upload{}
	}
	if string(raw) == "firewall" {
		if s.job != nil {
			return nil, false
		}
		code := s.p.restoreFirewall()
		if code != "restored" && code != "idle" {
			return []byte(code), false
		}
		return []byte(code), false
	}
	if string(raw) == "shutdown" {
		if s.job == nil {
			v := s.p.view("idle")
			if v.Known && !v.Running {
				if v.Ready {
					if s.p.execute(panelCommand{Action: "stop", Revision: v.Revision}) == "stopped" {
						return []byte("stopped"), true
					}
				} else if s.p.releaseIfApplied() == "" {
					return []byte("stopped"), true
				}
			}
		}
		return nil, false
	}
	var cmd panelCommand
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&cmd) != nil || d.Decode(new(any)) != io.EOF {
		return nil, false
	}
	switch cmd.Action {
	case "observe_delay", "observe_refresh", "observe_select", "observe_auto", "observe_measure":
	default:
		if cmd.ObserveGroup != "" || cmd.ObserveNode != "" || cmd.ObserveProvider != "" {
			return nil, false
		}
	}
	part := cmd.Action == "import" || cmd.Action == "router_preview" || cmd.Action == "preview" && cmd.Data != nil
	if cmd.Gzip && cmd.Action != "import" && cmd.Action != "router_preview" || cmd.AllowHTTP && cmd.Action != "preview" && cmd.Action != "refresh" && cmd.Action != "router_preview" && cmd.Action != "router_source_add" && cmd.Action != "router_source_update_url" && cmd.Action != "router_rule_add" {
		return nil, false
	}
	if cmd.Action != "router_share_add" && cmd.ShareLink != "" || cmd.Action == "router_share_add" && (cmd.ShareLink == "" || cmd.Link != "" || cmd.AllowHTTP || cmd.SourceID != "" || cmd.SourceName != "" || cmd.SourceURL != "" || cmd.SourceInterval != 0 || len(cmd.SourcePools) != 0 || cmd.Confirm != "" || cmd.Index != 0 || cmd.ObserveGroup != "" || cmd.ObserveNode != "" || cmd.ObserveProvider != "") {
		return nil, false
	}
	if cmd.Action == "router_privacy_harden" && (cmd.SourceID != "" || cmd.SourceURL != "" || cmd.SourceName != "" || cmd.ShareLink != "" || cmd.Link != "" || cmd.AllowHTTP || cmd.SourceInterval != 0 || len(cmd.SourcePools) != 0 || cmd.Confirm != "" || cmd.Index != 0 || cmd.ObserveGroup != "" || cmd.ObserveNode != "" || cmd.ObserveProvider != "") {
		return nil, false
	}
	if part && cmd.Link != "" || !part && (cmd.Data != nil || cmd.Offset != 0 || cmd.Size != 0 || cmd.Digest != "") {
		return nil, false
	}
	switch cmd.Action {
	case "router_source_add", "router_share_add", "router_source_remove", "router_source_rename", "router_source_update_url", "router_pool_set", "router_rule_add", "router_rule_chain", "router_auto_enable", "router_use_source", "router_use_group":
		if cmd.Action == "router_source_update_url" && (cmd.SourceID == "" || cmd.SourceURL == "" || cmd.SourceName != "" || cmd.ShareLink != "" || cmd.Link != "" || cmd.SourceInterval != 0 || len(cmd.SourcePools) != 0 || cmd.Confirm != "" || cmd.Index != 0) {
			return nil, false
		}
		if (cmd.Action == "router_pool_set" || cmd.Action == "router_auto_enable" || cmd.Action == "router_use_source" || cmd.Action == "router_use_group" || cmd.Action == "router_rule_chain") && (cmd.SourceURL != "" || cmd.SourceInterval != 0) {
			return nil, false
		}
	default:
		if cmd.SourceID != "" || cmd.SourceURL != "" || cmd.SourceInterval != 0 || len(cmd.SourcePools) != 0 {
			return nil, false
		}
	}
	switch cmd.Action {
	case "status":
		if s.job == nil {
			code, op := s.code, s.op
			if s.upload.data != nil {
				code, op = "incomplete", s.upload.operation
			}
			v := s.p.view(code)
			v.Operation = op
			if v.Code == "unknown" && v.Known {
				v.Known = false
				s.code = "idle"
			}
			return viewBytes(v), false
		}
	case "import", "preview", "select", "refresh", "apply", "start", "stop", "cancel", "rollback", "recover",
		"router_preview", "router_apply", "router_cancel", "router_rollback", "router_start", "router_stop",
		"router_source_add", "router_share_add", "router_source_remove", "router_source_rename", "router_source_update_url", "router_pool_set", "router_rule_add", "router_rule_chain", "router_auto_enable", "router_use_source", "router_use_group", "router_privacy_harden", "router_memory_fix", "router_conflict_fix":
		if !operationID.MatchString(cmd.Operation) || cmd.Action != "preview" && cmd.Link != "" {
			return nil, false
		}
		if s.op == cmd.Operation && s.digest != sha256.Sum256(raw) {
			return nil, false
		}
		if s.job == nil && s.op != cmd.Operation {
			if part {
				if !s.stage(&cmd) {
					return nil, false
				}
				if cmd.Offset < cmd.Size {
					s.code = "idle"
					return viewBytes(panelView{Code: "received", Operation: cmd.Operation, Offset: cmd.Offset}), false
				}
			} else {
				s.upload = upload{}
			}
			s.job = make(chan string, 1)
			s.op = cmd.Operation
			s.digest = sha256.Sum256(raw)
			go func(done chan string) { done <- s.p.execute(cmd) }(s.job)
		} else if s.op != cmd.Operation {
			return viewBytes(panelView{Code: "busy"}), false
		}
	case "observe_delay", "observe_refresh", "observe_select", "observe_auto", "observe_measure":
		if s.job != nil {
			return viewBytes(panelView{Code: "busy"}), false
		}
		if cmd.Operation != "" || cmd.Link != "" || cmd.Confirm != "" || cmd.Index != 0 {
			return nil, false
		}
		return viewBytes(s.p.observeAct(cmd)), false
	default:
		return nil, false
	}
	return viewBytes(panelView{Code: "working", Operation: s.op}), false
}

func commandRemove(f center.Files) bool {
	net, err := installedNetwork(f)
	if err != nil {
		return false
	}
	stopped := func() bool {
		return string(sendPanel(f, []byte("shutdown"))) == "stopped"
	}
	return removeCenterWithReclaim(f, net, stopped, func() bool {
		return coreStillRunning() || !reclaimOrphanManager(f.Run)
	})
}

// removeCenterWithReclaim retries removal after reclaiming an orphan manager.
// The reclaim precondition (return true to block retry) is injected so tests
// can exercise both the safe-retry and the never-kill-while-forwarding paths.
func removeCenterWithReclaim(f center.Files, net networkLifecycle, stopped func() bool, blocked func() bool) bool {
	if removeCenter(f, net, stopped) {
		return true
	}
	// A half-uninstalled install can leave an orphan manager holding the
	// run-directory flock, so the graceful shutdown above cannot connect to
	// its broker. Reclaim it only when the forwarding kernel is already gone;
	// while the kernel may still forward family traffic, never kill the owner.
	if blocked == nil || blocked() {
		return false
	}
	waitOrphanManagerExit(f.Run)
	return removeCenter(f, net, stopped)
}

func listenPanel(ctx context.Context, f center.Files) error {
	// Reboot clears /tmp. The panel listener needs the private broker directory
	// before it can accept the boot restore.
	if err := f.Prepare(); err != nil {
		return err
	}
	net, err := openCenterNetwork(f.Home)
	if err != nil {
		return err
	}
	l, cleanup, err := standalone.ListenLocal(broker(f))
	if err != nil {
		return err
	}
	release := sync.OnceFunc(cleanup)
	defer release()
	ctx, cancel := context.WithCancel(ctx)
	s := service{p: newPanel(ctx, f, net), code: "idle"}
	s.armResume()
	defer func() {
		cancel()
		if s.job != nil {
			<-s.job
		}
		if s.p.done != nil {
			<-s.p.done
		}
	}()
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	for {
		deadline := time.Now().Add(3 * time.Minute)
		if s.upload.data != nil && s.upload.deadline.Before(deadline) {
			deadline = s.upload.deadline
		}
		if l.SetDeadline(deadline) != nil {
			return errors.New("listener closed")
		}
		c, err := l.AcceptUnix()
		if errors.Is(err, os.ErrDeadlineExceeded) {
			s.upload = upload{}
			s.collect()
			if s.job == nil {
				v := s.p.view("idle")
				if s.p.done == nil || v.Known && !v.Running && v.Revision == 0 && s.p.draft == nil {
					return nil
				}
			}
			continue
		}
		if err != nil {
			return err
		}
		quit := false
		if standalone.LocalOwner(c) && c.SetDeadline(time.Now().Add(panelRequestBudget)) == nil {
			b, e := io.ReadAll(io.LimitReader(c, 16385))
			if e == nil && len(b) <= 16384 {
				var out []byte
				out, quit = s.request(b)
				if quit {
					release()
				}
				_, _ = c.Write(out)
			}
		}
		c.Close()
		if quit {
			return nil
		}
	}
}
