package provider

import (
	"net/netip"
	"net/url"
	"strings"
	"unicode"
)

// SuggestedName derives a safe display label from untrusted subscription
// metadata. Content-Disposition wins; a public hostname is the fallback. The
// result is sanitized so a provider cannot echo a token, URL or long key.
func SuggestedName(header, address string) string {
	if name := ContentDispositionName(header); name != "" {
		return name
	}
	return NameFromURL(address)
}

// ContentDispositionName implements the RFC 5987 filename* / filename priority
// used by subscription providers, without surfacing the original header.
func ContentDispositionName(header string) string {
	if len(header) > 1024 {
		return ""
	}
	var candidate, fallback string
	for part := range strings.SplitSeq(header, ";") {
		piece := strings.TrimSpace(part)
		lower := strings.ToLower(piece)
		if strings.HasPrefix(lower, "filename*=") {
			value := strings.TrimSpace(piece[len("filename*="):])
			fields := strings.Split(value, "'")
			if len(fields) == 3 {
				value = fields[2]
			} else if len(fields) != 1 {
				continue
			}
			if decoded, err := url.PathUnescape(value); err == nil {
				candidate = decoded
			}
			break
		}
		if fallback == "" && strings.HasPrefix(lower, "filename=") {
			fallback = strings.Trim(strings.TrimSpace(piece[len("filename="):]), `"`)
		}
	}
	if candidate == "" {
		candidate = fallback
	}
	for _, suffix := range []string{".yaml", ".yml", ".txt", ".conf"} {
		if len(candidate) > len(suffix) && strings.EqualFold(candidate[len(candidate)-len(suffix):], suffix) {
			candidate = candidate[:len(candidate)-len(suffix)]
			break
		}
	}
	return sanitizeLabel(candidate)
}

// NameFromURL derives a conservative fallback label from the hostname only.
// Query strings, fragments, credentials and bare IP literals are ignored.
func NameFromURL(address string) string {
	if len(address) > 8192 {
		return ""
	}
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.User != nil {
		return ""
	}
	host := strings.TrimSuffix(u.Hostname(), ".")
	if _, err := netip.ParseAddr(host); err == nil {
		return ""
	}
	return sanitizeLabel(host)
}

func sanitizeLabel(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || utf8RuneCount(raw) > 48 {
		return ""
	}
	run := 0
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return ""
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == ' ' || r == '-' || r == '_' || r == '.' || r == '(' || r == ')' || r == '[' || r == ']' || r == '·' {
			if r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
				run++
				if run >= 16 {
					return ""
				}
			} else {
				run = 0
			}
			continue
		}
		return ""
	}
	return raw
}

// SanitizeLabel validates a user supplied display label using the same rules
// as labels derived from subscription metadata.
func SanitizeLabel(raw string) string { return sanitizeLabel(raw) }

func utf8RuneCount(s string) int {
	n := 0
	for range s {
		n++
	}
	return n
}
