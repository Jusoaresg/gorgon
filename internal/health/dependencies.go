package health

import (
	"log/slog"

	"github.com/jmoiron/sqlx"
)

type Dependencies struct {
	Service *Service
	Logger  *slog.Logger
}

func NewDependencies(db *sqlx.DB, logger *slog.Logger) *Dependencies {
	return &Dependencies{
		Service: NewService(db, logger),
		Logger:  logger,
	}
}
