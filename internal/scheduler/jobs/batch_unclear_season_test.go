package jobs

import (
	"testing"

	"github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/require"
)

// Season 2 was imported while the pack was downloading. Its remaining file must
// still not be taken for season 1.
func TestLeaveOutUnclearSeasons_CountsImportedSeasons(t *testing.T) {
	db := testutils.GetTestDB()
	repo := episodeRepository.NewEpisodeRepository(db)
	showID, err := showRepository.NewShowRepository(db).Create(testutils.MakeFakeShow())
	require.NoError(t, err)

	var siblings []episodeTorrentModel.EpisodeTorrent
	var waiting []model.Episode
	for season, tracking := range map[int]string{1: model.TrackingSnatched, 2: model.TrackingDownloaded} {
		s := testutils.MakeFakeSeason()
		s.ShowID, s.Number = showID, season
		seasonID, err := seasonRepository.NewSeasonRepository(db).Create(s)
		require.NoError(t, err)
		ep := testutils.MakeFakeEpisode()
		ep.ShowID, ep.SeasonID, ep.Season, ep.Number, ep.Tracking = showID, seasonID, season, 5, tracking
		ep.ID, err = repo.Create(ep)
		require.NoError(t, err)
		siblings = append(siblings, episodeTorrentModel.EpisodeTorrent{EpisodeId: ep.ID})
		if tracking == model.TrackingSnatched {
			waiting = append(waiting, ep)
		}
	}

	files := []epContentModel.EpisodeContent{
		{Name: "Show/Show 2/Show - 05.mkv", Size: 9_000},
		{Name: "Show/Show 2/Show - 05.ass", Size: 1},
	}
	require.Len(t, MatchBatchFilesToEpisodes(files, waiting, "anime"), 1, "without the pack's seasons the file looks like S01E05")
	require.Empty(t, MatchBatchFilesToEpisodes(leaveOutUnclearSeasons(files, "Show", showID, siblings, repo, nil), waiting, "anime"))

	files = append(files, epContentModel.EpisodeContent{Name: "Show/Season 1/Show - 05.mkv", Size: 1_000})
	matched := MatchBatchFilesToEpisodes(leaveOutUnclearSeasons(files, "Show", showID, siblings, repo, nil), waiting, "anime")
	require.Len(t, matched[waiting[0].ID], 1)
	require.Equal(t, "Show/Season 1/Show - 05.mkv", matched[waiting[0].ID][0].Name)

	// Only season 1 was chosen from a complete series, but the show has two seasons.
	chosen := []episodeTorrentModel.EpisodeTorrent{{EpisodeId: waiting[0].ID}}
	unnamed := files[:1]
	require.Len(t, leaveOutUnclearSeasons(unnamed, "Show [Batch]", showID, chosen, repo, nil), 1)
	require.Empty(t, leaveOutUnclearSeasons(unnamed, "Show Complete Series", showID, chosen, repo, nil))
}
