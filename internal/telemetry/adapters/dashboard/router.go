package dashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// These are independent observations. No controller traffic or identities are inferred.
type deviceSample struct {
	At    int64    `json:"at"`
	RX    *float64 `json:"rx"`
	TX    *float64 `json:"tx"`
	CPU   []*int   `json:"cpu"`
	Used  int      `json:"used"`
	Free  *int     `json:"free"`
	Total int      `json:"total"`
}

type deviceReport struct {
	Model    string         `json:"model"`
	Firmware string         `json:"firmware"`
	Samples  []deviceSample `json:"samples"`
	Plugin   *struct {
		Version   string `json:"version"`
		Core      string `json:"core"`
		At        int64  `json:"at"`
		Before    int64  `json:"before"`
		SameStart *bool  `json:"sameStart"`
		Running   *bool  `json:"running"`
		Guard     *bool  `json:"guard"`
	} `json:"plugin,omitempty"`
	Terminal *struct {
		At       int64 `json:"at"`
		Domestic *bool `json:"domestic"`
		Overseas *bool `json:"overseas"`
	} `json:"terminal,omitempty"`
}

var errReport = errors.New("invalid device observation")

func Router(w io.Writer, input io.Reader) error {
	const maxBytes = 64 << 10
	b, err := io.ReadAll(io.LimitReader(input, maxBytes+1))
	if err != nil || len(b) > maxBytes {
		return errReport
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var r deviceReport
	if dec.Decode(&r) != nil || dec.Decode(new(any)) != io.EOF || !r.valid() {
		return errReport
	}
	return render(w, r)
}

func (r deviceReport) valid() bool {
	const maxTime = 253402300799999
	if r.Model != "RT-AX82U" || r.Firmware != "3004.388.10_2" || len(r.Samples) == 0 || len(r.Samples) > 30 {
		return false
	}
	if p := r.Plugin; p != nil {
		if p.Version != "1.3.1.A32" || p.Core != "v1.19.35" || p.Before <= 0 || p.Before >= p.At || p.At > maxTime || p.SameStart == nil || p.Guard == nil || p.Running == nil {
			return false
		}
	}
	if t := r.Terminal; t != nil && (t.At <= 0 || t.At > maxTime || t.Domestic == nil || t.Overseas == nil) {
		return false
	}
	var prev int64
	for _, s := range r.Samples {
		if s.At <= prev || s.At > maxTime || s.At-r.Samples[0].At >= 60000 || len(s.CPU) != 3 ||
			s.Total <= 0 || s.Total > 4096 || s.Used <= 0 || s.Used > s.Total || s.Free == nil || *s.Free < 0 || *s.Free > s.Total {
			return false
		}
		// The UI rounds each MB reading independently.
		if d := s.Used + *s.Free - s.Total; d < -1 || d > 1 {
			return false
		}
		for _, n := range s.CPU {
			if n == nil || *n < 0 || *n > 100 {
				return false
			}
		}
		for _, n := range []*float64{s.RX, s.TX} {
			if n == nil || *n < 0 || *n > 1e9 {
				return false
			}
		}
		prev = s.At
	}
	return true
}
