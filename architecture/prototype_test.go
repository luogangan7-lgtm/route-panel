package architecture

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestPrototypeSnapshot(t *testing.T) {
	const root = "../docs/design/"
	raw, err := os.ReadFile(root + "figma-readback.json")
	if err != nil {
		t.Fatal(err)
	}
	var trace struct {
		File, Version, TokenSHA256 string
		Starts                     struct{ Desktop, Mobile string }
		Frames                     map[string]struct {
			ID string
			To []string
		}
		Previews map[string]struct{ Key, SHA256 string }
		Links    int
	}
	if err = json.Unmarshal(raw, &trace); err != nil {
		t.Fatal(err)
	}
	if trace.File == "" || trace.Version == "" || trace.Starts.Desktop != "O" || trace.Starts.Mobile != "M" || len(trace.Previews) < 8 {
		t.Fatal("missing prototype evidence")
	}
	checkHash := func(file, want string) {
		b, err := os.ReadFile(root + file)
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprintf("%x", sha256.Sum256(b)) != want {
			t.Errorf("preview or token drift: %s", file)
		}
	}
	checkHash("tokens.json", trace.TokenSHA256)
	for name, img := range trace.Previews {
		if trace.Frames[img.Key].ID == "" {
			t.Errorf("unknown preview frame %s", img.Key)
		}
		checkHash("previews/"+name, img.SHA256)
	}
	ids := map[string]bool{}
	reverse := map[string][]string{}
	total := 0
	for from, f := range trace.Frames {
		if f.ID == "" || ids[f.ID] {
			t.Fatalf("missing or duplicate Figma node for %s", from)
		}
		ids[f.ID] = true
		for _, to := range f.To {
			total++
			if trace.Frames[to].ID == "" || strings.HasPrefix(from, "M") != strings.HasPrefix(to, "M") {
				t.Errorf("invalid link %s -> %s", from, to)
			}
			reverse[to] = append(reverse[to], from)
		}
	}
	if total != trace.Links {
		t.Errorf("got %d links, expected %d", total, trace.Links)
	}
	for _, back := range []bool{false, true} {
		seen := map[string]bool{}
		todo := []string{trace.Starts.Desktop, trace.Starts.Mobile}
		for len(todo) > 0 {
			k := todo[0]
			todo = todo[1:]
			if seen[k] {
				continue
			}
			seen[k] = true
			if back {
				todo = append(todo, reverse[k]...)
			} else {
				todo = append(todo, trace.Frames[k].To...)
			}
		}
		for k := range trace.Frames {
			if !seen[k] {
				t.Errorf("unreachable frame %q (return=%v)", k, back)
			}
		}
	}
	for _, story := range []string{
		"O N CH NH OH NH CHB N CF NF CE NF OF NF CFB N",
		"N NY SFAIL NT N", "O S SA SAV SA SAV SAD S3 S3PV S3OK N9 S3OK",
		"S SF SV U SD NREF SD", "S ST STC S",
		"O R RE REF RVF RDF RFR", "R RE RV RD RTR",
		"R RA RERR RA RVL R1 RUP R2 VIEWR2",
		"R RA RAA RERRA RAA RVA R1A RUPA R1A RUPA R2A VIEWR2A",
		"O B BQ BW BUE BW BM BC B", "BW BM BD O P R RL",
		"M ME MP ME MP MF MT MCE MT MRB M",
		"M ME MHF MFO MTF MCEF MTF MFB MTF MFB M",
		"M MR MRV MR MRV MRD M",
	} {
		seq := strings.Fields(story)
		for i, dst := range seq[1:] {
			if !slices.Contains(trace.Frames[seq[i]].To, dst) {
				t.Errorf("missing %s -> %s in %s", seq[i], dst, story)
			}
		}
	}
	for name, allow := range map[string][]string{
		"U": {"SD"}, "BM": {"BC", "BD"}, "RUP": {"R1", "R2", "VIEWR1"}, "RUPA": {"R1A", "R2A", "VIEWR1A"},
	} {
		for _, dst := range trace.Frames[name].To {
			if !slices.Contains(allow, dst) {
				t.Errorf("unsafe escape %s -> %s", name, dst)
			}
		}
	}
}
