package workers

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	"github.com/jusoaresg/gorgon/internal/episode/repository"
	"github.com/jusoaresg/gorgon/internal/health"
)

const defaultVerifyInterval = 30 * time.Second

func VerifySnatchedDownloadsWorker(ctx context.Context, workerCount int, torrents *TorrentClient, interval time.Duration) {
	logger := config.GetLogger().WithGroup("worker").With("name", health.WorkerVerifySnatched)
	episodeRepo := repository.NewEpisodeRepository(config.GetSQLite())
	if interval <= 0 {
		interval = defaultVerifyInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	runNow := health.ListenRunNow(health.WorkerVerifySnatched)
	defer health.StopRunNow(health.WorkerVerifySnatched)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-runNow:
		}

		client, err := torrents.connect(ctx)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errTorrentNotConfigured) {
			health.RecordWorkerRun(health.WorkerVerifySnatched, "pending", "Set up qBittorrent to check downloads.")
			continue
		}
		if err != nil {
			logger.Error("Failed to connect to qBittorrent", slog.Any("error", err))
			health.RecordWorkerRun(health.WorkerVerifySnatched, "error", torrentProblem(err))
			continue
		}

		episodes, err := episodeRepo.ListByTracking(model.TrackingSnatched)
		if err == nil {
			err = runBatch(ctx, workerCount, episodes, func(queue <-chan model.Episode) error {
				return processSnatchedDownloadsWorker(ctx, queue, client)
			})
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			logger.Error("Failed to verify downloads", slog.Any("error", err))
			health.RecordWorkerRun(health.WorkerVerifySnatched, "error", "Could not check all downloads.")
			continue
		}
		health.RecordWorkerRun(health.WorkerVerifySnatched, "ok", "")
	}
}
