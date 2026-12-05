package schema

import (
	"encoding/base32"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"
)

type SearchResponse struct {
	Title       string  `json:"title"`
	Guid        string  `json:"guid"`
	Age         float32 `json:"age"`
	AgeHours    float32 `json:"ageHours"`
	AgeMinutes  float32 `json:"ageMinutes"`
	Size        int64   `json:"size"`
	Filename    string  `json:"fileName"`
	IndexerId   int     `json:"indexerId"`
	Indexer     string  `json:"indexer"`
	InfoUrl     string  `json:"infoUrl"`
	InfoHash    string  `json:"infoHash"`
	PublishDate string  `json:"publishDate"`
	DownloadUrl string  `json:"downloadUrl"`
	MagnetUrl   string  `json:"magnetUrl"`
	Seeders     int     `json:"seeders"`
	Leechers    int     `json:"leechers"`
	Protocol    string  `json:"protocol"`
	Grabs       int     `json:"grabs"`
}

// TorrentURL returns the best available URL for adding the release to a torrent client,
// preferring DownloadUrl, then MagnetUrl, and falling back to Guid.
func (s *SearchResponse) TorrentURL() string {
	for _, candidate := range []string{s.DownloadUrl, s.MagnetUrl, s.Guid} {
		if trimmed := strings.TrimSpace(candidate); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// ResolvedInfoHash returns the normalized lowercase torrent info hash, falling back
// to extracting the btih hash from MagnetUrl (or a magnet Guid) when InfoHash is empty.
func (s *SearchResponse) ResolvedInfoHash() string {
	if h := strings.ToLower(strings.TrimSpace(s.InfoHash)); h != "" {
		return h
	}
	for _, candidate := range []string{s.MagnetUrl, s.Guid} {
		if h := extractInfoHashFromMagnet(candidate); h != "" {
			return h
		}
	}
	return ""
}

func extractInfoHashFromMagnet(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || !strings.EqualFold(parsed.Scheme, "magnet") {
		return ""
	}
	const btihPrefix = "urn:btih:"
	for _, xt := range parsed.Query()["xt"] {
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

func (s *SearchResponse) FormatSize() string {
	size := s.Size
	units := []string{"B", "KB", "MB", "GB", "TB"}
	i := 0

	for size >= 1024 && i < len(units)-1 {
		size /= 1024
		i++
	}

	return fmt.Sprintf("%v %s", size, units[i])
}

func (s *SearchResponse) FormatAge() string {
	if s.Age >= 1 {
		return fmt.Sprintf("%.1f days", s.Age)
	} else if s.AgeHours >= 1 {
		return fmt.Sprintf("%.1f hours", s.AgeHours)
	}
	return fmt.Sprintf("%.1f minutes", s.AgeMinutes)
}

func (s *SearchResponse) FormatPublishDate() string {
	t, err := time.Parse(time.RFC3339, s.PublishDate)
	if err != nil {
		return "Invalid date"
	}
	return t.Format("02/01/2006 15:04")
}
