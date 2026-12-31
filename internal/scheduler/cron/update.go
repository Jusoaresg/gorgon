package cron

import (
	"context"
	"log/slog"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/health"
)

const (
	DefaultShowsUpdateInterval = 6 * time.Hour
	// showsUpdateRetryInterval is the wait after a failed update, usually because TVMaze is down.
	showsUpdateRetryInterval = 30 * time.Minute
)

func StartDailyUpdate(ctx context.Context, callback func() error) {
	StartShowsUpdate(ctx, nil, DefaultShowsUpdateInterval, callback)
}

func StartShowsUpdate(ctx context.Context, db *sqlx.DB, interval time.Duration, callback func() error) {
	if interval <= 0 {
		interval = DefaultShowsUpdateInterval
	}
	logger := config.GetLogger().WithGroup("scheduler").With("name", "StartShowsUpdate")

	// run updates the shows and returns how long to wait for the next update.
	run := func() time.Duration {
		err := callback()
		if ctx.Err() != nil {
			return interval
		}
		if err != nil {
			next := min(interval, showsUpdateRetryInterval)
			health.RecordWorkerRun(health.WorkerTVMazeSync, "error", err.Error())
			logger.Warn("shows update failed, will try again", slog.String("error", err.Error()), slog.Duration("next_update_in", next))
			return next
		}
		health.RecordWorkerRun(health.WorkerTVMazeSync, "ok", "")
		logger.Info("shows update completed")
		return interval
	}

	lastUpdate, err := GetLastShowsUpdateTime(db)
	if err != nil {
		logger.Warn("failed to get last shows update time, proceeding with default behavior", slog.String("error", err.Error()))
	}

	var initialDelay time.Duration

	if lastUpdate.IsZero() || time.Since(lastUpdate) >= interval {
		logger.Info("running initial show update on startup")
		initialDelay = run()
	} else {
		elapsed := time.Since(lastUpdate)
		initialDelay = interval - elapsed
		logger.Info("skipping startup show update, recent update found",
			slog.Duration("time_since_last_update", elapsed),
			slog.Duration("next_update_in", initialDelay),
		)
	}

	timer := time.NewTimer(initialDelay)
	defer timer.Stop()

	runNow := health.ListenRunNow(health.WorkerTVMazeSync)
	defer health.StopRunNow(health.WorkerTVMazeSync)

	for {
		select {
		case <-ctx.Done():
			logger.Info("shows update stopped")
			return
		case <-timer.C:
		case <-runNow:
			logger.Info("manual shows update requested")
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
		logger.Info("starting to updating shows")
		timer.Reset(run())
	}
}
