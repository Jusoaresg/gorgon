package model

type ReleaseBlacklist struct {
	ID           int64  `db:"id" json:"id"`
	ShowID       int64  `db:"show_id" json:"show_id"`
	EpisodeID    *int64 `db:"episode_id" json:"episode_id,omitempty"`
	InfoHash     string `db:"info_hash" json:"info_hash"`
	ReleaseTitle string `db:"release_title" json:"release_title"`
	Indexer      string `db:"indexer" json:"indexer"`
	Reason       string `db:"reason" json:"reason"`
	CreatedAt    int64  `db:"created_at" json:"created_at"`
	ExpiresAt    *int64 `db:"expires_at" json:"expires_at,omitempty"`
}

type BlacklistEntryView struct {
	ID            int64   `db:"id" json:"id"`
	ShowID        int64   `db:"show_id" json:"show_id"`
	ShowName      string  `db:"show_name" json:"show_name"`
	EpisodeID     *int64  `db:"episode_id" json:"episode_id,omitempty"`
	EpisodeSeason *int    `db:"episode_season" json:"episode_season,omitempty"`
	EpisodeNumber *int    `db:"episode_number" json:"episode_number,omitempty"`
	EpisodeName   *string `db:"episode_name" json:"episode_name,omitempty"`
	InfoHash      string  `db:"info_hash" json:"info_hash"`
	ReleaseTitle  string  `db:"release_title" json:"release_title"`
	Indexer       string  `db:"indexer" json:"indexer"`
	Reason        string  `db:"reason" json:"reason"`
	CreatedAt     int64   `db:"created_at" json:"created_at"`
	ExpiresAt     *int64  `db:"expires_at" json:"expires_at,omitempty"`
}

type BlacklistFilter struct {
	ShowID         int64
	Search         string
	IncludeExpired bool
}
