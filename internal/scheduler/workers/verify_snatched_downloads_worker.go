package workers

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jusoaresg/gorgon/config"
	qbittorrent "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	"github.com/jusoaresg/gorgon/internal/episode/repository"
	"github.com/jusoaresg/gorgon/internal/health"
)

func VerifySnatchedDownloadsWorker(ctx context.Context, workerCount int, qbittorrentService *qbittorrent.QBittorrentService) {
	episodeChan := make(chan model.Episode, 100)
	var inFlight sync.Map
	var wg sync.WaitGroup

	for range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			processSnatchedDownloadsWorker(ctx, episodeChan, qbittorrentService, &inFlight)
		}()
	}

	ticker := time.NewTicker(time.Second * 30)
	defer func() {
		ticker.Stop()
		close(episodeChan)
		wg.Wait()
	}()

	runNow := health.ListenRunNow(health.WorkerVerifySnatched)
	defer health.StopRunNow(health.WorkerVerifySnatched)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-runNow:
		}

		episodes := fetchSnatchedEpisodes()
		health.RecordWorkerRun(health.WorkerVerifySnatched, "ok", "")
		if len(episodes) == 0 {
			continue
		}

		for _, ep := range episodes {
			if _, loaded := inFlight.LoadOrStore(ep.ID, struct{}{}); loaded {
				continue
			}
			select {
			case <-ctx.Done():
				inFlight.Delete(ep.ID)
				return
			case episodeChan <- ep:
			}
		}
	}
}

func fetchSnatchedEpisodes() []model.Episode {
	logger := config.GetLogger()
	episodeRepo := repository.NewEpisodeRepository(config.GetSQLite())

	//TODO: Put an limit of 100 here
	episodes, err := episodeRepo.ListByTracking(model.TrackingSnatched)
	if err != nil {
		logger.Error(
			"Error fetching snatched episodes",
			slog.Any("Episodes", episodes),
			slog.String("worker", "fetchSnatchedEpisodes"),
			slog.String("error", err.Error()))
		return nil
	}

	return episodes
}
