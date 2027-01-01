package cron

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/external/qbittorrent/schema"
	qbittorrentService "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeContentRepository "github.com/jusoaresg/gorgon/internal/episode_content/repository"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/utils"
)

const (
	defaultSeedCleanupInterval = 30 * time.Minute
	seedCleanupCategory        = "gorgon"
)

type SeedCleanupTorrentClient interface {
	CheckTorrentsWithCategory(filter, category string, response *[]schema.CheckTorrentResponse) error
	DeleteTorrents(hashes []string, deleteFile bool) error
}

type trackedSeedEpisodeRow struct {
	EpisodeID    int64  `db:"episode_id"`
	Hash         string `db:"hash"`
	PreviousHash string `db:"previous_hash"`
	Tracking     string `db:"tracking"`
}

func normalizeSeedHash(hash string) string {
	return strings.ToLower(strings.TrimSpace(hash))
}

func episodeMayNeedSource(contentRepo episodeContentRepository.EpisodeContentRepository, episodeIDs []int64) bool {
	for _, epID := range episodeIDs {
		contents, err := contentRepo.ListByEpisodeId(epID)
		if err != nil || len(contents) == 0 {
			// Without a file record we cannot verify a library copy.
			return true
		}
		for _, c := range contents {
			// The folder may have moved before the database path was updated.
			// A missing path cannot prove the library has an independent copy.
			info, err := os.Lstat(c.FilePath)
			if err != nil || !info.Mode().IsRegular() {
				return true
			}
		}
	}
	return false
}

// CleanSeededTorrentsOnce checks completed gorgon-category torrents whose associated
// episodes are already DOWNLOADED (with no pending upgrade) and removes them from
// qBittorrent once the configured seed ratio or seed time limit is reached.
//
// File deletion safety:
//   - In hardlink mode keep downloads if any registered library file is a
//     symlink, is missing or cannot be checked.
//   - When LinkMode is "symlink" (or empty/other), deleteFiles is ALWAYS false so
//     source files referenced by symlinks in /shows are never deleted.
func CleanSeededTorrentsOnce(
	db *sqlx.DB,
	cfg *schemas.ConfigFile,
	client SeedCleanupTorrentClient,
	logger *slog.Logger,
) (int, error) {
	if cfg == nil || !cfg.AutoRemoveSeededTorrents {
		return 0, nil
	}
	if cfg.SeedRatioLimit <= 0 && cfg.SeedTimeMinutes <= 0 {
		return 0, nil
	}
	if logger == nil {
		logger = slog.Default()
	}

	var torrents []schema.CheckTorrentResponse
	if err := client.CheckTorrentsWithCategory("completed", seedCleanupCategory, &torrents); err != nil {
		return 0, err
	}
	if len(torrents) == 0 {
		return 0, nil
	}

	var rows []trackedSeedEpisodeRow
	if err := db.Select(&rows, `
		SELECT
			et.episode_id,
			et.hash,
			et.previous_hash,
			e.tracking
		FROM episode_torrents et
		INNER JOIN episodes e ON e.id = et.episode_id
		WHERE et.hash != '' OR et.previous_hash != ''
	`); err != nil {
		return 0, err
	}

	pendingPrevHashes := make(map[string]bool)
	episodesByHash := make(map[string][]trackedSeedEpisodeRow)
	for _, row := range rows {
		if prev := normalizeSeedHash(row.PreviousHash); prev != "" {
			pendingPrevHashes[prev] = true
		}
		if h := normalizeSeedHash(row.Hash); h != "" {
			episodesByHash[h] = append(episodesByHash[h], row)
		}
	}

	contentRepo := episodeContentRepository.NewEpisodeContentRepository(db)
	minSeedSeconds := int64(cfg.SeedTimeMinutes) * 60
	hardlinkMode := cfg.LinkMode == utils.LinkModeHardlink

	var deleteWithFilesHashes []string
	var deleteKeepFilesHashes []string
	seen := make(map[string]bool)

	for _, t := range torrents {
		if !strings.EqualFold(strings.TrimSpace(t.Category), seedCleanupCategory) {
			continue
		}
		if t.Progress < 1.0 {
			continue
		}

		hash := normalizeSeedHash(t.Hash)
		if hash == "" || seen[hash] {
			continue
		}
		if pendingPrevHashes[hash] {
			continue
		}

		linked := episodesByHash[hash]
		if len(linked) == 0 {
			continue
		}

		allDownloadedAndSettled := true
		episodeIDs := make([]int64, 0, len(linked))
		for _, row := range linked {
			if row.Tracking != episodeModel.TrackingDownloaded || strings.TrimSpace(row.PreviousHash) != "" {
				allDownloadedAndSettled = false
				break
			}
			episodeIDs = append(episodeIDs, row.EpisodeID)
		}
		if !allDownloadedAndSettled {
			continue
		}

		ratioMet := cfg.SeedRatioLimit > 0 && t.Ratio >= cfg.SeedRatioLimit
		timeMet := minSeedSeconds > 0 && t.SeedingTime >= minSeedSeconds
		if !ratioMet && !timeMet {
			continue
		}

		seen[hash] = true

		if hardlinkMode {
			if episodeMayNeedSource(contentRepo, episodeIDs) {
				logger.Warn("Keeping source files because a library copy could not be verified",
					slog.String("hash", hash),
					slog.String("name", t.Name),
					slog.Float64("ratio", t.Ratio),
					slog.Int64("seeding_time_seconds", t.SeedingTime),
				)
				deleteKeepFilesHashes = append(deleteKeepFilesHashes, hash)
			} else {
				deleteWithFilesHashes = append(deleteWithFilesHashes, hash)
			}
		} else {
			deleteKeepFilesHashes = append(deleteKeepFilesHashes, hash)
		}
	}

	removed := 0
	if len(deleteWithFilesHashes) > 0 {
		if err := client.DeleteTorrents(deleteWithFilesHashes, true); err != nil {
			return removed, err
		}
		removed += len(deleteWithFilesHashes)
		logger.Info("Removed seeded torrents and source files (hardlink mode)",
			slog.Int("count", len(deleteWithFilesHashes)),
			slog.Bool("delete_files", true),
			slog.String("link_mode", cfg.LinkMode),
			slog.Float64("seed_ratio_limit", cfg.SeedRatioLimit),
			slog.Int("seed_time_minutes", cfg.SeedTimeMinutes),
			slog.Any("hashes", deleteWithFilesHashes),
		)
	}

	if len(deleteKeepFilesHashes) > 0 {
		if err := client.DeleteTorrents(deleteKeepFilesHashes, false); err != nil {
			return removed, err
		}
		removed += len(deleteKeepFilesHashes)
		logger.Info("Removed seeded torrents from qBittorrent while preserving source files",
			slog.Int("count", len(deleteKeepFilesHashes)),
			slog.Bool("delete_files", false),
			slog.String("link_mode", cfg.LinkMode),
			slog.Float64("seed_ratio_limit", cfg.SeedRatioLimit),
			slog.Int("seed_time_minutes", cfg.SeedTimeMinutes),
			slog.Any("hashes", deleteKeepFilesHashes),
		)
	}

	return removed, nil
}

// StartSeedCleanupCron periodically checks completed gorgon torrents against
// configured seed ratio and seed time limits and removes eligible torrents.
func StartSeedCleanupCron(ctx context.Context, db *sqlx.DB, interval time.Duration) {
	logger := config.GetLogger().WithGroup("cron").With("name", "SeedCleanupCron")
	if interval <= 0 {
		interval = defaultSeedCleanupInterval
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			logger.Info("seed cleanup cron stopped")
			return
		case <-ticker.C:
			cfg, err := config.LoadConfig()
			if err != nil {
				logger.Warn("failed to load config for seed cleanup", slog.String("error", err.Error()))
				continue
			}
			if !cfg.AutoRemoveSeededTorrents || (cfg.SeedRatioLimit <= 0 && cfg.SeedTimeMinutes <= 0) {
				continue
			}

			qbit, err := qbittorrentService.NewQBittorrentService(logger)
			if err != nil {
				logger.Warn("qbittorrent not available for seed cleanup", slog.String("error", err.Error()))
				continue
			}

			if _, err := CleanSeededTorrentsOnce(db, cfg, qbit, logger); err != nil {
				logger.Error("failed to clean seeded torrents", slog.String("error", err.Error()))
			}
		}
	}
}
