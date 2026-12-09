package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/jusoaresg/gorgon/config"
	prowlarrSchema "github.com/jusoaresg/gorgon/external/prowlarr/schema"
	qbittorrentService "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	blacklistRepository "github.com/jusoaresg/gorgon/internal/blacklist/repository"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeService "github.com/jusoaresg/gorgon/internal/episode/service"
	"github.com/jusoaresg/gorgon/internal/filter"
	filterService "github.com/jusoaresg/gorgon/internal/filter/service"
	seasonModel "github.com/jusoaresg/gorgon/internal/season/model"
	showModel "github.com/jusoaresg/gorgon/internal/show/model"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/utils"
	"github.com/labstack/echo/v4"
)

type magnetModalEpisode struct {
	ID       int64  `json:"id"`
	Season   int    `json:"season"`
	Number   int    `json:"number"`
	Name     string `json:"name"`
	Tracking string `json:"tracking"`
}

type addMagnetModalData struct {
	Show         showModel.Show
	Seasons      []seasonModel.Season
	EpisodesJSON template.JS
	ShowType     string
}

type parseMagnetRequest struct {
	Magnet string `json:"magnet"`
}

type ParseMagnetResponse struct {
	Valid       bool   `json:"valid"`
	Error       string `json:"error,omitempty"`
	InfoHash    string `json:"infoHash,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
	Detected    bool   `json:"detected"`
	Mode        string `json:"mode"` // "episode" or "batch"
	Season      int    `json:"season"`
	Episode     int    `json:"episode"`
	EpisodeID   int64  `json:"episodeId"`
	StartEp     int    `json:"startEp"`
	EndEp       int    `json:"endEp"`
}

type addMagnetRequest struct {
	Magnet    string `json:"magnet"`
	Mode      string `json:"mode"` // "episode" or "batch"
	Season    int    `json:"season"`
	EpisodeID int64  `json:"episodeId"`
	StartEp   int    `json:"startEp"`
	EndEp     int    `json:"endEp"`
}

func (h *Handler) AddMagnetModalHTMX(c echo.Context) error {
	showID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return c.String(http.StatusBadRequest, "Invalid show ID")
	}

	show, err := h.ShowRepo.GetById(showID)
	if err != nil {
		return c.String(http.StatusNotFound, "Show not found")
	}

	seasons, err := h.SeasonRepo.ListByShowId(showID)
	if err != nil {
		seasons = []seasonModel.Season{}
	}
	sort.Slice(seasons, func(i, j int) bool {
		return seasons[i].Number < seasons[j].Number
	})

	episodes, err := h.EpisodeRepo.ListByShowID(showID)
	if err != nil {
		episodes = []episodeModel.Episode{}
	}
	sort.Slice(episodes, func(i, j int) bool {
		if episodes[i].Season != episodes[j].Season {
			return episodes[i].Season < episodes[j].Season
		}
		return episodes[i].Number < episodes[j].Number
	})

	modalEps := make([]magnetModalEpisode, 0, len(episodes))
	for _, ep := range episodes {
		modalEps = append(modalEps, magnetModalEpisode{
			ID:       ep.ID,
			Season:   ep.Season,
			Number:   ep.Number,
			Name:     ep.Name,
			Tracking: ep.Tracking,
		})
	}
	epsBytes, _ := json.Marshal(modalEps)

	showType := "standard"
	if h.DB != nil {
		if settings, err := filterService.ResolveSettings(h.DB, showID); err == nil && settings.ShowType != "" {
			showType = settings.ShowType
		}
	}

	return c.Render(http.StatusOK, "add-magnet-modal", addMagnetModalData{
		Show:         show,
		Seasons:      seasons,
		EpisodesJSON: template.JS(epsBytes),
		ShowType:     showType,
	})
}

func (h *Handler) ParseMagnetHTMX(c echo.Context) error {
	showID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return c.JSON(http.StatusBadRequest, ParseMagnetResponse{Valid: false, Error: "Invalid show ID"})
	}

	var req parseMagnetRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, ParseMagnetResponse{Valid: false, Error: "Invalid request payload"})
	}

	infoHash, displayName, err := utils.ParseMagnetLink(req.Magnet)
	if err != nil {
		return c.JSON(http.StatusOK, ParseMagnetResponse{
			Valid: false,
			Error: err.Error(),
		})
	}

	showType := "standard"
	var seasonMappings []filter.SeasonMapping
	if h.DB != nil {
		if settings, err := filterService.ResolveSettings(h.DB, showID); err == nil {
			if settings.ShowType != "" {
				showType = settings.ShowType
			}
			seasonMappings = settings.SeasonMappings
		}
	}

	episodes, _ := h.EpisodeRepo.ListByShowID(showID)
	defaultSeason := 1
	if len(episodes) > 0 {
		defaultSeason = episodes[0].Season
		for _, ep := range episodes[1:] {
			if ep.Season < defaultSeason {
				defaultSeason = ep.Season
			}
		}
	}

	resp := ParseMagnetResponse{
		Valid:       true,
		InfoHash:    infoHash,
		DisplayName: displayName,
		Mode:        "episode",
		Season:      defaultSeason,
	}

	if displayName != "" {
		if isBatch, batchSeason, startEp, endEp := filter.IsBatchRelease(displayName); isBatch {
			resp.Detected = true
			resp.Mode = "batch"
			if _, batchPart := filter.ExtractExplicitPart(displayName); len(seasonMappings) > 0 && (batchPart > 0 || batchSeason > 0) {
				if mappedS, mappedStart, mappedEnd, mapped := filter.MapBatchToEpisodes(seasonMappings, batchSeason, batchPart, startEp, endEp); mapped {
					batchSeason = mappedS
					startEp = mappedStart
					endEp = mappedEnd
				}
			}
			if batchSeason > 0 {
				resp.Season = batchSeason
			}
			resp.StartEp = startEp
			resp.EndEp = endEp
		} else if found, s, epNum := filter.ExtractSingleEpisodeWithMappings(displayName, showType, seasonMappings); found {
			resp.Detected = true
			resp.Mode = "episode"
			resp.Season = s
			resp.Episode = epNum
			for _, ep := range episodes {
				if ep.Season == s && ep.Number == epNum {
					resp.EpisodeID = ep.ID
					break
				}
			}
		}
	}

	return c.JSON(http.StatusOK, resp)
}

func (h *Handler) AddMagnetHTMX(c echo.Context) error {
	logger := config.GetLogger()

	showID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		schemas.SendError(c, http.StatusBadRequest, "Invalid show ID")
		return nil
	}

	if _, err := h.ShowRepo.GetById(showID); err != nil {
		schemas.SendError(c, http.StatusNotFound, "Show not found")
		return nil
	}

	var req addMagnetRequest
	if err := c.Bind(&req); err != nil {
		schemas.SendError(c, http.StatusBadRequest, "Invalid request payload")
		return nil
	}

	magnetURL := strings.TrimSpace(req.Magnet)
	infoHash, displayName, err := utils.ParseMagnetLink(magnetURL)
	if err != nil {
		schemas.SendError(c, http.StatusBadRequest, err.Error())
		return nil
	}

	title := displayName
	if title == "" {
		short := infoHash
		if len(short) > 8 {
			short = short[:8]
		}
		title = "Magnet " + short
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "episode"
	}
	if mode != "episode" && mode != "batch" {
		schemas.SendError(c, http.StatusBadRequest, "Mode must be 'episode' or 'batch'")
		return nil
	}

	searchResponse := prowlarrSchema.SearchResponse{
		Title:     title,
		Filename:  title,
		InfoHash:  infoHash,
		MagnetUrl: magnetURL,
		Indexer:   "Magnet",
	}

	if h.DB != nil {
		blRepo := blacklistRepository.NewBlacklistRepository(h.DB)
		_ = blRepo.DeleteByHashOrTitle(showID, infoHash, title)
	}

	if mode == "episode" {
		if req.EpisodeID <= 0 {
			schemas.SendError(c, http.StatusBadRequest, "Please select an episode")
			return nil
		}
		ep, err := h.EpisodeRepo.GetByID(req.EpisodeID)
		if err != nil || ep.ShowID != showID {
			schemas.SendError(c, http.StatusBadRequest, "Selected episode does not belong to this show")
			return nil
		}

		if err := h.addMagnetTorrent(magnetURL); err != nil {
			logger.Error("failed to add direct magnet torrent to qBittorrent",
				slog.Int64("show_id", showID),
				slog.Int64("episode_id", ep.ID),
				slog.String("hash", infoHash),
				slog.String("error", err.Error()),
			)
			schemas.SendError(c, http.StatusInternalServerError, "Failed to add magnet to qBittorrent: "+err.Error())
			return nil
		}

		if err := episodeService.SnatchEpisodeManual(&ep, searchResponse, 0); err != nil {
			_ = h.deleteMagnetTorrent(infoHash, true)
			logger.Error("failed to record manual magnet episode snatch",
				slog.Int64("episode_id", ep.ID),
				slog.String("hash", infoHash),
				slog.String("error", err.Error()),
			)
			schemas.SendError(c, http.StatusInternalServerError, "Failed to track magnet download")
			return nil
		}

		schemas.SendSuccess(c, fmt.Sprintf("Magnet added for S%02dE%02d", ep.Season, ep.Number), map[string]any{
			"infoHash":  infoHash,
			"episodeId": ep.ID,
		})
		return nil
	}

	// Batch mode
	allEpisodes, err := h.EpisodeRepo.ListByShowID(showID)
	if err != nil {
		schemas.SendError(c, http.StatusInternalServerError, "Failed to load show episodes")
		return nil
	}

	var targetEpisodes []episodeModel.Episode
	for _, ep := range allEpisodes {
		if req.Season > 0 && ep.Season != req.Season {
			continue
		}
		if req.StartEp > 0 && ep.Number < req.StartEp {
			continue
		}
		if req.EndEp > 0 && ep.Number > req.EndEp {
			continue
		}
		targetEpisodes = append(targetEpisodes, ep)
	}

	if len(targetEpisodes) == 0 {
		schemas.SendError(c, http.StatusBadRequest, "No episodes match the selected season/range")
		return nil
	}

	if err := h.addBatchMagnetTorrent(magnetURL); err != nil {
		logger.Error("failed to add direct batch magnet torrent to qBittorrent",
			slog.Int64("show_id", showID),
			slog.String("hash", infoHash),
			slog.String("error", err.Error()),
		)
		schemas.SendError(c, http.StatusInternalServerError, "Failed to add magnet to qBittorrent: "+err.Error())
		return nil
	}

	if err := episodeService.SnatchBatchEpisodes(targetEpisodes, searchResponse, 0, true); err != nil {
		_ = h.deleteMagnetTorrent(infoHash, true)
		logger.Error("failed to record manual batch magnet snatch",
			slog.Int64("show_id", showID),
			slog.String("hash", infoHash),
			slog.String("error", err.Error()),
		)
		schemas.SendError(c, http.StatusInternalServerError, "Failed to track batch magnet download")
		return nil
	}

	schemas.SendSuccess(c, fmt.Sprintf("Batch magnet added for %d episodes", len(targetEpisodes)), map[string]any{
		"infoHash":     infoHash,
		"episodeCount": len(targetEpisodes),
	})
	return nil
}

func (h *Handler) addMagnetTorrent(magnetURL string) error {
	if h.AddTorrentFunc != nil {
		return h.AddTorrentFunc(magnetURL)
	}
	torrentService, err := qbittorrentService.NewQBittorrentService(config.GetLogger())
	if err != nil {
		return err
	}
	return torrentService.AddTorrent(magnetURL)
}

func (h *Handler) addBatchMagnetTorrent(magnetURL string) error {
	if h.AddTorrentFunc != nil {
		return h.AddTorrentFunc(magnetURL)
	}
	torrentService, err := qbittorrentService.NewQBittorrentService(config.GetLogger())
	if err != nil {
		return err
	}
	return torrentService.AddBatchTorrent(magnetURL)
}

func (h *Handler) deleteMagnetTorrent(hash string, deleteFiles bool) error {
	if h.DeleteTorrentFunc != nil {
		return h.DeleteTorrentFunc(hash, deleteFiles)
	}
	torrentService, err := qbittorrentService.NewQBittorrentService(config.GetLogger())
	if err != nil {
		return err
	}
	return torrentService.DeleteTorrent(hash, deleteFiles)
}
