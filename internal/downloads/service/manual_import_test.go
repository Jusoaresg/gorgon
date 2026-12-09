package service

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/external/qbittorrent/schema"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	epContentRepository "github.com/jusoaresg/gorgon/internal/episode_content/repository"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	"github.com/jusoaresg/gorgon/internal/filter"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showModel "github.com/jusoaresg/gorgon/internal/show/model"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	showAliasModel "github.com/jusoaresg/gorgon/internal/show_aliases/model"
	showSettingsModel "github.com/jusoaresg/gorgon/internal/show_settings/model"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/jusoaresg/gorgon/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSuggestShow(t *testing.T) {
	shows := []showModel.Show{
		{ID: 1, Name: "The Office"},
		{ID: 2, Name: "The Office US"},
		{ID: 3, Name: "Attack on Titan"},
	}
	aliases := map[int64][]showAliasModel.ShowAlias{
		3: {{ShowID: 3, Alias: "Shingeki no Kyojin"}},
	}

	assert.Equal(t, int64(2), SuggestShow("The.Office.US.S02E01.1080p.WEB-DL", shows, aliases))
	assert.Equal(t, int64(1), SuggestShow("The.Office.S01E01.720p", shows, aliases))
	assert.Equal(t, int64(3), SuggestShow("[SubsPlease] Shingeki no Kyojin - 12 (1080p).mkv", shows, aliases))
	assert.Equal(t, int64(0), SuggestShow("Completely.Unrelated.Release.S01E01", shows, aliases))
}

func TestSuggestEpisode(t *testing.T) {
	episodes := []episodeModel.Episode{
		{ID: 101, Season: 1, Number: 1},
		{ID: 102, Season: 1, Number: 2},
		{ID: 201, Season: 2, Number: 1},
		{ID: 202, Season: 2, Number: 2},
	}

	assert.Equal(t, int64(201), SuggestEpisode("Show.Name.S02E01.1080p.WEB-DL", episodes, showSettingsModel.ShowTypeStandard))
	assert.Equal(t, int64(202), SuggestEpisode("[SubsPlease] Anime Name - 04 (1080p).mkv", episodes, showSettingsModel.ShowTypeAnime))
	assert.Equal(t, int64(0), SuggestEpisode("Show.Name.S09E99.1080p", episodes, showSettingsModel.ShowTypeStandard))
}

func TestSuggestEpisodeWithMappings_Part2Offset(t *testing.T) {
	episodes := []episodeModel.Episode{
		{ID: 209, Season: 2, Number: 9},
		{ID: 221, Season: 2, Number: 21},
	}
	mappings := []filter.SeasonMapping{
		{TVMazeSeason: 2, StartEpisode: 13, EndEpisode: 24, ReleaseSeason: 2, ReleasePart: 2, ReleaseStartEpisode: 1},
	}

	assert.Equal(t, int64(221), SuggestEpisodeWithMappings(
		"[Erai-raws] Yozakura-san Chi no Daisakusen 2nd Season Part 2 - 09 [720p DSNP WEB-DL AVC AAC][MultiSub][1C353429]",
		episodes,
		showSettingsModel.ShowTypeAnime,
		mappings,
	))
	assert.Equal(t, int64(209), SuggestEpisodeWithMappings(
		"[Erai-raws] Yozakura-san Chi no Daisakusen 2nd Season - 09 [720p DSNP WEB-DL AVC AAC][MultiSub][ABCD1234]",
		episodes,
		showSettingsModel.ShowTypeAnime,
		mappings,
	))
}

func TestManualImportOrphanedTorrent_Success(t *testing.T) {
	db := testutils.GetTestDB()
	showRepo := showRepository.NewShowRepository(db)
	seasonRepo := seasonRepository.NewSeasonRepository(db)
	epRepo := episodeRepository.NewEpisodeRepository(db)
	epContentRepo := epContentRepository.NewEpisodeContentRepository(db)
	epTorrentRepo := episodeTorrentRepository.NewEpisodeTorrentRepository(db)

	sh := testutils.MakeFakeShow()
	sh.Name = "Fallout"
	showID, err := showRepo.Create(sh)
	require.NoError(t, err)

	s1 := testutils.MakeFakeSeason()
	s1.ShowID = showID
	s1.Number = 1
	s1ID, err := seasonRepo.Create(s1)
	require.NoError(t, err)

	ep := testutils.MakeFakeEpisode()
	ep.ShowID = showID
	ep.SeasonID = s1ID
	ep.Season = 1
	ep.Number = 1
	ep.Name = "The End"
	ep.Tracking = episodeModel.TrackingWanted
	epID, err := epRepo.Create(ep)
	require.NoError(t, err)

	downloadsDir := t.TempDir()
	showsDir := t.TempDir()

	videoRel := filepath.Join("Fallout.S01E01.1080p", "Fallout.S01E01.1080p.mkv")
	subRel := filepath.Join("Fallout.S01E01.1080p", "Fallout.S01E01.en.srt")
	nfoRel := filepath.Join("Fallout.S01E01.1080p", "release.nfo")

	for _, rel := range []string{videoRel, subRel, nfoRel} {
		full := filepath.Join(downloadsDir, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0755))
		require.NoError(t, os.WriteFile(full, []byte("test-media-bytes"), 0644))
	}

	rawContents := []epContentModel.EpisodeContent{
		{Name: videoRel, Size: 1024 * 1024 * 500},
		{Name: subRel, Size: 2048},
		{Name: nfoRel, Size: 256},
	}

	svc := NewDownloadsService(db, slog.Default())
	hash := "AABBCCDD11223344"

	// Before import, torrent is detected as orphaned
	now := time.Now()
	orphansBefore, err := svc.FindOrphanedTorrents([]schema.CheckTorrentResponse{
		{Hash: hash, Category: "gorgon", State: "stalledUP", Progress: 1.0, AddedOn: now.Add(-1 * time.Hour).Unix()},
	}, 5*time.Minute, now)
	require.NoError(t, err)
	require.Len(t, orphansBefore, 1)

	res, err := svc.ManualImportOrphanedTorrent(
		hash,
		"Fallout.S01E01.1080p.WEB-DL",
		epID,
		rawContents,
		showsDir,
		downloadsDir,
		utils.LinkModeSymlink,
	)
	require.NoError(t, err)

	assert.Equal(t, showID, res.ShowID)
	assert.Equal(t, "Fallout", res.ShowName)
	assert.Equal(t, epID, res.EpisodeID)
	assert.Equal(t, 1, res.Season)
	assert.Equal(t, 1, res.EpisodeNumber)
	assert.Equal(t, 2, res.FilesImported) // video + subtitle; nfo skipped
	assert.Len(t, res.LinkedPaths, 2)

	for _, linkedPath := range res.LinkedPaths {
		assert.True(t, utils.FileExists(linkedPath), "expected linked file to exist at %s", linkedPath)
	}

	// Episode marked DOWNLOADED
	updatedEp, err := epRepo.GetByID(epID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingDownloaded, updatedEp.Tracking)

	// EpisodeTorrent persisted with lowercase hash and IsManual=true
	epTorrent, err := epTorrentRepo.GetByEpisodeID(epID)
	require.NoError(t, err)
	assert.Equal(t, "aabbccdd11223344", epTorrent.Hash)
	assert.True(t, epTorrent.IsManual)
	assert.Equal(t, "manual", epTorrent.Indexer)

	// EpisodeContents persisted
	contents, err := epContentRepo.ListByEpisodeId(epID)
	require.NoError(t, err)
	assert.Len(t, contents, 2)

	// No longer reported as orphaned
	orphansAfter, err := svc.FindOrphanedTorrents([]schema.CheckTorrentResponse{
		{Hash: hash, Category: "gorgon", State: "stalledUP", Progress: 1.0, AddedOn: now.Add(-1 * time.Hour).Unix()},
	}, 5*time.Minute, now)
	require.NoError(t, err)
	assert.Empty(t, orphansAfter)
}

func TestManualImportOrphanedTorrent_Errors(t *testing.T) {
	db := testutils.GetTestDB()
	svc := NewDownloadsService(db, slog.Default())

	_, err := svc.ManualImportOrphanedTorrent("", "name", 1, nil, "/shows", "/dl", utils.LinkModeSymlink)
	assert.ErrorIs(t, err, ErrInvalidImportArgs)

	_, err = svc.ManualImportOrphanedTorrent("abc123", "name", 1, []epContentModel.EpisodeContent{
		{Name: "readme.nfo", Size: 100},
	}, "/shows", "/dl", utils.LinkModeSymlink)
	assert.ErrorIs(t, err, ErrNoImportableMedia)
}
