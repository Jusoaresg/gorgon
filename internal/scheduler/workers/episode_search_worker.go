package workers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	"github.com/jusoaresg/gorgon/internal/episode/repository"
	"github.com/jusoaresg/gorgon/internal/logging"
)

const episodeSearchInterval = 15 * time.Minute

func StartEpisodeSearchWorker(ctx context.Context, workerCount int, torrents *TorrentClient) {
	logger := config.GetLogger().WithGroup("worker").With("name", "episodeSync")
	ticker := time.NewTicker(episodeSearchInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		runEpisodeSearch(ctx, workerCount, torrents, logger.With(slog.String("trace_id", logging.NewTraceID("backfill"))))
	}
}

func runEpisodeSearch(ctx context.Context, workerCount int, torrents *TorrentClient, logger *slog.Logger) {
	err := searchWantedEpisodes(ctx, workerCount, torrents)
	switch {
	case err == nil, ctx.Err() != nil:
	case errors.Is(err, errProwlarrNotConfigured), errors.Is(err, errTorrentNotConfigured):
		logger.Debug("Skipping backfill search", slog.Any("error", err))
	default:
		logger.Error("Backfill search failed", slog.Any("error", err))
	}
}

// searchWantedEpisodes runs one cycle with the settings saved at that moment.
func searchWantedEpisodes(ctx context.Context, workerCount int, torrents *TorrentClient) error {
	episodes := fetchEpisodeSearchWantedEpisodes()
	if len(episodes) == 0 {
		return nil
	}
	search, err := currentProwlarr()
	if err != nil {
		return err
	}
	if _, err := torrents.connect(ctx); err != nil {
		return err
	}
	if err := checkProwlarr(ctx, search); err != nil {
		return fmt.Errorf("could not connect to Prowlarr: %w", err)
	}
	return runBatch(ctx, workerCount, episodes, func(queue <-chan model.Episode) error {
		return processEpisodesWorker(ctx, queue)
	})
}

const (
	backfillRecentThreshold = 48 * 3600 // 48 hours
	backfillRecentCooldown  = 30 * 60   // 30 minutes cooldown for recent episodes
	backfillOldCooldown     = 6 * 3600  // 6 hours cooldown for older backlog episodes
	backfillBatchLimit      = 25        // max episodes searched per cycle
)

func fetchEpisodeSearchWantedEpisodes() []model.Episode {
	logger := config.GetLogger().WithGroup("worker").With("name", "episodeSync")
	db := config.GetSQLite()

	episodeRepo := repository.NewEpisodeRepository(db)

	episodes, err := episodeRepo.ListBackfillCandidates(
		time.Now().Unix(),
		backfillRecentThreshold,
		backfillRecentCooldown,
		backfillOldCooldown,
		backfillBatchLimit,
	)
	if err != nil {
		logger.Error("Failed to list backfill candidates", slog.String("error", err.Error()))
		return nil
	}

	return episodes
}
