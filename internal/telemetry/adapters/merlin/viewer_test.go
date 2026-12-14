package merlin

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

func TestViewerSignatureBindsSampleAndTime(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	key := hex.EncodeToString(pub)
	const now int64 = 1800000000
	const request = "12345678.1800000000"
	proof := request + "." + hex.EncodeToString(ed25519.Sign(priv, []byte("RoutePanel.v1.sample."+request)))
	ticket, err := checkViewer(key, proof, now)
	if err != nil || ticket != now*100000000+12345678 {
		t.Fatal("valid request")
	}
	for _, bad := range []struct {
		k, p string
		sec  int64
	}{
		{"", proof, now}, {key, "", now}, {key, "xx", now}, {key, proof[:len(proof)-1], now},
		{key, proof, now + 11}, {key, proof, now - 11},
		{key, "2" + proof[1:], now}, {key, strings.Replace(proof, "1800000000", "1800000001", 1), now},
		{strings.Repeat("0", 64), proof, now}, {key, request + "." + strings.Repeat("!", 128), now},
		{key, request + "." + hex.EncodeToString(ed25519.Sign(priv, []byte("RoutePanel.v1.other."+request))), now},
	} {
		if _, err := checkViewer(bad.k, bad.p, bad.sec); !errors.Is(err, errViewer) {
			t.Fatal("invalid proof accepted")
		}
	}
}

func TestUsedProofCannotReadSharedFrame(t *testing.T) {
	dir := t.TempDir() + "/rp"
	now := int64(1800000000)
	a := now*100000000 + 12345678
	id := "11-123"
	get := func(ticket int64) error {
		_, err := sample(dir, now*1000, ticket, func() (string, error) { return id, nil }, func([32]byte) (domain.Snapshot, error) {
			return domain.Snapshot{AtMS: now * 1000}, nil
		})
		return err
	}
	if get(a) != nil || get(a+1) != nil {
		t.Fatal("fresh proofs must work")
	}
	if !errors.Is(get(a), errViewer) {
		t.Fatal("replayed proof returned a cached value")
	}
	id = "22-567"
	if !errors.Is(get(a+1), errViewer) {
		t.Fatal("restart lost replay protection")
	}
	for n := int64(1); n < 100; n++ {
		now++
		if err := get(now*100000000 + 12345678); err != nil {
			t.Fatal("expired requests never removed", err)
		}
	}
}
