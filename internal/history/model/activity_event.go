package model

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	EventSnatched      = "snatched"
	EventImported      = "imported"
	EventUpgraded      = "upgraded"
	EventBlacklisted   = "blacklisted"
	EventImportFailed  = "import_failed"
	EventDeleted       = "deleted"
	EventSearchAttempt = "search_attempt"
)

type EventDetails struct {
	Error             string `json:"error,omitempty"`
	Reason            string `json:"reason,omitempty"`
	LinkMode          string `json:"link_mode,omitempty"`
	Score             int    `json:"score,omitempty"`
	OldScore          int    `json:"old_score,omitempty"`
	NewScore          int    `json:"new_score,omitempty"`
	OldReleaseTitle   string `json:"old_release_title,omitempty"`
	Manual            bool   `json:"manual,omitempty"`
	Source            string `json:"source,omitempty"`
	TotalReleases     int    `json:"total_releases,omitempty"`
	RejectedFilter    int    `json:"rejected_filter,omitempty"`
	RejectedBlacklist int    `json:"rejected_blacklist,omitempty"`
	RejectedMismatch  int    `json:"rejected_mismatch,omitempty"`
	RejectedSeeders   int    `json:"rejected_seeders,omitempty"`
}

type ActivityEvent struct {
	ID             int64  `db:"id" json:"id"`
	EventType      string `db:"event_type" json:"event_type"`
	ShowID         int64  `db:"show_id" json:"show_id"`
	EpisodeID      int64  `db:"episode_id" json:"episode_id"`
	ShowName       string `db:"show_name" json:"show_name"`
	Season         int    `db:"season" json:"season"`
	EpisodeNumber  int    `db:"episode_number" json:"episode_number"`
	ReleaseTitle   string `db:"release_title" json:"release_title"`
	TorrentHash    string `db:"torrent_hash" json:"torrent_hash"`
	Indexer        string `db:"indexer" json:"indexer"`
	Details        string `db:"details" json:"details"`
	Occurrences    int    `db:"occurrences" json:"occurrences"`
	CreatedAt      int64  `db:"created_at" json:"created_at"`
	LastOccurredAt int64  `db:"last_occurred_at" json:"last_occurred_at"`
}

func (e ActivityEvent) ParsedDetails() EventDetails {
	var d EventDetails
	raw := strings.TrimSpace(e.Details)
	if raw == "" || raw == "{}" {
		return d
	}
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		d.Error = raw
	}
	return d
}

func (e ActivityEvent) EpisodeCode() string {
	if e.Season <= 0 && e.EpisodeNumber <= 0 {
		return ""
	}
	return fmt.Sprintf("S%02dE%02d", e.Season, e.EpisodeNumber)
}

func (e ActivityEvent) EffectiveTimestamp() int64 {
	if e.LastOccurredAt > 0 {
		return e.LastOccurredAt
	}
	return e.CreatedAt
}

type ListFilter struct {
	EventType string
	ShowID    int64
	Search    string
	Limit     int
	Offset    int
}

type ShowOption struct {
	ShowID   int64  `db:"show_id"`
	ShowName string `db:"show_name"`
}

func IsValidEventType(eventType string) bool {
	switch eventType {
	case EventSnatched, EventImported, EventUpgraded, EventBlacklisted, EventImportFailed, EventDeleted:
		return true
	default:
		return false
	}
}
