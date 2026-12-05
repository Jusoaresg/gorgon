package repository

import (
	"testing"

	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	"github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBatchEpisodeTorrent_ListAndCountByHash(t *testing.T) {
	db := testutils.GetTestDB()
	showRepo := showRepository.NewShowRepository(db)
	seasonRepo := seasonRepository.NewSeasonRepository(db)
	epRepo := episodeRepository.NewEpisodeRepository(db)
	torrentRepo := NewEpisodeTorrentRepository(db)

	showID, err := showRepo.Create(testutils.MakeFakeShow())
	require.NoError(t, err)

	season := testutils.MakeFakeSeason()
	season.ShowID = showID
	season.Number = 1
	seasonID, err := seasonRepo.Create(season)
	require.NoError(t, err)

	var epIDs []int64
	for i := 1; i <= 3; i++ {
		ep := testutils.MakeFakeEpisode()
		ep.ShowID = showID
		ep.SeasonID = seasonID
		ep.Season = 1
		ep.Number = i
		epID, err := epRepo.Create(ep)
		require.NoError(t, err)
		epIDs = append(epIDs, epID)
	}

	batchHash := "batchhash00112233445566778899aabbccddeef"
	for _, epID := range epIDs {
		_, err := torrentRepo.Upsert(model.EpisodeTorrent{
			EpisodeId: epID,
			Hash:      batchHash,
			Title:     "Show S01 [Batch]",
			Indexer:   "Nyaa",
			IsBatch:   true,
			IsManual:  true,
		})
		require.NoError(t, err)
	}

	listed, err := torrentRepo.ListByHash("BATCHHASH00112233445566778899AABBCCDDEEF")
	require.NoError(t, err)
	require.Len(t, listed, 3)
	for _, item := range listed {
		assert.True(t, item.IsBatch)
		assert.True(t, item.IsManual)
	}

	others, err := torrentRepo.CountOtherEpisodesByHash(batchHash, epIDs[0])
	require.NoError(t, err)
	assert.Equal(t, 2, others)

	require.NoError(t, torrentRepo.DeleteByEpisodeID(epIDs[0]))
	require.NoError(t, torrentRepo.DeleteByEpisodeID(epIDs[1]))

	others, err = torrentRepo.CountOtherEpisodesByHash(batchHash, epIDs[2])
	require.NoError(t, err)
	assert.Equal(t, 0, others)
}
