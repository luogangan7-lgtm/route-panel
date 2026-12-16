//go:build routepanel_center && !routepanel_trial

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/center"
)

type replyProbe func(*http.Request) (*http.Response, error)

func (f replyProbe) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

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
