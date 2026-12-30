package service

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	"github.com/jusoaresg/gorgon/pkg/concurrency"
)

// FindSupersededTorrents returns the unfinished downloads that newHash is about to
// replace on the given episodes. Call it before saving the new snatch. Finished
// downloads are not listed, they stay as the fallback until the new one is imported.
func FindSupersededTorrents(db *sqlx.DB, episodes []model.Episode, newHash string) []string {
	if db == nil {
		return nil
	}
	epRepo := episodeRepository.NewEpisodeRepository(db)
	epTorrentRepo := episodeTorrentRepository.NewEpisodeTorrentRepository(db)

	var hashes []string
	seen := make(map[string]bool)
	for _, ep := range episodes {
		current, err := epRepo.GetByID(ep.ID)
		if err != nil || current.Tracking != model.TrackingSnatched {
			continue
		}
		existing, err := epTorrentRepo.GetByEpisodeID(ep.ID)
		if err != nil || existing.Hash == "" ||
			strings.EqualFold(existing.Hash, newHash) ||
			strings.EqualFold(existing.Hash, existing.PreviousHash) {
			continue
		}
		key := strings.ToLower(existing.Hash)
		if !seen[key] {
			seen[key] = true
			hashes = append(hashes, existing.Hash)
		}
	}
	return hashes
}

// RemoveSupersededTorrents deletes replaced torrents that no episode uses anymore.
// Call it after the new snatch is saved. The new download is already running, so
// failures are only logged.
func RemoveSupersededTorrents(db *sqlx.DB, hashes []string, deleteTorrent func(hash string, deleteFiles bool) error) {
	if db == nil || len(hashes) == 0 {
		return
	}
	for _, hash := range hashes {
		if err := removeUnusedTorrent(db, hash, deleteTorrent); err != nil {
			config.GetLogger().Warn("failed to remove superseded snatched torrent from client",
				slog.String("hash", hash),
				slog.String("error", err.Error()),
			)
		}
	}
}

func removeUnusedTorrent(db *sqlx.DB, hash string, deleteTorrent func(hash string, deleteFiles bool) error) error {
	defer concurrency.LockTorrentsInClient(hash)()
	return deleteIfUnused(db, hash, deleteTorrent)
}

// deleteIfUnused must run under LockTorrentsInClient. If the check fails the torrent is
// kept, a leftover torrent is better than losing files another episode needs.
func deleteIfUnused(db *sqlx.DB, hash string, deleteTorrent func(hash string, deleteFiles bool) error) error {
	if db == nil {
		return errors.New("no database to check whether the torrent is in use")
	}
	users, err := episodeTorrentRepository.NewEpisodeTorrentRepository(db).CountOtherEpisodesByHash(hash, 0)
	if err != nil || users > 0 {
		return err
	}
	return deleteTorrent(hash, true)
}

// ErrSaveSnatch marks a torrent that was added to the client but could not be saved.
var ErrSaveSnatch = errors.New("failed to save snatch")

// AddAndSaveTorrent adds a torrent to the client and saves its snatch as one step, so
// nobody deletes the torrent in between. If saving fails the torrent is removed again,
// but only when add created it and no other episode uses it.
func AddAndSaveTorrent(db *sqlx.DB, hash string, add func() (created bool, err error), save func() error, deleteTorrent func(hash string, deleteFiles bool) error) error {
	defer concurrency.LockTorrentsInClient(hash)()
	created, err := add()
	if err != nil {
		return err
	}
	if err := save(); err != nil {
		if !created {
			return fmt.Errorf("%w: %w", ErrSaveSnatch, err)
		}
		if delErr := deleteIfUnused(db, hash, deleteTorrent); delErr != nil {
			config.GetLogger().Warn("failed to remove torrent after its snatch could not be saved",
				slog.String("hash", hash),
				slog.String("error", delErr.Error()),
			)
		}
		return fmt.Errorf("%w: %w", ErrSaveSnatch, err)
	}
	return nil
}
