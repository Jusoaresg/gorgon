package repository

import (
	"database/sql"
	"errors"
	"strings"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/internal/history/model"
)

type HistoryRepositoryInterface interface {
	Create(event model.ActivityEvent) (int64, error)
	GetLatestByEpisodeAndHash(episodeID int64, torrentHash string) (*model.ActivityEvent, error)
	IncrementOccurrence(id int64, lastOccurredAt int64) error
	List(filter model.ListFilter) ([]model.ActivityEvent, error)
	Count(filter model.ListFilter) (int, error)
	ListDistinctShows() ([]model.ShowOption, error)
	PruneOlderThan(cutoffUnix int64) (int64, error)
	PruneExceedingLimit(maxRows int) (int64, error)
}

type HistoryRepository struct {
	db *sqlx.DB
}

func NewHistoryRepository(db *sqlx.DB) *HistoryRepository {
	return &HistoryRepository{db: db}
}

func (r *HistoryRepository) Create(event model.ActivityEvent) (int64, error) {
	if event.Details == "" {
		event.Details = "{}"
	}
	if event.Occurrences <= 0 {
		event.Occurrences = 1
	}
	if event.LastOccurredAt == 0 {
		event.LastOccurredAt = event.CreatedAt
	}

	const query = `
		INSERT INTO activity_events (
			event_type, show_id, episode_id, show_name, season, episode_number,
			release_title, torrent_hash, indexer, details, occurrences, created_at, last_occurred_at
		) VALUES (
			:event_type, :show_id, :episode_id, :show_name, :season, :episode_number,
			:release_title, :torrent_hash, :indexer, :details, :occurrences, :created_at, :last_occurred_at
		)
	`
	res, err := r.db.NamedExec(query, event)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (r *HistoryRepository) GetLatestByEpisodeAndHash(episodeID int64, torrentHash string) (*model.ActivityEvent, error) {
	var event model.ActivityEvent
	const query = `
		SELECT * FROM activity_events
		WHERE episode_id = ? AND LOWER(torrent_hash) = LOWER(?)
		ORDER BY last_occurred_at DESC, id DESC
		LIMIT 1
	`
	err := r.db.Get(&event, query, episodeID, strings.TrimSpace(torrentHash))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &event, nil
}

func (r *HistoryRepository) IncrementOccurrence(id int64, lastOccurredAt int64) error {
	const query = `
		UPDATE activity_events
		SET occurrences = occurrences + 1,
			last_occurred_at = ?
		WHERE id = ?
	`
	_, err := r.db.Exec(query, lastOccurredAt, id)
	return err
}

func buildFilterWhere(filter model.ListFilter) (string, []any) {
	var clauses []string
	var args []any

	if et := strings.TrimSpace(filter.EventType); et != "" && et != "all" {
		clauses = append(clauses, "event_type = ?")
		args = append(args, et)
	} else {
		clauses = append(clauses, "event_type != ?")
		args = append(args, model.EventSearchAttempt)
	}

	if filter.ShowID > 0 {
		clauses = append(clauses, "show_id = ?")
		args = append(args, filter.ShowID)
	}

	if q := strings.TrimSpace(filter.Search); q != "" {
		like := "%" + strings.ToLower(q) + "%"
		clauses = append(clauses, "(LOWER(show_name) LIKE ? OR LOWER(release_title) LIKE ? OR LOWER(torrent_hash) LIKE ? OR LOWER(indexer) LIKE ? OR LOWER(details) LIKE ?)")
		args = append(args, like, like, like, like, like)
	}

	if len(clauses) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

func (r *HistoryRepository) List(filter model.ListFilter) ([]model.ActivityEvent, error) {
	where, args := buildFilterWhere(filter)
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	query := "SELECT * FROM activity_events" + where + " ORDER BY last_occurred_at DESC, id DESC LIMIT ? OFFSET ?"
	args = append(args, limit, offset)

	var events []model.ActivityEvent
	if err := r.db.Select(&events, query, args...); err != nil {
		return nil, err
	}
	if events == nil {
		events = []model.ActivityEvent{}
	}
	return events, nil
}

func (r *HistoryRepository) Count(filter model.ListFilter) (int, error) {
	where, args := buildFilterWhere(filter)
	query := "SELECT COUNT(*) FROM activity_events" + where

	var total int
	if err := r.db.Get(&total, query, args...); err != nil {
		return 0, err
	}
	return total, nil
}

func (r *HistoryRepository) ListDistinctShows() ([]model.ShowOption, error) {
	const query = `
		SELECT show_id, MAX(show_name) AS show_name
		FROM activity_events
		WHERE show_id > 0 AND show_name != ''
		GROUP BY show_id
		ORDER BY LOWER(MAX(show_name)) ASC
	`
	var shows []model.ShowOption
	if err := r.db.Select(&shows, query); err != nil {
		return nil, err
	}
	if shows == nil {
		shows = []model.ShowOption{}
	}
	return shows, nil
}

func (r *HistoryRepository) PruneOlderThan(cutoffUnix int64) (int64, error) {
	const query = `DELETE FROM activity_events WHERE last_occurred_at < ?`
	res, err := r.db.Exec(query, cutoffUnix)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (r *HistoryRepository) PruneExceedingLimit(maxRows int) (int64, error) {
	if maxRows <= 0 {
		return 0, nil
	}
	const query = `
		DELETE FROM activity_events
		WHERE id NOT IN (
			SELECT id FROM activity_events
			ORDER BY last_occurred_at DESC, id DESC
			LIMIT ?
		)
	`
	res, err := r.db.Exec(query, maxRows)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
