package dashboard

import (
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/application"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

//go:embed index.html
var page string

//go:embed dashboard.css
var style string

//go:embed readings.js
var readings string

//go:embed dashboard.js
var viewer string

//go:embed live.js
var live string

func Kernel(w io.Writer, f application.Frame) error {
	type point struct {
		At      int64           `json:"at"`
		Traffic *domain.Traffic `json:"traffic"`
	}
	window := make([]point, len(f.Window))
	for i, p := range f.Window {
		window[i] = point{p.AtMS, p.Traffic}
	}
	return render(w, struct {
		domain.Snapshot
		Window []point `json:"window"`
	}{f.Snapshot, window})
}

func Empty(w io.Writer) error { return render(w, nil) }

func DevicePage(w io.Writer) error { return livePage(w, false) }

func TailnetPage(w io.Writer) error { return livePage(w, true) }

func livePage(w io.Writer, tailnet bool) error {
	// WebKit can assume Windows-1252 for .asp without a declared MIME type.
	t := "\ufeff" + strings.Replace(page, "default-src 'none';", "default-src 'none'; connect-src 'self';", 1)
	return writePage(w, t, viewer+"\n"+live, struct {
		Live    bool `json:"live"`
		Tailnet bool `json:"tailnet,omitempty"`
	}{true, tailnet})
}

func render(w io.Writer, data any) error {
	return writePage(w, page, viewer, data)
}

func writePage(w io.Writer, template, script string, data any) error {
	// json.Marshal escapes HTML delimiters inside the inert data element.
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	js := readings + "\n" + script
	sum := sha256.Sum256([]byte(js))
	replace := strings.NewReplacer(
		"{{digest}}", base64.StdEncoding.EncodeToString(sum[:]),
		"{{style}}", style, "{{data}}", string(raw), "{{script}}", js,
	)
	_, err = replace.WriteString(w, template)
	return err
}

func TrialPage(w io.Writer) error {
	_, err := io.WriteString(w, "\ufeff"+`<!doctype html>
<html lang="zh-CN"><head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">
<title>访问验证 · RoutePanel</title>
<style>`+style+`
body { display: grid; min-height: 100vh; place-items: center; padding: var(--space-lg); }
article { background: var(--paper); border: 1px solid var(--line); border-radius: var(--radius-large);
  max-width: 34rem; padding: clamp(20px, 6vw, 40px); }
.brand { padding: 0; color: var(--accent); }
.brand small { color: var(--sub); font-weight: 500; }
h1 { margin: var(--space-gutter) 0 var(--space-sm); }
article p { font-size: var(--type-body); line-height: 1.75; }
article a { display: inline-block; margin-top: var(--space-gutter); color: var(--accent);
  padding-block: var(--space-sm); text-decoration: underline; text-underline-offset: 4px; }
</style></head><body>
<article aria-labelledby="state">
<div class="brand">RoutePanel <small>访问验证版</small></div>
<h1 id="state">私有采样已关闭</h1>
<p>本页仅用于核对华硕后台的登录保护。此版本不读取流量、节点或连接信息，也无需选择查看凭证。</p>
<a href="/Module_Softcenter.asp">返回软件中心</a>
</article></body></html>`)
	return err
}
