package utils

import (
	"encoding/base32"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
)

var (
	ErrInvalidMagnetURL = errors.New("invalid magnet link: must start with magnet:?")
	ErrMissingInfoHash  = errors.New("magnet link is missing a valid btih info hash")
)

// ParseMagnetLink validates a magnet URI and extracts its normalized lowercase 40-char hex infoHash
// (supporting both 40-char hex and 32-char base32 xt=urn:btih: values) and optional display name (dn).
func ParseMagnetLink(rawURL string) (infoHash string, displayName string, err error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", "", ErrInvalidMagnetURL
	}

	parsed, parseErr := url.Parse(trimmed)
	if parseErr != nil || !strings.EqualFold(parsed.Scheme, "magnet") {
		return "", "", ErrInvalidMagnetURL
	}

	query := parsed.Query()
	infoHash = extractBTIHFromValues(query["xt"])
	if infoHash == "" {
		return "", "", ErrMissingInfoHash
	}

	displayName = strings.TrimSpace(query.Get("dn"))
	return infoHash, displayName, nil
}

// ExtractInfoHashFromMagnet returns the normalized lowercase 40-char hex btih info hash
// from a magnet URI, or an empty string if the URI is invalid or has no valid btih hash.
func ExtractInfoHashFromMagnet(rawURL string) string {
	hash, _, err := ParseMagnetLink(rawURL)
	if err != nil {
		return ""
	}
	return hash
}

func extractBTIHFromValues(xtValues []string) string {
	const btihPrefix = "urn:btih:"
	for _, xt := range xtValues {
		if len(xt) <= len(btihPrefix) || !strings.EqualFold(xt[:len(btihPrefix)], btihPrefix) {
			continue
		}
		raw := strings.TrimSpace(xt[len(btihPrefix):])
		if len(raw) == 40 {
			if _, err := hex.DecodeString(raw); err == nil {
				return strings.ToLower(raw)
			}
		}
		if len(raw) == 32 {
			if decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(raw)); err == nil && len(decoded) == 20 {
				return hex.EncodeToString(decoded)
			}
		}
	}
	return ""
}
