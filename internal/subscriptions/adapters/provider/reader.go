// Package provider reads one authorized subscription at a time.
package provider

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/application"
	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/domain"
)

const MaxBytes = 256 << 10

var sourceID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// Reader consumes one response. Its owner approves the source, sets the read
// deadline, supplies any independently trusted pin and closes the body.
type Reader struct {
	Approved          application.SourceRevision
	ObservedUnixMilli int64
	ExpectedSHA256    [32]byte
	Address           string
	Response          *http.Response
}

func (r Reader) ReadSubscription(id domain.SourceID) (application.SourceReading, error) {
	reading, raw, problem := r.consume(id, false)
	if problem != "" {
		return application.SourceReading{}, application.ErrUnavailableCatalog
	}
	return offlineCatalog(reading, raw)
}

func offlineCatalog(reading application.SourceReading, raw []byte) (application.SourceReading, error) {
	reading.Catalog.Nodes = catalog(reading.Catalog.Source, raw)
	if len(reading.Catalog.Nodes) == 0 {
		return application.SourceReading{}, application.ErrUnavailableCatalog
	}
	return reading, nil
}

func (r Reader) consume(id domain.SourceID, online bool) (application.SourceReading, []byte, FeedProblem) {
	var empty application.SourceReading
	res := r.Response
	pinned := r.ExpectedSHA256 != [32]byte{}
	if id != r.Approved.Source || !sourceID.MatchString(string(id)) || r.Approved.Revision == 0 || r.ObservedUnixMilli <= 0 || res == nil || res.Body == nil {
		return empty, nil, FeedAddress
	}
	if res.StatusCode != http.StatusOK {
		return empty, nil, responseProblem(res.StatusCode)
	}
	// A complete chunked response ends with the terminal chunk. A bare
	// connection close is still ambiguous without an independent digest.
	framed := online && len(res.TransferEncoding) == 1 && res.TransferEncoding[0] == "chunked"
	if len(res.Header.Values("Content-Range")) != 0 || res.ContentLength < -1 || res.ContentLength < 0 && !pinned && !framed {
		return empty, nil, FeedIncomplete
	}
	enc := res.Header.Values("Content-Encoding")
	if res.Uncompressed || len(enc) != 0 && (!online || len(enc) != 1 || !strings.EqualFold(enc[0], "gzip")) {
		return empty, nil, FeedEncoding
	}
	if res.ContentLength > MaxBytes {
		return empty, nil, FeedTooLarge
	}
	usage, expires, ok := quota(res.Header.Values("Subscription-Userinfo"))
	if !ok {
		return empty, nil, FeedUsage
	}
	disposition := res.Header.Values("Content-Disposition")
	if len(disposition) > 1 || len(disposition) == 1 && len(disposition[0]) > 1024 {
		return empty, nil, FeedFormat
	}
	header := ""
	if len(disposition) == 1 {
		header = disposition[0]
	}
	suggested := SuggestedName(header, r.Address)
	raw, err := io.ReadAll(io.LimitReader(res.Body, MaxBytes+1))
	if len(raw) > MaxBytes {
		return empty, nil, FeedTooLarge
	}
	if err != nil || res.ContentLength >= 0 && int64(len(raw)) != res.ContentLength {
		return empty, nil, FeedIncomplete
	}
	if len(enc) == 1 {
		var problem FeedProblem
		raw, problem = UnpackDocument(raw)
		if problem != "" {
			return empty, nil, problem
		}
	}
	digest := sha256.Sum256(raw)
	if pinned && digest != r.ExpectedSHA256 {
		return empty, nil, FeedIncomplete
	}
	return application.SourceReading{
		Catalog:       application.SourceCatalog{Source: id, Revision: r.Approved.Revision},
		ContentSHA256: digest, ObservedUnixMilli: r.ObservedUnixMilli,
		ExpiresUnixMilli: expires, Provider: usage, SuggestedName: suggested,
	}, raw, ""
}

func quota(headers []string) (application.SubscriptionUsage, int64, bool) {
	var empty application.SubscriptionUsage
	if len(headers) == 0 {
		return empty, 0, true
	}
	if len(headers) != 1 || len(headers[0]) > 1024 {
		return empty, 0, false
	}
	fields := make(map[string]uint64)
	for item := range strings.SplitSeq(strings.TrimSuffix(strings.Trim(headers[0], " \t"), ";"), ";") {
		key, value, _ := strings.Cut(item, "=")
		key = strings.ToLower(strings.Trim(key, " \t"))
		switch key {
		case "upload", "download", "total", "expire":
		default:
			return empty, 0, false
		}
		_, duplicate := fields[key]
		n, err := strconv.ParseUint(strings.Trim(value, " \t"), 10, 64)
		if duplicate || err != nil {
			return empty, 0, false
		}
		fields[key] = n
	}
	up, u := fields["upload"]
	down, d := fields["download"]
	total, t := fields["total"]
	if up > math.MaxUint64-down || fields["expire"] > math.MaxInt64/1000 {
		return empty, 0, false
	}
	usage := application.SubscriptionUsage{TotalBytes: application.ByteCount{Value: total, Known: t}}
	if u && d {
		usage.UsedBytes = application.ByteCount{Value: up + down, Known: true}
	}
	return usage, int64(fields["expire"] * 1000), true
}

func take(d *json.Decoder, expected json.Token) bool {
	tok, err := d.Token()
	return err == nil && tok == expected
}

func catalog(source domain.SourceID, raw []byte) []domain.NodeID {
	if !utf8.Valid(raw) {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if !take(d, json.Delim('{')) || !take(d, "proxies") || !take(d, json.Delim('[')) {
		return nil
	}
	var nodes []domain.NodeID
	seen := make(map[string]bool)
	for d.More() {
		if len(nodes) == 256 || !take(d, json.Delim('{')) {
			return nil
		}
		var name, kind, server string
		var port uint16
		// Four required non-empty fields. A repeated key leaves a field missing.
		for range 4 {
			key, err := d.Token()
			if err != nil {
				return nil
			}
			switch key {
			case "name":
				err = d.Decode(&name)
			case "type":
				err = d.Decode(&kind)
			case "server":
				err = d.Decode(&server)
			case "port":
				err = d.Decode(&port)
			default:
				return nil
			}
			if err != nil {
				return nil
			}
		}
		ip, err := netip.ParseAddr(server)
		if !take(d, json.Delim('}')) || err != nil || !ip.Is4() || !ip.IsLoopback() || port == 0 ||
			(kind != "http" && kind != "socks5") || seen[name] || name == "" || len(name) > 128 ||
			strings.TrimSpace(name) != name || strings.ContainsAny(name, ",/\\\"'\uFFFD") ||
			strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			return nil
		}
		seen[name] = true
		identity := fmt.Sprintf("%q %q %q %q %d", source, name, kind, server, port)
		nodes = append(nodes, domain.NodeID(fmt.Sprintf("%x", sha256.Sum256([]byte(identity)))))
	}
	if !take(d, json.Delim(']')) || !take(d, json.Delim('}')) {
		return nil
	}
	if _, err := d.Token(); err != io.EOF {
		return nil
	}
	return nodes
}
