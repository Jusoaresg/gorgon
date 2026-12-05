package workers

import (
	"context"
	"log/slog"
	"time"

	"github.com/jusoaresg/gorgon/config"
	prowlarr "github.com/jusoaresg/gorgon/external/prowlarr/service"
	qbittorrent "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	"github.com/jusoaresg/gorgon/internal/scheduler/jobs"
	"github.com/jusoaresg/gorgon/pkg/services"
)

func processEpisodesWorker(ctx context.Context, episodesChan <-chan model.Episode, prowlarrService *prowlarr.ProwlarrSearchService, qbittorrentService *qbittorrent.QBittorrentService) {
	logger := config.GetLogger().WithGroup("worker").With("name", "processEpisodeWorker")

	if prowlarrService != nil || qbittorrentService != nil {
		for {
			errs := services.CheckAllConnections(prowlarrService, qbittorrentService)
			if len(errs) > 0 {
				logger.Error("Failed to connect to one or more services", slog.Any("errors", errs))
				select {
				case <-ctx.Done():
					return
				case <-time.After(30 * time.Second):
					continue
				}
			}
			break
		}
	}

	episodeLogger := logger.WithGroup("episode")
	for {
		select {
		case <-ctx.Done():
			return
		case episode, ok := <-episodesChan:
			if !ok {
				return
			}
			func(ep model.Episode) {
				defer func() {
					if r := recover(); r != nil {
						episodeLogger.Error(
							"Recovered from panic processing backfill episode",
							slog.Int64("episodeID", ep.ID),
							slog.Any("panic", r),
						)
					}
				}()
				episodeLogger.Info("Start processing episode",
					slog.Int("episodeID", int(ep.ID)),
					slog.Int64("showID", ep.ShowID),
					slog.String("episodeName", ep.Name),
				)
				err := jobs.ProcessBackfillSingleEpisode(&ep, prowlarrService, qbittorrentService)
				if err != nil {
					episodeLogger.Error(
						"Error processing single episode",
						slog.Int("episodeID", int(ep.ID)),
						slog.Int64("showID", ep.ShowID),
						slog.String("episodeName", ep.Name),
						slog.String("error", err.Error()))
				} else {
					episodeLogger.Info("Finished processing episode",
						slog.Int("episodeID", int(ep.ID)),
						slog.Int64("showID", ep.ShowID),
						slog.String("episodeName", ep.Name),
					)
				}
			}(episode)
		}
	}
}
