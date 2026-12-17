//go:build linux || darwin

package routernet

import (
	"bytes"
	"context"
	"io"
	"os/exec"
	"strings"
)

// Exec runs argv with exec.CommandContext. It does not invoke a shell.
func Exec() Runner { return execRunner{} }

type execRunner struct{}

func (execRunner) Run(ctx context.Context, argv []string) ([]byte, error) {
	cmd, err := newCommand(ctx, argv)
	if err != nil {
		return nil, err
	}
	var out capBuf
	out.max = maxProbe + 1
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		if out.over {
			return nil, fail(ErrUnknown, "output")
		}
		return out.buf.Bytes(), err
	}
	if out.over {
		return nil, fail(ErrUnknown, "output")
	}
	return out.buf.Bytes(), nil
}

func newCommand(ctx context.Context, argv []string) (*exec.Cmd, error) {
	if err := validateArgv(argv); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = []string{
		"PATH=/opt/sbin:/usr/sbin:/usr/bin:/sbin:/bin",
		"LC_ALL=C",
		"LANG=C",
	}
	cmd.Stdin = nil
	cmd.Stderr = io.Discard
	return cmd, nil
}

func validateArgv(argv []string) error {
	if len(argv) == 0 || len(argv) > 32 {
		return fail(ErrUnknown, "argv")
	}
	switch argv[0] {
	case "iptables", "ipset", "ip", "modprobe", "lsmod", "nvram":
	default:
		return fail(ErrUnknown, "argv")
	}
	for _, arg := range argv {
		if arg == "" || strings.ContainsAny(arg, "\x00\r\n") {
			return fail(ErrUnknown, "argv")
		}
	}
	return nil
}

type capBuf struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (c *capBuf) Write(p []byte) (int, error) {
	if c.buf.Len()+len(p) > c.max {
		c.over = true
		return len(p), nil
	}
	return c.buf.Write(p)
}
