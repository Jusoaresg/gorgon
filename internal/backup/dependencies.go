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
	svc.SetOnAfterRestore(func() {
		if cfgSvc := config.GetConfigService(); cfgSvc != nil {
			_ = cfgSvc.Reload()
		}
	})
	return &Dependencies{
		Service: svc,
		Logger:  logger,
	}
}
