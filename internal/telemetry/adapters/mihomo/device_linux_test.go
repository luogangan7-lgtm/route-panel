package mihomo

import (
	"fmt"
	"net/http"
	"testing"
)

func TestDeviceNeverDialsAnotherHost(t *testing.T) {
	var seed [32]byte
	seed[0] = 1
	for _, addr := range []string{"localhost:9090", "0.0.0.0:9090", "[::1]:9090", "192.0.2.1:9090", "192.168.1.1:8123", "169.254.1.2:8200", "127.0.0.1:0", "127.0.0.1:1/", "127.0.0.1:80?x=1"} {
		if c, err := NewDevice(addr, "192.168.1.2", fixtureToken, seed); err == nil || c != nil {
			t.Fatal("accepted", addr)
		}
	}
	base := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/connections" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"connections":null}`)
			return
		}
		fixture(w, r)
	})
	c, err := NewDevice(base.addr, "192.168.1.2", fixtureToken, seed)
	if err != nil {
		t.Fatal(err)
	}
	s := c.ReadActive(t.Context())
	if s.Active == nil || s.Active.Value == nil || s.Active.Value.Total != 0 {
		t.Fatal("device read", s.Controller.Reason)
	}
}
