package workers

import (
	"context"

	"github.com/jusoaresg/gorgon/config"
	qbittorrent "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	"github.com/jusoaresg/gorgon/internal/scheduler/jobs"
)

func processSnatchedDownloadsWorker(ctx context.Context, episodesChan <-chan model.Episode, client *qbittorrent.QBittorrentService) error {
	logger := config.GetLogger().WithGroup("worker").With("name", "processSnatchedDownloadsWorker")
	return processQueue(ctx, episodesChan, logger, sameEpisode, func(ep model.Episode) error {
		return jobs.ProcessSingleSnatchedDownload(&ep, client)
	})
}
