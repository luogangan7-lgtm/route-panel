package provider

import (
	"bytes"
	"compress/gzip"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
)

// Only these fixed categories can cross the private download boundary.
type FeedProblem string

const (
	FeedAddress     FeedProblem = "address"
	FeedConnect     FeedProblem = "connect"
	FeedCertificate FeedProblem = "certificate"
	FeedRedirect    FeedProblem = "redirect"
	FeedDenied      FeedProblem = "denied"
	FeedStatus      FeedProblem = "status"
	FeedTooLarge    FeedProblem = "size"
	FeedIncomplete  FeedProblem = "incomplete"
	FeedEncoding    FeedProblem = "encoding"
	FeedUsage       FeedProblem = "usage"
	FeedExpired     FeedProblem = "expired"
	FeedFormat      FeedProblem = "format"
	FeedNoNodes     FeedProblem = "nodes"
)

func connectionProblem(err error) FeedProblem {
	var cert *tls.CertificateVerificationError
	if errors.As(err, &cert) {
		return FeedCertificate
	}
	return FeedConnect
}

func responseProblem(status int) FeedProblem {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return FeedDenied
	case status >= 300 && status < 400:
		return FeedRedirect
	default:
		return FeedStatus
	}
}

// Decode a single complete document. Neither trailing bytes nor a second
// member can be part of a subscription.
func UnpackDocument(data []byte) ([]byte, FeedProblem) {
	if len(data) > MaxBytes {
		return nil, FeedTooLarge
	}
	src := bytes.NewReader(data)
	reader, err := gzip.NewReader(src)
	if err != nil {
		return nil, FeedEncoding
	}
	reader.Multistream(false)
	raw, err := io.ReadAll(io.LimitReader(reader, MaxBytes+1))
	closeErr := reader.Close()
	if len(raw) > MaxBytes {
		return nil, FeedTooLarge
	}
	if closeErr != nil || err != nil || src.Len() != 0 || len(raw) == 0 {
		return nil, FeedEncoding
	}
	return raw, ""
}
