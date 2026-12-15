//go:build !routepanel_trial

package merlin

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

const testHost = "router.example.ts.net"
const testOwner = "owner@example.invalid"

type privateView struct {
	client *http.Client
	key    ed25519.PrivateKey
	peer   *os.File
	server *http.Server
}

func newView(t *testing.T, trustedPID int, read func(context.Context) domain.Snapshot) privateView {
	t.Helper()
	peer, err := os.Open("/proc/" + strconv.Itoa(trustedPID))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { peer.Close() })
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := TailnetServer(peer, testHost, testOwner, pub, read)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "view.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", path)
	}}
	t.Cleanup(transport.CloseIdleConnections)
	return privateView{&http.Client{Transport: transport, Timeout: 4 * time.Second}, key, peer, srv}
}

func privateRequest(path, body string) *http.Request {
	method := "POST"
	if path == "/" {
		method = "GET"
	}
	r, _ := http.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
	r.Header.Set("X-Forwarded-Host", testHost)
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-Forwarded-For", "100.64.1.2")
	r.Header.Set("Tailscale-User-Login", testOwner)
	r.Header.Set("Origin", "https://"+testHost)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if body != "" {
		r.Header.Set("Content-Type", "text/plain")
	}
	return r
}

func (v privateView) do(t *testing.T, r *http.Request, want int) string {
	t.Helper()
	res, err := v.client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if r.Method == "GET" && want == 200 && res.Header.Get("Referrer-Policy") != "same-origin" {
		t.Fatal("WebKit needs same-origin policy to send the exact Origin on POST")
	}
	if err != nil || res.StatusCode != want || res.Header.Get("Cache-Control") != "no-store" ||
		res.Header.Get("Access-Control-Allow-Origin") != "" || want != 200 && len(body) != 0 {
		t.Fatalf("status %d, want %d, bytes %d, err %v", res.StatusCode, want, len(body), err)
	}
	return string(body)
}

func (v privateView) sign(t *testing.T) string {
	t.Helper()
	nonce := v.do(t, privateRequest("/challenge", ""), 200)
	if len(nonce) != 64 {
		t.Fatal("missing challenge")
	}
	return nonce + hex.EncodeToString(ed25519.Sign(v.key, []byte("RoutePanel.tailnet.v1.read\nhttps://"+testHost+"\n"+nonce)))
}

func testFrame() domain.Snapshot {
	return domain.Snapshot{Source: "mihomo", BootID: strings.Repeat("a", 24), AtMS: time.Now().UnixMilli(),
		Controller: domain.Known("v1.19.35"), Mode: domain.Known("rule"), Collector: &domain.Usage{CPUUs: 120},
		Traffic: domain.Known(domain.Traffic{DownloadBPS: 125000, UploadTotal: 9999})}
}

func TestTailnetConcurrentProofAndRevocation(t *testing.T) {
	var calls atomic.Int32
	entered := make(chan struct{}, 1)
	finish := make(chan struct{})
	v := newView(t, os.Getpid(), func(ctx context.Context) domain.Snapshot {
		calls.Add(1)
		entered <- struct{}{}
		select {
		case <-ctx.Done():
		case <-finish:
		}
		return testFrame()
	})
	proof := v.sign(t)
	other := v.sign(t)
	done := make(chan *http.Response, 1)
	go func() { r, _ := v.client.Do(privateRequest("/sample", proof)); done <- r }()
	select {
	case <-entered:
	case <-done:
		t.Fatal("first read never reached collector")
	}
	v.do(t, privateRequest("/sample", proof), 401)
	if v.do(t, privateRequest("/sample", other), 200) != "rp1.busy" {
		t.Fatal("overlapping collector")
	}
	v.do(t, privateRequest("/sample", other), 401)
	v.peer.Close()
	close(finish)
	res := <-done
	if res == nil {
		t.Fatal("no result")
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != 403 || len(b) > 0 || calls.Load() != 1 {
		t.Fatal("duplicate sampling or disclosure after revocation")
	}
}

func TestTailnetExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pub, key, _ := ed25519.GenerateKey(rand.Reader)
		v := &tailnetView{host: testHost, key: pub}
		source := netip.MustParseAddr("100.64.1.2")
		issue := func() *http.Request {
			nonce := v.issue(source)
			sig := ed25519.Sign(key, []byte("RoutePanel.tailnet.v1.read\nhttps://"+testHost+"\n"+nonce))
			return privateRequest("/sample", nonce+hex.EncodeToString(sig))
		}
		expired, good := issue(), issue()
		time.Sleep(10*time.Second - time.Nanosecond)
		if !v.authorize(good, source) {
			t.Fatal("fresh proof failed")
		}
		time.Sleep(time.Nanosecond)
		if v.authorize(expired, source) {
			t.Fatal("stale proof accepted")
		}
	})
}

func TestTailnetBothChecksBeforeRead(t *testing.T) {
	var calls atomic.Int32
	read := func(context.Context) domain.Snapshot {
		calls.Add(1)
		frame := testFrame()
		frame.ExitWindow = &domain.ExitWindow{ElapsedMS: 2000, Nodes: []domain.NodeTransfer{{Download: 6743}}}
		return frame
	}
	v := newView(t, os.Getpid(), read)
	page := privateRequest("/", "")
	page.Header.Del("Origin")
	page.Header.Set("Sec-Fetch-Site", "none")
	html := v.do(t, page, 200)
	if !strings.Contains(html, `"tailnet":true`) || strings.Contains(html, testOwner) {
		t.Fatal("private page")
	}
	for _, path := range []string{"/", "/challenge", "/sample"} {
		r := privateRequest(path, "")
		r.Header.Del("Tailscale-User-Login")
		v.do(t, r, 403)
	}
	proof := v.sign(t)
	for _, tc := range []struct{ header, value string }{
		{"Tailscale-User-Login", "not-owner@example.invalid"}, {"Tailscale-Funnel-Request", "?1"},
		{"X-Forwarded-Host", "other.example.ts.net"}, {"X-Forwarded-Proto", "http"},
		{"Sec-Fetch-Site", "cross-site"}, {"Origin", "https://other.example.ts.net"}, {"Origin", ""}, {"Origin", "null"},
	} {
		r := privateRequest("/sample", proof)
		r.Header.Set(tc.header, tc.value)
		v.do(t, r, 403)
	}
	r := privateRequest("/sample", proof)
	r.Header.Add("Tailscale-User-Login", testOwner)
	v.do(t, r, 403)
	for _, ctx := range []context.Context{t.Context(), context.WithValue(t.Context(), peerPID{}, os.Getppid())} {
		direct := httptest.NewRecorder()
		v.server.Handler.ServeHTTP(direct, privateRequest("/sample", proof).WithContext(ctx))
		if direct.Code != 403 || direct.Body.Len() != 0 {
			t.Fatal("signed read accepted without the designated peer")
		}
	}
	wrongPeer := newView(t, os.Getppid(), read)
	wrongPeer.do(t, privateRequest("/challenge", ""), 403)
	other := newView(t, os.Getpid(), read)
	nonce := proof[:64]
	for _, sig := range [][]byte{
		ed25519.Sign(other.key, []byte("RoutePanel.tailnet.v1.read\nhttps://"+testHost+"\n"+nonce)),
		ed25519.Sign(v.key, []byte("RoutePanel.tailnet.v1.read\nhttps://other.example.ts.net\n"+nonce)),
	} {
		v.do(t, privateRequest("/sample", nonce+hex.EncodeToString(sig)), 401)
	}
	other.key = v.key
	v.do(t, privateRequest("/sample", other.sign(t)), 401)
	r = privateRequest("/sample", v.sign(t))
	r.Header.Set("X-Forwarded-For", "100.64.1.3")
	v.do(t, r, 401)
	for _, s := range []string{"not a proof", proof[:64] + strings.Repeat("0", 128), v.sign(t) + "0"} {
		v.do(t, privateRequest("/sample", s), 401)
	}
	if calls.Load() != 0 {
		t.Fatal("private read before authorization")
	}
	signed := v.sign(t)
	out := v.do(t, privateRequest("/sample", signed), 200)
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(out, "rp1."))
	var f map[string]json.RawMessage
	var rates map[string]string
	if err != nil || json.Unmarshal(b, &f) != nil || len(f) != 4 || f["evidenceAtMs"] == nil || f["bootId"] == nil ||
		string(f["activeExits"]) != "null" || json.Unmarshal(f["kernelTraffic"], &rates) != nil ||
		len(rates) != 2 || rates["uploadBytesPerSecond"] != "0" || rates["downloadBytesPerSecond"] != "125000" {
		t.Fatal("private response must contain only time, instance, rates and active exits")
	}
	v.do(t, privateRequest("/sample", signed), 401)
	r = privateRequest("/sample", v.sign(t))
	r.Header.Del("Tailscale-User-Login")
	v.do(t, r, 403)
	r = privateRequest("/sample", v.sign(t))
	v.peer.Close()
	v.do(t, r, 403)
	if calls.Load() != 1 {
		t.Fatal("read after replay, identity loss or peer revocation")
	}
}

func TestTailnetNeverReusesAnEarlierFrame(t *testing.T) {
	var next atomic.Int32
	frame := testFrame()
	cases := []struct {
		state        domain.State
		reason, want string
	}{
		{domain.Unknown, "invalid", "rp1.denied"},
		{domain.Unavailable, "denied", "rp1.denied"},
		{domain.Unavailable, "unprotected", "rp1.denied"},
		{domain.Unavailable, "process_changed", "rp1.denied"},
		{domain.Unknown, "unsupported", "rp1.version"},
		{domain.Unavailable, "offline", "rp1.offline"},
		{domain.Unavailable, "redirect", "rp1.denied"},
		{domain.Unavailable, "unexpected", "rp1.denied"},
	}
	v := newView(t, os.Getpid(), func(context.Context) domain.Snapshot {
		i := next.Add(1) - 1
		if i == 0 {
			return frame
		}
		s := frame
		c := cases[i-1]
		s.Controller = domain.Reading[string]{State: c.state, Reason: c.reason}
		return s
	})
	sample := func() string { return v.do(t, privateRequest("/sample", v.sign(t)), 200) }
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(sample(), "rp1."))
	if err != nil || !strings.Contains(string(data), frame.BootID) {
		t.Fatal("missing first sample")
	}
	for _, c := range cases {
		if sample() != c.want {
			t.Errorf("unexpected response to %q, want %q", c.reason, c.want)
		}
	}
}

func TestTailnetLimitsOnlyActivity(t *testing.T) {
	s := testFrame()
	nodes := make([]domain.ActiveNode, 500)
	for i := range nodes {
		nodes[i] = domain.ActiveNode{NodeID: strings.Repeat("a", 20) + strconv.Itoa(1000+i), Connections: 1, Index: i + 1}
	}
	a := domain.Known(domain.Activity{Total: len(nodes), Nodes: nodes})
	s.Active = &a
	v := &tailnetView{read: func(context.Context) domain.Snapshot { return s }}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(v.sample(t.Context()), "rp1."))
	var f map[string]json.RawMessage
	if err != nil || json.Unmarshal(data, &f) != nil || string(f["limited"]) != "true" ||
		string(f["activeExits"]) != "null" || !strings.Contains(string(f["kernelTraffic"]), "125000") {
		t.Fatal("oversize activity must preserve only independent rates")
	}
	s.Controller.Reason = "unexpected"
	if v.sample(t.Context()) != "rp1.denied" {
		t.Fatal("inconsistent controller result")
	}
}
