package workers

import (
	"context"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	"github.com/jusoaresg/gorgon/internal/scheduler/jobs"
)

func processEpisodesWorker(ctx context.Context, episodesChan <-chan model.Episode) error {
	logger := config.GetLogger().WithGroup("worker").With("name", "processEpisodeWorker")
	return processQueue(ctx, episodesChan, logger, sameEpisode, func(ep model.Episode) error {
		return jobs.ProcessBackfillSingleEpisode(&ep)
	})
}
