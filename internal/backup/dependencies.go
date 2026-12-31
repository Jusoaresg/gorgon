package backup

import (
	"log/slog"
	"path/filepath"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
)

type Dependencies struct {
	Service *Service
	Logger  *slog.Logger
}

func NewDependencies(db *sqlx.DB, logger *slog.Logger) *Dependencies {
	backupDir := filepath.Join(config.ConfigFolder, "backups")
	svc := NewService(db, backupDir, logger)
	svc.SetOnRestoreCommit(func() {
		if cfgSvc := config.GetConfigService(); cfgSvc != nil {
			cfgSvc.MarkRestored()
		}
	})
	svc.SetOnAfterRestore(func() error {
		if cfgSvc := config.GetConfigService(); cfgSvc != nil {
			return cfgSvc.Reload()
		}
		return nil
	})
	return &Dependencies{
		Service: svc,
		Logger:  logger,
	}
}
