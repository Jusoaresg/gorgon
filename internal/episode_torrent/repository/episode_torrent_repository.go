package repository

import (
	"errors"

	"github.com/jusoaresg/gorgon/internal/episode_torrent/model"

	"github.com/jmoiron/sqlx"
)

type EpisodeTorrentRepository struct {
	db *sqlx.DB
}

func NewEpisodeTorrentRepository(db *sqlx.DB) *EpisodeTorrentRepository {
	return &EpisodeTorrentRepository{
		db: db,
	}
}

func (s *EpisodeTorrentRepository) Upsert(t model.EpisodeTorrent) (int64, error) {
	query := `
	INSERT INTO episode_torrents (
		episode_id,
		hash,
		title,
		indexer,
		info_url,
		publish_date,
		score,
		created_at,
		is_manual,
		is_batch,
		previous_hash,
		previous_title,
		previous_indexer,
		previous_info_url,
		previous_publish_date,
		previous_score,
		previous_is_manual
	)
	VALUES (
		:episode_id,
		:hash,
		:title,
		:indexer,
		:info_url,
		:publish_date,
		:score,
		:created_at,
		:is_manual,
		:is_batch,
		:previous_hash,
		:previous_title,
		:previous_indexer,
		:previous_info_url,
		:previous_publish_date,
		:previous_score,
		:previous_is_manual
	)
	ON CONFLICT(episode_id) DO UPDATE SET
		previous_hash = CASE
			WHEN :previous_hash != '' THEN :previous_hash
			ELSE episode_torrents.previous_hash
		END,
		previous_title = CASE
			WHEN :previous_hash != '' THEN :previous_title
			ELSE episode_torrents.previous_title
		END,
		previous_indexer = CASE
			WHEN :previous_hash != '' THEN :previous_indexer
			ELSE episode_torrents.previous_indexer
		END,
		previous_info_url = CASE
			WHEN :previous_hash != '' THEN :previous_info_url
			ELSE episode_torrents.previous_info_url
		END,
		previous_publish_date = CASE
			WHEN :previous_hash != '' THEN :previous_publish_date
			ELSE episode_torrents.previous_publish_date
		END,
		previous_score = CASE
			WHEN :previous_hash != '' THEN :previous_score
			ELSE episode_torrents.previous_score
		END,
		previous_is_manual = CASE
			WHEN :previous_hash != '' THEN :previous_is_manual
			ELSE episode_torrents.previous_is_manual
		END,
		hash = :hash,
		title = :title,
		indexer = :indexer,
		info_url = :info_url,
		publish_date = :publish_date,
		score = :score,
		created_at = :created_at,
		stalled_since = 0,
		last_amount_left = -1,
		is_manual = :is_manual,
		is_batch = :is_batch
	`
	if _, err := s.db.NamedExec(query, t); err != nil {
		return 0, err
	}

	var id int64
	if err := s.db.Get(&id, "SELECT id FROM episode_torrents WHERE episode_id = ? LIMIT 1", t.EpisodeId); err != nil {
		return 0, err
	}

	return id, nil
}

func (s *EpisodeTorrentRepository) UpsertTx(tx *sqlx.Tx, t model.EpisodeTorrent) (int64, error) {
	query := `
	INSERT INTO episode_torrents (
		episode_id,
		hash,
		title,
		indexer,
		info_url,
		publish_date,
		score,
		created_at,
		is_manual,
		is_batch,
		previous_hash,
		previous_title,
		previous_indexer,
		previous_info_url,
		previous_publish_date,
		previous_score,
		previous_is_manual
	)
	VALUES (
		:episode_id,
		:hash,
		:title,
		:indexer,
		:info_url,
		:publish_date,
		:score,
		:created_at,
		:is_manual,
		:is_batch,
		:previous_hash,
		:previous_title,
		:previous_indexer,
		:previous_info_url,
		:previous_publish_date,
		:previous_score,
		:previous_is_manual
	)
	ON CONFLICT(episode_id) DO UPDATE SET
		previous_hash = CASE
			WHEN :previous_hash != '' THEN :previous_hash
			ELSE episode_torrents.previous_hash
		END,
		previous_title = CASE
			WHEN :previous_hash != '' THEN :previous_title
			ELSE episode_torrents.previous_title
		END,
		previous_indexer = CASE
			WHEN :previous_hash != '' THEN :previous_indexer
			ELSE episode_torrents.previous_indexer
		END,
		previous_info_url = CASE
			WHEN :previous_hash != '' THEN :previous_info_url
			ELSE episode_torrents.previous_info_url
		END,
		previous_publish_date = CASE
			WHEN :previous_hash != '' THEN :previous_publish_date
			ELSE episode_torrents.previous_publish_date
		END,
		previous_score = CASE
			WHEN :previous_hash != '' THEN :previous_score
			ELSE episode_torrents.previous_score
		END,
		previous_is_manual = CASE
			WHEN :previous_hash != '' THEN :previous_is_manual
			ELSE episode_torrents.previous_is_manual
		END,
		hash = :hash,
		title = :title,
		indexer = :indexer,
		info_url = :info_url,
		publish_date = :publish_date,
		score = :score,
		created_at = :created_at,
		stalled_since = 0,
		last_amount_left = -1,
		is_manual = :is_manual,
		is_batch = :is_batch
	`
	if _, err := tx.NamedExec(query, t); err != nil {
		return 0, err
	}

	var id int64
	if err := tx.Get(&id, "SELECT id FROM episode_torrents WHERE episode_id = ? LIMIT 1", t.EpisodeId); err != nil {
		return 0, err
	}

	return id, nil
}

func (s *EpisodeTorrentRepository) GetByEpisodeID(episodeID int64) (model.EpisodeTorrent, error) {
	var t model.EpisodeTorrent
	if err := s.db.Get(&t, "SELECT * FROM episode_torrents WHERE episode_id = ? LIMIT 1", episodeID); err != nil {
		return model.EpisodeTorrent{}, err
	}
	return t, nil
}

func (s *EpisodeTorrentRepository) GetByHash(hash string) (model.EpisodeTorrent, error) {
	var t model.EpisodeTorrent
	if err := s.db.Get(&t, "SELECT * FROM episode_torrents WHERE hash = ? COLLATE NOCASE LIMIT 1", hash); err != nil {
		return model.EpisodeTorrent{}, err
	}
	return t, nil
}

func (s *EpisodeTorrentRepository) ListByHash(hash string) ([]model.EpisodeTorrent, error) {
	var torrents []model.EpisodeTorrent
	if err := s.db.Select(&torrents, "SELECT * FROM episode_torrents WHERE hash = ? COLLATE NOCASE ORDER BY episode_id ASC", hash); err != nil {
		return []model.EpisodeTorrent{}, err
	}
	return torrents, nil
}

func (s *EpisodeTorrentRepository) CountOtherEpisodesByHash(hash string, excludeEpisodeID int64) (int, error) {
	var count int
	err := s.db.Get(
		&count,
		`SELECT COUNT(*) FROM episode_torrents
		 WHERE episode_id != ?
		   AND (hash = ? COLLATE NOCASE OR (previous_hash != '' AND previous_hash = ? COLLATE NOCASE))`,
		excludeEpisodeID,
		hash,
		hash,
	)
	if err != nil {
		return 0, err
	}
	return count, nil
}

func (s *EpisodeTorrentRepository) ListByEpisodeIDs(episodeIDs []int64) ([]model.EpisodeTorrent, error) {
	if len(episodeIDs) == 0 {
		return []model.EpisodeTorrent{}, nil
	}

	query, args, err := sqlx.In("SELECT * FROM episode_torrents WHERE episode_id IN (?)", episodeIDs)
	if err != nil {
		return []model.EpisodeTorrent{}, err
	}

	query = s.db.Rebind(query)

	var torrents []model.EpisodeTorrent
	if err := s.db.Select(&torrents, query, args...); err != nil {
		return []model.EpisodeTorrent{}, err
	}

	return torrents, nil
}

func (s *EpisodeTorrentRepository) ClearPreviousHash(episodeID int64) error {
	return s.ClearPrevious(episodeID)
}

func (s *EpisodeTorrentRepository) UpdateStallState(episodeID int64, stalledSince, lastAmountLeft int64) error {
	_, err := s.db.Exec(
		"UPDATE episode_torrents SET stalled_since = ?, last_amount_left = ? WHERE episode_id = ?",
		stalledSince,
		lastAmountLeft,
		episodeID,
	)
	return err
}

func (s *EpisodeTorrentRepository) ClearPreviousTx(tx *sqlx.Tx, episodeID int64) error {
	_, err := tx.Exec(`
		UPDATE episode_torrents
		SET previous_hash = '',
		    previous_title = '',
		    previous_indexer = '',
		    previous_info_url = '',
		    previous_publish_date = '',
		    previous_score = 0,
		    previous_is_manual = 0
		WHERE episode_id = ?
	`, episodeID)
	return err
}

func (s *EpisodeTorrentRepository) ClearPrevious(episodeID int64) error {
	_, err := s.db.Exec(`
		UPDATE episode_torrents
		SET previous_hash = '',
		    previous_title = '',
		    previous_indexer = '',
		    previous_info_url = '',
		    previous_publish_date = '',
		    previous_score = 0,
		    previous_is_manual = 0
		WHERE episode_id = ?
	`, episodeID)
	return err
}

func (s *EpisodeTorrentRepository) RestorePrevious(episodeID int64) (model.EpisodeTorrent, error) {
	_, err := s.db.Exec(`
		UPDATE episode_torrents
		SET hash = previous_hash,
		    title = previous_title,
		    indexer = previous_indexer,
		    info_url = previous_info_url,
		    publish_date = previous_publish_date,
		    score = previous_score,
		    stalled_since = 0,
		    last_amount_left = -1,
		    is_manual = previous_is_manual,
		    is_batch = 0,
		    previous_hash = '',
		    previous_title = '',
		    previous_indexer = '',
		    previous_info_url = '',
		    previous_publish_date = '',
		    previous_score = 0,
		    previous_is_manual = 0
		WHERE episode_id = ? AND previous_hash != ''
	`, episodeID)
	if err != nil {
		return model.EpisodeTorrent{}, err
	}
	return s.GetByEpisodeID(episodeID)
}

func (s *EpisodeTorrentRepository) DeleteByEpisodeID(episodeID int64) error {
	if _, err := s.db.Exec("DELETE FROM episode_torrents WHERE episode_id = ?", episodeID); err != nil {
		return err
	}
	return nil
}

func (s *EpisodeTorrentRepository) DeleteByEpisodeIDTx(tx *sqlx.Tx, episodeID int64) error {
	if _, err := tx.Exec("DELETE FROM episode_torrents WHERE episode_id = ?", episodeID); err != nil {
		return err
	}
	return nil
}

func (s *EpisodeTorrentRepository) DeleteByEpisodeIDs(episodeIDs ...int64) error {
	if len(episodeIDs) <= 0 {
		return nil
	}

	query, args, err := sqlx.In("DELETE FROM episode_torrents WHERE episode_id IN (?)", episodeIDs)
	if err != nil {
		return err
	}

	query = s.db.Rebind(query)

	if _, err := s.db.Exec(query, args...); err != nil {
		return err
	}

	return nil
}

var ErrEpisodeTorrentNotFound = errors.New("episode torrent not found")

var _ EpisodeTorrentRepositoryInterface = (*EpisodeTorrentRepository)(nil)

type EpisodeTorrentRepositoryInterface interface {
	Upsert(t model.EpisodeTorrent) (int64, error)
	UpsertTx(tx *sqlx.Tx, t model.EpisodeTorrent) (int64, error)
	ClearPreviousHash(episodeID int64) error
	UpdateStallState(episodeID int64, stalledSince, lastAmountLeft int64) error
	ClearPrevious(episodeID int64) error
	ClearPreviousTx(tx *sqlx.Tx, episodeID int64) error
	RestorePrevious(episodeID int64) (model.EpisodeTorrent, error)
	GetByEpisodeID(episodeID int64) (model.EpisodeTorrent, error)
	GetByHash(hash string) (model.EpisodeTorrent, error)
	ListByHash(hash string) ([]model.EpisodeTorrent, error)
	CountOtherEpisodesByHash(hash string, excludeEpisodeID int64) (int, error)
	ListByEpisodeIDs(episodeIDs []int64) ([]model.EpisodeTorrent, error)
	DeleteByEpisodeID(episodeID int64) error
	DeleteByEpisodeIDTx(tx *sqlx.Tx, episodeID int64) error
	DeleteByEpisodeIDs(episodeIDs ...int64) error
}
