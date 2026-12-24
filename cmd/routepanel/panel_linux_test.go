//go:build routepanel_center && !routepanel_trial

package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/center"
	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/adapters/provider"
)

func TestMain(m *testing.M) {
	overcommitMemory = func() string { return "0" }
	os.Exit(m.Run())
}

type replyProbe func(*http.Request) (*http.Response, error)

func (f replyProbe) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPanelRequestBudgetCoversObserveWindow(t *testing.T) {
	// One status read before the action (2s), the longer of measure (6s) and
	// refresh (22s), and the status read attached to the reply (2s) must fit
	// in the broker deadline; otherwise a successful reading is discarded.
	const needed = 2*time.Second + 26*time.Second + 2*time.Second
	if panelRequestBudget < needed {
		t.Fatalf("panel request budget %s is shorter than %s", panelRequestBudget, needed)
	}
}

func TestPanelReply(t *testing.T) {
	for _, code := range []int{200, 302, 503} {
		calls := 0
		probe := replyProbe(func(r *http.Request) (*http.Response, error) {
			calls++
			body, err := io.ReadAll(r.Body)
			r.Body.Close()
			end, limited := r.Context().Deadline()
			if err != nil || string(body) != "rp2.sample-_" || !limited || time.Until(end) > 2*time.Second ||
				r.URL.String() != "http://127.0.0.1:3030/_resp/12345678" || r.Method != "POST" ||
				r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
				t.Fatal("unexpected software center reply")
			}
			return &http.Response{StatusCode: code, Body: http.NoBody, Header: http.Header{"Location": {"https://example.invalid/"}}}, nil
		})
		if postPanelReply(probe, "12345678", "rp2.sample-_") != (code == 200) || calls != 1 {
			t.Fatalf("reply status %d, calls %d", code, calls)
		}
	}
}

func TestPanelRPCRejectsBeforeDispatch(t *testing.T) {
	files := func(t *testing.T) center.Files {
		t.Helper()
		root := t.TempDir()
		f := center.Files{Home: filepath.Join(root, "home"), Run: filepath.Join(root, "run")}
		for _, dir := range []string{f.Home, f.Run} {
			if os.Mkdir(dir, 0700) != nil {
				t.Fatal("mkdir")
			}
		}
		return f
	}
	for _, tc := range []struct {
		name  string
		input func() io.Reader
		lock  func(*testing.T) func() bool
	}{
		{"shared lock busy", func() io.Reader { return strings.NewReader("e30") },
			func(*testing.T) func() bool { return func() bool { return false } }},
		{"input read failure", func() io.Reader { return iotest.ErrReader(errors.New("read failed")) },
			func(t *testing.T) func() bool {
				return func() bool { t.Error("lock checked after input failure"); return true }
			}},
		{"oversized packet", func() io.Reader { return strings.NewReader(strings.Repeat("x", 16385)) },
			func(t *testing.T) func() bool {
				return func() bool { t.Error("lock checked for oversized packet"); return true }
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := files(t)
			var replies []string
			ok := rpcPanel(f, "direct", "12345678", tc.input(), tc.lock(t), func(id, answer string) bool {
				replies = append(replies, id+":"+answer)
				return true
			})
			if !ok || len(replies) != 1 || replies[0] != "12345678:rp2.locked" {
				t.Fatalf("ok=%v replies=%v", ok, replies)
			}
			calls := 0
			if rpcPanel(f, "direct", "12345678", tc.input(), func() bool { return false },
				func(_, _ string) bool { calls++; return false }) || calls != 1 {
				t.Fatalf("delivery failure retried or hidden, calls=%d", calls)
			}
		})
	}
	f := files(t)
	var replies []string
	if !rpcPanel(f, "pair", "12345678", strings.NewReader("0"), func() bool { return true },
		func(id, answer string) bool { replies = append(replies, id+":"+answer); return true }) ||
		len(replies) != 1 || replies[0] != "12345678:rp2.locked" {
		t.Fatalf("direct denial must share the same fixed rejection: %v", replies)
	}
	calls := 0
	if rpcPanel(f, "direct", "1234567", strings.NewReader("e30"), func() bool { return true },
		func(_, _ string) bool { calls++; return true }) || calls != 0 {
		t.Fatal("invalid request id replied")
	}
	original := dispatchPanel
	defer func() { dispatchPanel = original }()
	dispatched := 0
	dispatchPanel = func(_ center.Files, body []byte) []byte {
		dispatched++
		if string(body) != `{"Action":"status"}` {
			t.Fatal("unexpected command body", string(body))
		}
		return []byte("view")
	}
	g := files(t)
	lockCalls := 0
	replies = nil
	packet := base64.RawURLEncoding.EncodeToString([]byte(`{"Action":"status"}`))
	ok := rpcPanel(g, "direct", "12345678", strings.NewReader(packet), func() bool { lockCalls++; return true },
		func(id, answer string) bool { replies = append(replies, id+":"+answer); return true })
	if !ok || lockCalls != 1 || dispatched != 1 || len(replies) != 1 ||
		replies[0] != "12345678:rp2."+base64.RawURLEncoding.EncodeToString([]byte("view")) {
		t.Fatalf("direct call reply %v dispatched %d lock %d", replies, dispatched, lockCalls)
	}
}

func TestPanelCommandOwnership(t *testing.T) {
	f := center.Files{Home: t.TempDir(), Run: t.TempDir()}
	if os.Chmod(f.Run, 0700) != nil || os.Chmod(f.Home, 0700) != nil || f.Prepare() != nil {
		t.Fatal("prepare")
	}
	p := &panel{ctx: context.Background(), files: f, draft: &pendingFeed{preview: pendingView{Confirm: "active", Expires: time.Now().Add(time.Minute).UnixMilli()}}}
	if code := p.execute(panelCommand{Action: "cancel", Confirm: "other"}); code != "expired" || p.draft == nil {
		t.Fatal("canceled a different pending selection")
	}
	s := service{p: p}
	cmd := panelCommand{Action: "cancel", Confirm: "active", Operation: strings.Repeat("b", 32)}
	w, _ := json.Marshal(cmd)
	r, _ := s.request(w)
	if !bytes.Contains(r, []byte("working")) {
		t.Fatal("command refused")
	}
	s.code = <-s.job
	s.job = nil
	if s.code != "canceled" || p.draft != nil {
		t.Fatal("pending selection")
	}
	cmd.Action = "start"
	w, _ = json.Marshal(cmd)
	if out, _ := s.request(w); len(out) > 0 || s.job != nil {
		t.Fatal("same operation id, different action")
	}
	if out, _ := s.request([]byte(`{"Action":"start","Link":"https://example.org/incompatible","Operation":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}`)); len(out) > 0 {
		t.Fatal("link in wrong command")
	}
}

func TestPanelProfile(t *testing.T) {
	n := []byte(`{"name":"first","type":"hysteria2","server":"192.0.2.4","port":443,"sni":"example.org","password":"fake-only"}`)
	raw, err := makeProfile(n)
	if err != nil || !bytes.Contains(raw, []byte(`"fallback":"default"`)) || bytes.Contains(raw, []byte("DIRECT")) {
		t.Fatal("safe local profile", err)
	}
	sibling := append(append(n, ','), bytes.Replace(n, []byte("first"), []byte("second"), 1)...)
	if _, err := makeProfile(sibling); err == nil {
		t.Fatal("accepted extra node")
	}
}

func TestPanelImportWire(t *testing.T) {
	s := service{}
	op := strings.Repeat("a", 32)
	plain := []byte("synthetic file only")
	sum := sha256.Sum256(plain)
	chunk := map[string]any{"Action": "import", "Operation": op, "Size": len(plain), "Offset": 0,
		"Data": plain[:5], "Digest": base64.RawURLEncoding.EncodeToString(sum[:])}
	send := func() []byte {
		wire, _ := json.Marshal(chunk)
		out, _ := s.request(wire)
		return out
	}
	var ack struct {
		Operation, Code string
		Offset          int
	}
	r := send()
	if json.Unmarshal(r, &ack) != nil || ack.Code != "received" || ack.Operation != op || ack.Offset != 5 || s.job != nil || bytes.Contains(r, plain[:5]) {
		t.Fatal("first part must have a private acknowledgement without starting a job")
	}
	reject := func() {
		t.Helper()
		if len(send()) != 0 || s.job != nil {
			t.Fatal("invalid part accepted")
		}
	}
	reject()
	chunk["Offset"], chunk["Data"] = 5, plain[5:]
	for field, bad := range map[string]any{"Operation": strings.Repeat("b", 32), "Revision": 1, "Size": len(plain) + 1,
		"Offset": 4, "Gzip": true, "Action": "preview", "Data": []byte{}, "Digest": strings.Repeat("x", 43), "Link": "https://example.invalid/p", "AllowHTTP": true} {
		v := chunk[field]
		chunk[field] = bad
		reject()
		chunk[field] = v
	}
	s.upload.deadline = time.Now().Add(-time.Second)
	reject()
	if s.upload.data != nil {
		t.Fatal("expired upload retained")
	}
	chunk["Offset"], chunk["Data"] = 0, plain
	chunk["Size"] = 256<<10 + 1
	reject()
	chunk["Size"] = len(plain)
	chunk["Digest"] = strings.Repeat("x", 43)
	reject()
	if s.upload.data != nil {
		t.Fatal("bad digest retained")
	}

	f := center.Files{Home: t.TempDir(), Run: t.TempDir()}
	if os.Chmod(f.Home, 0700) != nil || os.Chmod(f.Run, 0700) != nil || f.Prepare() != nil {
		t.Fatal("fixture")
	}
	s.p = &panel{ctx: t.Context(), files: f}
	s.code = "applied"
	chunk["Data"], chunk["Digest"] = plain[:5], base64.RawURLEncoding.EncodeToString(sum[:])
	if len(send()) == 0 {
		t.Fatal("new upload")
	}
	status, _ := s.request([]byte(`{"Action":"status"}`))
	var view panelView
	if json.Unmarshal(status, &view) != nil || view.Code != "incomplete" || !view.Known || view.Operation != op || view.Preview != nil {
		t.Fatal("partial upload reported previous success")
	}
	chunk["Offset"], chunk["Data"] = 5, plain[5:]
	if !bytes.Contains(send(), []byte("working")) || s.upload.data != nil || s.job == nil {
		t.Fatal("final part")
	}
	if code := <-s.job; code != "source_failed" {
		t.Fatal("invalid document must stop before preview", code)
	}
	s.job = nil
	if !bytes.Contains(send(), []byte("working")) || s.job != nil {
		t.Fatal("final part repeated the job")
	}
}

func TestPanelCompressedImport(t *testing.T) {
	for _, size := range []int{256 << 10, 256<<10 + 1} {
		data := bytes.Repeat([]byte("s"), size)
		sum := sha256.Sum256(data)
		var b bytes.Buffer
		w := gzip.NewWriter(&b)
		if _, err := w.Write(data); err != nil || w.Close() != nil {
			t.Fatal("gzip fixture")
		}
		for _, mode := range []string{"gzip", "truncated", "extra", "joined", "raw", "wrong"} {
			payload := b.Bytes()
			digest := base64.RawURLEncoding.EncodeToString(sum[:])
			switch mode {
			case "truncated":
				payload = payload[:len(payload)-1]
			case "extra":
				payload = append(bytes.Clone(payload), 1)
			case "joined":
				payload = append(bytes.Clone(payload), b.Bytes()...)
			case "wrong":
				digest = strings.Repeat("x", 43)
			}
			cmd := panelCommand{Action: "import", Operation: strings.Repeat("d", 32), Size: len(payload), Digest: digest, Data: payload}
			cmd.Gzip = mode != "raw"
			var s service
			ok := s.stage(&cmd)
			if ok != (size == 256<<10 && mode == "gzip") || ok && !bytes.Equal(cmd.Data, data) || s.upload.data != nil {
				t.Fatalf("compressed %d %s", size, mode)
			}
		}
	}
}

func TestPanelFeedFailureCodes(t *testing.T) {
	for problem, want := range map[provider.FeedProblem]string{
		provider.FeedAddress:     "feed_address",
		provider.FeedConnect:     "feed_connect",
		provider.FeedCertificate: "feed_certificate",
		provider.FeedRedirect:    "feed_redirect",
		provider.FeedDenied:      "feed_denied",
		provider.FeedStatus:      "feed_status",
		provider.FeedTooLarge:    "feed_size",
		provider.FeedIncomplete:  "feed_incomplete",
		provider.FeedEncoding:    "feed_encoding",
		provider.FeedUsage:       "feed_usage",
		provider.FeedExpired:     "feed_expired",
		provider.FeedFormat:      "feed_format",
		provider.FeedNoNodes:     "feed_nodes",
	} {
		if got := feedFailureCode(problem); got != want {
			t.Fatalf("problem %q returned %q", problem, got)
		}
	}
	if got := feedFailureCode("private raw detail"); got != "source_failed" {
		t.Fatal("unknown problem must not cross the boundary")
	}
}

func TestPanelLoadKeepsFixedFailure(t *testing.T) {
	p := &panel{ctx: t.Context()}
	if _, err := p.load(panelCommand{Action: "preview", Link: "http://192.168.1.1:45371/private?token=fixture", AllowHTTP: true}); err == nil || p.problem != provider.FeedAddress {
		t.Fatal("blocked address lost its fixed category")
	}
	if got := feedFailureCode(p.problem); got != "feed_address" || strings.Contains(got, "192.168") || strings.Contains(got, "fixture") {
		t.Fatal("failure leaked raw input")
	}
	if _, err := p.load(panelCommand{Action: "import", Data: []byte("not a subscription")}); err == nil || p.problem != "" {
		t.Fatal("local format failure kept a stale category")
	}
	if got := feedFailureCode(p.problem); got != "source_failed" {
		t.Fatal("local format failure reached the online category")
	}
}

func TestPanelImportLimit(t *testing.T) {
	var s service
	data := bytes.Repeat([]byte("x"), 256<<10)
	sum := sha256.Sum256(data)
	c := panelCommand{Action: "import", Operation: strings.Repeat("b", 32), Size: len(data), Digest: base64.RawURLEncoding.EncodeToString(sum[:])}
	for c.Offset < len(data) {
		next := min(c.Offset+720, len(data))
		c.Data = data[c.Offset:next]
		if !s.stage(&c) || c.Offset != next {
			t.Fatal("stage", next)
		}
	}
	if !bytes.Equal(c.Data, data) || s.upload.data != nil {
		t.Fatal("incomplete document")
	}
}

func TestPanelSkipsInapplicableFeedNodes(t *testing.T) {
	p := &panel{ctx: t.Context()}
	mixed := []byte(`proxies:
  - {name: Kept, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture}
  - {name: NullPorts, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, ports: null}
  - {name: Unsupported, type: anytls, server: 8.8.4.4, port: 443, password: fixture}
  - {name: UnknownPorts, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, ports: [443]}
  - {name: UnknownFoo, type: hysteria2, server: 8.8.4.4, port: 443, password: fixture, foo: bar}
  - {name: ZeroPort, type: hysteria2, server: 8.8.4.4, port: 0, password: fixture}
`)
	d, err := p.load(panelCommand{Action: "import", Data: mixed, Revision: 1})
	if err != nil || d == nil || d.preview.Excluded != 3 || len(d.preview.Protocols) != 3 ||
		!reflect.DeepEqual(d.preview.Protocols, []string{"hysteria2", "hysteria2", "anytls"}) || d.source.Count != 3 {
		t.Fatalf("mixed local feed preview: %v %+v", err, d)
	}
	for i := range d.preview.Protocols {
		item, err := d.feed.PrivateNode(t.Context(), i)
		if err != nil || bytes.Contains(item, []byte("null")) || bytes.Contains(item, []byte(`"ports"`)) || bytes.Contains(item, []byte(`"foo"`)) {
			t.Fatalf("retained node %d contains null or unknown fields: %s %v", i, item, err)
		}
		profile, err := makeProfile(item)
		if err != nil || bytes.Contains(profile, []byte("null")) || bytes.Contains(profile, []byte(`"ports"`)) || bytes.Contains(profile, []byte(`"foo"`)) {
			t.Fatalf("compiled profile %d contains null or unknown fields: %s %v", i, profile, err)
		}
	}
	empty := []byte("proxies: [{name: Only, type: hysteria2, server: 8.8.4.4, port: 443, password: null}]")
	if d, err := p.load(panelCommand{Action: "import", Data: empty, Revision: 2}); err == nil || d != nil || p.problem != "" {
		t.Fatal("all-inapplicable local feed accepted or classified")
	}
}

type riskReporter interface {
	Risk(int) bool
}

func syntheticPanelYAML() string {
	const uuid = "12345678-0000-0000-0000-012345678912"
	key := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte("x"), 32))
	return fmt.Sprintf(`proxies:
  - name: Vision
    type: vless
    server: 8.8.4.4
    port: 443
    uuid: %s
    tls: true
    servername: vision.example.org
    flow: xtls-rprx-vision
    reality-opts: {public-key: %s, short-id: '01ab'}
    client-fingerprint: chrome
  - name: WsPlain
    type: vmess
    server: 8.8.8.8
    port: 443
    uuid: %s
    alterId: 0
    cipher: auto
    network: ws
    tls: false
    servername: ws.example.org
    ws-opts:
      path: /ws
      headers: {Host: ws.example.org}
  - name: Hy2
    type: hysteria2
    server: 1.1.1.1
    port: 443
    password: fixture-hy2
    ports: null
    fast-open: true
    skip-cert-verify: true
    sni: hy2.example.org
    alpn: [h3]
  - name: Tuic
    type: tuic
    server: 9.9.9.9
    port: 443
    uuid: %s
    password: fixture-tuic
    sni: tuic.example.org
    alpn: [h3]
    disable-sni: true
    congestion-controller: bbr
    reduce-rtt: true
    udp-relay-mode: native
    fast-open: true
    skip-cert-verify: true
  - name: Any
    type: anytls
    server: 4.2.2.2
    port: 443
    password: fixture-anytls
    sni: anytls.example.org
    client-fingerprint: chrome
    idle-session-check-interval: 30
    idle-session-timeout: 30
    udp: true
    skip-cert-verify: true
`, uuid, key, uuid, uuid)
}

func TestPanelSyntheticProtocols(t *testing.T) {
	p := &panel{ctx: t.Context()}
	d, err := p.load(panelCommand{Action: "import", Data: []byte(syntheticPanelYAML()), Revision: 1})
	if err != nil || d == nil || d.preview.Excluded != 0 || d.source.Count != 5 {
		t.Fatalf("synthetic local feed preview: %v %+v", err, d)
	}
	want := []string{"vless", "vmess", "hysteria2", "tuic", "anytls"}
	if !reflect.DeepEqual(d.preview.Protocols, want) {
		t.Fatalf("protocols = %v, want %v", d.preview.Protocols, want)
	}
	rr, ok := any(d.feed).(riskReporter)
	if !ok {
		t.Fatal("feed does not expose fixed per-node risk marker")
	}
	wantRisk := []bool{false, true, true, true, true}
	for i := range want {
		item, err := d.feed.PrivateNode(t.Context(), i)
		if err != nil {
			t.Fatalf("private node %d: %v", i, err)
		}
		profile, err := makeProfile(item)
		if err != nil || !bytes.Contains(profile, []byte(`"fallback":"default"`)) {
			t.Fatalf("profile %d: %v", i, err)
		}
		if got := rr.Risk(i); got != wantRisk[i] {
			t.Fatalf("node %d risk = %v, want %v", i, got, wantRisk[i])
		}
	}
}

func TestPanelRiskView(t *testing.T) {
	v := pendingView{}
	field := reflect.ValueOf(&v).Elem().FieldByName("Risk")
	if !field.IsValid() || field.Kind() != reflect.Bool {
		t.Fatal("pendingView lacks fixed boolean risk marker")
	}
	field.SetBool(true)
	if !bytes.Contains(viewBytes(panelView{Preview: &v}), []byte(`"Risk":true`)) {
		t.Fatal("risk marker missing from server view")
	}
	field.SetBool(false)
	if !bytes.Contains(viewBytes(panelView{Preview: &v}), []byte(`"Risk":false`)) {
		t.Fatal("safe node did not carry false risk marker")
	}
}
