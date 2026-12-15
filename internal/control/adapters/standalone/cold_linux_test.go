package standalone

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type assetTransport func(*http.Request) (*http.Response, error)

func (f assetTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const testAsset = "approved"
const testRedirect = "https://release-assets.githubusercontent.com/github-production-release-asset/369178935/file?test=opaque"

func testRelease(f assetTransport) coldRelease {
	return coldRelease{client: assetClient(f), size: int64(len(testAsset)), packed: fmt.Sprintf("%x", sha256.Sum256([]byte(testAsset)))}
}

func answer(code int, data string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(data)), ContentLength: int64(len(data))}
}

func TestColdDelayedNetworkAndCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		name := filepath.Join(t.TempDir(), "core.gz")
		calls := 0
		release := testRelease(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Method != "GET" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
				t.Fatal("unexpected request")
			}
			if calls == 4 {
				if r.URL.String() != testRedirect {
					t.Fatal("redirect")
				}
				return answer(200, testAsset), nil
			}
			if r.URL.String() != assetURL {
				t.Fatal("unexpected retry target")
			}
			switch calls {
			case 1:
				return answer(503, "unavailable"), nil
			case 2:
				resp := answer(200, "half")
				resp.ContentLength = int64(len(testAsset))
				return resp, nil
			case 3:
				resp := answer(302, "")
				resp.Header.Set("Location", testRedirect)
				return resp, nil
			}
			t.Fatal("extra request")
			return nil, nil
		})
		start := time.Now()
		if err := release.ensure(t.Context(), name); err != nil || calls != 4 || time.Since(start) != 6*time.Second {
			t.Fatal("bounded recovery", err, calls, time.Since(start))
		}
		got, err := os.ReadFile(name)
		if err != nil || string(got) != testAsset {
			t.Fatal("wrong archive")
		}
		if err := release.ensure(t.Context(), name); err != nil || calls != 4 {
			t.Fatal("verified cache must work offline")
		}
		if os.Chmod(name, 0600) != nil || os.WriteFile(name, []byte("mismatch"), 0600) != nil || os.Chmod(name, 0400) != nil {
			t.Fatal("fixture")
		}
		if err := release.ensure(t.Context(), name); err == nil || calls != 4 {
			t.Fatal("changed cache accepted")
		}
	})
}

func TestColdRejectsUnapprovedResponse(t *testing.T) {
	for _, tc := range []struct {
		name           string
		code           int
		data, location string
	}{
		{"wrong digest", 200, "mismatch", ""}, {"oversize", 200, testAsset + "X", ""}, {"partial", 206, testAsset, ""},
		{"encoding", 200, testAsset, ""}, {"scheme", 302, "", strings.Replace(testRedirect, "https:", "http:", 1)},
		{"host", 302, "", "https://other.example.org/file"}, {"user", 302, "", strings.Replace(testRedirect, "//", "//user@", 1)},
		{"other repo", 302, "", strings.Replace(testRedirect, "369178935", "12345", 1)}, {"port", 302, "", strings.Replace(testRedirect, ".com/", ".com:8443/", 1)},
		{"encoded separator", 302, "", strings.Replace(testRedirect, "/file", "%2Ffile", 1)},
		{"second hop", 302, "", testRedirect},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			n := 0
			r := testRelease(func(*http.Request) (*http.Response, error) {
				n++
				resp := answer(tc.code, tc.data)
				if tc.location != "" {
					resp.Header.Set("Location", tc.location)
				}
				if tc.name == "encoding" {
					resp.Header.Set("Content-Encoding", "gzip")
				}
				return resp, nil
			})
			want := 1
			if tc.name == "second hop" {
				want = 2
			}
			err := r.ensure(t.Context(), filepath.Join(dir, "core.gz"))
			files, e := os.ReadDir(dir)
			if err == nil || n != want || e != nil || len(files) != 0 {
				t.Fatalf("unexpected publication, retry or residue: %v %d %d", err, n, len(files))
			}
		})
	}
}

func TestColdStopsWaiting(t *testing.T) {
	for _, mode := range []string{"canceled", "absent", "partial", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				n := 0
				r := testRelease(func(req *http.Request) (*http.Response, error) {
					n++
					if mode == "timeout" {
						<-req.Context().Done()
						return nil, req.Context().Err()
					}
					if mode == "canceled" {
						time.AfterFunc(time.Second, cancel)
					}
					if mode == "partial" {
						resp := answer(200, "abc")
						resp.ContentLength = int64(len(testAsset))
						return resp, nil
					}
					return answer(503, ""), nil
				})
				now := time.Now()
				err := r.ensure(ctx, filepath.Join(dir, "core.gz"))
				files, e := os.ReadDir(dir)
				want := map[string]int{"canceled": 1, "absent": 12, "partial": 3, "timeout": 4}[mode]
				if err == nil || n != want || e != nil || len(files) != 0 || time.Since(now) > 12*time.Minute {
					t.Fatalf("retry budget or cleanup: %v %d %d", err, n, len(files))
				}
			})
		})
	}
}
