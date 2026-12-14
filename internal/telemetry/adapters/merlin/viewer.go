package merlin

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
)

// Only the viewer's public key is linked into the router build.
var viewerKey string
var errViewer = errors.New("viewer authorization required")

const skew = 10
const idsPerSecond = 100_000_000

func checkViewer(key, proof string, now int64, page string) (int64, error) {
	for _, line := range strings.Fields(page) {
		if validGrant(line, now) {
			if ticket, err := checkSignature(key, proof, now, "sample", "."+line); err == nil {
				return ticket, nil
			}
		}
	}
	return 0, errViewer
}

func checkSignature(key, proof string, now int64, action, suffix string) (int64, error) {
	if len(key) != ed25519.PublicKeySize*2 || len(proof) != 8+1+10+1+ed25519.SignatureSize*2 || proof[8] != '.' || proof[19] != '.' {
		return 0, errViewer
	}
	id, err := strconv.ParseUint(proof[:8], 10, 32)
	if err != nil || id < 10_000_000 {
		return 0, errViewer
	}
	sec, err := strconv.ParseInt(proof[9:19], 10, 64)
	if err != nil || sec < now-skew || sec > now+skew {
		return 0, errViewer
	}
	pk, err := hex.DecodeString(key)
	if err != nil || key == strings.Repeat("0", 64) {
		return 0, errViewer
	}
	sig, err := hex.DecodeString(proof[20:])
	if err != nil || !ed25519.Verify(pk, []byte("RoutePanel.v2."+action+"."+proof[:19]+suffix), sig) {
		return 0, errViewer
	}
	return sec*idsPerSecond + int64(id), nil
}
