package service

import (
	"log/slog"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/external/qbittorrent/schema"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildDownloads_GroupsBatchTorrentEpisodes(t *testing.T) {
	db := testutils.GetTestDB()
	svc := NewDownloadsService(db, slog.Default())

	showRepo := showRepository.NewShowRepository(db)
	seasonRepo := seasonRepository.NewSeasonRepository(db)
	epRepo := episodeRepository.NewEpisodeRepository(db)
	etRepo := episodeTorrentRepository.NewEpisodeTorrentRepository(db)

	show := testutils.MakeFakeShow()
	show.Name = "Frieren"
	showID, err := showRepo.Create(show)
	require.NoError(t, err)

	season := testutils.MakeFakeSeason()
	season.ShowID = showID
	season.Number = 1
	seasonID, err := seasonRepo.Create(season)
	require.NoError(t, err)

	batchHash := "batchdownloadhash0123456789abcdef0123456"
	for i := 1; i <= 3; i++ {
		ep := testutils.MakeFakeEpisode()
		ep.ShowID = showID
		ep.SeasonID = seasonID
		ep.Season = 1
		ep.Number = i
		ep.Tracking = episodeModel.TrackingSnatched
		epID, err := epRepo.Create(ep)
		require.NoError(t, err)

		_, err = etRepo.Upsert(episodeTorrentModel.EpisodeTorrent{
			EpisodeId: epID,
			Hash:      batchHash,
			Title:     "[Erai-raws] Frieren - 01~03 [1080p][Batch]",
			Indexer:   "Nyaa",
			IsBatch:   true,
		})
		require.NoError(t, err)
	}

	torrents := []schema.CheckTorrentResponse{
		{
			Hash:     batchHash,
			Name:     "[Erai-raws] Frieren - 01~03 [1080p][Batch]",
			Category: "gorgon",
			State:    "downloading",
			Progress: 0.45,
			AddedOn:  time.Now().Add(-10 * time.Minute).Unix(),
		},
	}

	items, err := svc.BuildDownloads(torrents)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.NotNil(t, items[0].Episode)

	assert.Equal(t, "Frieren", items[0].Episode.ShowName)
	assert.True(t, items[0].Episode.IsBatch)
	assert.Equal(t, 3, items[0].Episode.EpisodeCount)
	assert.Equal(t, "S01 E01-E03", items[0].Episode.EpisodeRange)

	// Verify batch torrent is never flagged as orphaned
	orphans, err := svc.FindOrphanedTorrents(torrents, 5*time.Minute, time.Now())
	require.NoError(t, err)
	assert.Empty(t, orphans)
}
