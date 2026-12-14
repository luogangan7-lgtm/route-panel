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

func DevicePage(w io.Writer) error {
	// WebKit can assume Windows-1252 for .asp without a declared MIME type.
	t := "\ufeff" + strings.Replace(page, "default-src 'none';", "default-src 'none'; connect-src 'self';", 1)
	return writePage(w, t, viewer+"\n"+live, struct {
		Live bool `json:"live"`
	}{true})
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
