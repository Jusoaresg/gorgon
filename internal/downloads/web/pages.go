package web

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/external/qbittorrent/schema"
	qbittorrentService "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	blacklistModel "github.com/jusoaresg/gorgon/internal/blacklist/model"
	blacklistRepository "github.com/jusoaresg/gorgon/internal/blacklist/repository"
	"github.com/jusoaresg/gorgon/internal/downloads/service"
	episodeEvents "github.com/jusoaresg/gorgon/internal/episode/events"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeService "github.com/jusoaresg/gorgon/internal/episode/service"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	epContentRepository "github.com/jusoaresg/gorgon/internal/episode_content/repository"
	historyService "github.com/jusoaresg/gorgon/internal/history/service"
	"github.com/jusoaresg/gorgon/internal/scheduler/jobs"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	telegramSchema "github.com/jusoaresg/gorgon/external/telegram/schema"
	telegramService "github.com/jusoaresg/gorgon/external/telegram/service"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/utils"
	"github.com/jusoaresg/gorgon/views"
	"github.com/labstack/echo/v4"
)

const orphanMinAge = 5 * time.Minute

type DownloadsData struct {
	Items            []service.DownloadItem
	OrphanedTorrents []schema.CheckTorrentResponse
	Summary          service.DownloadsSummary
	ErrorMessage     string
}

func (h *Handler) DownloadsRoute(c echo.Context) error {
	items, orphans, summary, err := h.fetchDownloadItems()
	errorMessage := ""
	if err != nil {
		errorMessage = "Unable to reach the torrent client. Configure qBittorrent in Settings."
	}

	return views.Render(c, views.View{
		Layout:    "layout",
		Default:   "downloads",
		Templates: map[string]string{"download-items": "download-items"},
		Data:      DownloadsData{Items: items, OrphanedTorrents: orphans, Summary: summary, ErrorMessage: errorMessage},
		Styles:    []string{"downloads.css"},
	})
}

func (h *Handler) DownloadsItemsHTMX(c echo.Context) error {
	items, orphans, summary, err := h.fetchDownloadItems()
	if err != nil {
		return c.Render(http.StatusOK, "download-items", views.PageData{Data: DownloadsData{Items: []service.DownloadItem{}}})
	}

	return c.Render(http.StatusOK, "download-items", views.PageData{Data: DownloadsData{Items: items, OrphanedTorrents: orphans, Summary: summary}})
}

func (h *Handler) CleanOrphanedDownloads(c echo.Context) error {
	logger := config.GetLogger()

	torrentService, err := qbittorrentService.NewQBittorrentService(logger)
	if err != nil {
		logger.Error("failed to create qbittorrent service for cleaning orphaned torrents", slog.String("error", err.Error()))
		return c.Render(http.StatusOK, "download-items", views.PageData{Data: DownloadsData{
			Items:        []service.DownloadItem{},
			ErrorMessage: "Unable to reach the torrent client. Configure qBittorrent in Settings.",
		}})
	}

	var torrents []schema.CheckTorrentResponse
	if err := torrentService.CheckTorrentsWithCategory("all", "gorgon", &torrents); err != nil {
		logger.Error("failed to fetch torrents for cleaning orphaned torrents", slog.String("error", err.Error()))
		return c.Render(http.StatusOK, "download-items", views.PageData{Data: DownloadsData{
			Items:        []service.DownloadItem{},
			ErrorMessage: "Unable to reach the torrent client. Configure qBittorrent in Settings.",
		}})
	}

	orphans, err := h.Service.FindOrphanedTorrents(torrents, orphanMinAge, time.Now())
	if err != nil {
		logger.Error("failed to identify orphaned torrents", slog.String("error", err.Error()))
	} else if len(orphans) > 0 {
		hashes := make([]string, 0, len(orphans))
		for _, orphan := range orphans {
			hashes = append(hashes, orphan.Hash)
		}
		if err := torrentService.DeleteTorrents(hashes, true); err != nil {
			logger.Error("failed to delete orphaned torrents", slog.Int("count", len(hashes)), slog.String("error", err.Error()))
		} else {
			logger.Info("cleaned orphaned torrents manually", slog.Int("count", len(hashes)), slog.Any("hashes", hashes))
		}
	}

	items, remainingOrphans, summary, fetchErr := h.fetchDownloadItems()
	if fetchErr != nil {
		return c.Render(http.StatusOK, "download-items", views.PageData{Data: DownloadsData{Items: []service.DownloadItem{}}})
	}

	return c.Render(http.StatusOK, "download-items", views.PageData{Data: DownloadsData{
		Items:            items,
		OrphanedTorrents: remainingOrphans,
		Summary:          summary,
	}})
}

func (h *Handler) PauseDownload(c echo.Context) error {
	logger := config.GetLogger()

	hash := c.FormValue("hash")
	if hash == "" {
		schemas.SendError(c, 400, "Missing torrent hash")
		return nil
	}

	torrentService, err := qbittorrentService.NewQBittorrentService(logger)
	if err != nil {
		logger.Error("failed to create qbittorrent service for pausing download", slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Torrent client not available")
		return nil
	}

	if err := torrentService.PauseTorrent(hash); err != nil {
		logger.Error("failed to pause torrent in client", slog.String("hash", hash), slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Failed to pause download")
		return nil
	}

	schemas.SendSuccess(c, "Pause Download", map[string]any{
		"toastMessage": "Download paused",
	})
	return nil
}

func (h *Handler) ResumeDownload(c echo.Context) error {
	logger := config.GetLogger()

	hash := c.FormValue("hash")
	if hash == "" {
		schemas.SendError(c, 400, "Missing torrent hash")
		return nil
	}

	torrentService, err := qbittorrentService.NewQBittorrentService(logger)
	if err != nil {
		logger.Error("failed to create qbittorrent service for resuming download", slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Torrent client not available")
		return nil
	}

	if err := torrentService.ResumeTorrent(hash); err != nil {
		logger.Error("failed to resume torrent in client", slog.String("hash", hash), slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Failed to resume download")
		return nil
	}

	schemas.SendSuccess(c, "Resume Download", map[string]any{
		"toastMessage": "Download resumed",
	})
	return nil
}

func (h *Handler) ImportDownload(c echo.Context) error {
	logger := config.GetLogger()

	hash := c.FormValue("hash")
	if hash == "" {
		schemas.SendError(c, 400, "Missing torrent hash")
		return nil
	}

	episodeTorrent, err := h.EpisodeTorrentRepo.GetByHash(hash)
	if err != nil || episodeTorrent.EpisodeId == 0 {
		logger.Error("no episode torrent found for import", slog.String("hash", hash))
		schemas.SendError(c, 404, "No tracked episode found for this download")
		return nil
	}

	episode, err := h.EpisodeRepo.GetByID(episodeTorrent.EpisodeId)
	if err != nil {
		logger.Error("failed to get episode for import", slog.Int64("episode_id", episodeTorrent.EpisodeId), slog.String("error", err.Error()))
		schemas.SendError(c, 404, "Episode not found")
		return nil
	}

	torrentService, err := qbittorrentService.NewQBittorrentService(logger)
	if err != nil {
		logger.Error("failed to create qbittorrent service for importing download", slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Torrent client not available")
		return nil
	}

	if err := jobs.ProcessSingleSnatchedDownload(&episode, torrentService); err != nil {
		logger.Error("failed to process single snatched download manually", slog.String("hash", hash), slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Failed to import episode")
		return nil
	}

	schemas.SendSuccess(c, "Import Download", map[string]any{
		"toastMessage": "Episode imported successfully",
	})
	return nil
}

func (h *Handler) RemoveDownload(c echo.Context) error {
	logger := config.GetLogger()

	hash := c.FormValue("hash")
	if hash == "" {
		schemas.SendError(c, 400, "Missing torrent hash")
		return nil
	}

	torrentService, err := qbittorrentService.NewQBittorrentService(logger)
	if err != nil {
		logger.Error("failed to create qbittorrent service for removing download", slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Torrent client not available")
		return nil
	}

	if err := torrentService.DeleteTorrent(hash, true); err != nil {
		logger.Error("failed to delete torrent from client", slog.String("hash", hash), slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Failed to remove torrent")
		return nil
	}

	toastMsg := "Download removed"
	episodeTorrents, err := h.EpisodeTorrentRepo.ListByHash(hash)
	if err == nil && len(episodeTorrents) > 0 {
		epContentRepo := epContentRepository.NewEpisodeContentRepository(h.DB)
		cfg, cfgErr := config.LoadConfig()
		showRepo := showRepository.NewShowRepository(h.DB)

		for _, episodeTorrent := range episodeTorrents {
			if episodeTorrent.EpisodeId == 0 {
				continue
			}
			episode, err := h.EpisodeRepo.GetByID(episodeTorrent.EpisodeId)
			if err != nil {
				if delErr := h.EpisodeTorrentRepo.DeleteByEpisodeID(episodeTorrent.EpisodeId); delErr != nil {
					logger.Error("failed to delete episode torrent", slog.String("error", delErr.Error()))
				}
				continue
			}

			episodeContents, _ := epContentRepo.ListByEpisodeId(episode.ID)
			hasDownloadedFallback := episode.Tracking == episodeModel.TrackingSnatched && (episodeTorrent.HasPrevious() || len(episodeContents) > 0)

			if hasDownloadedFallback {
				var restoredInfoUrl string
				if episodeTorrent.HasPrevious() {
					if _, err := h.EpisodeTorrentRepo.RestorePrevious(episode.ID); err != nil {
						logger.Error("failed to restore previous episode torrent", slog.String("error", err.Error()))
					} else {
						restoredInfoUrl = episodeTorrent.PreviousInfoUrl
					}
				} else {
					_ = h.EpisodeTorrentRepo.DeleteByEpisodeID(episode.ID)
				}

				episode.Tracking = episodeModel.TrackingDownloaded
				if err := h.EpisodeRepo.Update(episode); err != nil {
					logger.Error("failed to restore episode tracking to downloaded", slog.Int64("episode_id", episode.ID), slog.String("error", err.Error()))
				} else {
					episodeEvents.EmitEpisodeTrackingUpdatedEvent(episode.ID, episode.Tracking, restoredInfoUrl)
				}
				toastMsg = "Upgrade cancelled — kept previous episode"
			} else {
				if err := h.EpisodeTorrentRepo.DeleteByEpisodeID(episodeTorrent.EpisodeId); err != nil {
					logger.Error("failed to delete episode torrent", slog.String("error", err.Error()))
				}

				if cfgErr == nil {
					show, showErr := showRepo.GetById(episode.ShowID)
					if showErr == nil {
						for _, ec := range episodeContents {
							_ = utils.DeleteSymlink(cfg.ShowsFolder, show.Name, episode, ec)
							_ = epContentRepo.DeleteById(ec.ID)
						}
						_ = utils.DeleteSymlink(cfg.ShowsFolder, show.Name, episode, epContentModel.EpisodeContent{})
						_ = utils.CleanBrokenSymlinksInSeason(cfg.ShowsFolder, show.Name, episode.Season)
					}
				}

				episode.Tracking = episodeModel.TrackingSkipped
				if err := h.EpisodeRepo.Update(episode); err != nil {
					logger.Error("failed to reset episode tracking to skipped", slog.Int64("episode_id", episode.ID), slog.String("error", err.Error()))
				} else {
					episodeEvents.EmitEpisodeTrackingUpdatedEvent(episode.ID, episode.Tracking, "")
				}
			}
		}
	}

	schemas.SendSuccess(c, "Remove Download", map[string]any{
		"toastMessage": toastMsg,
	})
	return nil
}

func (h *Handler) BlacklistDownload(c echo.Context) error {
	logger := config.GetLogger()

	hash := c.FormValue("hash")
	if hash == "" {
		schemas.SendError(c, 400, "Missing torrent hash")
		return nil
	}

	torrentService, err := qbittorrentService.NewQBittorrentService(logger)
	if err != nil {
		logger.Error("failed to create qbittorrent service for blacklisting download", slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Torrent client not available")
		return nil
	}

	if err := torrentService.DeleteTorrent(hash, true); err != nil {
		logger.Error("failed to delete torrent from client", slog.String("hash", hash), slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Failed to remove torrent")
		return nil
	}

	toastMsg := "Release blacklisted — searching for another"
	episodeTorrents, err := h.EpisodeTorrentRepo.ListByHash(hash)
	if err == nil && len(episodeTorrents) > 0 {
		blRepo := blacklistRepository.NewBlacklistRepository(h.DB)
		epContentRepo := epContentRepository.NewEpisodeContentRepository(h.DB)
		showRepo := showRepository.NewShowRepository(h.DB)
		isBatch := len(episodeTorrents) > 1 || episodeTorrents[0].IsBatch

		for idx, episodeTorrent := range episodeTorrents {
			if episodeTorrent.EpisodeId == 0 {
				continue
			}
			episode, epErr := h.EpisodeRepo.GetByID(episodeTorrent.EpisodeId)
			if epErr != nil {
				_ = h.EpisodeTorrentRepo.DeleteByEpisodeID(episodeTorrent.EpisodeId)
				continue
			}

			if idx == 0 {
				epIDCopy := episode.ID
				_, _ = blRepo.Create(blacklistModel.ReleaseBlacklist{
					ShowID:       episode.ShowID,
					EpisodeID:    &epIDCopy,
					InfoHash:     episodeTorrent.Hash,
					ReleaseTitle: episodeTorrent.Title,
					Indexer:      episodeTorrent.Indexer,
					Reason:       "manual blacklist",
					CreatedAt:    time.Now().Unix(),
				})
			}

			episodeContents, _ := epContentRepo.ListByEpisodeId(episode.ID)
			hasDownloadedFallback := episode.Tracking == episodeModel.TrackingSnatched && (episodeTorrent.HasPrevious() || len(episodeContents) > 0)

			var restoredInfoUrl string
			if hasDownloadedFallback {
				if episodeTorrent.HasPrevious() {
					_, _ = h.EpisodeTorrentRepo.RestorePrevious(episode.ID)
					restoredInfoUrl = episodeTorrent.PreviousInfoUrl
				} else {
					_ = h.EpisodeTorrentRepo.DeleteByEpisodeID(episode.ID)
				}
				episode.Tracking = episodeModel.TrackingDownloaded
			} else {
				_ = h.EpisodeTorrentRepo.DeleteByEpisodeID(episode.ID)
				episode.Tracking = episodeModel.TrackingWanted
			}

			if err := h.EpisodeRepo.Update(episode); err == nil {
				episodeEvents.EmitEpisodeTrackingUpdatedEvent(episode.ID, episode.Tracking, restoredInfoUrl)
			}

			if idx == 0 {
				showName := ""
				if s, err := showRepo.GetById(episode.ShowID); err == nil {
					showName = s.Name
				}

				histSvc := historyService.NewHistoryService(h.DB, logger)
				if _, err := histSvc.RecordBlacklisted(
					episode.ShowID,
					episode.ID,
					showName,
					episode.Season,
					episode.Number,
					episodeTorrent.Title,
					episodeTorrent.Hash,
					episodeTorrent.Indexer,
					"manual blacklist",
					true,
				); err != nil {
					logger.Warn("failed to record manual blacklist history event", slog.Int64("episode_id", episode.ID), slog.String("error", err.Error()))
				}

				go func(epCopy episodeModel.Episode, sName, epTorrTitle, epTorrURL, epTorrIndexer string) {
					tgSvc, err := telegramService.NewTelegramService(logger)
					if err != nil {
						return
					}
					_ = tgSvc.SendReleaseBlacklisted(telegramSchema.ReleaseBlacklistedTemplateInput{
						ShowName:     sName,
						Season:       epCopy.Season,
						Episode:      epCopy.Number,
						EpisodeTitle: epCopy.Name,
						ReleaseTitle: epTorrTitle,
						ReleaseURL:   epTorrURL,
						Indexer:      epTorrIndexer,
						Reason:       "manual blacklist",
					})
				}(episode, showName, episodeTorrent.Title, episodeTorrent.InfoUrl, episodeTorrent.Indexer)

				if !episodeTorrent.IsManual && !isBatch {
					searchSvc := episodeService.NewEpisodeSearchService(
						h.DB,
						logger,
						&episodeService.EpisodeSearcher{},
						episodeService.NewEpisodeDownloader(h.DB),
						h.EpisodeRepo,
						showRepo,
					)
					go func(epID int) {
						_ = searchSvc.ProcessSingleEpisode(epID)
					}(int(episode.ID))
				} else if hasDownloadedFallback {
					toastMsg = "Release blacklisted — kept previous episode"
				} else {
					toastMsg = "Release blacklisted"
				}
			}
		}
	}

	schemas.SendSuccess(c, "Blacklist Download", map[string]any{
		"toastMessage": toastMsg,
	})
	return nil
}

func (h *Handler) fetchDownloadItems() ([]service.DownloadItem, []schema.CheckTorrentResponse, service.DownloadsSummary, error) {
	logger := config.GetLogger()

	torrentService, err := qbittorrentService.NewQBittorrentService(logger)
	if err != nil {
		logger.Warn("failed to create qbittorrent service for downloads page", slog.String("error", err.Error()))
		return []service.DownloadItem{}, []schema.CheckTorrentResponse{}, service.DownloadsSummary{}, err
	}

	var torrents []schema.CheckTorrentResponse
	if err := torrentService.CheckTorrentsWithCategory("all", "gorgon", &torrents); err != nil {
		logger.Warn("failed to fetch torrents for downloads page", slog.String("error", err.Error()))
		return []service.DownloadItem{}, []schema.CheckTorrentResponse{}, service.DownloadsSummary{}, err
	}

	items, err := h.Service.BuildDownloads(torrents)
	if err != nil {
		return []service.DownloadItem{}, []schema.CheckTorrentResponse{}, service.DownloadsSummary{}, err
	}

	h.Service.EnrichBatchProgress(items, torrentService.GetContent)

	orphans, err := h.Service.FindOrphanedTorrents(torrents, orphanMinAge, time.Now())
	if err != nil {
		logger.Warn("failed to find orphaned torrents for downloads page", slog.String("error", err.Error()))
		orphans = []schema.CheckTorrentResponse{}
	}

	summary := h.Service.ComputeSummary(items)
	return items, orphans, summary, nil
}
