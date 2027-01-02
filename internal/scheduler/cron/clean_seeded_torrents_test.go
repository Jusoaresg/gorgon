package cron

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/external/qbittorrent/schema"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	episodeContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	episodeContentRepository "github.com/jusoaresg/gorgon/internal/episode_content/repository"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/jusoaresg/gorgon/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type deleteCall struct {
	hashes      []string
	deleteFiles bool
}

type fakeSeedCleanupClient struct {
	torrents    []schema.CheckTorrentResponse
	checkCalls  int
	lastFilter  string
	lastCat     string
	deleteCalls []deleteCall
}

func (f *fakeSeedCleanupClient) CheckTorrentsWithCategory(filter, category string, response *[]schema.CheckTorrentResponse) error {
	f.checkCalls++
	f.lastFilter = filter
	f.lastCat = category
	*response = append([]schema.CheckTorrentResponse(nil), f.torrents...)
	return nil
}

func (f *fakeSeedCleanupClient) DeleteTorrents(hashes []string, deleteFile bool) error {
	f.deleteCalls = append(f.deleteCalls, deleteCall{
		hashes:      append([]string(nil), hashes...),
		deleteFiles: deleteFile,
	})
	return nil
}

func seedEpisodeForCleanup(t *testing.T, db *sqlx.DB, tracking, hash, prevHash, storedFilePath string) int64 {
	t.Helper()

	showRepo := showRepository.NewShowRepository(db)
	seasonRepo := seasonRepository.NewSeasonRepository(db)
	episodeRepo := episodeRepository.NewEpisodeRepository(db)
	etRepo := episodeTorrentRepository.NewEpisodeTorrentRepository(db)
	ecRepo := episodeContentRepository.NewEpisodeContentRepository(db)

	showID, err := showRepo.Create(testutils.MakeFakeShow())
	require.NoError(t, err)

	season := testutils.MakeFakeSeason()
	season.ShowID = showID
	seasonID, err := seasonRepo.Create(season)
	require.NoError(t, err)

	ep := testutils.MakeFakeEpisode()
	ep.ShowID = showID
	ep.SeasonID = seasonID
	ep.Tracking = tracking
	epID, err := episodeRepo.Create(ep)
	require.NoError(t, err)

	_, err = etRepo.Upsert(episodeTorrentModel.EpisodeTorrent{
		EpisodeId:    epID,
		Hash:         hash,
		PreviousHash: prevHash,
	})
	require.NoError(t, err)

	if storedFilePath != "" {
		_, err = ecRepo.Create(episodeContentModel.EpisodeContent{
			EpisodeId: epID,
			Name:      filepath.Base(storedFilePath),
			FilePath:  storedFilePath,
			Size:      1024,
		})
		require.NoError(t, err)
	}

	return epID
}

func TestCleanSeededTorrentsOnce_DisabledOrZeroLimitsNoOp(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	seedEpisodeForCleanup(t, db, episodeModel.TrackingDownloaded, "hash_ready", "", "")

	client := &fakeSeedCleanupClient{
		torrents: []schema.CheckTorrentResponse{
			{Name: "Ready", Hash: "hash_ready", Category: "gorgon", Progress: 1.0, Ratio: 5.0, SeedingTime: 100000},
		},
	}

	// Disabled toggle
	removed, err := CleanSeededTorrentsOnce(db, &schemas.ConfigFile{
		AutoRemoveSeededTorrents: false,
		SeedRatioLimit:           1.0,
		SeedTimeMinutes:          60,
		LinkMode:                 utils.LinkModeHardlink,
	}, client, slog.Default())
	require.NoError(t, err)
	assert.Equal(t, 0, removed)
	assert.Equal(t, 0, client.checkCalls)

	// Enabled toggle but both limits disabled (0)
	removed, err = CleanSeededTorrentsOnce(db, &schemas.ConfigFile{
		AutoRemoveSeededTorrents: true,
		SeedRatioLimit:           0,
		SeedTimeMinutes:          0,
		LinkMode:                 utils.LinkModeHardlink,
	}, client, slog.Default())
	require.NoError(t, err)
	assert.Equal(t, 0, removed)
	assert.Equal(t, 0, client.checkCalls)
}

func TestCleanSeededTorrentsOnce_FiltersEligibilityAndCriteria(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	for _, hash := range []string{"hash_ratio_met", "hash_time_met"} {
		dir := t.TempDir()
		source, dest := filepath.Join(dir, "download.mkv"), filepath.Join(dir, "episode.mkv")
		require.NoError(t, os.WriteFile(source, []byte("video"), 0644))
		require.NoError(t, os.Link(source, dest))
		seedEpisodeForCleanup(t, db, episodeModel.TrackingDownloaded, hash, "", dest)
	}
	seedEpisodeForCleanup(t, db, episodeModel.TrackingDownloaded, "hash_below_limits", "", "")
	seedEpisodeForCleanup(t, db, episodeModel.TrackingSnatched, "hash_snatched", "", "")
	seedEpisodeForCleanup(t, db, episodeModel.TrackingDownloaded, "hash_upgrading", "hash_prev_rollback", "")
	seedEpisodeForCleanup(t, db, episodeModel.TrackingDownloaded, "hash_incomplete", "", "")
	seedEpisodeForCleanup(t, db, episodeModel.TrackingDownloaded, "hash_other_cat", "", "")

	client := &fakeSeedCleanupClient{
		torrents: []schema.CheckTorrentResponse{
			{Name: "RatioMet", Hash: "HASH_RATIO_MET", Category: "gorgon", Progress: 1.0, Ratio: 1.5, SeedingTime: 60},
			{Name: "TimeMet", Hash: "hash_time_met", Category: "gorgon", Progress: 1.0, Ratio: 0.2, SeedingTime: 1440 * 60},
			{Name: "Below", Hash: "hash_below_limits", Category: "gorgon", Progress: 1.0, Ratio: 0.9, SeedingTime: 600},
			{Name: "Snatched", Hash: "hash_snatched", Category: "gorgon", Progress: 1.0, Ratio: 3.0, SeedingTime: 99999},
			{Name: "Upgrading", Hash: "hash_upgrading", Category: "gorgon", Progress: 1.0, Ratio: 3.0, SeedingTime: 99999},
			{Name: "PrevRollback", Hash: "hash_prev_rollback", Category: "gorgon", Progress: 1.0, Ratio: 3.0, SeedingTime: 99999},
			{Name: "Incomplete", Hash: "hash_incomplete", Category: "gorgon", Progress: 0.95, Ratio: 3.0, SeedingTime: 99999},
			{Name: "OtherCat", Hash: "hash_other_cat", Category: "movies", Progress: 1.0, Ratio: 3.0, SeedingTime: 99999},
			{Name: "Untracked", Hash: "hash_untracked", Category: "gorgon", Progress: 1.0, Ratio: 3.0, SeedingTime: 99999},
		},
	}

	cfg := &schemas.ConfigFile{
		AutoRemoveSeededTorrents: true,
		SeedRatioLimit:           1.0,
		SeedTimeMinutes:          1440,
		LinkMode:                 utils.LinkModeHardlink,
	}

	removed, err := CleanSeededTorrentsOnce(db, cfg, client, slog.Default())
	require.NoError(t, err)
	assert.Equal(t, 2, removed)
	assert.Equal(t, "completed", client.lastFilter)
	assert.Equal(t, "gorgon", client.lastCat)
	require.Len(t, client.deleteCalls, 1)
	assert.True(t, client.deleteCalls[0].deleteFiles)
	assert.ElementsMatch(t, []string{"hash_ratio_met", "hash_time_met"}, client.deleteCalls[0].hashes)
}

func TestCleanSeededTorrentsOnce_SymlinkModeNeverDeletesSourceFiles(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	seedEpisodeForCleanup(t, db, episodeModel.TrackingDownloaded, "hash_symlink", "", "")

	client := &fakeSeedCleanupClient{
		torrents: []schema.CheckTorrentResponse{
			{Name: "SymlinkEp", Hash: "hash_symlink", Category: "gorgon", Progress: 1.0, Ratio: 2.5, SeedingTime: 7200},
		},
	}

	for _, mode := range []string{utils.LinkModeSymlink, ""} {
		client.deleteCalls = nil
		removed, err := CleanSeededTorrentsOnce(db, &schemas.ConfigFile{
			AutoRemoveSeededTorrents: true,
			SeedRatioLimit:           1.0,
			LinkMode:                 mode,
		}, client, slog.Default())
		require.NoError(t, err)
		assert.Equal(t, 1, removed)
		require.Len(t, client.deleteCalls, 1)
		assert.False(t, client.deleteCalls[0].deleteFiles, "symlink mode must NEVER delete source files")
		assert.Equal(t, []string{"hash_symlink"}, client.deleteCalls[0].hashes)
	}
}

func TestCleanSeededTorrentsOnce_HardlinkModeProtectsLegacySymlinkOnDisk(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	tmpDir := t.TempDir()
	srcFile := filepath.Join(tmpDir, "download.mkv")
	require.NoError(t, os.WriteFile(srcFile, []byte("video"), 0644))

	hardlinkPath := filepath.Join(tmpDir, "hardlinked.mkv")
	require.NoError(t, os.Link(srcFile, hardlinkPath))

	symlinkPath := filepath.Join(tmpDir, "legacy_symlink.mkv")
	require.NoError(t, os.Symlink(srcFile, symlinkPath))

	seedEpisodeForCleanup(t, db, episodeModel.TrackingDownloaded, "hash_hardlink_ok", "", hardlinkPath)
	seedEpisodeForCleanup(t, db, episodeModel.TrackingDownloaded, "hash_legacy_symlink", "", symlinkPath)

	client := &fakeSeedCleanupClient{
		torrents: []schema.CheckTorrentResponse{
			{Name: "HardlinkEp", Hash: "hash_hardlink_ok", Category: "gorgon", Progress: 1.0, Ratio: 2.0},
			{Name: "LegacySymlinkEp", Hash: "hash_legacy_symlink", Category: "gorgon", Progress: 1.0, Ratio: 2.0},
		},
	}

	removed, err := CleanSeededTorrentsOnce(db, &schemas.ConfigFile{
		AutoRemoveSeededTorrents: true,
		SeedRatioLimit:           1.0,
		LinkMode:                 utils.LinkModeHardlink,
	}, client, slog.Default())
	require.NoError(t, err)
	assert.Equal(t, 2, removed)
	require.Len(t, client.deleteCalls, 2)

	// Hardlink episode deletes files; legacy symlink episode keeps source files.
	assert.True(t, client.deleteCalls[0].deleteFiles)
	assert.Equal(t, []string{"hash_hardlink_ok"}, client.deleteCalls[0].hashes)

	assert.False(t, client.deleteCalls[1].deleteFiles)
	assert.Equal(t, []string{"hash_legacy_symlink"}, client.deleteCalls[1].hashes)
}

func TestSeedCleanupKeepsSourceWhileShowIsMoving(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	dir := t.TempDir()
	source := filepath.Join(dir, "video.mkv")
	require.NoError(t, os.WriteFile(source, []byte("video"), 0644))
	stored := filepath.Join(dir, "Old", "Pilot.mkv")
	require.NoError(t, utils.CreateSymlink(source, stored))
	seedEpisodeForCleanup(t, db, episodeModel.TrackingDownloaded, "hash", "", stored)
	require.NoError(t, os.Rename(filepath.Dir(stored), filepath.Join(dir, "New")))

	client := &fakeSeedCleanupClient{torrents: []schema.CheckTorrentResponse{{Hash: "hash", Category: "gorgon", Progress: 1, Ratio: 2}}}
	cfg := &schemas.ConfigFile{AutoRemoveSeededTorrents: true, SeedRatioLimit: 1, LinkMode: utils.LinkModeHardlink}
	_, err := CleanSeededTorrentsOnce(db, cfg, client, nil)
	require.NoError(t, err)
	for _, call := range client.deleteCalls {
		assert.False(t, call.deleteFiles, "the moved link still needs the source")
	}
}

func TestSeedCleanupKeepsSourceWithoutContentRecords(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	seedEpisodeForCleanup(t, db, episodeModel.TrackingDownloaded, "hash", "", "")
	client := &fakeSeedCleanupClient{torrents: []schema.CheckTorrentResponse{{Hash: "hash", Category: "gorgon", Progress: 1, Ratio: 2}}}
	cfg := &schemas.ConfigFile{AutoRemoveSeededTorrents: true, SeedRatioLimit: 1, LinkMode: utils.LinkModeHardlink}
	_, err := CleanSeededTorrentsOnce(db, cfg, client, nil)
	require.NoError(t, err)
	require.Len(t, client.deleteCalls, 1)
	assert.False(t, client.deleteCalls[0].deleteFiles)
}
