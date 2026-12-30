package service

import (
	"log/slog"
	"testing"

	"github.com/jusoaresg/gorgon/external/qbittorrent/schema"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnrichBatchProgress_IgnoresFilesWithUnclearSeason(t *testing.T) {
	info := &EpisodeInfo{IsBatch: true, Title: "Show", BatchEpisodes: []BatchEpisodeStatus{
		{EpisodeID: 1, Season: 1, Number: 5}, {EpisodeID: 2, Season: 2, Number: 5},
	}}
	items := []DownloadItem{{Torrent: schema.CheckTorrentResponse{Hash: "pack"}, Episode: info}}

	(&DownloadsService{}).EnrichBatchProgress(items, func(string) ([]epContentModel.EpisodeContent, error) {
		return []epContentModel.EpisodeContent{
			{Name: "Show/Show 2/Show - 05.mkv", Size: 9_000, Progress: 1},
			{Name: "Show/Season 1/Show - 05.mkv", Size: 1_000, Progress: 0.25},
		}, nil
	})

	assert.InDelta(t, 0.25, info.BatchEpisodes[0].Progress, 0.001)
	assert.Zero(t, info.BatchEpisodes[1].Progress)
}

// Only season 1 was chosen from a complete series, but the show has two seasons.
func TestEnrichBatchProgress_CompleteSeriesLooksAtTheWholeShow(t *testing.T) {
	db := testutils.GetTestDB()
	showID, err := showRepository.NewShowRepository(db).Create(testutils.MakeFakeShow())
	require.NoError(t, err)
	for number := 1; number <= 2; number++ {
		season := testutils.MakeFakeSeason()
		season.ShowID, season.Number = showID, number
		seasonID, err := seasonRepository.NewSeasonRepository(db).Create(season)
		require.NoError(t, err)
		ep := testutils.MakeFakeEpisode()
		ep.ShowID, ep.SeasonID, ep.Season, ep.Number = showID, seasonID, number, 5
		_, err = episodeRepository.NewEpisodeRepository(db).Create(ep)
		require.NoError(t, err)
	}

	progress := func(title string) float64 {
		info := &EpisodeInfo{ShowID: showID, IsBatch: true, Title: title, BatchEpisodes: []BatchEpisodeStatus{{EpisodeID: 1, Season: 1, Number: 5}}}
		items := []DownloadItem{{Torrent: schema.CheckTorrentResponse{Hash: "pack"}, Episode: info}}
		NewDownloadsService(db, slog.Default()).EnrichBatchProgress(items, func(string) ([]epContentModel.EpisodeContent, error) {
			return []epContentModel.EpisodeContent{{Name: "Show/Show 2/Show - 05.mkv", Size: 1, Progress: 1}}, nil
		})
		return info.BatchEpisodes[0].Progress
	}
	assert.InDelta(t, 1, progress("Show [Batch]"), 0.001)
	assert.Zero(t, progress("Show Complete Series"))
}
