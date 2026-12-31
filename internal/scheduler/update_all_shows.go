package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/external/tvmaze/service"
	"github.com/jusoaresg/gorgon/internal/scheduler/cron"
	showHandler "github.com/jusoaresg/gorgon/internal/show/api"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	showManager "github.com/jusoaresg/gorgon/internal/show/service"
)

// maxUpdateOutages is how many shows in a row may fail because TVMaze is down before the
// update stops. It runs again soon, so there is no point in waiting for every show.
const maxUpdateOutages = 3

func UpdateAllShows() error {
	return UpdateAllShowsWithContext(context.Background(), config.GetSQLite())
}

func UpdateAllShowsWithContext(ctx context.Context, db *sqlx.DB) error {
	logger := config.GetLogger().WithGroup("scheduler").With("name", "UpdateAllShows")
	return updateAllShows(ctx, db, service.NewTvMazeSearchService(logger), logger)
}

// updatesPeriod picks the TVMaze change list that covers everything since the last update,
// with a day of margin. Empty means the full list.
func updatesPeriod(lastUpdate, now time.Time) string {
	const day = 24 * time.Hour
	switch elapsed := now.Sub(lastUpdate); {
	case lastUpdate.IsZero() || elapsed > 27*day:
		return ""
	case elapsed > 6*day:
		return "month"
	default:
		return "week"
	}
}

// updateAllShows returns an error when some show could not be updated because of a problem
// that may go away. The last update time is only saved when that did not happen.
func updateAllShows(ctx context.Context, db *sqlx.DB, tvMazeService *service.TvMazeSearchService, logger *slog.Logger) error {
	if db == nil {
		return nil
	}

	tvMazeService = tvMazeService.WithContext(ctx)
	showRepo := showRepository.NewShowRepository(db)
	shows, err := showRepo.List()
	if err != nil {
		logger.Error("failed to list shows from repository", slog.String("error", err.Error()))
		return errors.New("Could not read the shows from the database")
	}

	startedAt := time.Now()
	lastUpdate, err := cron.GetLastShowsUpdateTime(db)
	if err != nil {
		logger.Warn("failed to get last shows update time, checking every show", slog.String("error", err.Error()))
	}

	updates, err := tvMazeService.SearchUpdates(updatesPeriod(lastUpdate, startedAt))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		logger.Error("failed to get updated shows from tvmaze", slog.String("error", err.Error()))
		return errors.New(service.UserMessage(err, "TVMaze sent an answer Gorgon could not read"))
	}

	showManagerService := showManager.NewShowManagerService(logger, db)
	updatedCount, failedCount, outages := 0, 0, 0
	for _, show := range shows {
		if err := ctx.Err(); err != nil {
			logger.Info("show updates stopped due to context cancellation")
			return err
		}

		updatedAt, changed := updates[strconv.FormatInt(show.TvMazeID, 10)]
		if show.Updated != 0 && (!changed || int64(show.Updated) >= updatedAt) {
			continue
		}

		logger.Info(
			"updating show",
			slog.Int64("show_id", show.ID),
			slog.Int64("tv_maze_id", show.TvMazeID),
			slog.String("title", show.Name),
		)

		_, err := showHandler.UpdateSingleShowInfo(showRepo, tvMazeService, showManagerService, logger, show.ID)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			updatedCount++
			outages = 0
		} else {
			logger.Error("failed to update show in batch, continuing to next show",
				slog.Int64("show_id", show.ID),
				slog.Int64("tv_maze_id", show.TvMazeID),
				slog.String("title", show.Name),
				slog.String("error", err.Error()),
			)
			switch {
			case service.IsUnavailable(err):
				failedCount++
				outages++
				if outages >= maxUpdateOutages {
					return errors.New(service.UnavailableMessage)
				}
			case errors.Is(err, service.ErrShowNotFound):
				// The show no longer exists on TVMaze, so trying again would never work.
			default:
				failedCount++
			}
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}

	logger.Info("finished updating shows", slog.Int("total_updated", updatedCount), slog.Int("total_failed", failedCount))
	if failedCount > 0 {
		return fmt.Errorf("%d show(s) could not be updated", failedCount)
	}
	return cron.SetLastShowsUpdateTime(ctx, db, startedAt)
}
