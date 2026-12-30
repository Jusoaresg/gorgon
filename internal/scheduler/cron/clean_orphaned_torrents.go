package cron

import (
	"context"
	"log/slog"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/external/qbittorrent/schema"
	qbittorrentService "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	downloadsService "github.com/jusoaresg/gorgon/internal/downloads/service"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	"github.com/jusoaresg/gorgon/internal/health"
	"github.com/jusoaresg/gorgon/pkg/concurrency"
	"github.com/jusoaresg/gorgon/pkg/schemas"
)

const (
	defaultOrphanCleanupInterval = 6 * time.Hour
	orphanCleanupCategory        = "gorgon"
)

type OrphanTorrentClient interface {
	CheckTorrentsWithCategory(filter, category string, response *[]schema.CheckTorrentResponse) error
	DeleteTorrents(hashes []string, deleteFile bool) error
}

// CleanOrphanedTorrentsOnce checks for orphaned gorgon-category torrents older than
// the configured threshold and deletes them (including files) when auto-cleanup is enabled.
func CleanOrphanedTorrentsOnce(
	db *sqlx.DB,
	cfg *schemas.ConfigFile,
	client OrphanTorrentClient,
	now time.Time,
	logger *slog.Logger,
) (int, error) {
	if cfg == nil || !cfg.AutoCleanOrphanedTorrents {
		return 0, nil
	}
	if logger == nil {
		logger = slog.Default()
	}

	ageHours := cfg.OrphanCleanupAgeHours
	if ageHours < 1 {
		ageHours = 1
	}

	var torrents []schema.CheckTorrentResponse
	if err := client.CheckTorrentsWithCategory("all", orphanCleanupCategory, &torrents); err != nil {
		return 0, err
	}

	svc := downloadsService.NewDownloadsService(db, logger)
	orphans, err := svc.FindOrphanedTorrents(torrents, time.Duration(ageHours)*time.Hour, now)
	if err != nil {
		return 0, err
	}
	if len(orphans) == 0 {
		return 0, nil
	}

	hashes := make([]string, 0, len(orphans))
	for _, orphan := range orphans {
		hashes = append(hashes, orphan.Hash)
	}

	// An episode may have picked one of these torrents since the list was read.
	unlock := concurrency.LockTorrentsInClient(hashes...)
	defer unlock()
	torrentRepo := episodeTorrentRepository.NewEpisodeTorrentRepository(db)
	unused := hashes[:0]
	for _, hash := range hashes {
		users, err := torrentRepo.CountOtherEpisodesByHash(hash, 0)
		if err != nil {
			return 0, err
		}
		if users == 0 {
			unused = append(unused, hash)
		}
	}
	hashes = unused
	if len(hashes) == 0 {
		return 0, nil
	}

	if err := client.DeleteTorrents(hashes, true); err != nil {
		return 0, err
	}

	logger.Info("Cleaned orphaned torrents automatically",
		slog.Int("count", len(hashes)),
		slog.Int("min_age_hours", ageHours),
		slog.Any("hashes", hashes),
	)

	return len(hashes), nil
}

// StartOrphanCleanupCron periodically checks and deletes orphaned gorgon torrents
// when AutoCleanOrphanedTorrents is enabled in application settings.
func StartOrphanCleanupCron(ctx context.Context, db *sqlx.DB, interval time.Duration) {
	logger := config.GetLogger().WithGroup("cron").With("name", "OrphanCleanupCron")
	if interval <= 0 {
		interval = defaultOrphanCleanupInterval
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	runNow := health.ListenRunNow(health.WorkerOrphanCleanup)
	defer health.StopRunNow(health.WorkerOrphanCleanup)

	for {
		manual := false
		select {
		case <-ctx.Done():
			logger.Info("orphan cleanup cron stopped")
			return
		case <-ticker.C:
		case <-runNow:
			manual = true
		}

		cfg, err := config.LoadConfig()
		if err != nil {
			logger.Warn("failed to load config for orphan cleanup", slog.String("error", err.Error()))
			if manual {
				health.RecordWorkerRun(health.WorkerOrphanCleanup, "error", err.Error())
			}
			continue
		}
		// Deleting torrents and files stays opt-in, even for a manual run.
		if !cfg.AutoCleanOrphanedTorrents {
			if manual {
				health.RecordWorkerRun(health.WorkerOrphanCleanup, "ok", "Skipped: auto clean is disabled in qBittorrent settings")
			}
			continue
		}

		qbit, err := qbittorrentService.NewQBittorrentService(logger)
		if err != nil {
			logger.Warn("qbittorrent not available for orphan cleanup", slog.String("error", err.Error()))
			if manual {
				health.RecordWorkerRun(health.WorkerOrphanCleanup, "error", err.Error())
			}
			continue
		}

		if _, err := CleanOrphanedTorrentsOnce(db, cfg, qbit, time.Now(), logger); err != nil {
			logger.Error("failed to clean orphaned torrents", slog.String("error", err.Error()))
			health.RecordWorkerRun(health.WorkerOrphanCleanup, "error", err.Error())
		} else {
			health.RecordWorkerRun(health.WorkerOrphanCleanup, "ok", "")
		}
	}
}
