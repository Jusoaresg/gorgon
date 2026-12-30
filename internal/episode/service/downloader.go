package service

import (
	"errors"
	"log/slog"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/external/prowlarr/schema"
	qbittorrentService "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	"github.com/jusoaresg/gorgon/internal/episode/model"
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

	add := func() (bool, error) {
		created, err := torrentService.EnsureTorrent(torrentURL, response.InfoHash, false)
		if err != nil {
			logger.Error("failed to add torrent",
				slog.String("component", "downloader"),
				slog.Int64("show_id", ep.ShowID),
				slog.Int64("episode_id", ep.ID),
				slog.String("title", response.Title),
				slog.String("error", err.Error()),
			)
			return false, err
		}

		logger.Info("added torrent to torrent client",
			slog.String("component", "downloader"),
			slog.Int64("show_id", ep.ShowID),
			slog.Int64("episode_id", ep.ID),
			slog.String("title", response.Title),
		)
		return created, nil
	}
	save := func() error { return SnatchEpisode(&ep, response, score...) }
	if err := AddAndSaveTorrent(d.getDB(), response.InfoHash, add, save, torrentService.DeleteTorrent); err != nil {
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

	add := func() (bool, error) {
		created, err := torrentService.EnsureTorrent(torrentURL, response.InfoHash, false)
		if err != nil {
			logger.Error("failed to add manual torrent",
				slog.String("component", "downloader"),
				slog.Int64("show_id", ep.ShowID),
				slog.Int64("episode_id", ep.ID),
				slog.String("title", response.Title),
				slog.String("error", err.Error()),
			)
			return false, err
		}

		logger.Info("added manual torrent to torrent client",
			slog.String("component", "downloader"),
			slog.Int64("show_id", ep.ShowID),
			slog.Int64("episode_id", ep.ID),
			slog.String("title", response.Title),
		)
		return created, nil
	}

	s := 0
	if len(score) > 0 {
		s = score[0]
	}
	save := func() error { return SnatchEpisodeManual(&ep, response, s) }
	if err := AddAndSaveTorrent(d.getDB(), response.InfoHash, add, save, torrentService.DeleteTorrent); err != nil {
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

	superseded := FindSupersededTorrents(d.getDB(), episodes, response.InfoHash)

	add := func() (bool, error) {
		created, err := torrentService.EnsureTorrent(torrentURL, response.InfoHash, true)
		if err != nil {
			logger.Error("failed to add batch torrent", slog.String("error", err.Error()))
			return false, err
		}

		logger.Info("added batch torrent to torrent client",
			slog.String("title", response.Title),
			slog.Int("episode_count", len(episodes)),
		)
		return created, nil
	}
	save := func() error { return SnatchBatchEpisodes(episodes, response, score, isManual) }
	if err := AddAndSaveTorrent(d.getDB(), response.InfoHash, add, save, torrentService.DeleteTorrent); err != nil {
		return err
	}

	RemoveSupersededTorrents(d.getDB(), superseded, torrentService.DeleteTorrent)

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

	superseded := FindSupersededTorrents(d.getDB(), []model.Episode{ep}, response.InfoHash)

	// Add the candidate upgrade torrent into the client without deleting existing downloaded files
	add := func() (bool, error) {
		created, err := torrentService.EnsureTorrent(torrentURL, response.InfoHash, false)
		if err != nil {
			logger.Error("failed to add upgrade torrent to client", slog.String("error", err.Error()))
			return false, err
		}

		logger.Info("added upgrade torrent to client",
			slog.String("title", response.Title),
			slog.Int("new_score", newScore),
		)
		return created, nil
	}

	var upgPtr *UpgradeInfo
	if len(upgrade) > 0 {
		u := upgrade[0]
		upgPtr = &u
	} else {
		upgPtr = &UpgradeInfo{NewScore: newScore}
	}

	// Persist the snatch record with the upgraded score and upgrade metadata
	save := func() error { return SnatchEpisodeWithUpgrade(&ep, response, newScore, upgPtr) }
	if err := AddAndSaveTorrent(d.getDB(), response.InfoHash, add, save, torrentService.DeleteTorrent); err != nil {
		return err
	}

	RemoveSupersededTorrents(d.getDB(), superseded, torrentService.DeleteTorrent)

	return nil
}
