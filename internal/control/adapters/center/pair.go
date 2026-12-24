// Package center authenticates operations from paired HTTPS browsers.
// The software-center method is a transport, not an identity provider.
package center

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type Files struct {
	Home, Run, Grant string
}

type owner struct {
	Origin string
	Key    []byte
}
type ownerBook struct {
	Origin string
	Key    []byte
	Owners []owner
}

const ownerLimit = 4096

type envelope struct {
	Origin    string          `json:"origin"`
	Challenge string          `json:"challenge"`
	Body      json.RawMessage `json:"body"`
}

var (
	denied = errors.New("unavailable operation")
	codec  = base64.RawURLEncoding.Strict()
)

func private(dir string) bool {
	p, err := filepath.EvalSymlinks(dir)
	if err != nil || p != dir || !filepath.IsAbs(p) {
		return false
	}
	info, err := os.Lstat(p)
	return err == nil && info.Mode() == os.ModeDir|0700 && info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid())
}

// The persistent parent is created by the installer. A reboot may clear
// the two private working directories, never the owner's record.
func (f Files) Prepare() error {
	if !private(f.Home) || !private(f.Run) {
		return denied
	}
	for _, path := range []string{filepath.Join(f.Home, "state"), filepath.Join(f.Run, "broker"), filepath.Join(f.Run, "engine")} {
		if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) || !private(path) {
			return denied
		}
	}
	return nil
}

func read(path string, limit int64, lifetime time.Duration) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Mode() != 0600 || st.Size() < 1 || st.Size() > limit {
		return nil, denied
	}
	s := st.Sys().(*syscall.Stat_t)
	age := time.Since(st.ModTime())
	if s.Uid != uint32(os.Geteuid()) || s.Nlink != 1 || lifetime > 0 && (age < 0 || age >= lifetime) {
		return nil, denied
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != st.Size() {
		return nil, denied
	}
	return data, nil
}

// A short write or interrupted publication never grants authority.
func create(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if errors.Join(err, f.Sync(), f.Close()) != nil {
		return denied
	}
	return nil
}

func derive(priv *ecdh.PrivateKey, raw, salt []byte) ([]byte, error) {
	pub, err := ecdh.P256().NewPublicKey(raw)
	if err != nil {
		return nil, denied
	}
	shared, err := priv.ECDH(pub)
	if err != nil {
		return nil, denied
	}
	return hkdf.Key(sha256.New, shared, salt, "routepanel/center/v1", 32)
}

func box(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil || len(key) != 32 {
		return nil, denied
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func seal(key []byte, binding string, raw []byte) string {
	b, err := box(key)
	if err != nil {
		return ""
	}
	return codec.EncodeToString(b.Seal(nil, nil, raw, []byte(binding)))
}

func openBox(key []byte, binding, code string) []byte {
	b, err := box(key)
	if err != nil {
		return nil
	}
	packet, err := codec.DecodeString(code)
	if err != nil {
		return nil
	}
	plain, err := b.Open(nil, nil, packet, []byte(binding))
	if err != nil {
		return nil
	}
	return plain
}

func validOrigin(s string) bool {
	if len(s) > 280 {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && s == "https://"+u.Host
}

func (f Files) owners() ([]owner, error) {
	data, err := read(filepath.Join(f.Home, "owner"), ownerLimit, 0)
	if err != nil {
		return nil, err
	}
	var book ownerBook
	if json.Unmarshal(data, &book) != nil {
		return nil, denied
	}
	list := book.Owners
	if len(list) == 0 {
		list = []owner{{Origin: book.Origin, Key: book.Key}}
	} else if book.Origin != "" || len(book.Key) != 0 {
		return nil, denied
	}
	if len(list) < 1 || len(list) > 8 {
		return nil, denied
	}
	seen := map[string]bool{}
	for _, item := range list {
		if !validOrigin(item.Origin) || len(item.Key) != 32 || seen[item.Origin] {
			return nil, denied
		}
		seen[item.Origin] = true
	}
	return list, nil
}

func encodeOwners(list []owner) []byte {
	if len(list) == 1 {
		encoded, _ := json.Marshal(list[0])
		return encoded
	}
	encoded, _ := json.Marshal(ownerBook{Owners: list})
	return encoded
}

func publish(path string, data []byte) error {
	tmp := path + ".next"
	if info, err := os.Lstat(tmp); err == nil {
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || info.Mode() != 0600 || st.Nlink != 1 || os.Remove(tmp) != nil {
			return denied
		}
	} else if !os.IsNotExist(err) {
		return denied
	}
	if create(tmp, data) != nil || os.Rename(tmp, path) != nil {
		os.Remove(tmp)
		return denied
	}
	return nil
}

func (f Files) invitationFresh() bool {
	data, err := read(filepath.Join(f.Run, "invitation"), 64, 10*time.Minute)
	if err != nil || len(data) != 64 {
		return false
	}
	priv, err := ecdh.P256().NewPrivateKey(data[:32])
	if err != nil {
		return false
	}
	grant, err := read(f.Grant, 200, 10*time.Minute)
	return err == nil && string(grant) == codec.EncodeToString(append(priv.PublicKey().Bytes(), data[32:]...))
}

func (f Files) publishInvite() error {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return denied
	}
	salt := make([]byte, 32)
	rand.Read(salt)
	tmp := filepath.Join(f.Run, "invitation")
	if err := create(tmp, append(k.Bytes(), salt...)); err != nil {
		return denied
	}
	grant := codec.EncodeToString(append(k.PublicKey().Bytes(), salt...))
	if create(f.Grant, []byte(grant)) != nil {
		os.Remove(tmp)
		return denied
	}
	return nil
}

// The invitation is served through the firmware's authenticated /user/
// directory. The long-term key is never served there. A still-valid
// invitation is reused so a second HTTPS address can pair without rotating it.
func (f Files) Invite() error {
	if !private(f.Home) || !private(f.Run) {
		return denied
	}
	if _, err := os.Lstat(filepath.Join(f.Home, "owner")); !os.IsNotExist(err) {
		return denied
	}
	return f.publishInvite()
}

func (f Files) offer() error {
	if !private(f.Home) || !private(f.Run) {
		return denied
	}
	if f.invitationFresh() {
		return nil
	}
	if f.RevokeInvitation() != nil {
		return denied
	}
	return f.publishInvite()
}

// Reinstallation retains an existing pairing. Only a first install may
// offer enrollment, and only an identical grant can be unpublished.
func (f Files) Enroll() error {
	if err := f.Prepare(); err != nil {
		return err
	}
	_, err := f.owners()
	if os.IsNotExist(err) {
		return f.Invite()
	}
	if err != nil {
		return denied
	}
	return nil
}

func (f Files) RevokeInvitation() error {
	tmp := filepath.Join(f.Run, "invitation")
	data, err := read(tmp, 64, 0)
	grant, e := read(f.Grant, 200, 0)
	if os.IsNotExist(err) && os.IsNotExist(e) {
		return nil
	}
	if err != nil || len(data) != 64 {
		return denied
	}
	k, err := ecdh.P256().NewPrivateKey(data[:32])
	if err != nil {
		return denied
	}
	if !os.IsNotExist(e) {
		if e != nil || string(grant) != codec.EncodeToString(append(k.PublicKey().Bytes(), data[32:]...)) || os.Remove(f.Grant) != nil {
			return denied
		}
	}
	return os.Remove(tmp)
}

// Authorizations in the persistent directory are retained on uninstall.
func (f Files) ClearTemporary() error {
	if !private(f.Run) || f.RevokeInvitation() != nil {
		return denied
	}
	name := filepath.Join(f.Run, "challenge")
	b, err := read(name, 32, 0)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || len(b) != 32 {
		return denied
	}
	if _, err := codec.DecodeString(string(b)); err != nil {
		return denied
	}
	return os.Remove(name)
}

func (f Files) pair(packet string) (string, error) {
	prefix, encrypted, ok := strings.Cut(packet, ".")
	pub, err := codec.DecodeString(prefix)
	if !ok || err != nil || len(pub) != 65 {
		return "", denied
	}
	tmp := filepath.Join(f.Run, "invitation")
	data, err := read(tmp, 64, 10*time.Minute)
	if err != nil || len(data) != 64 {
		return "", denied
	}
	priv, err := ecdh.P256().NewPrivateKey(data[:32])
	if err != nil {
		return "", denied
	}
	grant, err := read(f.Grant, 200, 10*time.Minute)
	if err != nil || string(grant) != codec.EncodeToString(append(priv.PublicKey().Bytes(), data[32:]...)) {
		return "", denied
	}
	key, err := derive(priv, pub, data[32:])
	if err != nil {
		return "", denied
	}
	origin := string(openBox(key, "enroll", encrypted))
	if !validOrigin(origin) {
		return "", denied
	}
	list, err := f.owners()
	if err != nil && !os.IsNotExist(err) {
		return "", denied
	}
	for _, item := range list {
		if item.Origin == origin {
			return "", denied
		}
	}
	if len(list) >= 8 {
		return "", denied
	}
	dir, err := os.Open(f.Home)
	if err != nil {
		return "", denied
	}
	defer dir.Close()
	encoded := encodeOwners(append(list, owner{Origin: origin, Key: key}))
	path := filepath.Join(f.Home, "owner")
	if len(list) == 0 {
		if create(path, encoded) != nil {
			return "", denied
		}
	} else if publish(path, encoded) != nil {
		return "", denied
	}
	if dir.Sync() != nil {
		return "", denied
	}
	if f.RevokeInvitation() != nil {
		return "", denied
	}
	return seal(key, "reply:"+packet, []byte("paired")), nil
}

func challenge(path string) (string, error) {
	data, err := read(path, 32, 0)
	if err == nil {
		if fresh, e := read(path, 32, 30*time.Second); e == nil && len(fresh) == 32 {
			return string(fresh), nil
		}
		if len(data) != 32 || os.Remove(path) != nil {
			return "", denied
		}
	} else if !os.IsNotExist(err) {
		return "", denied
	}
	raw := make([]byte, 24)
	rand.Read(raw)
	value := codec.EncodeToString(raw)
	if create(path, []byte(value)) != nil {
		return "", denied
	}
	return value, nil
}

// Exchange consumes the proof before dispatch. The response authenticates the
// exact request, even if a vendor request number is reused.
func (f Files) Exchange(verb, packet string, execute func([]byte) []byte) (string, error) {
	if !private(f.Home) || !private(f.Run) || len(packet) > 16384 || strings.ContainsAny(packet, "\r\n") {
		return "", denied
	}
	lock, err := os.Open(f.Run)
	if err != nil {
		return "", denied
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return "", denied
	}
	path := filepath.Join(f.Run, "challenge")
	switch verb {
	case "pair":
		return f.pair(packet)
	case "challenge":
		if packet != "0" {
			return "", denied
		}
		return challenge(path)
	case "invite":
		if packet != "0" || f.offer() != nil {
			return "", denied
		}
		return "invited", nil
	case "call":
	default:
		return "", denied
	}
	list, err := f.owners()
	if err != nil {
		return "", denied
	}
	var auth owner
	var req envelope
	opened := false
	for _, item := range list {
		plain := openBox(item.Key, "call", packet)
		if plain == nil {
			continue
		}
		if json.Unmarshal(plain, &req) != nil || req.Origin != item.Origin || len(req.Body) == 0 {
			return "", denied
		}
		auth, opened = item, true
		break
	}
	if !opened {
		return "", denied
	}
	expected, err := read(path, 32, 30*time.Second)
	if err != nil || len(expected) != 32 || !bytes.Equal(expected, []byte(req.Challenge)) || os.Remove(path) != nil {
		return "", denied
	}
	result := execute(req.Body)
	return seal(auth.Key, "reply:"+packet, result), nil
}
