package model

import "github.com/jusoaresg/gorgon/internal/filter"

type ShowSeasonMapping struct {
	ID                  int64  `db:"id" json:"id,omitempty"`
	ShowID              int64  `db:"show_id" json:"show_id,omitempty"`
	TVMazeSeason        int    `db:"tvmaze_season" json:"tvmaze_season"`
	StartEpisode        int    `db:"start_episode" json:"start_episode"`
	EndEpisode          int    `db:"end_episode" json:"end_episode"`
	ReleaseSeason       int    `db:"release_season" json:"release_season"`
	ReleasePart         int    `db:"release_part" json:"release_part"`
	ReleaseStartEpisode int    `db:"release_start_episode" json:"release_start_episode"`
	SearchPattern       string `db:"search_pattern" json:"search_pattern"`
	Position            int    `db:"position" json:"position,omitempty"`
}

func (m ShowSeasonMapping) ToFilterMapping() filter.SeasonMapping {
	return filter.SeasonMapping{
		TVMazeSeason:        m.TVMazeSeason,
		StartEpisode:        m.StartEpisode,
		EndEpisode:          m.EndEpisode,
		ReleaseSeason:       m.ReleaseSeason,
		ReleasePart:         m.ReleasePart,
		ReleaseStartEpisode: m.ReleaseStartEpisode,
		SearchPattern:       m.SearchPattern,
	}
}

func ToFilterMappings(rows []ShowSeasonMapping) []filter.SeasonMapping {
	if len(rows) == 0 {
		return nil
	}
	out := make([]filter.SeasonMapping, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.ToFilterMapping())
	}
	return out
}
