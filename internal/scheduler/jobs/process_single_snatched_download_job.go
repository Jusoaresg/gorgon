package jobs

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/external/qbittorrent/schema"
	"github.com/jusoaresg/gorgon/external/qbittorrent/service"
	telegramSchema "github.com/jusoaresg/gorgon/external/telegram/schema"
	telegramService "github.com/jusoaresg/gorgon/external/telegram/service"
	blacklistModel "github.com/jusoaresg/gorgon/internal/blacklist/model"
	blacklistRepository "github.com/jusoaresg/gorgon/internal/blacklist/repository"
	"github.com/jusoaresg/gorgon/internal/episode/events"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	episodeService "github.com/jusoaresg/gorgon/internal/episode/service"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	epContentRepository "github.com/jusoaresg/gorgon/internal/episode_content/repository"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	"github.com/jusoaresg/gorgon/internal/filter"
	filterService "github.com/jusoaresg/gorgon/internal/filter/service"
	historyService "github.com/jusoaresg/gorgon/internal/history/service"
	"github.com/jusoaresg/gorgon/internal/paths"
	showModel "github.com/jusoaresg/gorgon/internal/show/model"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/pkg/concurrency"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/utils"
)

type StallEvaluationConfig struct {
	FreshReleaseGracePeriod time.Duration
	MetaDLTimeout           time.Duration
	StalledDLTimeout        time.Duration
	RecentReleaseTTLWindow  time.Duration
	RecentReleaseTTL        time.Duration
}

func DefaultStallConfig() StallEvaluationConfig {
	return StallEvaluationConfig{
		FreshReleaseGracePeriod: 60 * time.Minute,
		MetaDLTimeout:           25 * time.Minute,
		StalledDLTimeout:        60 * time.Minute,
		RecentReleaseTTLWindow:  24 * time.Hour,
		RecentReleaseTTL:        12 * time.Hour,
	}
}

// EvaluateStalledTorrent determines whether an in-progress torrent should be blacklisted due to a download stall,
// honoring a warm-up grace period for newly published RSS releases and tracking real byte progress.
func EvaluateStalledTorrent(
	torrent schema.CheckTorrentResponse,
	epTorrent episodeTorrentModel.EpisodeTorrent,
	cfg StallEvaluationConfig,
	now time.Time,
) (shouldBlacklist bool, reason string, nextStalledSince int64, nextAmountLeft int64, expiresAt *int64) {
	nextAmountLeft = torrent.AmountLeft

	// Client errors (including error and missingFiles) do not establish a bad release.
	// Only download stalls are eligible for blacklisting; other states reset the
	// timer so client downtime cannot count toward a subsequent stall timeout.
	// Check whether real byte progress occurred since last tick.
	isStalledState := torrent.State == "stalledDL" || torrent.State == "metaDL" || torrent.State == "forcedMetaDL"
	madeProgress := epTorrent.LastAmountLeft != -1 && torrent.AmountLeft >= 0 && torrent.AmountLeft < epTorrent.LastAmountLeft

	if !isStalledState || madeProgress {
		return false, "", 0, nextAmountLeft, nil
	}

	// Fresh RSS release protection (swarm warm-up)
	var pubTime time.Time
	hasPubTime := false
	if epTorrent.PublishDate != "" {
		if parsed, err := time.Parse(time.RFC3339, epTorrent.PublishDate); err == nil {
			pubTime = parsed
			hasPubTime = true
		}
	}

	if hasPubTime && now.Sub(pubTime) < cfg.FreshReleaseGracePeriod {
		// Release is brand new on the indexer; keep stall timer frozen at 0 during swarm warm-up
		return false, "", 0, nextAmountLeft, nil
	}

	// Start or continue stall timer
	stalledSince := epTorrent.StalledSince
	if stalledSince == 0 {
		return false, "", now.Unix(), nextAmountLeft, nil
	}

	stalledDuration := now.Sub(time.Unix(stalledSince, 0))

	// Helper to compute optional TTL for releases published within the last 24h
	computeTTL := func() *int64 {
		if hasPubTime && now.Sub(pubTime) <= cfg.RecentReleaseTTLWindow {
			exp := now.Add(cfg.RecentReleaseTTL).Unix()
			return &exp
		}
		return nil
	}

	// Evaluate state-specific timeouts
	if (torrent.State == "metaDL" || torrent.State == "forcedMetaDL") && stalledDuration >= cfg.MetaDLTimeout {
		return true, "metadata download timeout (metaDL)", stalledSince, nextAmountLeft, computeTTL()
	}

	timeout := cfg.StalledDLTimeout
	if torrent.Progress >= 0.50 {
		timeout = timeout * 2
	}

	if torrent.State == "stalledDL" && stalledDuration >= timeout {
		return true, "stalled download timeout (stalledDL)", stalledSince, nextAmountLeft, computeTTL()
	}

	return false, "", stalledSince, nextAmountLeft, nil
}

const torrentAddGracePeriod = 2 * time.Minute

func isWithinAddGracePeriod(createdAt int64, now time.Time) bool {
	if createdAt <= 0 {
		return false
	}
	return now.Sub(time.Unix(createdAt, 0)) < torrentAddGracePeriod
}

func isTorrentReadyForImport(torrent schema.CheckTorrentResponse) bool {
	if torrent.Progress < 1.0 {
		return false
	}
	switch torrent.State {
	case "moving", "checkingUP", "checkingDL", "checkingResumeData", "error", "missingFiles":
		return false
	default:
		return true
	}
}

func isTorrentEligibleForPartialBatchImport(torrent schema.CheckTorrentResponse) bool {
	if torrent.Progress <= 0 || torrent.Progress >= 1.0 {
		return false
	}
	switch torrent.State {
	case "moving", "checkingUP", "checkingDL", "checkingResumeData", "metaDL", "forcedMetaDL", "error", "missingFiles":
		return false
	default:
		return true
	}
}

func areBatchEpisodeFilesReadyOnDisk(downloadFolder string, files []epContentModel.EpisodeContent) bool {
	if len(files) == 0 || downloadFolder == "" {
		return false
	}
	for _, f := range files {
		if f.Progress < 1.0 {
			return false
		}
		downloadFile, err := filepath.Abs(filepath.Join(downloadFolder, f.Name))
		if err != nil {
			return false
		}
		info, err := os.Stat(downloadFile)
		if err != nil || info.IsDir() {
			return false
		}
	}
	return true
}

func ProcessSingleSnatchedDownload(ep *model.Episode, qbittorrentService *service.QBittorrentService) error {
	if ep.ID > 0 {
		unlock, acquired := concurrency.TryLockEpisode(ep.ID)
		if !acquired {
			return nil
		}
		defer unlock()
	}

	logger := config.GetLogger()
	safeDB := config.GetSafeDB()

	episodeRepo := episodeRepository.NewEpisodeRepository(safeDB.Db)
	episodeContentRepo := epContentRepository.NewEpisodeContentRepository(safeDB.Db)
	episodeTorrentRepo := episodeTorrentRepository.NewEpisodeTorrentRepository(safeDB.Db)

	// Re-check episode tracking after acquiring the lock to avoid re-importing
	// episodes already processed by a concurrent batch worker.
	if ep.ID > 0 {
		if freshEp, fetchErr := episodeRepo.GetByID(ep.ID); fetchErr == nil {
			if freshEp.Tracking != model.TrackingSnatched {
				return nil
			}
			*ep = freshEp
		}
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		return err
	}

	episodeTorrent, err := episodeTorrentRepo.GetByEpisodeID(ep.ID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			logger.Info(fmt.Sprintf("Episode S%02d E%02d %s has no torrent associated, resetting to skipped.", ep.Season, ep.Number, ep.Name))
			return resetToSkipped(ep, episodeRepo)
		}
		return err
	}

	// For batch torrents, serialize processing per torrent hash so concurrent workers
	// handling sibling episodes do not hammer qBittorrent or race on the same import.
	hashLocked := false
	if episodeTorrent.IsBatch && episodeTorrent.Hash != "" {
		unlockHash, acquired := concurrency.TryLockTorrentHash(episodeTorrent.Hash)
		if !acquired {
			return nil
		}
		defer unlockHash()
		hashLocked = true
	}

	var torrentResponse []schema.CheckTorrentResponse
	if err := qbittorrentService.CheckTorrentsWithHash("completed", episodeTorrent.Hash, &torrentResponse); err != nil {
		return err
	}

	if len(torrentResponse) == 0 {
		var anyTorrents []schema.CheckTorrentResponse
		if err := qbittorrentService.CheckTorrentsWithHash("all", episodeTorrent.Hash, &anyTorrents); err != nil {
			return err
		}

		if len(anyTorrents) == 0 {
			if isWithinAddGracePeriod(episodeTorrent.CreatedAt, time.Now()) {
				logger.Debug(
					"Torrent not yet visible in client; waiting for add grace period",
					slog.Int64("episode_id", ep.ID),
					slog.String("hash", episodeTorrent.Hash),
				)
				return nil
			}

			existingContents, _ := episodeContentRepo.ListByEpisodeId(ep.ID)
			if episodeTorrent.HasPrevious() || len(existingContents) > 0 {
				logger.Info(fmt.Sprintf("Upgrade torrent for episode S%02d E%02d %s no longer in torrent client, restoring previously downloaded episode.", ep.Season, ep.Number, ep.Name))
				return restorePreviousDownloaded(ep, episodeTorrent, episodeRepo, episodeTorrentRepo)
			}

			logger.Info(fmt.Sprintf("Episode S%02d E%02d %s no longer in torrent client, resetting to skipped.", ep.Season, ep.Number, ep.Name))

			if err := resetToSkipped(ep, episodeRepo); err != nil {
				return err
			}

			showRepo := showRepository.NewShowRepository(safeDB.Db)
			show, err := showRepo.GetById(ep.ShowID)
			if err == nil {
				_ = utils.DeleteSymlink(cfg.ShowsFolder, show.Name, *ep, epContentModel.EpisodeContent{})
				_ = utils.CleanBrokenSymlinksInSeason(cfg.ShowsFolder, show.Name, ep.Season)
			}

			if err := episodeTorrentRepo.DeleteByEpisodeID(ep.ID); err != nil {
				logger.Error("failed to delete episode torrent", slog.Int64("episode_id", ep.ID), slog.String("error", err.Error()))
				return err
			}

			return nil
		}

		activeTorrent := anyTorrents[0]
		now := time.Now()
		shouldBlacklist, reason, nextStalledSince, nextAmountLeft, expiresAt := EvaluateStalledTorrent(
			activeTorrent,
			episodeTorrent,
			DefaultStallConfig(),
			now,
		)

		if shouldBlacklist {
			// Siblings are updated below, so keep status changes on them out until this is done.
			if !hashLocked {
				unlockHash, acquired := concurrency.TryLockTorrentHash(episodeTorrent.Hash)
				if !acquired {
					return nil
				}
				defer unlockHash()
			}
			existingContents, _ := episodeContentRepo.ListByEpisodeId(ep.ID)
			hasDownloadedFallback := episodeTorrent.HasPrevious() || len(existingContents) > 0

			logger.Warn(
				"Blacklisting stalled or failed torrent",
				slog.Int64("episode_id", ep.ID),
				slog.Int64("show_id", ep.ShowID),
				slog.String("hash", episodeTorrent.Hash),
				slog.String("title", episodeTorrent.Title),
				slog.String("state", activeTorrent.State),
				slog.String("reason", reason),
				slog.Bool("is_manual", episodeTorrent.IsManual),
				slog.Bool("has_downloaded_fallback", hasDownloadedFallback),
			)

			siblings, unlockSiblings := lockSiblings(ep.ID, episodeTorrent.Hash, episodeTorrentRepo)
			defer unlockSiblings()
			anyDownloadedSibling := hasDownloadedFallback
			if !anyDownloadedSibling {
				for _, sib := range siblings {
					if sib.EpisodeId == ep.ID {
						continue
					}
					if sibEp, sibErr := episodeRepo.GetByID(sib.EpisodeId); sibErr == nil && sibEp.Tracking == model.TrackingDownloaded {
						anyDownloadedSibling = true
						break
					}
				}
			}

			// Another episode may have picked this torrent after the siblings were read.
			unlockClient := concurrency.LockTorrentsInClient(episodeTorrent.Hash)
			users, usersErr := episodeTorrentRepo.CountOtherEpisodesByHash(episodeTorrent.Hash, ep.ID)
			if usersErr == nil && users <= len(siblings)-1 {
				_ = qbittorrentService.DeleteTorrent(episodeTorrent.Hash, !anyDownloadedSibling)
			}

			releaseTitle := episodeTorrent.Title
			if releaseTitle == "" {
				releaseTitle = activeTorrent.Name
			}

			var restoredInfoUrl string
			type siblingUpdate struct {
				epID     int64
				tracking string
				infoURL  string
			}
			var siblingUpdates []siblingUpdate

			_ = concurrency.WithWriteLock(safeDB.Write, func() error {
				blRepo := blacklistRepository.NewBlacklistRepository(safeDB.Db)
				epIDCopy := ep.ID
				_, _ = blRepo.Create(blacklistModel.ReleaseBlacklist{
					ShowID:       ep.ShowID,
					EpisodeID:    &epIDCopy,
					InfoHash:     episodeTorrent.Hash,
					ReleaseTitle: releaseTitle,
					Indexer:      episodeTorrent.Indexer,
					Reason:       reason,
					CreatedAt:    now.Unix(),
					ExpiresAt:    expiresAt,
				})
				if hasDownloadedFallback {
					if episodeTorrent.HasPrevious() {
						_, _ = episodeTorrentRepo.RestorePrevious(ep.ID)
						restoredInfoUrl = episodeTorrent.PreviousInfoUrl
					} else {
						_ = episodeTorrentRepo.DeleteByEpisodeID(ep.ID)
					}
					ep.Tracking = model.TrackingDownloaded
				} else {
					_ = episodeTorrentRepo.DeleteByEpisodeID(ep.ID)
					ep.Tracking = model.TrackingWanted
				}
				_ = episodeRepo.Update(*ep)

				for _, sib := range siblings {
					if sib.EpisodeId == ep.ID {
						continue
					}
					sibEp, sibErr := episodeRepo.GetByID(sib.EpisodeId)
					if sibErr != nil {
						_ = episodeTorrentRepo.DeleteByEpisodeID(sib.EpisodeId)
						continue
					}
					sibContents, _ := episodeContentRepo.ListByEpisodeId(sibEp.ID)
					sibFallback := sib.HasPrevious() || len(sibContents) > 0
					var sibInfoURL string
					if sibFallback {
						if sib.HasPrevious() {
							_, _ = episodeTorrentRepo.RestorePrevious(sibEp.ID)
							sibInfoURL = sib.PreviousInfoUrl
						} else {
							_ = episodeTorrentRepo.DeleteByEpisodeID(sibEp.ID)
						}
						sibEp.Tracking = model.TrackingDownloaded
					} else {
						_ = episodeTorrentRepo.DeleteByEpisodeID(sibEp.ID)
						sibEp.Tracking = model.TrackingWanted
					}
					_ = episodeRepo.Update(sibEp)
					siblingUpdates = append(siblingUpdates, siblingUpdate{
						epID:     sibEp.ID,
						tracking: sibEp.Tracking,
						infoURL:  sibInfoURL,
					})
				}
				return nil
			})

			unlockClient()

			episode.EmitEpisodeTrackingUpdatedEvent(ep.ID, ep.Tracking, restoredInfoUrl)
			for _, su := range siblingUpdates {
				episode.EmitEpisodeTrackingUpdatedEvent(su.epID, su.tracking, su.infoURL)
			}

			showRepo := showRepository.NewShowRepository(safeDB.Db)
			showName := ""
			if s, err := showRepo.GetById(ep.ShowID); err == nil {
				showName = s.Name
			}

			histSvc := historyService.NewHistoryService(safeDB.Db, logger)
			_ = concurrency.WithWriteLock(safeDB.Write, func() error {
				if _, err := histSvc.RecordBlacklisted(
					ep.ShowID,
					ep.ID,
					showName,
					ep.Season,
					ep.Number,
					releaseTitle,
					episodeTorrent.Hash,
					episodeTorrent.Indexer,
					reason,
					false,
				); err != nil {
					logger.Warn("failed to record blacklist history event", slog.Int64("episode_id", ep.ID), slog.String("error", err.Error()))
				}
				return nil
			})

			go func(epCopy model.Episode, sName, relTitle, relURL, indexerName, blReason string) {
				tgService, err := telegramService.NewTelegramService(logger)
				if err != nil {
					return
				}
				if err := tgService.SendReleaseBlacklisted(telegramSchema.ReleaseBlacklistedTemplateInput{
					ShowName:     sName,
					Season:       epCopy.Season,
					Episode:      epCopy.Number,
					EpisodeTitle: epCopy.Name,
					ReleaseTitle: relTitle,
					ReleaseURL:   relURL,
					Indexer:      indexerName,
					Reason:       blReason,
				}); err != nil {
					logger.Error("failed to send telegram blacklist notification", slog.String("error", err.Error()))
				}
			}(*ep, showName, releaseTitle, episodeTorrent.InfoUrl, episodeTorrent.Indexer, reason)

			if !episodeTorrent.IsManual {
				searchSvc := episodeService.NewEpisodeSearchService(
					safeDB.Db,
					logger,
					&episodeService.EpisodeSearcher{},
					episodeService.NewEpisodeDownloader(safeDB.Db),
					episodeRepo,
					showRepo,
				)
				go func(episodeID int) {
					if err := searchSvc.ProcessSingleEpisode(episodeID); err != nil {
						logger.Error("Failed to re-search episode after blacklisting stalled torrent",
							slog.Int("episode_id", episodeID),
							slog.String("error", err.Error()),
						)
					}
				}(int(ep.ID))
			} else {
				logger.Info("Skipping automatic re-search after blacklisting stalled manual download",
					slog.Int64("episode_id", ep.ID),
					slog.Bool("restored_previous", hasDownloadedFallback),
				)
			}

			return nil
		}

		if nextStalledSince != episodeTorrent.StalledSince || nextAmountLeft != episodeTorrent.LastAmountLeft {
			_ = concurrency.WithWriteLock(safeDB.Write, func() error {
				return episodeTorrentRepo.UpdateStallState(ep.ID, nextStalledSince, nextAmountLeft)
			})
		}

		// Incremental batch import: while a batch torrent is still downloading, import any
		// individual episodes whose files have already reached 100% and exist on disk.
		if isTorrentEligibleForPartialBatchImport(activeTorrent) {
			siblings, _ := episodeTorrentRepo.ListByHash(episodeTorrent.Hash)
			if episodeTorrent.IsBatch || len(siblings) > 1 {
				if !hashLocked && episodeTorrent.Hash != "" {
					unlockHash, acquired := concurrency.TryLockTorrentHash(episodeTorrent.Hash)
					if !acquired {
						return nil
					}
					defer unlockHash()
				}
				if rawContents, contentErr := qbittorrentService.GetContent(activeTorrent.Hash); contentErr == nil && len(rawContents) > 0 {
					showRepo := showRepository.NewShowRepository(safeDB.Db)
					if show, showErr := showRepo.GetById(ep.ShowID); showErr == nil {
						if importErr := importBatchTorrent(
							ep,
							episodeTorrent,
							siblings,
							show,
							rawContents,
							cfg,
							qbittorrentService,
							episodeRepo,
							&episodeContentRepo,
							episodeTorrentRepo,
							true,
						); importErr != nil {
							logger.Warn("Partial batch import encountered an error",
								slog.Int64("show_id", ep.ShowID),
								slog.String("hash", episodeTorrent.Hash),
								slog.String("error", importErr.Error()),
							)
						}
					}
				}
			}
		}

		logger.Debug(fmt.Sprintf("Episode S%02d E%02d %s still downloading (state=%s).", ep.Season, ep.Number, ep.Name, activeTorrent.State))
		return nil
	}
	torrent := torrentResponse[0]

	if !isTorrentReadyForImport(torrent) {
		logger.Debug(
			"Torrent not yet ready for import, retrying next tick",
			slog.Int64("episode_id", ep.ID),
			slog.String("hash", torrent.Hash),
			slog.Float64("progress", float64(torrent.Progress)),
			slog.String("state", torrent.State),
		)
		return nil
	}

	if strings.EqualFold(torrent.Hash, episodeTorrent.Hash) {
		logger.Info(fmt.Sprintf("Episode S%02d E%02d %s found - Torrent: %s", ep.Season, ep.Number, ep.Name, torrent.Name))

		showRepo := showRepository.NewShowRepository(safeDB.Db)
		histSvc := historyService.NewHistoryService(safeDB.Db, logger)
		releaseTitle := episodeTorrent.Title
		if releaseTitle == "" {
			releaseTitle = torrent.Name
		}

		recordImportFailure := func(showName string, importErr error) {
			if importErr == nil {
				return
			}
			if showName == "" {
				if s, sErr := showRepo.GetById(ep.ShowID); sErr == nil {
					showName = s.Name
				}
			}
			_ = concurrency.WithWriteLock(safeDB.Write, func() error {
				if _, hErr := histSvc.RecordImportFailed(
					ep.ShowID,
					ep.ID,
					showName,
					ep.Season,
					ep.Number,
					releaseTitle,
					episodeTorrent.Hash,
					episodeTorrent.Indexer,
					importErr.Error(),
				); hErr != nil {
					logger.Warn("failed to record import_failed history event", slog.Int64("episode_id", ep.ID), slog.String("error", hErr.Error()))
				}
				return nil
			})
		}

		rawContents, err := qbittorrentService.GetContent(torrent.Hash)
		if err != nil {
			recordImportFailure("", err)
			return err
		}

		show, err := showRepo.GetById(ep.ShowID)
		if err != nil {
			recordImportFailure("", err)
			return err
		}

		siblings, _ := episodeTorrentRepo.ListByHash(episodeTorrent.Hash)
		isBatch := episodeTorrent.IsBatch || len(siblings) > 1

		if isBatch {
			if !hashLocked && episodeTorrent.Hash != "" {
				unlockHash, acquired := concurrency.TryLockTorrentHash(episodeTorrent.Hash)
				if !acquired {
					return nil
				}
				defer unlockHash()
			}
			return importBatchTorrent(
				ep,
				episodeTorrent,
				siblings,
				show,
				rawContents,
				cfg,
				qbittorrentService,
				episodeRepo,
				&episodeContentRepo,
				episodeTorrentRepo,
				false,
			)
		}

		contents := utils.FilterMediaContents(rawContents)
		if len(contents) == 0 {
			noMediaErr := fmt.Errorf("torrent %s for episode %d contains no importable media files", torrent.Hash, ep.ID)
			recordImportFailure(show.Name, noMediaErr)
			return noMediaErr
		}

		return importSingleEpisodeFiles(
			ep,
			episodeTorrent,
			releaseTitle,
			show,
			contents,
			cfg,
			qbittorrentService,
			episodeRepo,
			&episodeContentRepo,
			episodeTorrentRepo,
		)
	}
	logger.Info(fmt.Sprintf("Episode S%02d E%02d %s not found between the progress torrents.", ep.Season, ep.Number, ep.Name))
	return nil
}

// MatchBatchFilesToEpisodes matches all non-extra video and subtitle files in a batch torrent
// to their corresponding episodes using filter.MatchEpisode and filename-stem subtitle pairing.
func MatchBatchFilesToEpisodes(
	rawContents []epContentModel.EpisodeContent,
	episodes []model.Episode,
	showType string,
) map[int64][]epContentModel.EpisodeContent {
	return MatchBatchFilesToEpisodesWithMappings(rawContents, episodes, showType, nil)
}

// MatchBatchFilesToEpisodesWithMappings matches all non-extra video and subtitle files in a batch torrent
// to their corresponding episodes, applying optional per-show SeasonMappings.
func MatchBatchFilesToEpisodesWithMappings(
	rawContents []epContentModel.EpisodeContent,
	episodes []model.Episode,
	showType string,
	mappings []filter.SeasonMapping,
) map[int64][]epContentModel.EpisodeContent {
	videos, subtitles := utils.FilterAllMediaContents(rawContents)

	effectiveShowType := showType
	bestVideoByEp := matchBatchVideos(videos, episodes, effectiveShowType, mappings)
	// Fallback to anime episode matching if standard matching found no files
	// (e.g. an anime batch added to a show whose ShowType was left as "standard").
	if len(bestVideoByEp) == 0 && effectiveShowType != "anime" {
		if animeMatches := matchBatchVideos(videos, episodes, "anime", mappings); len(animeMatches) > 0 {
			bestVideoByEp = animeMatches
			effectiveShowType = "anime"
		}
	}

	matched := make(map[int64][]epContentModel.EpisodeContent, len(bestVideoByEp))
	for epID, v := range bestVideoByEp {
		matched[epID] = []epContentModel.EpisodeContent{v}
	}

	// Pair subtitles with their matched video by directory+stem first, then fall back to episode matcher.
	for _, sub := range subtitles {
		if filter.IsExtraMediaFile(sub.Name) {
			continue
		}
		subNorm := strings.ReplaceAll(sub.Name, "\\", "/")
		subDir := filepath.Dir(subNorm)
		subBase := filepath.Base(subNorm)
		subStem := strings.ToLower(strings.TrimSuffix(subBase, filepath.Ext(subBase)))

		paired := false
		for epID, vid := range bestVideoByEp {
			vidNorm := strings.ReplaceAll(vid.Name, "\\", "/")
			vidDir := filepath.Dir(vidNorm)
			vidBase := filepath.Base(vidNorm)
			vidStem := strings.ToLower(strings.TrimSuffix(vidBase, filepath.Ext(vidBase)))

			if subDir == vidDir && (subStem == vidStem || strings.HasPrefix(subStem, vidStem+".") || strings.HasPrefix(subStem, vidStem+"_") || strings.HasPrefix(subStem, vidStem+" ")) {
				matched[epID] = append(matched[epID], sub)
				paired = true
				break
			}
		}
		if paired {
			continue
		}

		for _, ep := range episodes {
			if _, hasVideo := bestVideoByEp[ep.ID]; !hasVideo {
				continue
			}
			if matchBatchFileToEpisode(sub.Name, ep.Season, ep.Number, effectiveShowType, mappings) {
				matched[ep.ID] = append(matched[ep.ID], sub)
				break
			}
		}
	}

	return matched
}

func matchBatchVideos(
	videos []epContentModel.EpisodeContent,
	episodes []model.Episode,
	showType string,
	mappings []filter.SeasonMapping,
) map[int64]epContentModel.EpisodeContent {
	bestVideoByEp := make(map[int64]epContentModel.EpisodeContent)
	for _, v := range videos {
		if filter.IsExtraMediaFile(v.Name) {
			continue
		}
		for _, ep := range episodes {
			if matchBatchFileToEpisode(v.Name, ep.Season, ep.Number, showType, mappings) {
				if existing, ok := bestVideoByEp[ep.ID]; !ok || v.Size > existing.Size {
					bestVideoByEp[ep.ID] = v
				}
				break
			}
		}
	}
	return bestVideoByEp
}

func matchBatchFileToEpisode(filePath string, season, episode int, showType string, mappings []filter.SeasonMapping) bool {
	return filter.MatchBatchFileToEpisodeWithMappings(filePath, season, episode, showType, mappings)
}

// lockSiblings locks the other episodes of a torrent and returns the rows that still
// point to it. The user may have picked another release for one of them meanwhile.
// The caller holds triggerID and the torrent hash lock, like importBatchTorrent.
func lockSiblings(triggerID int64, hash string, repo *episodeTorrentRepository.EpisodeTorrentRepository) ([]episodeTorrentModel.EpisodeTorrent, func()) {
	rows, _ := repo.ListByHash(hash)
	siblings := make([]episodeTorrentModel.EpisodeTorrent, 0, len(rows))
	var held []func()
	for _, row := range rows {
		if row.EpisodeId == triggerID {
			siblings = append(siblings, row)
			continue
		}
		unlock := concurrency.LockEpisode(row.EpisodeId)
		fresh, err := repo.GetByEpisodeID(row.EpisodeId)
		if err != nil || !strings.EqualFold(fresh.Hash, hash) {
			unlock()
			continue
		}
		held = append(held, unlock)
		siblings = append(siblings, fresh)
	}
	return siblings, func() {
		for _, unlock := range held {
			unlock()
		}
	}
}

func importBatchTorrent(
	triggerEp *model.Episode,
	triggerTorrent episodeTorrentModel.EpisodeTorrent,
	siblings []episodeTorrentModel.EpisodeTorrent,
	show showModel.Show,
	rawContents []epContentModel.EpisodeContent,
	cfg *schemas.ConfigFile,
	qbittorrentService *service.QBittorrentService,
	episodeRepo *episodeRepository.EpisodeRepository,
	episodeContentRepo *epContentRepository.EpisodeContentRepository,
	episodeTorrentRepo *episodeTorrentRepository.EpisodeTorrentRepository,
	partial bool,
) error {
	logger := config.GetLogger()
	safeDB := config.GetSafeDB()

	showType := "standard"
	var seasonMappings []filter.SeasonMapping
	if settings, err := filterService.ResolveSettings(safeDB.Db, show.ID); err == nil {
		if settings.ShowType != "" {
			showType = settings.ShowType
		}
		seasonMappings = settings.SeasonMappings
	}

	torrentByEpID := make(map[int64]episodeTorrentModel.EpisodeTorrent, len(siblings)+1)
	torrentByEpID[triggerEp.ID] = triggerTorrent
	for _, s := range siblings {
		torrentByEpID[s.EpisodeId] = s
	}

	var targetEpisodes []model.Episode
	seenEp := make(map[int64]bool)
	targetEpisodes = append(targetEpisodes, *triggerEp)
	seenEp[triggerEp.ID] = true

	for _, s := range siblings {
		if seenEp[s.EpisodeId] {
			continue
		}
		ep, err := episodeRepo.GetByID(s.EpisodeId)
		if err != nil {
			continue
		}
		if ep.Tracking != model.TrackingSnatched {
			continue
		}
		seenEp[ep.ID] = true
		targetEpisodes = append(targetEpisodes, ep)
	}

	matchable := leaveOutUnclearSeasons(rawContents, triggerTorrent.Title, show.ID, siblings, episodeRepo, seasonMappings)
	matchedByEpID := MatchBatchFilesToEpisodesWithMappings(matchable, targetEpisodes, showType, seasonMappings)
	if len(matchedByEpID) == 0 {
		if partial {
			return nil
		}
		if len(rawContents) == 0 {
			return fmt.Errorf("batch torrent %s for show %s has no files yet", triggerTorrent.Hash, show.Name)
		}
		// Go on, so every episode is released below instead of staying snatched for good.
		logger.Warn("Finished batch torrent matched no episodes", slog.String("hash", triggerTorrent.Hash), slog.String("show", show.Name))
	}

	var firstErr error
	for i := range targetEpisodes {
		targetEp := targetEpisodes[i]
		targetTorrent := torrentByEpID[targetEp.ID]

		// triggerEp is already locked by the caller; because this goroutine holds the
		// per-torrent-hash lock (and sibling workers bail out non-blockingly on TryLockTorrentHash),
		// locking each sibling episode here safely serializes without deadlocking.
		var unlock func()
		if targetEp.ID != triggerEp.ID {
			unlock = concurrency.LockEpisode(targetEp.ID)
			freshEp, fetchErr := episodeRepo.GetByID(targetEp.ID)
			if fetchErr != nil || freshEp.Tracking != model.TrackingSnatched {
				unlock()
				continue
			}
			// The user may have discarded this download and started another one meanwhile.
			if freshTorrent, torrErr := episodeTorrentRepo.GetByEpisodeID(targetEp.ID); torrErr != nil || !strings.EqualFold(freshTorrent.Hash, targetTorrent.Hash) {
				unlock()
				continue
			}
			targetEp = freshEp
		}

		matchedFiles := matchedByEpID[targetEp.ID]
		if len(matchedFiles) == 0 {
			if partial {
				if unlock != nil {
					unlock()
				}
				continue
			}
			logger.Warn("No matching media file found in completed batch torrent for episode",
				slog.Int64("episode_id", targetEp.ID),
				slog.Int("season", targetEp.Season),
				slog.Int("episode", targetEp.Number),
				slog.String("hash", targetTorrent.Hash),
			)
			existingContents, _ := episodeContentRepo.ListByEpisodeId(targetEp.ID)
			if targetTorrent.HasPrevious() || len(existingContents) > 0 {
				_ = restorePreviousDownloaded(&targetEp, targetTorrent, episodeRepo, episodeTorrentRepo)
			} else {
				// Nobody chose to skip this episode, so let the next search look for it again.
				_ = resetToWanted(&targetEp, episodeRepo)
				_ = concurrency.WithWriteLock(safeDB.Write, func() error {
					return episodeTorrentRepo.DeleteByEpisodeID(targetEp.ID)
				})
			}
			if unlock != nil {
				unlock()
			}
			continue
		}

		if partial && (cfg == nil || !areBatchEpisodeFilesReadyOnDisk(cfg.QBittorrentDownloadFolder, matchedFiles)) {
			if unlock != nil {
				unlock()
			}
			continue
		}

		if err := importSingleEpisodeFiles(
			&targetEp,
			targetTorrent,
			"",
			show,
			matchedFiles,
			cfg,
			qbittorrentService,
			episodeRepo,
			episodeContentRepo,
			episodeTorrentRepo,
		); err != nil {
			logger.Error("Failed to import episode from batch torrent",
				slog.Int64("episode_id", targetEp.ID),
				slog.Int("season", targetEp.Season),
				slog.Int("episode", targetEp.Number),
				slog.String("hash", targetTorrent.Hash),
				slog.String("error", err.Error()),
			)
			if firstErr == nil {
				firstErr = err
			}
		}

		if unlock != nil {
			unlock()
		}
	}

	return firstErr
}

func importSingleEpisodeFiles(
	ep *model.Episode,
	episodeTorrent episodeTorrentModel.EpisodeTorrent,
	releaseTitle string,
	show showModel.Show,
	contents []epContentModel.EpisodeContent,
	cfg *schemas.ConfigFile,
	qbittorrentService *service.QBittorrentService,
	episodeRepo *episodeRepository.EpisodeRepository,
	episodeContentRepo *epContentRepository.EpisodeContentRepository,
	episodeTorrentRepo *episodeTorrentRepository.EpisodeTorrentRepository,
) error {
	logger := config.GetLogger()
	safeDB := config.GetSafeDB()

	histSvc := historyService.NewHistoryService(safeDB.Db, logger)
	if releaseTitle == "" {
		releaseTitle = episodeTorrent.Title
	}
	recordImportFailure := func(importErr error) {
		_ = concurrency.WithWriteLock(safeDB.Write, func() error {
			if _, hErr := histSvc.RecordImportFailed(
				ep.ShowID,
				ep.ID,
				show.Name,
				ep.Season,
				ep.Number,
				releaseTitle,
				episodeTorrent.Hash,
				episodeTorrent.Indexer,
				importErr.Error(),
			); hErr != nil {
				logger.Warn("failed to record import_failed history event", slog.Int64("episode_id", ep.ID), slog.String("error", hErr.Error()))
			}
			return nil
		})
	}

	existingContents, _ := episodeContentRepo.ListByEpisodeId(ep.ID)
	hasDistinctPrevious := episodeTorrent.HasPrevious() && !strings.EqualFold(episodeTorrent.PreviousHash, episodeTorrent.Hash)
	wasUpgrade := len(existingContents) > 0 || hasDistinctPrevious

	anySameFile := false
	sameFileSet := make(map[string]bool)
	for _, ec := range existingContents {
		for _, newContent := range contents {
			if newContent.Name == ec.Name {
				sameFileSet[ec.Name] = true
				anySameFile = true
				break
			}
		}
	}

	var createdLinks []string
	createdLinkSet := make(map[string]bool, len(contents))
	cleanupCreatedLinks := func() {
		for _, p := range createdLinks {
			_ = os.Remove(p)
		}
	}

	for i := range contents {
		destPath, err := utils.UniqueSymlinkPathForEpisodeWithTemplate(cfg.ShowsFolder, show.Name, *ep, contents[i], createdLinkSet, cfg.EpisodeNamingTemplate)
		if err != nil {
			cleanupCreatedLinks()
			recordImportFailure(err)
			return err
		}
		episodeDownloadFile, err := paths.GetEpisodeDownloadFile(contents[i].Name)
		if err != nil {
			cleanupCreatedLinks()
			recordImportFailure(err)
			return err
		}

		if err := utils.CreateMediaLink(episodeDownloadFile, destPath, cfg.LinkMode); err != nil {
			logger.Error("Failed to create media link",
				slog.String("mode", cfg.LinkMode),
				slog.String("from", episodeDownloadFile),
				slog.String("to", destPath),
				slog.String("error", err.Error()),
			)
			cleanupCreatedLinks()
			recordImportFailure(err)
			return err
		}
		createdLinks = append(createdLinks, destPath)
		createdLinkSet[destPath] = true

		contents[i].FilePath = destPath
		contents[i].EpisodeId = ep.ID
	}

	ep.Tracking = model.TrackingDownloaded
	if err := concurrency.WithWriteLock(safeDB.Write, func() error {
		tx, err := safeDB.Db.Beginx()
		if err != nil {
			return err
		}
		defer tx.Rollback()

		if err := episodeRepo.UpdateTx(tx, *ep); err != nil {
			return err
		}
		if episodeTorrent.HasPrevious() && !hasDistinctPrevious {
			if err := episodeTorrentRepo.ClearPreviousTx(tx, ep.ID); err != nil {
				return err
			}
		}
		if err := episodeContentRepo.DeleteByEpisodeIDTx(tx, ep.ID); err != nil {
			return err
		}
		for _, content := range contents {
			if _, err := episodeContentRepo.CreateTx(tx, content); err != nil {
				return err
			}
		}
		return tx.Commit()
	}); err != nil {
		cleanupCreatedLinks()
		recordImportFailure(err)
		return err
	}

	previousHashShared := false
	unlockPrevious := func() {}
	if hasDistinctPrevious {
		unlockPrevious = concurrency.LockTorrentsInClient(episodeTorrent.PreviousHash)
		if others, countErr := episodeTorrentRepo.CountOtherEpisodesByHash(episodeTorrent.PreviousHash, ep.ID); countErr == nil && others > 0 {
			previousHashShared = true
		}
	}

	// Clean up obsolete links and download files only after the new links and DB transaction are committed
	downloadFolder, _ := paths.GetTorrentDownloadFolder()
	for _, ec := range existingContents {
		if cfg != nil && show.Name != "" {
			if oldPath, pathErr := utils.ResolveStoredLinkPath(cfg.ShowsFolder, show.Name, *ep, ec); pathErr == nil && !createdLinkSet[oldPath] {
				_ = os.Remove(oldPath)
			}
			if computedPath, pathErr := utils.SymlinkPathForEpisodeWithTemplate(cfg.ShowsFolder, show.Name, *ep, ec, cfg.EpisodeNamingTemplate); pathErr == nil && !createdLinkSet[computedPath] {
				_ = os.Remove(computedPath)
			}
		}
		if !previousHashShared && !sameFileSet[ec.Name] && downloadFolder != "" && ec.Name != "" {
			_, _ = utils.DeleteFile(downloadFolder, ec.Name)
		}
	}
	if cfg != nil && show.Name != "" {
		_ = utils.CleanBrokenSymlinksInSeason(cfg.ShowsFolder, show.Name, ep.Season)
	}

	if hasDistinctPrevious {
		if previousHashShared {
			if clearErr := concurrency.WithWriteLock(safeDB.Write, func() error {
				return episodeTorrentRepo.ClearPrevious(ep.ID)
			}); clearErr != nil {
				logger.Error("failed to clear previous torrent snapshot after upgrade",
					slog.Int64("episode_id", ep.ID),
					slog.String("error", clearErr.Error()),
				)
			}
		} else if delErr := qbittorrentService.DeleteTorrent(episodeTorrent.PreviousHash, !anySameFile); delErr != nil {
			logger.Error("failed to delete previous torrent from client after upgrade",
				slog.Int64("episode_id", ep.ID),
				slog.String("previous_hash", episodeTorrent.PreviousHash),
				slog.String("error", delErr.Error()),
			)
		} else if clearErr := concurrency.WithWriteLock(safeDB.Write, func() error {
			return episodeTorrentRepo.ClearPrevious(ep.ID)
		}); clearErr != nil {
			logger.Error("failed to clear previous torrent snapshot after upgrade",
				slog.Int64("episode_id", ep.ID),
				slog.String("error", clearErr.Error()),
			)
		}
	}

	unlockPrevious()

	episode.EmitEpisodeTrackingUpdatedEvent(ep.ID, model.TrackingDownloaded, episodeTorrent.InfoUrl)

	linkMode := cfg.LinkMode
	if linkMode == "" {
		linkMode = "symlink"
	}
	_ = concurrency.WithWriteLock(safeDB.Write, func() error {
		var hErr error
		if wasUpgrade {
			_, hErr = histSvc.RecordUpgraded(
				ep.ShowID,
				ep.ID,
				show.Name,
				ep.Season,
				ep.Number,
				episodeTorrent.PreviousTitle,
				releaseTitle,
				episodeTorrent.Hash,
				episodeTorrent.Indexer,
				linkMode,
				episodeTorrent.PreviousScore,
				episodeTorrent.Score,
			)
		} else {
			_, hErr = histSvc.RecordImported(
				ep.ShowID,
				ep.ID,
				show.Name,
				ep.Season,
				ep.Number,
				releaseTitle,
				episodeTorrent.Hash,
				episodeTorrent.Indexer,
				linkMode,
				episodeTorrent.Score,
			)
		}
		if hErr != nil {
			logger.Warn("failed to record import/upgrade history event", slog.Int64("episode_id", ep.ID), slog.String("error", hErr.Error()))
		}
		return nil
	})

	go func() {
		tgService, err := telegramService.NewTelegramService(logger)
		if err != nil {
			return
		}
		if err := tgService.SendEpisodeDownloaded(telegramSchema.EpisodeDownloadedTemplateInput{
			ShowName:     show.Name,
			Season:       ep.Season,
			Episode:      ep.Number,
			EpisodeTitle: ep.Name,
			IsUpgrade:    wasUpgrade,
			Score:        episodeTorrent.Score,
			ReleaseTitle: episodeTorrent.Title,
		}); err != nil {
			logger.Error("failed to send telegram episode downloaded notification", slog.String("error", err.Error()))
		}
	}()

	return nil
}

func restorePreviousDownloaded(
	ep *model.Episode,
	episodeTorrent episodeTorrentModel.EpisodeTorrent,
	episodeRepo *episodeRepository.EpisodeRepository,
	episodeTorrentRepo *episodeTorrentRepository.EpisodeTorrentRepository,
) error {
	logger := config.GetLogger()
	safeDB := config.GetSafeDB()

	var restoredInfoUrl string
	if err := concurrency.WithWriteLock(safeDB.Write, func() error {
		if episodeTorrent.HasPrevious() {
			if _, err := episodeTorrentRepo.RestorePrevious(ep.ID); err != nil {
				logger.Error("failed to restore previous episode torrent", slog.Int64("episode_id", ep.ID), slog.String("error", err.Error()))
				return err
			}
			restoredInfoUrl = episodeTorrent.PreviousInfoUrl
		} else {
			_ = episodeTorrentRepo.DeleteByEpisodeID(ep.ID)
		}

		ep.Tracking = model.TrackingDownloaded
		if err := episodeRepo.Update(*ep); err != nil {
			logger.Error("failed to restore episode tracking to downloaded", slog.Int64("episode_id", ep.ID), slog.String("error", err.Error()))
			return err
		}
		return nil
	}); err != nil {
		return err
	}

	episode.EmitEpisodeTrackingUpdatedEvent(ep.ID, model.TrackingDownloaded, restoredInfoUrl)
	return nil
}

func resetToSkipped(ep *model.Episode, episodeRepo *episodeRepository.EpisodeRepository) error {
	return resetTracking(ep, model.TrackingSkipped, episodeRepo)
}

func resetToWanted(ep *model.Episode, episodeRepo *episodeRepository.EpisodeRepository) error {
	return resetTracking(ep, model.TrackingWanted, episodeRepo)
}

func resetTracking(ep *model.Episode, tracking string, episodeRepo *episodeRepository.EpisodeRepository) error {
	logger := config.GetLogger()
	safeDB := config.GetSafeDB()

	if err := concurrency.WithWriteLock(safeDB.Write, func() error {
		ep.Tracking = tracking
		if err := episodeRepo.Update(*ep); err != nil {
			logger.Error("failed to reset episode tracking", slog.Int64("episode_id", ep.ID), slog.String("tracking", tracking), slog.String("error", err.Error()))
			return err
		}
		return nil
	}); err != nil {
		return err
	}

	episode.EmitEpisodeTrackingUpdatedEvent(ep.ID, tracking, "")

	return nil
}
