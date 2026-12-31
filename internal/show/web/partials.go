package web

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/jusoaresg/gorgon/config"
	tvMazeSchema "github.com/jusoaresg/gorgon/external/tvmaze/schema"
	tvMazeService "github.com/jusoaresg/gorgon/external/tvmaze/service"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	filterProfileModel "github.com/jusoaresg/gorgon/internal/filter_profile/model"
	filterProfileRepository "github.com/jusoaresg/gorgon/internal/filter_profile/repository"
	filterSettingsModel "github.com/jusoaresg/gorgon/internal/filter_settings/model"
	filterSettingsRepository "github.com/jusoaresg/gorgon/internal/filter_settings/repository"
	"github.com/jusoaresg/gorgon/internal/library"
	seasonModel "github.com/jusoaresg/gorgon/internal/season/model"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showModel "github.com/jusoaresg/gorgon/internal/show/model"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	showSchema "github.com/jusoaresg/gorgon/internal/show/schema"
	showAliasModel "github.com/jusoaresg/gorgon/internal/show_aliases/model"
	showSearchPatternsRepository "github.com/jusoaresg/gorgon/internal/show_search_patterns/repository"
	showSeasonMappingsModel "github.com/jusoaresg/gorgon/internal/show_season_mappings/model"
	showSeasonMappingsRepository "github.com/jusoaresg/gorgon/internal/show_season_mappings/repository"
	showSettingsModel "github.com/jusoaresg/gorgon/internal/show_settings/model"
	showSettingsRepository "github.com/jusoaresg/gorgon/internal/show_settings/repository"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/pkg/schemas/dtos"
	"github.com/jusoaresg/gorgon/pkg/services"
	"github.com/labstack/echo/v4"
)

func (h *Handler) SearchShowHTMX(c echo.Context) error {
	var request schemas.NameRequest
	if err := c.Bind(&request); err != nil {
		return nil
	}

	shows := []tvMazeSchema.SearchResult{}
	query := strings.TrimSpace(request.Name)
	if query != "" {
		results, err := h.ShowManager.SearchAndEnrich(query)
		if err != nil {
			return c.Render(http.StatusOK, "add-show-card", map[string]any{
				"Error": tvMazeService.UserMessage(err, "The search did not work. Try again in a few minutes."),
			})
		}
		if results != nil {
			shows = *results
		}
	}

	data := map[string]any{
		"Shows": shows,
		"Query": query,
	}

	return c.Render(http.StatusOK, "add-show-card", data)
}

func (h *Handler) addShowToLibrary(id64 int64, trackingType string, scanExisting bool) (int64, error) {
	logger := config.GetLogger()

	tvMazeSvc := tvMazeService.NewTvMazeSearchService(logger).ReuseRecent()

	showDto, err := tvMazeSvc.SearchByTvMazeId(id64)
	if err != nil {
		return 0, err
	}

	episodesDto, err := tvMazeSvc.SearchEpisodes(showDto.TvMazeID)
	if err != nil {
		return 0, err
	}

	services.ApplyTrackingToEpisodes(episodesDto, trackingType)

	seasonsDto, err := tvMazeSvc.SearchSeasons(showDto.TvMazeID)
	if err != nil {
		return 0, err
	}

	show := showDto.ToModel()

	filterSettingsRepo := filterSettingsRepository.NewFilterSettingsRepository(h.DB)
	globalSettings, err := filterSettingsRepo.Get()
	if err != nil {
		globalSettings = filterSettingsModel.DefaultFilterSettings()
	}

	tx, err := h.DB.Beginx()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	showRepo := showRepository.NewShowRepository(h.DB)
	showID, err := showRepo.CreateTx(tx, show)
	if err != nil {
		logger.Error("Failed to add show to database", slog.String("error", err.Error()))
		return 0, err
	}
	show.ID = showID

	showSettingsRepo := showSettingsRepository.NewShowSettingsRepository(h.DB)
	showSettings := showSettingsModel.ShowSettings{
		ShowID:          showID,
		FilterProfileID: globalSettings.DefaultFilterProfileID,
		ShowType:        showSettingsModel.DetectShowType(showDto.Genres, showDto.Type),
		UseAliases:      globalSettings.UseAliases,
		OnlyLatin:       globalSettings.OnlyLatin,
	}
	if err := showSettingsRepo.UpsertTx(tx, showSettings); err != nil {
		logger.Error("Failed to add show settings to database", slog.String("error", err.Error()))
		return 0, err
	}

	aliases := showDto.ToAliasModel()
	for _, alias := range aliases {
		alias.ShowID = showID
		alias.Source = "tvmaze"
		_, err := h.ShowAliasesRepo.CreateTx(tx, alias)
		if err != nil {
			logger.Error(
				"failed to create show alias",
				slog.String("error", err.Error()),
				slog.String("alias", alias.Alias),
				slog.String("country", alias.Country),
			)
			continue
		}
	}

	seasons := dtos.SeasonDtoSliceToModel(*seasonsDto, showID)
	var episodes []episodeModel.Episode

	for _, season := range seasons {
		seasonRepo := seasonRepository.NewSeasonRepository(h.DB)
		seasonID, err := seasonRepo.CreateTx(tx, season)
		if err != nil {
			logger.Error("Failed to add season to database", slog.String("error", err.Error()))
			return 0, err
		}

		tempEpisodesDTO := *episodesDto
		for _, episode := range tempEpisodesDTO {
			if episode.Season == season.Number {
				ep := episode.ToModel(showID, seasonID)
				episodes = append(episodes, *ep)
			}
		}
	}

	for _, episode := range episodes {
		episodeRepo := episodeRepository.NewEpisodeRepository(h.DB)
		if _, err := episodeRepo.CreateTx(tx, episode); err != nil {
			logger.Error("Failed to add episode to database", slog.String("error", err.Error()))
			return 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		logger.Error("Failed to commit transaction", slog.String("error", err.Error()))
		return 0, err
	}

	if scanExisting {
		scanner := library.NewScanner(h.DB, logger)
		if scanRes, scanErr := scanner.ScanShow(showID, "", false); scanErr != nil {
			logger.Warn("Failed to scan existing library files after adding show",
				slog.Int64("show_id", showID),
				slog.String("error", scanErr.Error()),
			)
		} else if scanRes.UpdatedEpisodes > 0 {
			logger.Info("Registered existing episodes on disk while adding show",
				slog.Int64("show_id", showID),
				slog.Int("updated_episodes", scanRes.UpdatedEpisodes),
			)
		}
	}

	return showID, nil
}

// sendAddShowError answers with a message the page shows as a toast.
func sendAddShowError(c echo.Context, err error) error {
	config.GetLogger().Error("Failed to add show", slog.String("error", err.Error()))
	code := http.StatusInternalServerError
	if tvMazeService.IsUnavailable(err) {
		code = http.StatusServiceUnavailable
	}
	schemas.SendError(c, code, tvMazeService.UserMessage(err, "The show could not be added. Try again in a few minutes."))
	return nil
}

func (h *Handler) AddShowHTMX(c echo.Context) error {
	id, err := strconv.Atoi(c.FormValue("id"))
	if err != nil {
		return err
	}

	trackingType := c.FormValue("monitor")

	request := showSchema.AddShowToListRequest{
		Id:           id,
		TrackingType: trackingType,
	}

	validTrackings := map[string]bool{
		"all":    true,
		"future": true,
		"none":   true,
	}

	if !validTrackings[request.TrackingType] {
		return echo.NewHTTPError(400, "Invalid tracking type")
	}

	selectedProfileID, err := h.parseSelectedFilterProfile(c.FormValue("filter_profile_id"))
	if err != nil {
		return err
	}

	scanExisting := strings.EqualFold(c.FormValue("scan_existing"), "true") || strings.EqualFold(c.FormValue("scan_existing"), "on")
	showID, err := h.addShowToLibrary(int64(request.Id), request.TrackingType, scanExisting)
	if err != nil {
		return sendAddShowError(c, err)
	}

	if selectedProfileID != nil {
		if err := h.applySelectedFilterProfile(showID, *selectedProfileID); err != nil {
			return err
		}
	}

	c.Response().Header().Set("HX-Redirect", fmt.Sprintf("/show/%d", showID))
	return c.NoContent(http.StatusOK)
}

// QuickAddShowHTMX adds a show in one click using smart defaults (monitor all + scan existing).
func (h *Handler) QuickAddShowHTMX(c echo.Context) error {
	id64, err := strconv.ParseInt(strings.TrimSpace(c.FormValue("id")), 10, 64)
	if err != nil || id64 <= 0 {
		return echo.NewHTTPError(http.StatusBadRequest, "Invalid show ID")
	}

	showID, err := h.addShowToLibrary(id64, "all", true)
	if err != nil {
		return sendAddShowError(c, err)
	}

	return c.HTML(http.StatusOK, fmt.Sprintf(
		`<a href="/show/%d" class="btn-add-small is-added">In Library →</a>`,
		showID,
	))
}

type CommandPaletteShow struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

func (h *Handler) CommandPaletteSearch(c echo.Context) error {
	q := strings.TrimSpace(c.QueryParam("q"))
	shows, err := h.AggregatorService.ListFullShowsFiltered(q, "")
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]any{"shows": []CommandPaletteShow{}})
	}

	limit := 8
	if len(shows) < limit {
		limit = len(shows)
	}
	out := make([]CommandPaletteShow, 0, limit)
	for i := 0; i < limit; i++ {
		out = append(out, CommandPaletteShow{
			ID:     shows[i].Show.ID,
			Name:   shows[i].Show.Name,
			Status: shows[i].Show.Status,
		})
	}
	return c.JSON(http.StatusOK, map[string]any{"shows": out})
}

func (h *Handler) ScanShowLibraryHTMX(c echo.Context) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		schemas.SendError(c, http.StatusBadRequest, "Invalid show ID")
		return nil
	}

	dryRun := strings.EqualFold(c.QueryParam("dry_run"), "true") || strings.EqualFold(c.FormValue("dry_run"), "true")

	logger := config.GetLogger()
	scanner := library.NewScanner(h.DB, logger)
	result, err := scanner.ScanShow(id, "", dryRun)
	if err != nil {
		logger.Error("Failed to scan show library",
			slog.Int64("show_id", id),
			slog.String("error", err.Error()),
		)
		schemas.SendError(c, http.StatusInternalServerError, "Failed to scan show library")
		return nil
	}

	var toastMsg string
	switch {
	case !result.FolderFound:
		toastMsg = "No show folder found on disk"
	case result.DryRun:
		toastMsg = fmt.Sprintf("Dry run: %d episode(s) matched (%d unmatched file(s))", result.MatchedEpisodes, len(result.UnmatchedFiles))
	case result.UpdatedEpisodes > 0:
		toastMsg = fmt.Sprintf("Registered %d existing episode(s) from disk", result.UpdatedEpisodes)
	case result.SkippedExisting > 0:
		toastMsg = fmt.Sprintf("Library up to date (%d episode(s) already tracked)", result.SkippedExisting)
	default:
		toastMsg = "Scan complete — no new episodes found on disk"
	}

	schemas.SendSuccess(c, "Scan Show Library", map[string]any{
		"toastMessage": toastMsg,
		"scanResult":   result,
	})
	return nil
}

type editShowModalData struct {
	Show           showModel.Show
	Profiles       []filterProfileModel.FilterProfile
	Settings       showSettingsModel.ShowSettings
	SearchPatterns []string
	SeasonMappings []showSeasonMappingsModel.ShowSeasonMapping
	Aliases        []showAliasModel.ShowAlias
}

func (h *Handler) EditShowModalHTMX(c echo.Context) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return err
	}

	show, err := h.AggregatorService.GetShowWithRelationsById(id)
	if err != nil {
		return err
	}

	profileRepo := filterProfileRepository.NewFilterProfileRepository(h.DB)
	profiles, err := profileRepo.List()
	if err != nil {
		return err
	}

	settingsRepo := filterSettingsRepository.NewFilterSettingsRepository(h.DB)
	global, err := settingsRepo.Get()
	if err != nil {
		return err
	}

	showSettingsRepo := showSettingsRepository.NewShowSettingsRepository(h.DB)
	stored, err := showSettingsRepo.GetByShowID(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			stored = showSettingsModel.ShowSettings{
				FilterProfileID: global.DefaultFilterProfileID,
				UseAliases:      global.UseAliases,
				OnlyLatin:       global.OnlyLatin,
			}
		} else {
			return err
		}
	}

	searchPatternsRepo := showSearchPatternsRepository.NewShowSearchPatternsRepository(h.DB)
	searchPatterns, err := searchPatternsRepo.GetByShowID(id)
	if err != nil {
		return err
	}

	seasonMappingsRepo := showSeasonMappingsRepository.NewShowSeasonMappingsRepository(h.DB)
	seasonMappings, err := seasonMappingsRepo.GetByShowID(id)
	if err != nil {
		return err
	}

	data := editShowModalData{
		Show:           show.Show,
		Profiles:       profiles,
		Settings:       stored,
		SearchPatterns: searchPatterns,
		SeasonMappings: seasonMappings,
		Aliases:        show.ShowAliases,
	}

	return c.Render(http.StatusOK, "edit-show-modal", data)
}

type seasonModal struct {
	Season     seasonModel.Season
	EpisodeIds []int
}

func (h *Handler) ChangeSeasonTrackingModal(c echo.Context) error {
	seasonIdStr := c.Param("id")
	seasonIdInt, err := strconv.Atoi(seasonIdStr)
	if err != nil {
		return err
	}

	episodes, err := h.EpisodeRepo.ListBySeasonID(seasonIdInt)
	if err != nil {
		return err
	}

	season, err := h.SeasonRepo.GetById(int64(seasonIdInt))
	if err != nil {
		return err
	}

	episodesIds := make([]int, 0, len(episodes))
	for _, e := range episodes {
		episodesIds = append(episodesIds, int(e.ID))
	}

	return c.Render(http.StatusOK, "season-tracking-modal", seasonModal{
		Season:     season,
		EpisodeIds: episodesIds,
	})
}
