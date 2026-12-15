// Package coreproc checks and runs a pinned, foreground core in a private directory.
package coreproc

import (
	"context"
	"os"
)

type Spec struct {
	Binary         string
	SHA256         [32]byte
	Dir            string
	Config         []byte
	ControllerPort int
	MixedPort      int
	Token          string
}

type Process struct {
	pid    int
	image  os.FileInfo
	done   chan struct{}
	cancel context.CancelFunc
	err    error // Published when done closes, after Wait and cleanup.
}

// Image identifies the running executable after the owned listeners were verified.
func (p *Process) Image() os.FileInfo { return p.image }

func (p *Process) PID() int              { return p.pid }
func (p *Process) Done() <-chan struct{} { return p.done }

// Err returns the terminal result once Done closes.
func (p *Process) Err() error {
	select {
	case <-p.done:
		return p.err
	default:
		return nil
	}
}

// Stop waits for this child and its private state to be released.
func (p *Process) Stop() error {
	p.cancel()
	<-p.done
	return p.err
}
