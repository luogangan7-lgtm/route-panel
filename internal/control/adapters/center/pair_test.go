package center

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testOrigin = "https://router.example.org"

func isolated(t *testing.T) Files {
	t.Helper()
	root := t.TempDir()
	// private() requires EvalSymlinks(dir) == dir. On macOS t.TempDir() lives
	// under /var -> /private/var, so resolve the fixture root to its real path
	// without weakening the production ownership/symlink check.
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	f := Files{Home: filepath.Join(root, "home"), Run: filepath.Join(root, "work"), Grant: filepath.Join(root, "pair.asp")}
	for _, d := range []string{f.Home, f.Run} {
		if os.Mkdir(d, 0700) != nil {
			t.Fatal("mkdir")
		}
	}
	return f
}

func TestOneBrowser(t *testing.T) {
	f := isolated(t)
	var calls int
	business := func(b []byte) []byte { calls++; return []byte("view") }
	if _, err := f.Exchange("call", "none", business); err == nil || calls != 0 {
		t.Fatal("unpaired")
	}
	if err := f.Invite(); err != nil {
		t.Fatal(err)
	}
	client, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(f.Grant)
	if err != nil {
		t.Fatal(err)
	}
	boot, err := codec.DecodeString(string(text))
	if err != nil || len(boot) != 97 {
		t.Fatal("enrollment")
	}
	key, err := derive(client, boot[:65], boot[65:])
	if err != nil {
		t.Fatal(err)
	}
	req := codec.EncodeToString(client.PublicKey().Bytes()) + "." + seal(key, "enroll", []byte(testOrigin))
	if _, err := f.Exchange("pair", req+"x", business); err == nil {
		t.Fatal("unconfirmed")
	}
	resp, err := f.Exchange("pair", req, business)
	if err != nil || string(openBox(key, "reply:"+req, resp)) != "paired" {
		t.Fatal("pair", err)
	}
	if _, e := os.Lstat(f.Grant); !os.IsNotExist(e) {
		t.Fatal("invitation still published")
	}
	if _, e := f.Exchange("pair", req, business); e == nil || f.Invite() == nil {
		t.Fatal("paired twice")
	}
	if f.Enroll() != nil {
		t.Fatal("reinstall")
	}
	if _, e := os.Lstat(f.Grant); !os.IsNotExist(e) {
		t.Fatal("re-opened pairing")
	}
	nonce, err := f.Exchange("challenge", "0", business)
	if err != nil || len(nonce) < 20 {
		t.Fatal("challenge")
	}
	payload := func(origin, n string) string {
		b, _ := json.Marshal(envelope{Origin: origin, Challenge: n, Body: json.RawMessage(`{"action":"status"}`)})
		return seal(key, "call", b)
	}
	for _, packet := range []string{req, payload("https://another.example.org", nonce), payload(testOrigin, "x"), payload(testOrigin, nonce) + "x"} {
		if _, err := f.Exchange("call", packet, business); err == nil || calls != 0 {
			t.Fatal("untrusted request reached owner")
		}
	}
	packet := payload(testOrigin, nonce)
	result, err := f.Exchange("call", packet, business)
	if err != nil || string(openBox(key, "reply:"+packet, result)) != "view" || calls != 1 {
		t.Fatal("authenticated call", err)
	}
	if _, err := f.Exchange("call", packet, business); err == nil || calls != 1 {
		t.Fatal("consumed twice")
	}
	if openBox(key, "reply:"+req, result) != nil {
		t.Fatal("different request")
	}
	next, _ := f.Exchange("challenge", "0", business)
	if next == nonce || next == "" {
		t.Fatal("stale nonce")
	}
	old := time.Now().Add(-time.Minute)
	if os.Chtimes(filepath.Join(f.Run, "challenge"), old, old) != nil {
		t.Fatal("age")
	}
	if _, err := f.Exchange("call", payload(testOrigin, next), business); err == nil || calls != 1 {
		t.Fatal("expired proof")
	}
}
func pairOrigin(t *testing.T, f Files, origin string) []byte {
	t.Helper()
	client, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(f.Grant)
	if err != nil {
		t.Fatal(err)
	}
	boot, err := codec.DecodeString(string(text))
	if err != nil || len(boot) != 97 {
		t.Fatal("enrollment")
	}
	key, err := derive(client, boot[:65], boot[65:])
	if err != nil {
		t.Fatal(err)
	}
	req := codec.EncodeToString(client.PublicKey().Bytes()) + "." + seal(key, "enroll", []byte(origin))
	resp, err := f.Exchange("pair", req, func([]byte) []byte { return []byte("view") })
	if err != nil || string(openBox(key, "reply:"+req, resp)) != "paired" {
		t.Fatal("pair", origin, err)
	}
	return key
}

func statusCall(t *testing.T, f Files, key []byte, origin string) {
	t.Helper()
	nonce, err := f.Exchange("challenge", "0", func([]byte) []byte { return nil })
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(envelope{Origin: origin, Challenge: nonce, Body: json.RawMessage(`{"action":"status"}`)})
	packet := seal(key, "call", body)
	result, err := f.Exchange("call", packet, func([]byte) []byte { return []byte("view") })
	if err != nil || string(openBox(key, "reply:"+packet, result)) != "view" {
		t.Fatal("status", origin, err)
	}
}

func TestAdditionalHTTPSOriginKeepsTheFirstPairing(t *testing.T) {
	f := isolated(t)
	if f.Invite() != nil {
		t.Fatal("invite")
	}
	first := pairOrigin(t, f, testOrigin)
	statusCall(t, f, first, testOrigin)
	if f.Invite() == nil {
		t.Fatal("first invite reopened")
	}
	if _, err := f.Exchange("invite", "0", func([]byte) []byte { return nil }); err != nil {
		t.Fatal("additional invite", err)
	}
	const lan = "https://192.168.50.1:8443"
	second := pairOrigin(t, f, lan)
	statusCall(t, f, first, testOrigin)
	statusCall(t, f, second, lan)
	nonce, err := f.Exchange("challenge", "0", func([]byte) []byte { return nil })
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(envelope{Origin: "http://192.168.50.1", Challenge: nonce, Body: json.RawMessage(`{"action":"status"}`)})
	if _, err := f.Exchange("call", seal(second, "call", body), func([]byte) []byte { t.Fatal("http origin"); return nil }); err == nil {
		t.Fatal("http origin accepted")
	}
}

func TestPairingGrantOwnership(t *testing.T) {
	f := isolated(t)
	if f.Enroll() != nil || f.RevokeInvitation() != nil || f.RevokeInvitation() != nil {
		t.Fatal("uninstall before pairing")
	}
	if os.WriteFile(f.Grant, []byte("foreign"), 0600) != nil {
		t.Fatal("write")
	}
	if f.Invite() == nil || f.RevokeInvitation() == nil {
		t.Fatal("overwrote a pre-existing page")
	}
	b, _ := os.ReadFile(f.Grant)
	if string(b) != "foreign" {
		t.Fatal("unrelated file changed")
	}
	for _, s := range []string{"http://router.example.org", "https://owner@router.example.org", "https://router.example.org/admin", "https://router.example.org?x", "https://router.example.org#x", "https://" + strings.Repeat("a", 300)} {
		if validOrigin(s) {
			t.Fatal("not an origin")
		}
	}
}
