package architecture

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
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
			ID, Name string
			Visible  int
			Text, To []string
		}
		Previews map[string]struct{ Key, SHA256 string }
		Links    int
		Contrast map[string]int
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
		frame, ok := trace.Frames[name]
		if !ok || len(frame.To) == 0 {
			t.Errorf("missing guarded frame %s", name)
			continue
		}
		for _, required := range allow {
			if !slices.Contains(frame.To, required) {
				t.Errorf("missing guarded exit %s -> %s", name, required)
			}
		}
		for _, dst := range frame.To {
			if !slices.Contains(allow, dst) {
				t.Errorf("unsafe escape %s -> %s", name, dst)
			}
		}
	}
	for key, expected := range map[string][]string{
		"O":       {"默认池出口", "旅行 / 日本 01", "家庭 / 新加坡 02", "家庭订阅用量"},
		"S":       {"2 条订阅", "7 个节点", "38.6 / 100 GB", "12.0 / 50 GB"},
		"N":       {"5 / 7", "家庭订阅 / 日本 01", "旅行订阅 / 日本 01"},
		"NH":      {"2 / 3 可用", "51 ms"},
		"NF":      {"3 / 4 可用", "42 ms"},
		"OF":      {"仅家庭订阅", "3 / 4", "家庭订阅用量"},
		"OH":      {"仅旅行订阅", "2 / 3", "旅行订阅用量", "12.0 GB"},
		"S3":      {"3 条订阅", "默认池  ·  5 / 7 可用", "尚未加入"},
		"S3PV":    {"7 个", "9 个", "家庭 + 旅行 + 备用"},
		"S3OK":    {"默认池  ·  7 / 9 可用"},
		"N9":      {"7 / 9 可用", "备用订阅 / 日本 02", "备用订阅 / 新加坡 03"},
		"NY":      {"0 / 4", "0 / 3"},
		"SFAIL":   {"0 / 4 可用", "0 / 3 可用"},
		"R":       {"8 组已加载", "第 9–23 位"},
		"RL":      {"最终兜底", "默认池"},
		"RUP":     {"9 → 9", "126 → 128", "第 24 位"},
		"RUPA":    {"9 → 9", "126 → 128", "第 24 位"},
		"VIEWR2A": {"更新后共 128 条", "第 24 位为唯一兜底"},
		"VIEWR2":  {"更新后共 128 条", "第 24 位为唯一兜底"},
		"MT":      {"1 条订阅  ·  3 个节点"},
		"MTF":     {"1 条订阅  ·  4 个节点"},
		"BD":      {"384.0", "64.0", "221.3 MiB", "192 MB / 4.0 s", "32 MB / 4.0 s", "8 MB"},
		"U":       {"等待核对", "模拟重连并核对"},
		"B":       {"本次最多消耗", "模拟预检"},
		"BW":      {"确认预算并模拟实测", "256 MiB"},
		"BM":      {"正在测量下载", "传输中", "停止测试"},
		"BC":      {"已停止测试", "手动停止"},
		"BQ":      {"样本不足", "共 32 MiB"},
		"BU":      {"未产生流量"},
		"BUE":     {"未产生流量"},
		"SAD":     {"默认池成员", "新增 2 个，共 3 条订阅、9 个节点"},
		"R1":      {"版本 1", "126 条域名"},
		"R1A":     {"每天检查一次"},
		"R2":      {"版本 2", "128 条域名"},
		"R2A":     {"版本 2", "每天检查一次"},
		"SD":      {"新加坡 03"},
		"RVL":     {"仅手动"},
		"RVA":     {"每天一次"},
	} {
		body := strings.Join(trace.Frames[key].Text, " / ")
		for _, want := range expected {
			if !strings.Contains(body, want) {
				t.Errorf("%s missing visible evidence %q", key, want)
			}
		}
	}
	visible, samples := 0, 0
	for key, frame := range trace.Frames {
		if !strings.HasPrefix(frame.Name, key+" · ") || frame.Visible < 1 {
			t.Errorf("missing frame semantics %s", key)
		}
		visible += frame.Visible
	}
	for pair, count := range trace.Contrast {
		var fg, bg uint32
		var size string
		if n, err := fmt.Sscanf(pair, "#%06x #%06x %s", &fg, &bg, &size); err != nil || n != 3 || count <= 0 || (size != "large" && size != "body") {
			t.Fatalf("invalid color record %q", pair)
		}
		samples += count
		a, b := luminance(fg), luminance(bg)
		limit := 4.5
		if size == "large" {
			limit = 3
		}
		if ratio := (max(a, b) + 0.05) / (min(a, b) + 0.05); ratio < limit {
			t.Errorf("low contrast %s: %.3f", pair, ratio)
		}
	}
	if visible != 3321 || samples != visible {
		t.Errorf("text coverage: %d visible, %d samples", visible, samples)
	}
}

func luminance(rgb uint32) float64 {
	channel := func(v uint32) float64 {
		x := float64(v&255) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(rgb>>16) + 0.7152*channel(rgb>>8) + 0.0722*channel(rgb)
}
