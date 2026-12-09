package library

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	epContentRepository "github.com/jusoaresg/gorgon/internal/episode_content/repository"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showModel "github.com/jusoaresg/gorgon/internal/show/model"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	showAliasModel "github.com/jusoaresg/gorgon/internal/show_aliases/model"
	showAliasRepository "github.com/jusoaresg/gorgon/internal/show_aliases/repository"
	showSeasonMappingsModel "github.com/jusoaresg/gorgon/internal/show_season_mappings/model"
	showSeasonMappingsRepository "github.com/jusoaresg/gorgon/internal/show_season_mappings/repository"
	showSettingsModel "github.com/jusoaresg/gorgon/internal/show_settings/model"
	showSettingsRepository "github.com/jusoaresg/gorgon/internal/show_settings/repository"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createTestFile(t *testing.T, path string, sizeBytes int) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
	data := make([]byte, sizeBytes)
	require.NoError(t, os.WriteFile(path, data, 0644))
}

func TestFindShowFolder(t *testing.T) {
	root := t.TempDir()

	require.NoError(t, os.MkdirAll(filepath.Join(root, "Breaking Bad"), 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "mr.robot"), 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "Shingeki no Kyojin"), 0755))

	// Exact normalized match
	p, ok := FindShowFolder(root, "Breaking Bad", nil)
	require.True(t, ok)
	assert.Equal(t, filepath.Join(root, "Breaking Bad"), p)

	// Case-insensitive match
	p, ok = FindShowFolder(root, "breaking bad", nil)
	require.True(t, ok)
	assert.Equal(t, filepath.Join(root, "Breaking Bad"), p)

	// Normalized title match (punctuation/case differences)
	p, ok = FindShowFolder(root, "Mr. Robot", nil)
	require.True(t, ok)
	assert.Equal(t, filepath.Join(root, "mr.robot"), p)

	// Alias match
	p, ok = FindShowFolder(root, "Attack on Titan", []showAliasModel.ShowAlias{
		{Alias: "Shingeki no Kyojin"},
	})
	require.True(t, ok)
	assert.Equal(t, filepath.Join(root, "Shingeki no Kyojin"), p)

	// Missing folder
	_, ok = FindShowFolder(root, "Nonexistent Show", nil)
	assert.False(t, ok)
}

func TestScanShow_StandardSxxExxAndSubtitles(t *testing.T) {
	db := testutils.GetTestDB()
	showRepo := showRepository.NewShowRepository(db)
	seasonRepo := seasonRepository.NewSeasonRepository(db)
	epRepo := episodeRepository.NewEpisodeRepository(db)
	epContentRepo := epContentRepository.NewEpisodeContentRepository(db)

	sh := testutils.MakeFakeShow()
	sh.Name = "Breaking Bad"
	showID, err := showRepo.Create(sh)
	require.NoError(t, err)

	season := testutils.MakeFakeSeason()
	season.ShowID = showID
	season.Number = 1
	seasonID, err := seasonRepo.Create(season)
	require.NoError(t, err)

	ep1 := testutils.MakeFakeEpisode()
	ep1.ShowID = showID
	ep1.SeasonID = seasonID
	ep1.Season = 1
	ep1.Number = 1
	ep1.Name = "Pilot"
	ep1.Tracking = episodeModel.TrackingWanted
	ep1ID, err := epRepo.Create(ep1)
	require.NoError(t, err)

	ep2 := testutils.MakeFakeEpisode()
	ep2.ShowID = showID
	ep2.SeasonID = seasonID
	ep2.Season = 1
	ep2.Number = 2
	ep2.Name = "Cat's in the Bag"
	ep2.Tracking = episodeModel.TrackingWanted
	ep2ID, err := epRepo.Create(ep2)
	require.NoError(t, err)

	showsRoot := t.TempDir()
	showDir := filepath.Join(showsRoot, "Breaking Bad", "Season 1")
	ep1Video := filepath.Join(showDir, "Breaking Bad - S01E01 - Pilot.mkv")
	ep1Sub := filepath.Join(showDir, "Breaking Bad - S01E01 - Pilot.en.srt")
	sampleVideo := filepath.Join(showDir, "Sample", "Breaking.Bad.S01E02.sample.mkv")
	unmatchedVideo := filepath.Join(showDir, "bonus-featurette.mkv")
	nonMedia := filepath.Join(showDir, "README.txt")

	createTestFile(t, ep1Video, 4096)
	createTestFile(t, ep1Sub, 256)
	createTestFile(t, sampleVideo, 512)
	createTestFile(t, unmatchedVideo, 1024)
	createTestFile(t, nonMedia, 64)

	scanner := NewScanner(db, slog.Default())
	res, err := scanner.ScanShow(showID, showsRoot, false)
	require.NoError(t, err)

	assert.True(t, res.FolderFound)
	assert.Equal(t, 3, res.ScannedFiles) // video + sub + unmatchedVideo (sample & txt ignored)
	assert.Equal(t, 1, res.MatchedEpisodes)
	assert.Equal(t, 1, res.UpdatedEpisodes)
	assert.Equal(t, 0, res.SkippedExisting)
	assert.Len(t, res.MatchedFiles, 2)
	assert.Equal(t, []string{"Season 1/bonus-featurette.mkv"}, res.UnmatchedFiles)

	updatedEp1, err := epRepo.GetByID(ep1ID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingDownloaded, updatedEp1.Tracking)

	updatedEp2, err := epRepo.GetByID(ep2ID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingWanted, updatedEp2.Tracking)

	contents, err := epContentRepo.ListByEpisodeId(ep1ID)
	require.NoError(t, err)
	assert.Len(t, contents, 2)
}

func TestScanShow_FolderSeasonContext(t *testing.T) {
	db := testutils.GetTestDB()
	showRepo := showRepository.NewShowRepository(db)
	seasonRepo := seasonRepository.NewSeasonRepository(db)
	epRepo := episodeRepository.NewEpisodeRepository(db)

	sh := testutils.MakeFakeShow()
	sh.Name = "Dark"
	showID, err := showRepo.Create(sh)
	require.NoError(t, err)

	s2 := testutils.MakeFakeSeason()
	s2.ShowID = showID
	s2.Number = 2
	s2ID, err := seasonRepo.Create(s2)
	require.NoError(t, err)

	ep := testutils.MakeFakeEpisode()
	ep.ShowID = showID
	ep.SeasonID = s2ID
	ep.Season = 2
	ep.Number = 3
	ep.Name = "Ghosts"
	ep.Tracking = episodeModel.TrackingWanted
	epID, err := epRepo.Create(ep)
	require.NoError(t, err)

	showsRoot := t.TempDir()
	createTestFile(t, filepath.Join(showsRoot, "Dark", "Season 2", "Episode 03.mkv"), 2048)

	scanner := NewScanner(db, slog.Default())
	res, err := scanner.ScanShow(showID, showsRoot, false)
	require.NoError(t, err)

	assert.Equal(t, 1, res.UpdatedEpisodes)
	updated, err := epRepo.GetByID(epID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingDownloaded, updated.Tracking)
}

func TestScanShow_AnimeAbsoluteNumbering(t *testing.T) {
	db := testutils.GetTestDB()
	showRepo := showRepository.NewShowRepository(db)
	seasonRepo := seasonRepository.NewSeasonRepository(db)
	epRepo := episodeRepository.NewEpisodeRepository(db)
	settingsRepo := showSettingsRepository.NewShowSettingsRepository(db)

	sh := testutils.MakeFakeShow()
	sh.Name = "Naruto"
	showID, err := showRepo.Create(sh)
	require.NoError(t, err)

	require.NoError(t, settingsRepo.Upsert(showSettingsModel.ShowSettings{
		ShowID:   showID,
		ShowType: showSettingsModel.ShowTypeAnime,
	}))

	s1 := testutils.MakeFakeSeason()
	s1.ShowID = showID
	s1.Number = 1
	s1ID, err := seasonRepo.Create(s1)
	require.NoError(t, err)

	s2 := testutils.MakeFakeSeason()
	s2.ShowID = showID
	s2.Number = 2
	s2ID, err := seasonRepo.Create(s2)
	require.NoError(t, err)

	makeEp := func(seasonID int64, s, n int) int64 {
		e := testutils.MakeFakeEpisode()
		e.ShowID = showID
		e.SeasonID = seasonID
		e.Season = s
		e.Number = n
		e.Tracking = episodeModel.TrackingWanted
		id, createErr := epRepo.Create(e)
		require.NoError(t, createErr)
		return id
	}

	ep1ID := makeEp(s1ID, 1, 1) // abs 1
	_ = makeEp(s1ID, 1, 2)      // abs 2
	_ = makeEp(s2ID, 2, 1)      // abs 3
	ep4ID := makeEp(s2ID, 2, 2) // abs 4

	showsRoot := t.TempDir()
	createTestFile(t, filepath.Join(showsRoot, "Naruto", "[SubsPlease] Naruto - 01 (1080p) [ABCDEF12].mkv"), 2048)
	createTestFile(t, filepath.Join(showsRoot, "Naruto", "[SubsPlease] Naruto - 04 (1080p) [12345678].mkv"), 2048)

	scanner := NewScanner(db, slog.Default())
	res, err := scanner.ScanShow(showID, showsRoot, false)
	require.NoError(t, err)

	assert.Equal(t, 2, res.UpdatedEpisodes)

	got1, err := epRepo.GetByID(ep1ID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingDownloaded, got1.Tracking)

	got4, err := epRepo.GetByID(ep4ID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingDownloaded, got4.Tracking)
}

func TestScanShow_SkipsAlreadyDownloadedWithValidContent(t *testing.T) {
	db := testutils.GetTestDB()
	showRepo := showRepository.NewShowRepository(db)
	seasonRepo := seasonRepository.NewSeasonRepository(db)
	epRepo := episodeRepository.NewEpisodeRepository(db)
	epContentRepo := epContentRepository.NewEpisodeContentRepository(db)

	sh := showModel.Show{TvMazeID: 999, Name: "Severance"}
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
	ep.Tracking = episodeModel.TrackingDownloaded
	epID, err := epRepo.Create(ep)
	require.NoError(t, err)

	showsRoot := t.TempDir()
	existingFile := filepath.Join(showsRoot, "Severance", "Season 1", "Severance - S01E01.mkv")
	createTestFile(t, existingFile, 4096)

	_, err = epContentRepo.Create(epContentModel.EpisodeContent{
		EpisodeId: epID,
		Name:      "original-content.mkv",
		FilePath:  existingFile,
		Size:      4096,
	})
	require.NoError(t, err)

	scanner := NewScanner(db, slog.Default())
	res, err := scanner.ScanShow(showID, showsRoot, false)
	require.NoError(t, err)

	assert.Equal(t, 1, res.SkippedExisting)
	assert.Equal(t, 0, res.UpdatedEpisodes)

	contents, err := epContentRepo.ListByEpisodeId(epID)
	require.NoError(t, err)
	require.Len(t, contents, 1)
	assert.Equal(t, "original-content.mkv", contents[0].Name)
}

func TestScanShow_DryRunDoesNotMutateDB(t *testing.T) {
	db := testutils.GetTestDB()
	showRepo := showRepository.NewShowRepository(db)
	seasonRepo := seasonRepository.NewSeasonRepository(db)
	epRepo := episodeRepository.NewEpisodeRepository(db)
	epContentRepo := epContentRepository.NewEpisodeContentRepository(db)
	aliasRepo := showAliasRepository.NewShowAliasesRepository(db)

	sh := testutils.MakeFakeShow()
	sh.Name = "Andor"
	showID, err := showRepo.Create(sh)
	require.NoError(t, err)

	_, _ = aliasRepo.Create(showAliasModel.ShowAlias{ShowID: showID, Alias: "Star Wars Andor", Source: "user"})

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
	ep.Tracking = episodeModel.TrackingWanted
	epID, err := epRepo.Create(ep)
	require.NoError(t, err)

	showsRoot := t.TempDir()
	createTestFile(t, filepath.Join(showsRoot, "Star Wars Andor", "Andor.S01E01.1080p.mkv"), 4096)

	scanner := NewScanner(db, slog.Default())
	res, err := scanner.ScanShow(showID, showsRoot, true)
	require.NoError(t, err)

	assert.True(t, res.DryRun)
	assert.True(t, res.FolderFound)
	assert.Equal(t, 1, res.MatchedEpisodes)
	assert.Equal(t, 0, res.UpdatedEpisodes)

	gotEp, err := epRepo.GetByID(epID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingWanted, gotEp.Tracking)

	contents, err := epContentRepo.ListByEpisodeId(epID)
	require.NoError(t, err)
	assert.Empty(t, contents)
}

func TestScanShow_SubtitleOnlyDoesNotMarkDownloaded(t *testing.T) {
	db := testutils.GetTestDB()
	showRepo := showRepository.NewShowRepository(db)
	seasonRepo := seasonRepository.NewSeasonRepository(db)
	epRepo := episodeRepository.NewEpisodeRepository(db)

	sh := testutils.MakeFakeShow()
	sh.Name = "Silo"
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
	ep.Tracking = episodeModel.TrackingWanted
	epID, err := epRepo.Create(ep)
	require.NoError(t, err)

	showsRoot := t.TempDir()
	createTestFile(t, filepath.Join(showsRoot, "Silo", "Season 1", "Silo.S01E01.en.srt"), 512)

	scanner := NewScanner(db, slog.Default())
	res, err := scanner.ScanShow(showID, showsRoot, false)
	require.NoError(t, err)

	assert.Equal(t, 0, res.UpdatedEpisodes)
	gotEp, err := epRepo.GetByID(epID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingWanted, gotEp.Tracking)
}

func TestScanShow_AnimePart2SeasonMapping(t *testing.T) {
	db := testutils.GetTestDB()
	showRepo := showRepository.NewShowRepository(db)
	seasonRepo := seasonRepository.NewSeasonRepository(db)
	epRepo := episodeRepository.NewEpisodeRepository(db)
	settingsRepo := showSettingsRepository.NewShowSettingsRepository(db)
	mappingsRepo := showSeasonMappingsRepository.NewShowSeasonMappingsRepository(db)

	sh := testutils.MakeFakeShow()
	sh.Name = "Mission: Yozakura Family"
	showID, err := showRepo.Create(sh)
	require.NoError(t, err)

	require.NoError(t, settingsRepo.Upsert(showSettingsModel.ShowSettings{
		ShowID:     showID,
		ShowType:   showSettingsModel.ShowTypeAnime,
		UseAliases: true,
		OnlyLatin:  true,
	}))
	require.NoError(t, mappingsRepo.Replace(showID, []showSeasonMappingsModel.ShowSeasonMapping{
		{
			TVMazeSeason:        2,
			StartEpisode:        13,
			EndEpisode:          24,
			ReleaseSeason:       2,
			ReleasePart:         2,
			ReleaseStartEpisode: 1,
		},
	}))

	s2 := testutils.MakeFakeSeason()
	s2.ShowID = showID
	s2.Number = 2
	s2ID, err := seasonRepo.Create(s2)
	require.NoError(t, err)

	ep9 := testutils.MakeFakeEpisode()
	ep9.ShowID = showID
	ep9.SeasonID = s2ID
	ep9.Season = 2
	ep9.Number = 9
	ep9.Tracking = episodeModel.TrackingWanted
	ep9ID, err := epRepo.Create(ep9)
	require.NoError(t, err)

	ep21 := testutils.MakeFakeEpisode()
	ep21.ShowID = showID
	ep21.SeasonID = s2ID
	ep21.Season = 2
	ep21.Number = 21
	ep21.Tracking = episodeModel.TrackingWanted
	ep21ID, err := epRepo.Create(ep21)
	require.NoError(t, err)

	showsRoot := t.TempDir()
	// Only Part 2 - 09 exists on disk; must match S02E21 and NOT S02E09
	createTestFile(t, filepath.Join(showsRoot, "Mission Yozakura Family", "Season 2", "[Erai-raws] Yozakura-san Chi no Daisakusen 2nd Season Part 2 - 09 [720p DSNP WEB-DL AVC AAC][MultiSub][1C353429].mkv"), 4096)

	scanner := NewScanner(db, slog.Default())
	res, err := scanner.ScanShow(showID, showsRoot, false)
	require.NoError(t, err)

	assert.Equal(t, 1, res.UpdatedEpisodes)

	got9, err := epRepo.GetByID(ep9ID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingWanted, got9.Tracking)

	got21, err := epRepo.GetByID(ep21ID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingDownloaded, got21.Tracking)
}
