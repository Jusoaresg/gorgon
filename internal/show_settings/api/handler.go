package api

import (
	"log/slog"

	"github.com/jusoaresg/gorgon/internal/show_settings"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	showSearchPatternsRepository "github.com/jusoaresg/gorgon/internal/show_search_patterns/repository"
	showSeasonMappingsRepository "github.com/jusoaresg/gorgon/internal/show_season_mappings/repository"
	showSettingsRepository "github.com/jusoaresg/gorgon/internal/show_settings/repository"
)

type Handler struct {
	ShowSettingsRepo       showSettingsRepository.ShowSettingsRepositoryInterface
	ShowSearchPatternsRepo showSearchPatternsRepository.ShowSearchPatternsRepositoryInterface
	ShowSeasonMappingsRepo showSeasonMappingsRepository.ShowSeasonMappingsRepositoryInterface
	ShowRepo               showRepository.ShowRepositoryInterface
	Logger                 *slog.Logger
}

func NewHandler(deps *show_settings.Dependencies) *Handler {
	return &Handler{
		ShowSettingsRepo:       deps.ShowSettingsRepo,
		ShowSearchPatternsRepo: deps.ShowSearchPatternsRepo,
		ShowSeasonMappingsRepo: deps.ShowSeasonMappingsRepo,
		ShowRepo:               deps.ShowRepo,
		Logger:                 deps.Logger,
	}
}
