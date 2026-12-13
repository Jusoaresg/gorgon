package cron

import (
	"context"
	"time"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/health"
)

func StartVerifyEpisodeWasDeleted(ctx context.Context, callback func()) {
	logger := config.GetLogger().WithGroup("cron").With("name", "StartVerifyEpisodeWasDeleted")
	if callback != nil {
		callback()
		health.RecordWorkerRun(health.WorkerVerifyDeleted, "ok", "")
	}

	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	runNow := health.ListenRunNow(health.WorkerVerifyDeleted)
	defer health.StopRunNow(health.WorkerVerifyDeleted)

	for {
		select {
		case <-ctx.Done():
			logger.Info("verification of deleted episodes stopped")
			return
		case <-ticker.C:
		case <-runNow:
		}
		if callback != nil {
			logger.Debug("Starting to verifying if any episode has been deleted")
			callback()
			health.RecordWorkerRun(health.WorkerVerifyDeleted, "ok", "")
			logger.Debug("Verification of deleted episodes completed")
		}
	}
}
