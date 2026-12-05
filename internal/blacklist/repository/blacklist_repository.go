package repository

import (
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/internal/blacklist/model"
	"github.com/jusoaresg/gorgon/utils"
)

type BlacklistRepositoryInterface interface {
	Create(entry model.ReleaseBlacklist) (int64, error)
	ListActiveByShowID(showID int64, now int64) ([]model.ReleaseBlacklist, error)
	ListAll(filter model.BlacklistFilter, now int64) ([]model.BlacklistEntryView, error)
	DeleteByID(id int64) error
	DeleteByHashOrTitle(showID int64, infoHash, releaseTitle string) error
	DeleteExpired(now int64) (int64, error)
	DeleteByShowID(showID int64) (int64, error)
}

type BlacklistRepository struct {
	db *sqlx.DB
}

func NewBlacklistRepository(db *sqlx.DB) *BlacklistRepository {
	return &BlacklistRepository{
		db: db,
	}
}

func (r *BlacklistRepository) Create(entry model.ReleaseBlacklist) (int64, error) {
	if entry.CreatedAt == 0 {
		entry.CreatedAt = time.Now().Unix()
	}
	entry.InfoHash = strings.TrimSpace(entry.InfoHash)
	entry.ReleaseTitle = strings.TrimSpace(entry.ReleaseTitle)

	query := `
	INSERT INTO release_blacklist (
		show_id,
		episode_id,
		info_hash,
		release_title,
		indexer,
		reason,
		created_at,
		expires_at
	)
	VALUES (
		:show_id,
		:episode_id,
		:info_hash,
		:release_title,
		:indexer,
		:reason,
		:created_at,
		:expires_at
	)
	`
	result, err := r.db.NamedExec(query, entry)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

func (r *BlacklistRepository) ListActiveByShowID(showID int64, now int64) ([]model.ReleaseBlacklist, error) {
	var entries []model.ReleaseBlacklist
	query := `
	SELECT * FROM release_blacklist
	WHERE show_id = ?
	  AND (expires_at IS NULL OR expires_at = 0 OR expires_at > ?)
	ORDER BY created_at DESC
	`
	if err := r.db.Select(&entries, query, showID, now); err != nil {
		return nil, err
	}
	return entries, nil
}

func (r *BlacklistRepository) DeleteByID(id int64) error {
	_, err := r.db.Exec("DELETE FROM release_blacklist WHERE id = ?", id)
	return err
}

func (r *BlacklistRepository) DeleteByHashOrTitle(showID int64, infoHash, releaseTitle string) error {
	hash := strings.TrimSpace(infoHash)
	title := strings.TrimSpace(releaseTitle)

	if hash != "" {
		if _, err := r.db.Exec(
			"DELETE FROM release_blacklist WHERE show_id = ? AND info_hash != '' AND info_hash = ? COLLATE NOCASE",
			showID,
			hash,
		); err != nil {
			return err
		}
	}

	if title != "" {
		normTarget := utils.NormalizeTitle(title)
		entries, err := r.ListActiveByShowID(showID, 0)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.ReleaseTitle != "" && utils.NormalizeTitle(e.ReleaseTitle) == normTarget {
				_ = r.DeleteByID(e.ID)
			}
		}
	}

	return nil
}

func (r *BlacklistRepository) ListAll(filter model.BlacklistFilter, now int64) ([]model.BlacklistEntryView, error) {
	if now == 0 {
		now = time.Now().Unix()
	}

	var conditions []string
	var args []any

	if filter.ShowID > 0 {
		conditions = append(conditions, "rb.show_id = ?")
		args = append(args, filter.ShowID)
	}

	if !filter.IncludeExpired {
		conditions = append(conditions, "(rb.expires_at IS NULL OR rb.expires_at = 0 OR rb.expires_at > ?)")
		args = append(args, now)
	}

	if search := strings.TrimSpace(filter.Search); search != "" {
		like := "%" + search + "%"
		conditions = append(conditions, "(rb.release_title LIKE ? COLLATE NOCASE OR rb.info_hash LIKE ? COLLATE NOCASE OR rb.indexer LIKE ? COLLATE NOCASE OR rb.reason LIKE ? COLLATE NOCASE OR s.name LIKE ? COLLATE NOCASE)")
		args = append(args, like, like, like, like, like)
	}

	query := `
	SELECT
		rb.id,
		rb.show_id,
		s.name AS show_name,
		rb.episode_id,
		e.season AS episode_season,
		e.number AS episode_number,
		e.name AS episode_name,
		rb.info_hash,
		rb.release_title,
		rb.indexer,
		rb.reason,
		rb.created_at,
		rb.expires_at
	FROM release_blacklist rb
	JOIN shows s ON rb.show_id = s.id
	LEFT JOIN episodes e ON rb.episode_id = e.id
	`
	if len(conditions) > 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}
	query += " ORDER BY rb.created_at DESC, rb.id DESC"

	entries := []model.BlacklistEntryView{}
	if err := r.db.Select(&entries, query, args...); err != nil {
		return nil, err
	}
	return entries, nil
}

func (r *BlacklistRepository) DeleteExpired(now int64) (int64, error) {
	if now == 0 {
		now = time.Now().Unix()
	}
	res, err := r.db.Exec(
		"DELETE FROM release_blacklist WHERE expires_at IS NOT NULL AND expires_at > 0 AND expires_at <= ?",
		now,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (r *BlacklistRepository) DeleteByShowID(showID int64) (int64, error) {
	res, err := r.db.Exec("DELETE FROM release_blacklist WHERE show_id = ?", showID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

var _ BlacklistRepositoryInterface = (*BlacklistRepository)(nil)
