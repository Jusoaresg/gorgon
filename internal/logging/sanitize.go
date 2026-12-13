package logging

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	// MaxBodyPreviewBytes caps any logged HTTP request/response preview.
	MaxBodyPreviewBytes = 2048
	redactedValue       = "[REDACTED]"
)

var sensitiveKeyFragments = []string{
	"apikey",
	"api_key",
	"api-key",
	"password",
	"passwd",
	"secret",
	"token",
	"authorization",
	"cookie",
	"set-cookie",
	"x-api-key",
}

var (
	sensitiveQueryPattern   = regexp.MustCompile(`(?i)([?&](?:apikey|api_key|token|password|pass|secret|key)=)([^&\s"']+)`)
	bearerPattern           = regexp.MustCompile(`(?i)(Bearer\s+)([A-Za-z0-9._\-+/=]+)`)
	basicAuthPattern        = regexp.MustCompile(`(?i)(Basic\s+)([A-Za-z0-9+/=]+)`)
	telegramBotTokenPattern = regexp.MustCompile(`/bot[^/\s"'?]+`)
)

// IsSensitiveKey reports whether a JSON/attribute key likely holds credentials.
func IsSensitiveKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	for _, frag := range sensitiveKeyFragments {
		if strings.Contains(lower, frag) {
			return true
		}
	}
	return false
}

// SanitizeString redacts sensitive query parameters, bearer/basic auth headers,
// and Telegram bot tokens from arbitrary text.
func SanitizeString(s string) string {
	if s == "" {
		return s
	}
	s = telegramBotTokenPattern.ReplaceAllString(s, "/bot"+redactedValue)
	s = sensitiveQueryPattern.ReplaceAllString(s, "${1}"+redactedValue)
	s = bearerPattern.ReplaceAllString(s, "${1}"+redactedValue)
	s = basicAuthPattern.ReplaceAllString(s, "${1}"+redactedValue)
	return s
}

// TruncatePreview sanitizes and truncates a payload string to at most maxBytes
// without splitting a multi-byte UTF-8 rune.
func TruncatePreview(raw string, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = MaxBodyPreviewBytes
	}
	clean := SanitizeString(raw)
	if len(clean) <= maxBytes {
		return clean
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(clean[cut]) {
		cut--
	}
	return clean[:cut] + "... [truncated]"
}

// SanitizeAttr recursively redacts sensitive slog.Attr keys and string values.
func SanitizeAttr(a slog.Attr) slog.Attr {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return a
	}
	if a.Key != "" && IsSensitiveKey(a.Key) {
		return slog.String(a.Key, redactedValue)
	}
	switch a.Value.Kind() {
	case slog.KindString:
		return slog.String(a.Key, SanitizeString(a.Value.String()))
	case slog.KindGroup:
		group := a.Value.Group()
		sanitized := make([]any, 0, len(group))
		for _, sub := range group {
			sanitized = append(sanitized, SanitizeAttr(sub))
		}
		return slog.Group(a.Key, sanitized...)
	case slog.KindAny:
		switch val := a.Value.Any().(type) {
		case nil:
			return a
		case error:
			return slog.String(a.Key, SanitizeString(val.Error()))
		case fmt.Stringer:
			return slog.String(a.Key, SanitizeString(val.String()))
		default:
			return slog.String(a.Key, SanitizeString(fmt.Sprint(val)))
		}
	default:
		return a
	}
}

// SanitizeJSON redacts sensitive keys inside a JSON object string.
// If the input is not valid JSON, it falls back to SanitizeString.
func SanitizeJSON(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var data any
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return SanitizeString(raw)
	}
	redacted := sanitizeValue(data)
	out, err := json.Marshal(redacted)
	if err != nil {
		return SanitizeString(raw)
	}
	return string(out)
}

func sanitizeValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		res := make(map[string]any, len(val))
		for k, item := range val {
			if IsSensitiveKey(k) {
				res[k] = redactedValue
			} else {
				res[k] = sanitizeValue(item)
			}
		}
		return res
	case []any:
		res := make([]any, len(val))
		for i, item := range val {
			res[i] = sanitizeValue(item)
		}
		return res
	case string:
		return SanitizeString(val)
	default:
		return val
	}
}
