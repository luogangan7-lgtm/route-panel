package mihomo

import (
	"fmt"
	"net"
	"net/http"
	"strconv"
	"testing"
)

func TestDeviceNeverDialsAnotherHost(t *testing.T) {
	var seed [32]byte
	seed[0] = 1
	for _, invalid := range []int{-1, 0, 65536} {
		if c, err := NewDevice(invalid, fixtureToken, seed); err == nil || c != nil {
			t.Fatalf("accepted port %d", invalid)
		}
	}
	if c, err := NewDevice(1, fixtureToken, [32]byte{}); err == nil || c != nil {
		t.Fatal("accepted missing seed")
	}
	if c, err := NewDevice(1, "", seed); err == nil || c != nil {
		t.Fatal("accepted missing token")
	}
	base := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/connections" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"connections":null}`)
			return
		}
		fixture(w, r)
	})
	_, rawPort, err := net.SplitHostPort(base.addr)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewDevice(port, fixtureToken, seed)
	if err != nil {
		t.Fatal(err)
	}
	if c.addr != base.addr || !c.dialer.LocalAddr.(*net.TCPAddr).IP.Equal(net.IPv4(127, 0, 0, 1)) || c.salt != seed {
		t.Fatal("unexpected loopback endpoint or seed")
	}
	s := c.ReadActive(t.Context())
	if s.Active == nil || s.Active.Value == nil || s.Active.Value.Total != 0 {
		t.Fatal("device read", s.Controller.Reason)
	}
}
