//go:build routepanel_center && !routepanel_trial

package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/adapters/provider"
)

// One paired browser can stage one document, in memory, without starting the
// manager. The final part is the only command that may request a preview.
type upload struct {
	operation, digest, action string
	allowHTTP, compressed     bool
	revision                  uint64
	deadline                  time.Time
	data                      []byte
}

func (s *service) stage(c *panelCommand) bool {
	if c.Size < 1 || c.Size > provider.MaxBytes || c.Action == "preview" && c.Size > 8192 ||
		len(c.Data) == 0 || len(c.Data) > 720 ||
		c.Offset < 0 || c.Offset > c.Size-len(c.Data) || len(c.Digest) != base64.RawURLEncoding.EncodedLen(sha256.Size) {
		return false
	}
	if c.Offset == 0 && c.Operation != s.upload.operation {
		s.upload = upload{operation: c.Operation, digest: c.Digest, revision: c.Revision,
			action: c.Action, allowHTTP: c.AllowHTTP, compressed: c.Gzip, data: make([]byte, 0, c.Size)}
	}
	u := &s.upload
	if c.Operation != u.operation || c.Revision != u.revision || c.Digest != u.digest ||
		c.Action != u.action || c.AllowHTTP != u.allowHTTP || c.Gzip != u.compressed || c.Size != cap(u.data) || c.Offset != len(u.data) {
		return false
	}
	u.deadline = time.Now().Add(time.Minute)
	u.data = append(u.data, c.Data...)
	c.Offset = len(u.data)
	if c.Offset == c.Size {
		c.Data = u.data
		s.upload = upload{}
		if c.Gzip {
			src := bytes.NewReader(c.Data)
			reader, err := gzip.NewReader(src)
			if err != nil {
				return false
			}
			reader.Multistream(false)
			raw, err := io.ReadAll(io.LimitReader(reader, provider.MaxBytes+1))
			if reader.Close() != nil || err != nil || src.Len() != 0 || len(raw) == 0 || len(raw) > provider.MaxBytes {
				return false
			}
			c.Data = raw
		}
		sum := sha256.Sum256(c.Data)
		if base64.RawURLEncoding.EncodeToString(sum[:]) != c.Digest {
			return false
		}
		if c.Action == "preview" {
			c.Link, c.Data = string(c.Data), nil
		}
	}
	return true
}
