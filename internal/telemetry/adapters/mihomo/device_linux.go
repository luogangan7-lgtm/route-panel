package mihomo

import (
	"errors"
	"net"
	"syscall"
)

// NewDevice restricts all three authenticated lanes to IPv4 loopback.
func NewDevice(port int, token string, seed [32]byte) (*Client, error) {
	if seed == [32]byte{} {
		return nil, errors.New("missing collector seed")
	}
	c, err := New(port, token)
	if err != nil {
		return nil, err
	}
	c.salt = seed
	c.dialer.LocalAddr = &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}
	c.dialer.Control = func(_, _ string, raw syscall.RawConn) error {
		var bindErr error
		err := raw.Control(func(fd uintptr) {
			bindErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_DONTROUTE, 1)
		})
		if err != nil {
			return err
		}
		return bindErr
	}
	return c, nil
}
