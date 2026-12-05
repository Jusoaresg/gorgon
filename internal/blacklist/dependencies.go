package blacklist

import (
	"log/slog"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/internal/blacklist/repository"
)

type Dependencies struct {
	BlacklistRepo repository.BlacklistRepositoryInterface
	DB            *sqlx.DB
	Logger        *slog.Logger
}

func NewDependencies(db *sqlx.DB, logger *slog.Logger) *Dependencies {
	return &Dependencies{
		BlacklistRepo: repository.NewBlacklistRepository(db),
		DB:            db,
		Logger:        logger,
	}
}
