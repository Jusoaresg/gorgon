package workers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/external/prowlarr/schema"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	"github.com/jusoaresg/gorgon/internal/episode/repository"
	"github.com/jusoaresg/gorgon/internal/health"
	"github.com/jusoaresg/gorgon/internal/logging"
)

const (
	rssFetchLimit   = 100
	rssPollInterval = 3 * time.Minute
	rssSeenCacheTTL = 6 * time.Hour
)

type EpisodeJob struct {
	Episode   model.Episode
	Responses []schema.SearchResponse
}

func releaseIdentifier(r schema.SearchResponse) string {
	if r.InfoHash != "" {
		return r.InfoHash
	}
	if r.Guid != "" {
		return r.Guid
	}
	return r.Title
}

func StartRssEpisodeFetcherWorker(ctx context.Context, workerCount int, torrents *TorrentClient) {
	logger := config.GetLogger().WithGroup("worker").With("name", "StartRssFeedWorker")
	processor := NewRssReleaseProcessor(config.GetSQLite())
	seen := make(map[string]time.Time)

	ticker := time.NewTicker(rssPollInterval)
	defer ticker.Stop()
	runNow := health.ListenRunNow(health.WorkerRSSFeed)
	defer health.StopRunNow(health.WorkerRSSFeed)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-runNow:
		}

		cycleLogger := logger.With(slog.String("trace_id", logging.NewTraceID("rss")))
		detail, err := processor.poll(ctx, workerCount, torrents, seen, cycleLogger)
		if ctx.Err() != nil {
			return
		}
		switch {
		case errors.Is(err, errProwlarrNotConfigured), errors.Is(err, errTorrentNotConfigured):
			health.RecordWorkerRun(health.WorkerRSSFeed, "pending", detail)
		case err != nil:
			cycleLogger.Error(detail, slog.Any("error", err))
			health.RecordWorkerRun(health.WorkerRSSFeed, "error", detail)
		default:
			health.RecordWorkerRun(health.WorkerRSSFeed, "ok", detail)
		}
	}
}

func (rss *RssReleaseProcessor) poll(ctx context.Context, workerCount int, torrents *TorrentClient, seen map[string]time.Time, logger *slog.Logger) (string, error) {
	search, err := currentProwlarr()
	if err != nil {
		return "Set up Prowlarr to search for episodes.", err
	}
	episodes, err := repository.NewEpisodeRepository(rss.db).ListReleasedByTracking(
		model.TrackingWanted, model.TrackingMissing, model.TrackingSnatched, model.TrackingDownloaded,
	)
	if err != nil {
		return "Could not read the episode list.", err
	}
	if len(episodes) == 0 {
		if err := checkProwlarr(ctx, search); err != nil {
			return "Could not connect to Prowlarr.", err
		}
		return "No eligible episodes", nil
	}

	// Let the current server select its enabled indexers. Cached indexer IDs
	// from another server may point at entirely different feeds.
	var releases []schema.SearchResponse
	if err := search.FetchRssFeed(rssFetchLimit, &releases); err != nil {
		return "Could not get releases from Prowlarr. Check the address and API key.", err
	}
	detail := fmt.Sprintf("%d releases checked", len(releases))
	now := time.Now()
	for k, ts := range seen {
		if now.Sub(ts) > rssSeenCacheTTL {
			delete(seen, k)
		}
	}
	matched, matchErr := rss.MatchReleasesToEpisodes(episodes, releases)
	if matchErr != nil {
		detail = "Could not match releases for all shows."
	}
	var pending []EpisodeJob
	for _, job := range matched {
		var unseen []schema.SearchResponse
		for _, r := range job.Responses {
			if _, ok := seen[releaseKey(job.Episode, r)]; !ok {
				unseen = append(unseen, r)
			}
		}
		if len(unseen) > 0 {
			job.Responses = unseen
			pending = append(pending, job)
		}
	}
	if len(pending) == 0 {
		return detail, matchErr
	}
	if _, err := torrents.connect(ctx); err != nil {
		problem := torrentProblem(err)
		if errors.Is(err, errTorrentNotConfigured) {
			problem = "Set up qBittorrent to download new episodes."
		}
		if matchErr != nil {
			// Reported as an error even when qBittorrent is only missing its settings.
			return detail + " " + problem, fmt.Errorf("%w (qBittorrent: %v)", matchErr, err)
		}
		return problem, err
	}

	var seenMu sync.Mutex
	err = runBatch(ctx, workerCount, pending, func(queue <-chan EpisodeJob) error {
		return processQueue(ctx, queue, logger, func(job EpisodeJob) model.Episode { return job.Episode }, func(job EpisodeJob) error {
			if err := rss.RssProcessRelease(job.Episode, job.Responses); err != nil {
				return err
			}
			seenMu.Lock()
			for _, r := range job.Responses {
				seen[releaseKey(job.Episode, r)] = time.Now()
			}
			seenMu.Unlock()
			return nil
		})
	})
	if err != nil {
		return "Could not process all releases.", errors.Join(matchErr, err)
	}
	return detail, matchErr
}

func releaseKey(ep model.Episode, r schema.SearchResponse) string {
	return fmt.Sprintf("%d:%s:%s", ep.ID, ep.Tracking, releaseIdentifier(r))
}
