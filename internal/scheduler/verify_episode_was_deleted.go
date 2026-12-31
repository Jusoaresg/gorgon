package scheduler

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
	qbittorrentService "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepositoy "github.com/jusoaresg/gorgon/internal/episode/repository"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	epContentRepository "github.com/jusoaresg/gorgon/internal/episode_content/repository"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	historyService "github.com/jusoaresg/gorgon/internal/history/service"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/utils"
)

func VerifyEpisodeWasDeleted() {
	VerifyEpisodeWasDeletedWithDB(config.GetSQLite())
}

func VerifyEpisodeWasDeletedWithDB(db *sqlx.DB) {
	if db == nil {
		return
	}
	configFile, err := config.LoadConfig()
	if err != nil {
		return
	}
	removeEmptyShowFolders(db, configFile.ShowsFolder)
	verifyEpisodeWasDeletedWithDeps(db, configFile, func(logger *slog.Logger) (qbittorrentService.TorrentDeleter, error) {
		return qbittorrentService.NewQBittorrentService(logger)
	})
}

// removeEmptyShowFolders cleans up folders left without episodes, such as the ones created
// before Gorgon removed them by itself.
func removeEmptyShowFolders(db *sqlx.DB, showsFolder string) {
	if showsFolder == "" {
		return
	}
	shows, err := showRepository.NewShowRepository(db).List()
	if err != nil {
		return
	}
	for _, show := range shows {
		utils.RemoveEmptyShowFolders(showsFolder, show.Name)
	}
}

func verifyFolderAccessible(path string) error {
	if path == "" {
		return fmt.Errorf("folder path is empty")
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("path is not a directory: %s", path)
	}
	if _, err := os.ReadDir(path); err != nil {
		return err
	}
	return nil
}

func verifyEpisodeWasDeletedWithDeps(
	db *sqlx.DB,
	configFile *schemas.ConfigFile,
	newQbitClient func(*slog.Logger) (qbittorrentService.TorrentDeleter, error),
) {
	if db == nil || configFile == nil {
		return
	}
	logger := config.GetLogger().WithGroup("scheduler").With("name", "VerifyEpisodeWasDeleted")

	episodeRepo := episodeRepositoy.NewEpisodeRepository(db)
	episodeTorrentRepo := episodeTorrentRepository.NewEpisodeTorrentRepository(db)
	showRepo := showRepository.NewShowRepository(db)
	episodes, err := episodeRepo.ListByTracking(model.TrackingDownloaded)
	if err != nil || len(episodes) == 0 {
		return
	}

	if err := verifyFolderAccessible(configFile.ShowsFolder); err != nil {
		logger.Warn("Shows folder is not accessible; aborting deleted-episode check",
			slog.String("shows_folder", configFile.ShowsFolder),
			slog.String("error", err.Error()),
		)
		return
	}
	if err := verifyFolderAccessible(configFile.QBittorrentDownloadFolder); err != nil {
		logger.Warn("Download folder is not accessible; aborting deleted-episode check",
			slog.String("download_folder", configFile.QBittorrentDownloadFolder),
			slog.String("error", err.Error()),
		)
		return
	}

	episodeContentRepo := epContentRepository.NewEpisodeContentRepository(db)

	var (
		qbitClient     qbittorrentService.TorrentDeleter
		qbitClientInit bool
		qbitClientErr  error
	)
	getQbitClient := func() (qbittorrentService.TorrentDeleter, error) {
		if !qbitClientInit {
			qbitClientInit = true
			qbitClient, qbitClientErr = newQbitClient(logger)
		}
		return qbitClient, qbitClientErr
	}

	for _, episode := range episodes {
		contents, err := episodeContentRepo.ListByEpisodeId(episode.ID)
		if err != nil || len(contents) == 0 {
			continue
		}

		show, _ := showRepo.GetById(episode.ShowID)
		if show.Name != "" && configFile.ShowsFolder != "" {
			_ = utils.MigrateShowFolder(configFile.ShowsFolder, show.Name, show.Name)
		}

		allMissing := true
		for _, episode_content := range contents {
			if episode_content.Name == "" {
				continue
			}

			destExists := false
			if show.Name != "" && configFile.ShowsFolder != "" {
				reconciledPath, recErr := utils.ReconcileEpisodeLinkWithTemplate(
					configFile.ShowsFolder,
					configFile.QBittorrentDownloadFolder,
					show.Name,
					show.Name,
					episode,
					episode,
					episode_content,
					configFile.LinkMode,
					configFile.EpisodeNamingTemplate,
				)
				if recErr == nil && reconciledPath != "" {
					if episode_content.FilePath != reconciledPath {
						episode_content.FilePath = reconciledPath
						_ = episodeContentRepo.Update(episode_content)
					}
					if _, statErr := os.Stat(reconciledPath); statErr == nil {
						destExists = true
					}
				}
			}

			fileFolder := filepath.Join(configFile.QBittorrentDownloadFolder, episode_content.Name)
			filePath, _ := filepath.Abs(fileFolder)
			_, downloadStatErr := os.Stat(filePath)

			if destExists || !os.IsNotExist(downloadStatErr) {
				allMissing = false
			}
		}

		if !allMissing {
			continue
		}

		var epTorrent episodeTorrentModel.EpisodeTorrent
		if fetchedTorr, torrErr := episodeTorrentRepo.GetByEpisodeID(episode.ID); torrErr == nil {
			epTorrent = fetchedTorr
			var hashesToDelete []string
			for _, hash := range epTorrent.AllHashes() {
				if others, countErr := episodeTorrentRepo.CountOtherEpisodesByHash(hash, episode.ID); countErr == nil && others > 0 {
					continue
				}
				hashesToDelete = append(hashesToDelete, hash)
			}
			if len(hashesToDelete) > 0 {
				qbit, qErr := getQbitClient()
				if qErr != nil || qbit == nil {
					logger.Warn(
						"qBittorrent client unavailable; deferring episode deletion check",
						slog.Int64("episode_id", episode.ID),
						slog.Any("hashes", hashesToDelete),
						slog.Any("error", qErr),
					)
					continue
				}
				if delErr := qbit.DeleteTorrents(hashesToDelete, true); delErr != nil {
					logger.Error(
						"Failed to delete orphaned torrent from qBittorrent; will retry on next check",
						slog.Int64("episode_id", episode.ID),
						slog.Any("hashes", hashesToDelete),
						slog.String("error", delErr.Error()),
					)
					continue
				}
			}
		}

		episode.SetNotInstalled()

		if err := episodeRepo.Update(episode); err != nil {
			continue
		}

		if show.Name != "" {
			for _, episode_content := range contents {
				_ = utils.DeleteSymlink(configFile.ShowsFolder, show.Name, episode, episode_content)
			}
			_ = utils.DeleteSymlink(configFile.ShowsFolder, show.Name, episode, epContentModel.EpisodeContent{})
			_ = utils.CleanBrokenSymlinksInSeason(configFile.ShowsFolder, show.Name, episode.Season)
		}

		for _, episode_content := range contents {
			_ = episodeContentRepo.DeleteById(episode_content.ID)
		}
		_ = episodeTorrentRepo.DeleteByEpisodeID(episode.ID)

		histSvc := historyService.NewHistoryService(db, logger)
		if _, err := histSvc.RecordDeleted(
			episode.ShowID,
			episode.ID,
			show.Name,
			episode.Season,
			episode.Number,
			epTorrent.Title,
			epTorrent.Hash,
			epTorrent.Indexer,
			"disk_missing",
			"episode files removed from disk",
		); err != nil {
			logger.Warn("failed to record deleted history event", slog.Int64("episode_id", episode.ID), slog.String("error", err.Error()))
		}

		logger.Info(
			"Episode file not found, setting tracking to skipped",
			slog.Int64("showID", episode.ShowID),
			slog.Int("episodeNumber", episode.Number),
			slog.String("episodeName", episode.Name),
		)
	}
}
