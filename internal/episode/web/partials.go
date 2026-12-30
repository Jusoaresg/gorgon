package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/jusoaresg/gorgon/config"
	prowlarrSchema "github.com/jusoaresg/gorgon/external/prowlarr/schema"
	blacklistRepository "github.com/jusoaresg/gorgon/internal/blacklist/repository"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeService "github.com/jusoaresg/gorgon/internal/episode/service"
	filterService "github.com/jusoaresg/gorgon/internal/filter/service"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/utils"
	"github.com/labstack/echo/v4"
)

func (h *Handler) ChangeEpisodeTrackingModal(c echo.Context) error {
	epIdStr := c.Param("id")
	epIdInt, err := strconv.Atoi(epIdStr)
	if err != nil {
		return err
	}

	episode, err := h.EpisodeRepo.GetByID(int64(epIdInt))
	if err != nil {
		return err
	}

	return c.Render(http.StatusOK, "episode-tracking-modal", episode)
}

type interactiveSearchData struct {
	EpisodeID   int64
	EpisodeName string
	Season      int
	Number      int
	AutoSearch  bool
	Seasons     []int // seasons of the show, offered when a pack is downloaded
}

func (h *Handler) InteractiveSearchModal(c echo.Context) error {
	epIdStr := c.Param("id")
	epId, err := strconv.ParseInt(epIdStr, 10, 64)
	if err != nil {
		return err
	}

	episode, err := h.EpisodeRepo.GetByID(epId)
	if err != nil {
		return err
	}

	return c.Render(http.StatusOK, "interactive-search-modal", interactiveSearchData{
		EpisodeID:   episode.ID,
		EpisodeName: episode.Name,
		Season:      episode.Season,
		Number:      episode.Number,
		AutoSearch:  true,
		Seasons:     h.showSeasonNumbers(episode),
	})
}

type aliasProgressItem struct {
	Name    string
	Encoded string
	Delay   string // " delay:3s" for low-priority aliases, empty for high-priority
}

var latinAliasRegex = regexp.MustCompile(`^[a-zA-Z0-9\s\-_!?',.:]+$`)

type searchProgressData struct {
	EpisodeID int64
	Season    int
	Number    int
	Titles    []aliasProgressItem
}

func (h *Handler) SearchEpisodeResults(c echo.Context) error {
	epIdStr := c.Param("id")
	epId, err := strconv.ParseInt(epIdStr, 10, 64)
	if err != nil {
		return err
	}

	logger := config.GetLogger()

	episode, err := h.EpisodeRepo.GetByID(epId)
	if err != nil {
		return err
	}

	show, err := h.ShowRepo.GetById(episode.ShowID)
	if err != nil {
		return err
	}

	aliases, err := h.ShowAliasesRepo.ListByShowID(show.ID)
	if err != nil {
		logger.Error("error fetching show aliases", slog.String("error", err.Error()))
		return err
	}

	normalizedShowName := utils.NormalizeTitle(show.Name)
	seenTitles := make(map[string]struct{})
	seenTitles[strings.ToLower(normalizedShowName)] = struct{}{}

	titles := []aliasProgressItem{
		{Name: normalizedShowName, Encoded: url.QueryEscape(normalizedShowName)},
	}

	var latinAliases []aliasProgressItem
	var nonLatinAliases []aliasProgressItem

	for _, alias := range aliases {
		norm := strings.TrimSpace(alias.Alias)
		if norm == "" {
			continue
		}
		normKey := strings.ToLower(utils.NormalizeTitle(norm))
		if _, seen := seenTitles[normKey]; seen {
			continue
		}
		seenTitles[normKey] = struct{}{}

		item := aliasProgressItem{
			Name:    norm,
			Encoded: url.QueryEscape(norm),
		}
		if latinAliasRegex.MatchString(norm) {
			latinAliases = append(latinAliases, item)
		} else {
			item.Delay = " delay:3s"
			nonLatinAliases = append(nonLatinAliases, item)
		}
	}

	titles = append(titles, latinAliases...)
	titles = append(titles, nonLatinAliases...)

	return c.Render(http.StatusOK, "search-results-progress", searchProgressData{
		EpisodeID: epId,
		Season:    episode.Season,
		Number:    episode.Number,
		Titles:    titles,
	})
}

type searchAliasResultsData struct {
	Alias      string
	Results    []episodeService.EvaluatedResult
	EpisodeID  int64
	TopScore   int
	MatchCount int
}

func (h *Handler) SearchAliasResult(c echo.Context) error {
	epIdStr := c.Param("id")
	epId, err := strconv.ParseInt(epIdStr, 10, 64)
	if err != nil {
		return err
	}

	title := c.QueryParam("t")
	if title == "" {
		return c.NoContent(http.StatusBadRequest)
	}

	logger := config.GetLogger()

	episode, err := h.EpisodeRepo.GetByID(epId)
	if err != nil {
		logger.Error("error fetching episode for search", slog.String("error", err.Error()))
		return c.Render(http.StatusOK, "search-alias-results", searchAliasResultsData{
			Alias:      title,
			Results:    nil,
			EpisodeID:  epId,
			TopScore:   0,
			MatchCount: 0,
		})
	}

	show, err := h.ShowRepo.GetById(episode.ShowID)
	if err != nil {
		logger.Error("error fetching show for search", slog.String("error", err.Error()))
		return c.Render(http.StatusOK, "search-alias-results", searchAliasResultsData{
			Alias:      title,
			Results:    nil,
			EpisodeID:  epId,
			TopScore:   0,
			MatchCount: 0,
		})
	}

	evaluated, err := h.EpisodeSearchSvc.Searcher.SearchAliasForEpisode(episode, show, title, h.DB, episodeService.SearchOptions{
		SkipCooldown: true,
		StopOnGood:   false,
		Context:      c.Request().Context(),
	})
	if err != nil {
		if errors.Is(err, context.Canceled) || c.Request().Context().Err() != nil {
			return c.NoContent(http.StatusNoContent)
		}
		logger.Error("error searching alias for episode", slog.String("title", title), slog.String("error", err.Error()))
		return c.Render(http.StatusOK, "search-alias-results", searchAliasResultsData{
			Alias:      title,
			Results:    nil,
			EpisodeID:  epId,
			TopScore:   0,
			MatchCount: 0,
		})
	}

	topScore := 0
	matchCount := 0
	for _, item := range evaluated {
		if item.PassedFilter {
			matchCount++
			if item.Score > topScore {
				topScore = item.Score
			}
		}
	}

	return c.Render(http.StatusOK, "search-alias-results", searchAliasResultsData{
		Alias:      title,
		Results:    evaluated,
		EpisodeID:  epId,
		TopScore:   topScore,
		MatchCount: matchCount,
	})
}

func (h *Handler) DownloadEpisodeTorrent(c echo.Context) error {
	epIdStr := c.Param("id")
	epId, err := strconv.ParseInt(epIdStr, 10, 64)
	if err != nil {
		schemas.SendError(c, 400, "Invalid episode ID")
		return nil
	}

	var request struct {
		Guid         string `json:"guid"`
		InfoHash     string `json:"infoHash"`
		Title        string `json:"title,omitempty"`
		Indexer      string `json:"indexer,omitempty"`
		InfoUrl      string `json:"infoUrl,omitempty"`
		PublishDate  string `json:"publishDate,omitempty"`
		AsBatch      bool   `json:"asBatch,omitempty"`
		BatchSeason  int    `json:"batchSeason,omitempty"`
		BatchStartEp int    `json:"batchStartEp,omitempty"`
		BatchEndEp   int    `json:"batchEndEp,omitempty"`
		BatchSeasons []int  `json:"batchSeasons,omitempty"`
	}
	if err := c.Bind(&request); err != nil {
		schemas.SendError(c, 400, "Invalid request")
		return nil
	}

	logger := config.GetLogger()

	ep, err := h.EpisodeRepo.GetByID(epId)
	if err != nil {
		logger.Error("error fetching episode", slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Episode not found")
		return nil
	}

	searchResponse := prowlarrSchema.SearchResponse{
		Guid:        request.Guid,
		InfoHash:    request.InfoHash,
		Title:       request.Title,
		Filename:    request.Title,
		Indexer:     request.Indexer,
		InfoUrl:     request.InfoUrl,
		PublishDate: request.PublishDate,
	}

	// A release the user picks leaves the blacklist. Only once the pick is saved,
	// a failed request must not change it.
	allowRelease := func() {
		blRepo := blacklistRepository.NewBlacklistRepository(h.DB)
		_ = blRepo.DeleteByHashOrTitle(ep.ShowID, request.InfoHash, request.Title)
	}

	show, _ := h.ShowRepo.GetById(ep.ShowID)
	settings, _ := filterService.ResolveSettings(h.DB, show.ID)
	profile, _ := filterService.ResolveProfile(h.DB, settings)
	ctx, _ := filterService.BuildContext(h.DB, show, ep.Season, ep.Number, settings)
	manualScore := episodeService.CalculateScore(searchResponse, profile, ctx)

	if request.AsBatch {
		allShowEpisodes, err := h.EpisodeRepo.ListByShowID(ep.ShowID)
		if err != nil {
			logger.Error("failed to list show episodes for batch download", slog.Int64("show_id", ep.ShowID), slog.String("error", err.Error()))
			schemas.SendError(c, 500, "Failed to load episodes for batch download")
			return nil
		}

		targetEpisodes := selectBatchEpisodes(batchSelection{
			Title:   request.Title,
			Seasons: request.BatchSeasons,
			Season:  request.BatchSeason,
			StartEp: request.BatchStartEp,
			EndEp:   request.BatchEndEp,
		}, ep, allShowEpisodes, settings.SeasonMappings)
		if len(targetEpisodes) == 0 {
			schemas.SendError(c, 400, "No episodes found for the selected seasons")
			return nil
		}

		unlock, ok := episodeService.LockForManualPick(targetEpisodes...)
		if !ok {
			schemas.SendError(c, http.StatusConflict, episodeService.EpisodeBusyMessage)
			return nil
		}
		defer unlock()

		if err := h.EpisodeSearchSvc.Downloader.DownloadBatchTorrent(targetEpisodes, searchResponse, manualScore, true); err != nil {
			logger.Error("failed to download batch torrent", slog.Int64("episode_id", ep.ID), slog.String("error", err.Error()))
			schemas.SendError(c, 500, "Failed to start batch download: "+err.Error())
			return nil
		}

		allowRelease()
		schemas.SendSuccess(c, "Batch download started", nil)
		return nil
	}

	unlock, ok := episodeService.LockForManualPick(ep)
	if !ok {
		schemas.SendError(c, http.StatusConflict, episodeService.EpisodeBusyMessage)
		return nil
	}
	defer unlock()

	// An automatic search may have changed the episode while this request waited.
	ep, err = h.EpisodeRepo.GetByID(epId)
	if err != nil {
		logger.Error("error reading episode before manual download", slog.Int64("episode_id", epId), slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Failed to load episode")
		return nil
	}

	if ep.Tracking == episodeModel.TrackingDownloaded || ep.Tracking == episodeModel.TrackingSnatched {
		existingTorrent, existingErr := h.EpisodeTorrentRepo.GetByEpisodeID(ep.ID)
		if existingErr == nil && existingTorrent.Hash != "" && request.InfoHash != "" && strings.EqualFold(existingTorrent.Hash, request.InfoHash) {
			if ep.Tracking == episodeModel.TrackingDownloaded {
				schemas.SendError(c, 400, "This release is already downloaded")
			} else {
				schemas.SendError(c, 400, "This release is already being downloaded")
			}
			return nil
		}

		cutoff := 0
		if profile != nil {
			cutoff = profile.UpgradeUntilScore
		}
		upgradeInfo := episodeService.UpgradeInfo{
			OldScore:       existingTorrent.Score,
			NewScore:       manualScore,
			CutoffScore:    cutoff,
			OldReleaseName: existingTorrent.Title,
			IsManual:       true,
		}
		if err := h.EpisodeSearchSvc.Downloader.UpgradeEpisode(ep, searchResponse, manualScore, upgradeInfo); err != nil {
			logger.Error("failed to upgrade episode torrent manually", slog.Int64("episode_id", ep.ID), slog.String("error", err.Error()))
			schemas.SendError(c, 500, "Failed to start upgrade: "+err.Error())
			return nil
		}

		allowRelease()
		schemas.SendSuccess(c, "Upgrade started", nil)
		return nil
	}

	if err := h.EpisodeSearchSvc.Downloader.DownloadEpisodeTorrent(ep, searchResponse, manualScore); err != nil {
		logger.Error("failed to download episode torrent", slog.Int64("episode_id", ep.ID), slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Failed to download torrent: "+err.Error())
		return nil
	}

	allowRelease()
	schemas.SendSuccess(c, "Download started", nil)
	return nil
}

