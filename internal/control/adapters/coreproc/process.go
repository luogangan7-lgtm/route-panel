// Package coreproc checks and runs a pinned, foreground core in a private directory.
package coreproc

import (
	"context"
	"os"
	"sync"
)

// GzipImage holds one verified executable for a local manager. Its zero value
// loads on first use. Close it when the manager exits.
type GzipImage struct {
	mu     sync.Mutex
	file   *os.File
	packed [32]byte
}

func (g *GzipImage) Close() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.file == nil {
		return nil
	}
	err := g.file.Close()
	g.file = nil
	return err
}

type Source struct {
	Gzip   *GzipImage // When set, Binary names a gzip and SHA256 pins the executable.
	Binary string
	SHA256 [32]byte
}

type Spec struct {
	Source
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
