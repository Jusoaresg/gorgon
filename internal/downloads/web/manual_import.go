package web

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/external/qbittorrent/schema"
	qbittorrentService "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	"github.com/jusoaresg/gorgon/internal/downloads/service"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeService "github.com/jusoaresg/gorgon/internal/episode/service"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	"github.com/jusoaresg/gorgon/internal/filter"
	showModel "github.com/jusoaresg/gorgon/internal/show/model"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	showAliasModel "github.com/jusoaresg/gorgon/internal/show_aliases/model"
	showAliasRepository "github.com/jusoaresg/gorgon/internal/show_aliases/repository"
	showSeasonMappingsModel "github.com/jusoaresg/gorgon/internal/show_season_mappings/model"
	showSeasonMappingsRepository "github.com/jusoaresg/gorgon/internal/show_season_mappings/repository"
	showSettingsModel "github.com/jusoaresg/gorgon/internal/show_settings/model"
	showSettingsRepository "github.com/jusoaresg/gorgon/internal/show_settings/repository"
	"github.com/jusoaresg/gorgon/pkg/concurrency"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/utils"
	"github.com/labstack/echo/v4"
)

type OrphanImportModalData struct {
	Hash               string
	TorrentName        string
	Files              []epContentModel.EpisodeContent
	Shows              []showModel.Show
	SuggestedShowID    int64
	Episodes           []episodeModel.Episode
	SuggestedEpisodeID int64
	ErrorMessage       string
}

type OrphanImportEpisodesData struct {
	Episodes           []episodeModel.Episode
	SuggestedEpisodeID int64
}

func (h *Handler) OrphanImportModalHTMX(c echo.Context) error {
	logger := config.GetLogger()
	hash := strings.TrimSpace(c.Param("hash"))
	if hash == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "Missing torrent hash")
	}

	data := OrphanImportModalData{
		Hash: hash,
	}

	torrentService, err := qbittorrentService.NewQBittorrentService(logger)
	if err != nil {
		data.ErrorMessage = "Unable to reach qBittorrent client."
		return c.Render(http.StatusOK, "orphan-import-modal", data)
	}

	var torrents []schema.CheckTorrentResponse
	if err := torrentService.CheckTorrentsWithHash("all", hash, &torrents); err != nil || len(torrents) == 0 {
		data.ErrorMessage = "Torrent not found in qBittorrent."
		return c.Render(http.StatusOK, "orphan-import-modal", data)
	}
	torrent := torrents[0]
	data.TorrentName = torrent.Name

	rawContents, err := torrentService.GetContent(hash)
	if err != nil {
		logger.Warn("failed to fetch torrent contents for manual import modal",
			slog.String("hash", hash),
			slog.String("error", err.Error()),
		)
	} else {
		data.Files = utils.FilterMediaContents(rawContents)
	}

	showRepo := showRepository.NewShowRepository(h.DB)
	shows, err := showRepo.List()
	if err != nil {
		data.ErrorMessage = "Failed to load shows from library."
		return c.Render(http.StatusOK, "orphan-import-modal", data)
	}
	sort.Slice(shows, func(i, j int) bool {
		return strings.ToLower(shows[i].Name) < strings.ToLower(shows[j].Name)
	})
	data.Shows = shows

	aliasRepo := showAliasRepository.NewShowAliasesRepository(h.DB)
	aliasesByShow := make(map[int64][]showAliasModel.ShowAlias, len(shows))
	for _, sh := range shows {
		if aliases, aErr := aliasRepo.ListByShowID(sh.ID); aErr == nil && len(aliases) > 0 {
			aliasesByShow[sh.ID] = aliases
		}
	}

	data.SuggestedShowID = service.SuggestShow(torrent.Name, shows, aliasesByShow)
	if data.SuggestedShowID > 0 {
		episodes, epErr := h.loadSortedEpisodes(data.SuggestedShowID)
		if epErr == nil {
			data.Episodes = episodes
			showType := h.loadShowType(data.SuggestedShowID)
			mappings := h.loadSeasonMappings(data.SuggestedShowID)
			data.SuggestedEpisodeID = service.SuggestEpisodeWithMappings(torrent.Name, episodes, showType, mappings)
		}
	}

	return c.Render(http.StatusOK, "orphan-import-modal", data)
}

func (h *Handler) OrphanImportEpisodesHTMX(c echo.Context) error {
	showID, err := strconv.ParseInt(strings.TrimSpace(c.QueryParam("show_id")), 10, 64)
	if err != nil || showID <= 0 {
		return c.Render(http.StatusOK, "orphan-import-episodes-options", OrphanImportEpisodesData{})
	}

	episodes, err := h.loadSortedEpisodes(showID)
	if err != nil {
		return c.Render(http.StatusOK, "orphan-import-episodes-options", OrphanImportEpisodesData{})
	}

	var suggestedEpID int64
	if torrentName := strings.TrimSpace(c.QueryParam("torrent_name")); torrentName != "" {
		showType := h.loadShowType(showID)
		mappings := h.loadSeasonMappings(showID)
		suggestedEpID = service.SuggestEpisodeWithMappings(torrentName, episodes, showType, mappings)
	}

	return c.Render(http.StatusOK, "orphan-import-episodes-options", OrphanImportEpisodesData{
		Episodes:           episodes,
		SuggestedEpisodeID: suggestedEpID,
	})
}

func (h *Handler) ManualImportOrphan(c echo.Context) error {
	logger := config.GetLogger()

	hash := strings.TrimSpace(c.FormValue("hash"))
	if hash == "" {
		schemas.SendError(c, http.StatusBadRequest, "Missing torrent hash")
		return nil
	}

	episodeID, err := strconv.ParseInt(strings.TrimSpace(c.FormValue("episode_id")), 10, 64)
	if err != nil || episodeID <= 0 {
		schemas.SendError(c, http.StatusBadRequest, "Please select a valid episode")
		return nil
	}

	if _, err := h.EpisodeRepo.GetByID(episodeID); err != nil {
		schemas.SendError(c, http.StatusNotFound, "Episode not found")
		return nil
	}

	torrentService, err := qbittorrentService.NewQBittorrentService(logger)
	if err != nil {
		logger.Error("failed to create qbittorrent service for manual orphan import", slog.String("error", err.Error()))
		schemas.SendError(c, http.StatusInternalServerError, "Torrent client not available")
		return nil
	}

	var torrents []schema.CheckTorrentResponse
	if err := torrentService.CheckTorrentsWithHash("all", hash, &torrents); err != nil {
		logger.Error("failed to query torrent for manual import", slog.String("hash", hash), slog.String("error", err.Error()))
		schemas.SendError(c, http.StatusInternalServerError, "Failed to fetch torrent from client")
		return nil
	}
	if len(torrents) == 0 {
		schemas.SendError(c, http.StatusNotFound, "Torrent not found in qBittorrent")
		return nil
	}

	torrent := torrents[0]
	if torrent.Progress < 1.0 {
		schemas.SendError(c, http.StatusBadRequest, "Torrent is not completed yet")
		return nil
	}

	rawContents, err := torrentService.GetContent(hash)
	if err != nil {
		logger.Error("failed to get torrent contents for manual import", slog.String("hash", hash), slog.String("error", err.Error()))
		schemas.SendError(c, http.StatusInternalServerError, "Failed to read torrent files")
		return nil
	}

	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		schemas.SendError(c, http.StatusInternalServerError, "Failed to load application config")
		return nil
	}

	episode := episodeModel.Episode{ID: episodeID}
	unlock, ok := episodeService.LockForManualPick(episode)
	if !ok {
		schemas.SendError(c, http.StatusConflict, episodeService.EpisodeBusyMessage)
		return nil
	}
	defer unlock()

	superseded := episodeService.FindSupersededTorrents(h.DB, []episodeModel.Episode{episode}, hash)
	unlockTorrent := concurrency.LockTorrentsInClient(hash)
	res, err := h.Service.ManualImportOrphanedTorrent(
		hash,
		torrent.Name,
		episodeID,
		rawContents,
		cfg.ShowsFolder,
		cfg.QBittorrentDownloadFolder,
		cfg.LinkMode,
	)
	unlockTorrent()
	if err != nil {
		logger.Error("manual orphan import failed",
			slog.String("hash", hash),
			slog.Int64("episode_id", episodeID),
			slog.String("error", err.Error()),
		)
		if errors.Is(err, service.ErrNoImportableMedia) {
			schemas.SendError(c, http.StatusBadRequest, "Torrent contains no importable video files")
			return nil
		}
		schemas.SendError(c, http.StatusInternalServerError, "Failed to import orphaned torrent")
		return nil
	}

	episodeService.RemoveSupersededTorrents(h.DB, superseded, torrentService.DeleteTorrent)

	schemas.SendSuccess(c, "Manual Import Orphan", map[string]any{
		"toastMessage": fmt.Sprintf("Imported %s S%02dE%02d", res.ShowName, res.Season, res.EpisodeNumber),
		"result":       res,
	})
	return nil
}

func (h *Handler) loadSortedEpisodes(showID int64) ([]episodeModel.Episode, error) {
	episodes, err := h.EpisodeRepo.ListByShowID(showID)
	if err != nil {
		return nil, err
	}
	sort.Slice(episodes, func(i, j int) bool {
		if episodes[i].Season != episodes[j].Season {
			return episodes[i].Season < episodes[j].Season
		}
		return episodes[i].Number < episodes[j].Number
	})
	return episodes, nil
}

func (h *Handler) loadShowType(showID int64) string {
	settingsRepo := showSettingsRepository.NewShowSettingsRepository(h.DB)
	settings, err := settingsRepo.GetByShowID(showID)
	if err != nil || settings.ShowType == "" {
		return showSettingsModel.ShowTypeStandard
	}
	return settings.ShowType
}

func (h *Handler) loadSeasonMappings(showID int64) []filter.SeasonMapping {
	if h.DB == nil {
		return nil
	}
	mappingsRepo := showSeasonMappingsRepository.NewShowSeasonMappingsRepository(h.DB)
	rows, err := mappingsRepo.GetByShowID(showID)
	if err != nil {
		return nil
	}
	return showSeasonMappingsModel.ToFilterMappings(rows)
}
