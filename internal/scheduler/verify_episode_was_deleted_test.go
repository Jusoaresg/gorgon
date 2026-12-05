package scheduler

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmoiron/sqlx"
	qbittorrentService "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	epContentRepository "github.com/jusoaresg/gorgon/internal/episode_content/repository"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	seasonModel "github.com/jusoaresg/gorgon/internal/season/model"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showModel "github.com/jusoaresg/gorgon/internal/show/model"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeTorrentDeleter struct {
	deletedHashes [][]string
	err           error
}

func (f *fakeTorrentDeleter) DeleteTorrent(hash string, deleteFiles bool) error {
	return f.DeleteTorrents([]string{hash}, deleteFiles)
}

func (f *fakeTorrentDeleter) DeleteTorrents(hashes []string, deleteFiles bool) error {
	if f.err != nil {
		return f.err
	}
	f.deletedHashes = append(f.deletedHashes, hashes)
	return nil
}

func seedDownloadedEpisode(t *testing.T, contentNames []string, torrentHash string) (*sqlx.DB, int64, *episodeRepository.EpisodeRepository, *episodeTorrentRepository.EpisodeTorrentRepository, func()) {
	t.Helper()
	db := testutils.GetTestDB()

	showRepo := showRepository.NewShowRepository(db)
	seasonRepo := seasonRepository.NewSeasonRepository(db)
	epRepo := episodeRepository.NewEpisodeRepository(db)
	contentRepo := epContentRepository.NewEpisodeContentRepository(db)
	torrentRepo := episodeTorrentRepository.NewEpisodeTorrentRepository(db)

	showID, err := showRepo.Create(showModel.Show{Name: "Test Show", TvMazeID: 1})
	require.NoError(t, err)

	seasonID, err := seasonRepo.Create(seasonModel.Season{ShowID: showID, Number: 1})
	require.NoError(t, err)

	epID, err := epRepo.Create(episodeModel.Episode{
		ShowID:   showID,
		SeasonID: seasonID,
		Season:   1,
		Number:   1,
		Name:     "Pilot",
		Tracking: episodeModel.TrackingDownloaded,
	})
	require.NoError(t, err)

	for _, name := range contentNames {
		_, err := contentRepo.Create(epContentModel.EpisodeContent{
			EpisodeId: epID,
			Name:      name,
			FilePath:  "",
			Size:      1024,
		})
		require.NoError(t, err)
	}

	if torrentHash != "" {
		_, err := torrentRepo.Upsert(episodeTorrentModel.EpisodeTorrent{
			EpisodeId: epID,
			Hash:      torrentHash,
			Title:     "Test.Show.S01E01.1080p",
		})
		require.NoError(t, err)
	}

	return db, epID, epRepo, torrentRepo, func() { _ = db.Close() }
}

func TestVerifyEpisodeWasDeleted_AbortsOnMissingFolder(t *testing.T) {
	db, epID, epRepo, _, cleanup := seedDownloadedEpisode(t, []string{"Test.Show.S01E01.mkv"}, "hash123")
	defer cleanup()

	showsDir := t.TempDir()
	missingDownloadDir := filepath.Join(t.TempDir(), "unmounted-downloads")

	cfg := &schemas.ConfigFile{
		ShowsFolder:               showsDir,
		QBittorrentDownloadFolder: missingDownloadDir,
		LinkMode:                  "symlink",
	}
	fakeQbit := &fakeTorrentDeleter{}

	verifyEpisodeWasDeletedWithDeps(db, cfg, func(_ *slog.Logger) (qbittorrentService.TorrentDeleter, error) {
		return fakeQbit, nil
	})

	ep, err := epRepo.GetByID(epID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingDownloaded, ep.Tracking, "episode must remain downloaded when storage folder is inaccessible")
	assert.Empty(t, fakeQbit.deletedHashes, "torrents must not be deleted when storage folder is inaccessible")
}

func TestVerifyEpisodeWasDeleted_MultiFilePartialMissing(t *testing.T) {
	db, epID, epRepo, _, cleanup := seedDownloadedEpisode(t, []string{"Test.Show.S01E01.nfo", "Test.Show.S01E01.mkv"}, "hash123")
	defer cleanup()

	showsDir := t.TempDir()
	downloadDir := t.TempDir()

	// Create only the video file; the .nfo auxiliary file is missing.
	require.NoError(t, os.WriteFile(filepath.Join(downloadDir, "Test.Show.S01E01.mkv"), []byte("video"), 0644))

	cfg := &schemas.ConfigFile{
		ShowsFolder:               showsDir,
		QBittorrentDownloadFolder: downloadDir,
		LinkMode:                  "symlink",
	}
	fakeQbit := &fakeTorrentDeleter{}

	verifyEpisodeWasDeletedWithDeps(db, cfg, func(_ *slog.Logger) (qbittorrentService.TorrentDeleter, error) {
		return fakeQbit, nil
	})

	ep, err := epRepo.GetByID(epID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingDownloaded, ep.Tracking, "episode must remain downloaded if any tracked file still exists")
	assert.Empty(t, fakeQbit.deletedHashes, "torrent must not be deleted when only an auxiliary file is missing")
}

func TestVerifyEpisodeWasDeleted_UnreachableQbitDefersDeletion(t *testing.T) {
	db, epID, epRepo, torrentRepo, cleanup := seedDownloadedEpisode(t, []string{"Test.Show.S01E01.mkv"}, "hash123")
	defer cleanup()

	showsDir := t.TempDir()
	downloadDir := t.TempDir()

	cfg := &schemas.ConfigFile{
		ShowsFolder:               showsDir,
		QBittorrentDownloadFolder: downloadDir,
		LinkMode:                  "symlink",
	}

	verifyEpisodeWasDeletedWithDeps(db, cfg, func(_ *slog.Logger) (qbittorrentService.TorrentDeleter, error) {
		return nil, errors.New("qbittorrent unreachable")
	})

	ep, err := epRepo.GetByID(epID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingDownloaded, ep.Tracking, "episode must remain downloaded when qBittorrent is unreachable")

	torr, err := torrentRepo.GetByEpisodeID(epID)
	require.NoError(t, err)
	assert.Equal(t, "hash123", torr.Hash, "torrent record must not be deleted when qBittorrent is unreachable")
}

func TestVerifyEpisodeWasDeleted_EmptyContentNameDoesNotStatRoot(t *testing.T) {
	db, epID, epRepo, _, cleanup := seedDownloadedEpisode(t, []string{""}, "hash456")
	defer cleanup()

	showsDir := t.TempDir()
	downloadDir := t.TempDir()

	cfg := &schemas.ConfigFile{
		ShowsFolder:               showsDir,
		QBittorrentDownloadFolder: downloadDir,
		LinkMode:                  "symlink",
	}
	fakeQbit := &fakeTorrentDeleter{}

	verifyEpisodeWasDeletedWithDeps(db, cfg, func(_ *slog.Logger) (qbittorrentService.TorrentDeleter, error) {
		return fakeQbit, nil
	})

	ep, err := epRepo.GetByID(epID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingSkipped, ep.Tracking, "empty content name should be treated as missing rather than statting download root")
	require.Len(t, fakeQbit.deletedHashes, 1)
	assert.Equal(t, []string{"hash456"}, fakeQbit.deletedHashes[0])
}
