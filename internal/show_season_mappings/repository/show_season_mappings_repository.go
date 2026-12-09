package repository

import (
	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/internal/show_season_mappings/model"
)

type ShowSeasonMappingsRepositoryInterface interface {
	Replace(showID int64, mappings []model.ShowSeasonMapping) error
	GetByShowID(showID int64) ([]model.ShowSeasonMapping, error)
}

type ShowSeasonMappingsRepository struct {
	db *sqlx.DB
}

func NewShowSeasonMappingsRepository(db *sqlx.DB) ShowSeasonMappingsRepository {
	return ShowSeasonMappingsRepository{
		db: db,
	}
}

func (s *ShowSeasonMappingsRepository) Replace(showID int64, mappings []model.ShowSeasonMapping) error {
	tx, err := s.db.Beginx()
	if err != nil {
		return err
	}

	if _, err := tx.Exec("DELETE FROM show_season_mappings WHERE show_id = ?", showID); err != nil {
		tx.Rollback()
		return err
	}

	for position, m := range mappings {
		startEp := m.StartEpisode
		if startEp <= 0 {
			startEp = 1
		}
		if _, err := tx.Exec(
			`INSERT INTO show_season_mappings (
				show_id, tvmaze_season, start_episode, end_episode,
				release_season, release_part, release_start_episode, search_pattern, position
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			showID,
			m.TVMazeSeason,
			startEp,
			m.EndEpisode,
			m.ReleaseSeason,
			m.ReleasePart,
			m.ReleaseStartEpisode,
			m.SearchPattern,
			position,
		); err != nil {
			tx.Rollback()
			return err
		}
	}

	return tx.Commit()
}

func (s *ShowSeasonMappingsRepository) GetByShowID(showID int64) ([]model.ShowSeasonMapping, error) {
	var mappings []model.ShowSeasonMapping
	if err := s.db.Select(
		&mappings,
		`SELECT id, show_id, tvmaze_season, start_episode, end_episode,
		        release_season, release_part, release_start_episode, search_pattern, position
		 FROM show_season_mappings
		 WHERE show_id = ?
		 ORDER BY position ASC, id ASC`,
		showID,
	); err != nil {
		return nil, err
	}
	if mappings == nil {
		mappings = []model.ShowSeasonMapping{}
	}
	return mappings, nil
}

var _ ShowSeasonMappingsRepositoryInterface = (*ShowSeasonMappingsRepository)(nil)
