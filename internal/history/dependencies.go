package history

import (
	"log/slog"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/internal/history/repository"
	"github.com/jusoaresg/gorgon/internal/history/service"
)

type Dependencies struct {
	Repository repository.HistoryRepositoryInterface
	Service    *service.HistoryService
	DB         *sqlx.DB
	Logger     *slog.Logger
}

func NewDependencies(db *sqlx.DB, logger *slog.Logger) *Dependencies {
	repo := repository.NewHistoryRepository(db)
	return &Dependencies{
		Repository: repo,
		Service:    service.NewHistoryServiceWithRepo(repo, logger),
		DB:         db,
		Logger:     logger,
	}
}
