package mihomo

import (
	"errors"
	"net"
	"net/netip"
	"syscall"
)

// MC2 binds to the router's LAN address. Require local ownership, dial
// from that same IP and forbid gateway routing. Binding lo breaks LAN self-dials.
func NewDevice(endpoint, lan, token string, seed [32]byte) (*Client, error) {
	target, err := netip.ParseAddrPort(endpoint)
	ip := target.Addr()
	if err != nil || !ip.Is4() || seed == [32]byte{} || !localDevice(ip, lan) {
		return nil, errors.New("invalid device endpoint")
	}
	c, err := New(int(target.Port()), token)
	if err != nil {
		return nil, err
	}
	c.addr = target.String()
	c.salt = seed
	c.dialer.LocalAddr = &net.TCPAddr{IP: net.IP(ip.AsSlice())}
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

func localDevice(ip netip.Addr, lan string) bool {
	if ip.String() == "127.0.0.1" {
		return true
	}
	if !ip.IsPrivate() || ip.String() != lan {
		return false
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if network, ok := a.(*net.IPNet); ok && network.IP.Equal(net.IP(ip.AsSlice())) {
			return true
		}
	}
	return false
}
