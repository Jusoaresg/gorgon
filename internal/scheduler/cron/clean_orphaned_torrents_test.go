package cron

import (
	"log/slog"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/external/qbittorrent/schema"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/pkg/concurrency"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeOrphanTorrentClient struct {
	torrents          []schema.CheckTorrentResponse
	checkCalls        int
	lastFilter        string
	lastCategory      string
	deleteCalls       int
	deletedHashes     []string
	deletedWithFiles  bool
}

func (f *fakeOrphanTorrentClient) CheckTorrentsWithCategory(filter, category string, response *[]schema.CheckTorrentResponse) error {
	f.checkCalls++
	f.lastFilter = filter
	f.lastCategory = category
	*response = append([]schema.CheckTorrentResponse(nil), f.torrents...)
	return nil
}

func (f *fakeOrphanTorrentClient) DeleteTorrents(hashes []string, deleteFile bool) error {
	f.deleteCalls++
	f.deletedHashes = append([]string(nil), hashes...)
	f.deletedWithFiles = deleteFile
	return nil
}

func seedTrackedEpisodeTorrent(t *testing.T, db *sqlx.DB, hash, prevHash string) {
	t.Helper()

	showRepo := showRepository.NewShowRepository(db)
	seasonRepo := seasonRepository.NewSeasonRepository(db)
	episodeRepo := episodeRepository.NewEpisodeRepository(db)
	etRepo := episodeTorrentRepository.NewEpisodeTorrentRepository(db)

	showID, err := showRepo.Create(testutils.MakeFakeShow())
	require.NoError(t, err)

	season := testutils.MakeFakeSeason()
	season.ShowID = showID
	seasonID, err := seasonRepo.Create(season)
	require.NoError(t, err)

	ep := testutils.MakeFakeEpisode()
	ep.ShowID = showID
	ep.SeasonID = seasonID
	ep.Tracking = episodeModel.TrackingSnatched
	epID, err := episodeRepo.Create(ep)
	require.NoError(t, err)

	_, err = etRepo.Upsert(episodeTorrentModel.EpisodeTorrent{
		EpisodeId:    epID,
		Hash:         hash,
		PreviousHash: prevHash,
	})
	require.NoError(t, err)
}

func TestCleanOrphanedTorrentsOnce_DisabledNoOp(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	now := time.Unix(1_700_000_000, 0)
	client := &fakeOrphanTorrentClient{
		torrents: []schema.CheckTorrentResponse{
			{Name: "OldOrphan", Hash: "orphan1", Category: "gorgon", AddedOn: now.Add(-48 * time.Hour).Unix()},
		},
	}

	cfg := &schemas.ConfigFile{
		AutoCleanOrphanedTorrents: false,
		OrphanCleanupAgeHours:     24,
	}

	cleaned, err := CleanOrphanedTorrentsOnce(db, cfg, client, now, slog.Default())
	require.NoError(t, err)
	assert.Equal(t, 0, cleaned)
	assert.Equal(t, 0, client.checkCalls)
	assert.Equal(t, 0, client.deleteCalls)
}

func TestCleanOrphanedTorrentsOnce_DeletesOnlyEligibleGorgonOrphans(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	seedTrackedEpisodeTorrent(t, db, "tracked_curr", "tracked_prev")

	now := time.Unix(1_700_000_000, 0)
	client := &fakeOrphanTorrentClient{
		torrents: []schema.CheckTorrentResponse{
			{Name: "TrackedCurr", Hash: "tracked_curr", Category: "gorgon", AddedOn: now.Add(-48 * time.Hour).Unix()},
			{Name: "TrackedPrev", Hash: "tracked_prev", Category: "gorgon", AddedOn: now.Add(-48 * time.Hour).Unix()},
			{Name: "OtherCat", Hash: "other_cat_orphan", Category: "movies", AddedOn: now.Add(-48 * time.Hour).Unix()},
			{Name: "TooYoung", Hash: "young_orphan", Category: "gorgon", AddedOn: now.Add(-12 * time.Hour).Unix()},
			{Name: "Eligible1", Hash: "eligible_old", Category: "gorgon", AddedOn: now.Add(-30 * time.Hour).Unix()},
			{Name: "Eligible2", Hash: "eligible_older", Category: "gorgon", AddedOn: now.Add(-72 * time.Hour).Unix()},
		},
	}

	cfg := &schemas.ConfigFile{
		AutoCleanOrphanedTorrents: true,
		OrphanCleanupAgeHours:     24,
	}

	cleaned, err := CleanOrphanedTorrentsOnce(db, cfg, client, now, slog.Default())
	require.NoError(t, err)
	assert.Equal(t, 2, cleaned)
	assert.Equal(t, 1, client.checkCalls)
	assert.Equal(t, "all", client.lastFilter)
	assert.Equal(t, "gorgon", client.lastCategory)
	assert.Equal(t, 1, client.deleteCalls)
	assert.True(t, client.deletedWithFiles)
	assert.Equal(t, []string{"eligible_older", "eligible_old"}, client.deletedHashes)
}

func TestCleanOrphanedTorrentsOnce_ClampsAgeToAtLeastOneHour(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	now := time.Unix(1_700_000_000, 0)
	client := &fakeOrphanTorrentClient{
		torrents: []schema.CheckTorrentResponse{
			{Name: "TooYoungFor1h", Hash: "young_30m", Category: "gorgon", AddedOn: now.Add(-30 * time.Minute).Unix()},
			{Name: "OldEnoughFor1h", Hash: "old_2h", Category: "gorgon", AddedOn: now.Add(-2 * time.Hour).Unix()},
		},
	}

	cfg := &schemas.ConfigFile{
		AutoCleanOrphanedTorrents: true,
		OrphanCleanupAgeHours:     0,
	}

	cleaned, err := CleanOrphanedTorrentsOnce(db, cfg, client, now, slog.Default())
	require.NoError(t, err)
	assert.Equal(t, 1, cleaned)
	assert.Equal(t, []string{"old_2h"}, client.deletedHashes)
}

func TestCleanOrphanedTorrentsOnce_KeepsTorrentPickedMeanwhile(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	now := time.Unix(1_700_000_000, 0)
	old := now.Add(-48 * time.Hour).Unix()
	client := &fakeOrphanTorrentClient{torrents: []schema.CheckTorrentResponse{
		{Name: "Picked", Hash: "picked", Category: "gorgon", AddedOn: old},
		{Name: "Orphan", Hash: "orphan", Category: "gorgon", AddedOn: old},
	}}

	// A magnet for the first torrent is being saved when the cleanup starts.
	unlock := concurrency.LockTorrentsInClient("picked")
	done := make(chan error, 1)
	go func() {
		_, err := CleanOrphanedTorrentsOnce(db, &schemas.ConfigFile{AutoCleanOrphanedTorrents: true, OrphanCleanupAgeHours: 1}, client, now, slog.Default())
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	seedTrackedEpisodeTorrent(t, db, "picked", "")
	unlock()

	require.NoError(t, <-done)
	assert.Equal(t, []string{"orphan"}, client.deletedHashes)
}
