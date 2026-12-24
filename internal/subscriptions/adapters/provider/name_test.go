package provider

import (
	"strings"
	"testing"
)

func TestSuggestedNameFromContentDisposition(t *testing.T) {
	cases := []struct {
		header, address, want string
	}{
		{`attachment; filename="worker.yaml"`, "", "worker"},
		{`attachment; filename*=UTF-8''%E6%97%A5%E6%9C%AC%E7%AB%9E%E9%80%9F.yaml`, "", "日本竞速"},
		{`attachment; filename="fallback.txt"; filename*=UTF-8''%E7%BE%8E%E5%9B%BD%E7%AB%9E%E9%80%9F.yml`, "", "美国竞速"},
		{`attachment; filename="sub-abc123.yaml"`, "", "sub-abc123"},
		{`attachment; filename="token=eyJhbGciOiJIUzI1NiJ9.payload.yaml"`, "", ""},
		{`attachment; filename="https://sub.example.org/secret?token=abc"`, "", ""},
		{`attachment; filename="` + strings.Repeat("a", 80) + `.yaml"`, "", ""},
		{`attachment; filename="日本 竞速 (自动).yaml"`, "", "日本 竞速 (自动)"},
		{`attachment; filename="sub\ninjected.yaml"`, "", ""},
		{`attachment`, "https://worker.example.org/subscribe/abc?token=secret", "worker.example.org"},
		{`attachment`, "https://a1b2c3d4e5f6g7h8.example.org/sub", ""},
		{"", "https://worker.example.org/subscribe/abc?token=secret", "worker.example.org"},
		{"", "", ""},
	}
	for _, tc := range cases {
		got := SuggestedName(tc.header, tc.address)
		if got != tc.want {
			t.Fatalf("SuggestedName(%q, %q) = %q, want %q", tc.header, tc.address, got, tc.want)
		}
	}
}

func TestSuggestedNameNeverEchoesCredentials(t *testing.T) {
	for _, candidate := range []string{
		"sub?token=abcdef123456",
		"user@host",
		"a2V5OnNlY3JldA==",
		"0123456789abcdef0123456789abcdef",
		"secret/path",
	} {
		if got := sanitizeLabel(candidate); got != "" {
			t.Fatalf("sanitizeLabel leaked %q as %q", candidate, got)
		}
	}
}

func TestSanitizeLabelPublicAPI(t *testing.T) {
	for raw, want := range map[string]string{"  日本 1  ": "日本 1", "https://example.org/x": "", "abcdefghijklmnop": "", "line\nfeed": "", strings.Repeat("界", 49): ""} {
		if got := SanitizeLabel(raw); got != want {
			t.Errorf("SanitizeLabel(%q) = %q, want %q", raw, got, want)
		}
	}
}
