// Package routekit checks the integrity of the eight files in the approved baseline.
package routekit

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
)

// The release also supplies files that the local policy did not select.
var baseline = [...]string{
	"mihomo-private.mrs", "mihomo-webrtc-guard.list", "mihomo-ai-block.mrs", "mihomo-ai.mrs",
	"mihomo-ai-ip.mrs", "mihomo-proxy.mrs", "mihomo-direct.mrs", "mihomo-cn-ip.mrs",
}

type FileDigest struct {
	File   string
	Bytes  int
	SHA256 [sha256.Size]byte
}

// Inventory carries evidence of byte equality only. It cannot be applied as a rule set.
type Inventory struct {
	Manifest [sha256.Size]byte
	Files    [len(baseline)]FileDigest
}

var (
	checksumLine = regexp.MustCompile(`^[0-9a-f]{64}  [A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	errInventory = errors.New("rule archive incomplete or inconsistent")
)

// CheckBaseline requires a trusted digest obtained independently of the supplied files.
func CheckBaseline(approved [sha256.Size]byte, sums []byte, files map[string][]byte) (Inventory, error) {
	if len(files) != len(baseline) || len(sums) > 64<<10 || approved == [sha256.Size]byte{} || sha256.Sum256(sums) != approved {
		return Inventory{}, errInventory
	}
	expected := make(map[string]string)
	for line := range strings.SplitSeq(strings.TrimSuffix(string(sums), "\n"), "\n") {
		if !checksumLine.MatchString(line) {
			return Inventory{}, errInventory
		}
		name := line[66:]
		if _, exists := expected[name]; exists {
			return Inventory{}, errInventory
		}
		expected[name] = line[:64]
	}
	result := Inventory{Manifest: approved}
	for i, name := range baseline {
		data := files[name]
		if len(data) == 0 || len(data) > 1<<20 {
			return Inventory{}, errInventory
		}
		hash := sha256.Sum256(data)
		if expected[name] != hex.EncodeToString(hash[:]) {
			return Inventory{}, errInventory
		}
		result.Files[i] = FileDigest{File: name, Bytes: len(data), SHA256: hash}
	}
	return result, nil
}
