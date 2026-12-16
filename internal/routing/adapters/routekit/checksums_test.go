package routekit

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func fixture() ([]byte, map[string][]byte) {
	names := []string{
		"mihomo-private.mrs", "mihomo-webrtc-guard.list", "mihomo-ai-block.mrs", "mihomo-ai.mrs",
		"mihomo-ai-ip.mrs", "mihomo-proxy.mrs", "mihomo-direct.mrs", "mihomo-cn-ip.mrs",
	}
	files := make(map[string][]byte)
	var manifest bytes.Buffer
	fmt.Fprintf(&manifest, "%x  mihomo-reject.mrs\n", sha256.Sum256([]byte("unselected")))
	for i := len(names) - 1; i >= 0; i-- {
		data := []byte(fmt.Sprintf("synthetic-%d", i))
		files[names[i]] = data
		fmt.Fprintf(&manifest, "%x  %s\n", sha256.Sum256(data), names[i])
	}
	return manifest.Bytes(), files
}

func TestBaselineInventory(t *testing.T) {
	sums, files := fixture()
	pin := sha256.Sum256(sums)
	got, err := CheckBaseline(pin, sums, files)
	if err != nil || got.Manifest != pin || len(got.Files) != 8 {
		t.Fatal("expected complete selection", err)
	}
	for i, v := range got.Files {
		want := fmt.Sprintf("synthetic-%d", i)
		if string(files[v.File]) != want || v.Bytes != len(want) || v.SHA256 != sha256.Sum256([]byte(want)) {
			t.Fatalf("wrong baseline position %d", i+1)
		}
	}
	files[got.Files[0].File][0]++
	if got.Files[0].SHA256 != sha256.Sum256([]byte("synthetic-0")) {
		t.Fatal("caller mutation changed the receipt")
	}
}

func TestRejectPartialOrMixedBaseline(t *testing.T) {
	for _, test := range []string{"unapproved", "different-pin", "missing-file", "missing-entry", "duplicate", "substitution", "last-byte", "swapped", "blank", "oversize", "extra", "replacement", "bad-line", "oversize-list", "path"} {
		t.Run(test, func(t *testing.T) {
			sums, files := fixture()
			const name = "mihomo-private.mrs"
			line := fmt.Sprintf("%x  %s\n", sha256.Sum256(files[name]), name)
			original := sha256.Sum256(sums)
			switch test {
			case "missing-file":
				delete(files, name)
			case "missing-entry":
				sums = bytes.TrimSuffix(sums, []byte(line))
			case "duplicate":
				sums = append(sums, []byte(line)...)
			case "substitution":
				files[name] = []byte("version-2")
			case "last-byte":
				last := files["mihomo-cn-ip.mrs"]
				last[len(last)-1]++
			case "swapped":
				files[name], files["mihomo-ai.mrs"] = files["mihomo-ai.mrs"], files[name]
			case "blank", "oversize":
				size := 0
				if test == "oversize" {
					size = 1<<20 + 1
				}
				files[name] = make([]byte, size)
				sums = bytes.Replace(sums, []byte(line), fmt.Appendf(nil, "%x  %s\n", sha256.Sum256(files[name]), name), 1)
			case "extra":
				files["mihomo-reject.mrs"] = []byte("unselected")
			case "replacement":
				delete(files, name)
				files["mihomo-reject.mrs"] = []byte("unselected")
			case "bad-line":
				sums = append(sums, []byte("malformed\n")...)
			case "oversize-list":
				for i := 0; len(sums) <= 64<<10; i++ {
					sums = fmt.Appendf(sums, "%x  extra%d.txt\n", original, i)
				}
			case "path":
				sums = append(sums, []byte(strings.Replace(line, name, "../private", 1))...)
			case "different-pin":
				sums = append(sums, fmt.Appendf(nil, "%x  other.txt\n", original)...)
			}
			pin := sha256.Sum256(sums)
			if test == "unapproved" {
				pin = [32]byte{}
			}
			if test == "different-pin" {
				pin = original
			}
			if got, err := CheckBaseline(pin, sums, files); err == nil || got != (Inventory{}) {
				t.Fatal("accepted or returned partial inventory")
			}
		})
	}
}
