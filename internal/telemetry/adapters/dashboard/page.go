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

func render(w io.Writer, data any) error {
	// json.Marshal escapes HTML delimiters inside the inert data element.
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	js := readings + "\n" + viewer
	sum := sha256.Sum256([]byte(js))
	replace := strings.NewReplacer(
		"{{digest}}", base64.StdEncoding.EncodeToString(sum[:]),
		"{{style}}", style, "{{data}}", string(raw), "{{script}}", js,
	)
	_, err = replace.WriteString(w, page)
	return err
}
