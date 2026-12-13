package service

import (
	"errors"
	"log/slog"
	"strings"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/external/prowlarr/schema"
	qbittorrentService "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
)

func prepareSearchResponseForDownload(response *schema.SearchResponse) (string, error) {
	torrentURL := response.TorrentURL()
	if torrentURL == "" {
		return "", errors.New("search response has no torrent download URL")
	}
	infoHash := response.ResolvedInfoHash()
	if infoHash == "" {
		return "", errors.New("search response has no torrent info hash")
	}
	response.InfoHash = infoHash
	return torrentURL, nil
}

type EpisodeDownloaderInterface interface {
	DownloadEpisode(ep model.Episode, response schema.SearchResponse, score ...int) error
	DownloadEpisodeTorrent(ep model.Episode, response schema.SearchResponse, score ...int) error
	DownloadBatchTorrent(episodes []model.Episode, response schema.SearchResponse, score int, isManual bool) error
	UpgradeEpisode(ep model.Episode, response schema.SearchResponse, newScore int, upgrade ...UpgradeInfo) error
}

type EpisodeDownloader struct {
	db *sqlx.DB
}

func NewEpisodeDownloader(db ...*sqlx.DB) *EpisodeDownloader {
	var d *sqlx.DB
	if len(db) > 0 {
		d = db[0]
	}
	return &EpisodeDownloader{db: d}
}

func (d *EpisodeDownloader) getDB() *sqlx.DB {
	if d != nil && d.db != nil {
		return d.db
	}
	return config.GetSQLite()
}

func (d *EpisodeDownloader) DownloadEpisode(ep model.Episode, response schema.SearchResponse, score ...int) error {
	logger := config.GetLogger()

	torrentURL, err := prepareSearchResponseForDownload(&response)
	if err != nil {
		return err
	}

	torrentService, err := qbittorrentService.NewQBittorrentService(logger)
	if err != nil {
		return err
	}

	if err := torrentService.AddTorrent(torrentURL); err != nil {
		logger.Error("failed to add torrent",
			slog.String("component", "downloader"),
			slog.Int64("show_id", ep.ShowID),
			slog.Int64("episode_id", ep.ID),
			slog.String("title", response.Title),
			slog.String("error", err.Error()),
		)
		return err
	}

	logger.Info("added torrent to torrent client",
		slog.String("component", "downloader"),
		slog.Int64("show_id", ep.ShowID),
		slog.Int64("episode_id", ep.ID),
		slog.String("title", response.Title),
	)

	if err := SnatchEpisode(&ep, response, score...); err != nil {
		if err := torrentService.DeleteTorrent(response.InfoHash, true); err != nil {
			return err
		}
		return err
	}

	return nil
}

func (d *EpisodeDownloader) DownloadEpisodeTorrent(ep model.Episode, response schema.SearchResponse, score ...int) error {
	logger := config.GetLogger()

	torrentURL, err := prepareSearchResponseForDownload(&response)
	if err != nil {
		return err
	}

	torrentService, err := qbittorrentService.NewQBittorrentService(logger)
	if err != nil {
		return err
	}

	if err := torrentService.AddTorrent(torrentURL); err != nil {
		logger.Error("failed to add manual torrent",
			slog.String("component", "downloader"),
			slog.Int64("show_id", ep.ShowID),
			slog.Int64("episode_id", ep.ID),
			slog.String("title", response.Title),
			slog.String("error", err.Error()),
		)
		return err
	}

	logger.Info("added manual torrent to torrent client",
		slog.String("component", "downloader"),
		slog.Int64("show_id", ep.ShowID),
		slog.Int64("episode_id", ep.ID),
		slog.String("title", response.Title),
	)

	s := 0
	if len(score) > 0 {
		s = score[0]
	}

	if err := SnatchEpisodeManual(&ep, response, s); err != nil {
		if delErr := torrentService.DeleteTorrent(response.InfoHash, true); delErr != nil {
			return delErr
		}
		return err
	}

	return nil
}

func (d *EpisodeDownloader) DownloadBatchTorrent(episodes []model.Episode, response schema.SearchResponse, score int, isManual bool) error {
	if len(episodes) == 0 {
		return errors.New("no target episodes specified for batch download")
	}

	logger := config.GetLogger()

	torrentURL, err := prepareSearchResponseForDownload(&response)
	if err != nil {
		return err
	}

	torrentService, err := qbittorrentService.NewQBittorrentService(logger)
	if err != nil {
		return err
	}

	if err := torrentService.AddBatchTorrent(torrentURL); err != nil {
		logger.Error("failed to add batch torrent", slog.String("error", err.Error()))
		return err
	}

	logger.Info("added batch torrent to torrent client",
		slog.String("title", response.Title),
		slog.Int("episode_count", len(episodes)),
	)

	if err := SnatchBatchEpisodes(episodes, response, score, isManual); err != nil {
		if delErr := torrentService.DeleteTorrent(response.InfoHash, true); delErr != nil {
			return delErr
		}
		return err
	}

	return nil
}

func (d *EpisodeDownloader) UpgradeEpisode(ep model.Episode, response schema.SearchResponse, newScore int, upgrade ...UpgradeInfo) error {
	logger := config.GetLogger()

	torrentURL, err := prepareSearchResponseForDownload(&response)
	if err != nil {
		return err
	}

	torrentService, err := qbittorrentService.NewQBittorrentService(logger)
	if err != nil {
		return err
	}

	// If superseding an in-progress snatched torrent (not the downloaded one), record its hash
	// so we can remove the superseded download once the new torrent is safely added.
	var supersededSnatchedHash string
	if db := d.getDB(); db != nil {
		tracking := ep.Tracking
		epRepo := episodeRepository.NewEpisodeRepository(db)
		if currentEp, err := epRepo.GetByID(ep.ID); err == nil {
			tracking = currentEp.Tracking
		}
		if tracking == model.TrackingSnatched {
			epTorrentRepo := episodeTorrentRepository.NewEpisodeTorrentRepository(db)
			if existing, err := epTorrentRepo.GetByEpisodeID(ep.ID); err == nil &&
				existing.Hash != "" &&
				!strings.EqualFold(existing.Hash, response.InfoHash) &&
				!strings.EqualFold(existing.Hash, existing.PreviousHash) {
				supersededSnatchedHash = existing.Hash
			}
		}
	}

	// Add the candidate upgrade torrent into the client without deleting existing downloaded files
	if err := torrentService.AddTorrent(torrentURL); err != nil {
		logger.Error("failed to add upgrade torrent to client", slog.String("error", err.Error()))
		return err
	}

	logger.Info("added upgrade torrent to client",
		slog.String("title", response.Title),
		slog.Int("new_score", newScore),
	)

	var upgPtr *UpgradeInfo
	if len(upgrade) > 0 {
		u := upgrade[0]
		upgPtr = &u
	} else {
		upgPtr = &UpgradeInfo{NewScore: newScore}
	}

	// Persist the snatch record with the upgraded score and upgrade metadata
	if err := SnatchEpisodeWithUpgrade(&ep, response, newScore, upgPtr); err != nil {
		_ = torrentService.DeleteTorrent(response.InfoHash, true)
		return err
	}

	if supersededSnatchedHash != "" {
		shouldDelete := true
		if db := d.getDB(); db != nil {
			epTorrentRepo := episodeTorrentRepository.NewEpisodeTorrentRepository(db)
			if others, err := epTorrentRepo.CountOtherEpisodesByHash(supersededSnatchedHash, ep.ID); err == nil && others > 0 {
				shouldDelete = false
			}
		}
		if shouldDelete {
			if err := torrentService.DeleteTorrent(supersededSnatchedHash, true); err != nil {
				logger.Warn("failed to remove superseded snatched torrent from client",
					slog.String("hash", supersededSnatchedHash),
					slog.String("error", err.Error()),
				)
			}
		}
	}

	return nil
}
