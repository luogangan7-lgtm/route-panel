//go:build !routepanel_trial

package merlin

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/dashboard"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

// TailnetServer builds a read-only handler. It never opens a listener. The
// trusted caller keeps the verified Serve process's /proc/PID directory open
// for the lifetime of this grant. Closing that handle also revokes keep-alives.
func TailnetServer(peer *os.File, host, login string, key ed25519.PublicKey, read func(context.Context) domain.Snapshot) (*http.Server, error) {
	if peer == nil || read == nil || !strings.HasSuffix(host, ".ts.net") || len(host) > 253 ||
		strings.Trim(host, "abcdefghijklmnopqrstuvwxyz0123456789.-") != "" || strings.HasPrefix(host, ".") || strings.Contains(host, "..") ||
		login == "" || strings.ContainsAny(login, " \t\r\n,") || len(key) != ed25519.PublicKeySize || bytes.Equal(key, make([]byte, ed25519.PublicKeySize)) {
		return nil, errViewer
	}
	v := &tailnetView{peer: peer, host: host, login: login, key: slices.Clone(key), read: read}
	return &http.Server{Handler: v, ConnContext: servePeer, ReadTimeout: 4 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 16 << 10}, nil
}

type peerPID struct{}

func servePeer(ctx context.Context, c net.Conn) context.Context {
	u, ok := c.(*net.UnixConn)
	if !ok {
		return ctx
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return ctx
	}
	var cred *syscall.Ucred
	var peerErr error
	err = raw.Control(func(fd uintptr) {
		cred, peerErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	if err != nil || peerErr != nil || cred.Pid <= 0 || cred.Uid != uint32(os.Geteuid()) {
		return ctx
	}
	return context.WithValue(ctx, peerPID{}, int(cred.Pid))
}

type challenge struct {
	nonce  string
	source netip.Addr
	until  time.Time
}

type tailnetView struct {
	peer        *os.File
	host, login string
	key         ed25519.PublicKey
	read        func(context.Context) domain.Snapshot

	mu       sync.Mutex
	pending  [32]challenge
	next     int
	sampling sync.Mutex
}

func (v *tailnetView) connected(r *http.Request) bool {
	pid, ok := r.Context().Value(peerPID{}).(int)
	if !ok || r.Context().Err() != nil {
		return false
	}
	trusted, err := v.peer.Stat()
	if err != nil {
		return false
	}
	actual, err := os.Stat("/proc/" + strconv.Itoa(pid))
	return err == nil && os.SameFile(trusted, actual)
}

func single(h http.Header, k string) string {
	if values := h.Values(k); len(values) == 1 {
		return values[0]
	}
	return ""
}

func (v *tailnetView) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "frame-ancestors 'none'")
	// WebKit sends Origin: null on same-origin POST under no-referrer.
	h.Set("Referrer-Policy", "same-origin")
	source, err := netip.ParseAddr(single(r.Header, "X-Forwarded-For"))
	if !v.connected(r) || r.Host != "localhost" || err != nil || source.Zone() != "" ||
		single(r.Header, "Tailscale-User-Login") != v.login || len(r.Header.Values("Tailscale-Funnel-Request")) != 0 ||
		single(r.Header, "X-Forwarded-Host") != v.host || single(r.Header, "X-Forwarded-Proto") != "https" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if r.Method == "GET" && r.RequestURI == "/" {
		h.Set("Content-Type", "text/html; charset=utf-8")
		_ = dashboard.TailnetPage(w)
		return
	}
	if r.Method != "POST" || single(r.Header, "Origin") != "https://"+v.host || single(r.Header, "Sec-Fetch-Site") != "same-origin" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	h.Set("Content-Type", "text/plain; charset=utf-8")
	switch r.RequestURI {
	case "/challenge":
		if r.ContentLength != 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		io.WriteString(w, v.issue(source))
	case "/sample":
		if !v.authorize(r, source) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !v.sampling.TryLock() {
			io.WriteString(w, "rp1.busy")
			return
		}
		defer v.sampling.Unlock()
		if !v.connected(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		result := v.sample(r.Context())
		if !v.connected(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		io.WriteString(w, result)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// A private read never exports the dashboard snapshot or its cumulative counters.
type privateRates struct {
	UploadBPS   uint64 `json:"uploadBytesPerSecond,string"`
	DownloadBPS uint64 `json:"downloadBytesPerSecond,string"`
}

type privateFrame struct {
	AtMS    int64            `json:"evidenceAtMs"`
	BootID  string           `json:"bootId"`
	Traffic *privateRates    `json:"kernelTraffic"`
	Active  *domain.Activity `json:"activeExits"`
	Limited bool             `json:"limited,omitempty"`
}

func (v *tailnetView) sample(ctx context.Context) string {
	s := v.read(ctx)
	if s.Controller.Reason == "unsupported" {
		return "rp1.version"
	}
	// An unconfirmed handshake must never schedule another signed read.
	if s.Controller.State == domain.Unavailable && s.Controller.Reason == "offline" {
		return "rp1.offline"
	}
	if s.Controller.State != domain.Observed || s.Controller.Reason != "" || s.Controller.Value == nil {
		return "rp1.denied"
	}
	if *s.Controller.Value != "v1.19.35" {
		return "rp1.version"
	}
	f := privateFrame{AtMS: s.AtMS, BootID: s.BootID}
	if t := s.Traffic.Value; s.Traffic.State == domain.Observed && t != nil {
		f.Traffic = &privateRates{UploadBPS: t.UploadBPS, DownloadBPS: t.DownloadBPS}
	}
	if a := s.Active; a != nil {
		if a.State == domain.Observed {
			f.Active = a.Value
		}
		f.Limited = a.Reason == "too_large"
	}
	b, err := json.Marshal(f)
	if len(b) > 22<<10 {
		f.Active, f.Limited = nil, true
		b, err = json.Marshal(f)
	}
	if err != nil || len(b) > 22<<10 {
		return "rp1.limit"
	}
	return "rp1." + base64.StdEncoding.EncodeToString(b)
}

func (v *tailnetView) issue(source netip.Addr) string {
	var entropy [32]byte
	rand.Read(entropy[:])
	nonce := hex.EncodeToString(entropy[:])
	v.mu.Lock()
	v.pending[v.next] = challenge{nonce, source, time.Now().Add(10 * time.Second)}
	v.next = (v.next + 1) % len(v.pending)
	v.mu.Unlock()
	return nonce
}

func (v *tailnetView) authorize(r *http.Request, source netip.Addr) bool {
	var body [64 + 2*ed25519.SignatureSize]byte
	if r.ContentLength != int64(len(body)) || single(r.Header, "Content-Type") != "text/plain" {
		return false
	}
	if _, err := io.ReadFull(r.Body, body[:]); err != nil {
		return false
	}
	nonce := string(body[:64])
	sig, err := hex.DecodeString(string(body[64:]))
	if err != nil || !ed25519.Verify(v.key, []byte("RoutePanel.tailnet.v1.read\nhttps://"+v.host+"\n"+nonce), sig) {
		return false
	}
	// Consuming under the lock precedes both the busy decision and the read.
	v.mu.Lock()
	defer v.mu.Unlock()
	for i, c := range v.pending {
		if c.nonce == nonce && c.source == source && time.Now().Before(c.until) {
			v.pending[i] = challenge{}
			return true
		}
	}
	return false
}
