//go:build routepanel_center && !routepanel_trial

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/center"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/standalone"
)

func (s *service) armResume() {
	if s.p.needsResume() {
		s.job = make(chan string, 1)
		s.op = "boot-restore"
		go func(done chan string) { done <- s.p.resumeRouter() }(s.job)
		return
	}
	r, err := s.p.inspect()
	if err != nil || r.LastChange == "" || s.p.network == nil {
		return
	}
	rec, err := s.p.files.Router(r.LastChange)
	if err == nil && rec.Applied {
		_ = s.p.network.SetBoot(s.p.ctx, true)
	}
}

// bootInspectWait bounds how long boot restore waits for saved state to become
// readable. A failed read is not treated as "nothing to resume".
var bootInspectWait = 2 * time.Minute
var bootInspectPoll = time.Second

func bootRestore(f center.Files) bool {
	signal.Ignore(syscall.SIGHUP)
	deadline := time.Now().Add(bootInspectWait)
	for {
		p := newPanel(context.Background(), f, nil)
		if _, err := p.inspect(); err == nil {
			break
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(bootInspectPoll)
	}
	p := newPanel(context.Background(), f, nil)
	if !p.needsResume() {
		return true
	}
	_ = standalone.RestoreCache(filepath.Join(f.Home, "engine"), filepath.Join(f.Run, "engine"))
	if !panelAlive(f) && !startPanel(f) {
		return false
	}
	readyBy := time.Now().Add(13 * time.Minute)
	for time.Now().Before(readyBy) {
		var view struct {
			Code    string
			Running bool
		}
		raw := sendPanel(f, []byte(`{"Action":"status"}`))
		if json.Unmarshal(raw, &view) == nil && view.Code != "working" && view.Code != "busy" {
			return view.Running
		}
		time.Sleep(time.Second)
	}
	return false
}

// firewallRestore asks the running panel to put takeover rules back.
// A missing panel is left alone: reboot recovery is services-start, not this hook.
func firewallRestore(f center.Files) bool {
	if !panelAlive(f) {
		p := newPanel(context.Background(), f, nil)
		r, err := p.inspect()
		return firewallRestoreMissingPanel(f, r, err)
	}
	switch string(sendPanel(f, []byte("firewall"))) {
	case "restored", "idle":
		return true
	}
	return false
}

func firewallRestoreMissingPanel(f center.Files, r standalone.Reply, inspectErr error) bool {
	if inspectErr != nil {
		return false
	}
	if r.LastChange == "" {
		return true
	}
	saved, err := f.Router(r.LastChange)
	return err == nil && !saved.Applied
}

func panelAlive(f center.Files) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	c, err := standalone.DialLocal(ctx, broker(f))
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func startPanel(f center.Files) bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	cmd := exec.Command(self, "panel")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "GOMAXPROCS=2", "GODEBUG=disablethp=1", "HOME=" + f.Run, "TMPDIR=" + f.Run}
	if cmd.Start() != nil {
		return false
	}
	cmd.Process.Release()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if panelAlive(f) {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}
