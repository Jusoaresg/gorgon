package cron

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/backup"
	"github.com/jusoaresg/gorgon/internal/health"
)

func StartAutoBackupCron(ctx context.Context, backupSvc *backup.Service) {
	if backupSvc == nil {
		return
	}
	logger := config.GetLogger().WithGroup("cron").With("name", "autoBackup")
	logger.Info("Auto backup cron started")

	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()

	runNow := health.ListenRunNow(health.WorkerAutoBackup)
	defer health.StopRunNow(health.WorkerAutoBackup)

	runIfDue := func(force bool) {
		cfg := config.GetAppConfig()
		if !cfg.AutoBackupEnabled && !force {
			return
		}
		intervalHours := cfg.AutoBackupIntervalHours
		if intervalHours < 1 {
			intervalHours = 24
		}
		retention := cfg.AutoBackupRetention
		if retention < 1 {
			retention = 7
		}

		// Check most recent auto backup timestamp
		backups, err := backupSvc.ListBackups()
		if err == nil && !force {
			for _, b := range backups {
				if strings.HasPrefix(b.Filename, "gorgon-auto-") {
					if time.Since(time.Unix(b.CreatedAt, 0)) < time.Duration(intervalHours)*time.Hour {
						return
					}
					break
				}
			}
		}

		info, _, err := backupSvc.CreateBackup("auto")
		if err != nil {
			logger.Error("Scheduled SQLite backup failed", slog.String("error", err.Error()))
			health.RecordWorkerRun(health.WorkerAutoBackup, "error", err.Error())
			return
		}
		pruned, err := backupSvc.PruneBackups(retention)
		if err != nil {
			logger.Warn("Failed to prune old backups", slog.String("error", err.Error()))
		}
		health.RecordWorkerRun(health.WorkerAutoBackup, "ok", info.Filename)
		logger.Info("Scheduled SQLite backup completed",
			slog.String("filename", info.Filename),
			slog.Int("pruned", pruned),
		)
	}

	for {
		select {
		case <-ctx.Done():
			logger.Info("Auto backup cron stopped")
			return
		case <-ticker.C:
			runIfDue(false)
		case <-runNow:
			runIfDue(true)
		}
	}
}
