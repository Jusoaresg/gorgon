package jobs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jusoaresg/gorgon/external/qbittorrent/schema"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMatchBatchFilesToEpisodes_StandardWithSubtitlesAndExtras(t *testing.T) {
	episodes := []model.Episode{
		{ID: 101, Season: 1, Number: 1},
		{ID: 102, Season: 1, Number: 2},
		{ID: 103, Season: 1, Number: 3},
	}

	rawContents := []epContentModel.EpisodeContent{
		{Name: "Show.S01.1080p/Show.S01E01.1080p.mkv", Size: 1_500_000_000},
		{Name: "Show.S01.1080p/Show.S01E01.1080p.en.srt", Size: 40_000},
		{Name: "Show.S01.1080p/Show.S01E02.1080p.mkv", Size: 1_450_000_000},
		{Name: "Show.S01.1080p/Show.S01E03.1080p.mkv", Size: 1_600_000_000},
		// Extras and samples that must be ignored
		{Name: "Show.S01.1080p/Extras/NCOP1.mkv", Size: 120_000_000},
		{Name: "Show.S01.1080p/Specials/Show.S00E01.Special.mkv", Size: 500_000_000},
		{Name: "Show.S01.1080p/Sample/Show.S01E01.sample.mkv", Size: 50_000_000},
		{Name: "Show.S01.1080p/README.nfo", Size: 1024},
	}

	matched := MatchBatchFilesToEpisodes(rawContents, episodes, "standard")
	require.Len(t, matched, 3)

	require.Len(t, matched[101], 2)
	assert.Equal(t, "Show.S01.1080p/Show.S01E01.1080p.mkv", matched[101][0].Name)
	assert.Equal(t, "Show.S01.1080p/Show.S01E01.1080p.en.srt", matched[101][1].Name)

	require.Len(t, matched[102], 1)
	assert.Equal(t, "Show.S01.1080p/Show.S01E02.1080p.mkv", matched[102][0].Name)

	require.Len(t, matched[103], 1)
	assert.Equal(t, "Show.S01.1080p/Show.S01E03.1080p.mkv", matched[103][0].Name)
}

func TestMatchBatchFilesToEpisodes_AnimeIgnoresOPEDAndOVA(t *testing.T) {
	episodes := []model.Episode{
		{ID: 201, Season: 1, Number: 1},
		{ID: 202, Season: 1, Number: 2},
	}

	rawContents := []epContentModel.EpisodeContent{
		{Name: "[Judas] Frieren/[Judas] Frieren - 01 [1080p].mkv", Size: 400_000_000},
		{Name: "[Judas] Frieren/[Judas] Frieren - 02 [1080p].mkv", Size: 410_000_000},
		{Name: "[Judas] Frieren/[Judas] Frieren - NCOP01 [1080p].mkv", Size: 50_000_000},
		{Name: "[Judas] Frieren/[Judas] Frieren - NCED01 [1080p].mkv", Size: 45_000_000},
		{Name: "[Judas] Frieren/[Judas] Frieren - OVA 01 [1080p].mkv", Size: 300_000_000},
	}

	matched := MatchBatchFilesToEpisodes(rawContents, episodes, "anime")
	require.Len(t, matched, 2)
	assert.Equal(t, "[Judas] Frieren/[Judas] Frieren - 01 [1080p].mkv", matched[201][0].Name)
	assert.Equal(t, "[Judas] Frieren/[Judas] Frieren - 02 [1080p].mkv", matched[202][0].Name)
}

func TestMatchBatchFilesToEpisodes_SeasonFolderHint(t *testing.T) {
	episodes := []model.Episode{
		{ID: 301, Season: 2, Number: 1},
		{ID: 302, Season: 2, Number: 2},
	}

	rawContents := []epContentModel.EpisodeContent{
		{Name: "Show Complete/Season 2/Ep 01.mkv", Size: 350_000_000},
		{Name: "Show Complete/Season 2/Ep 02.mkv", Size: 360_000_000},
	}

	matched := MatchBatchFilesToEpisodes(rawContents, episodes, "anime")
	require.Len(t, matched, 2)
	assert.Equal(t, "Show Complete/Season 2/Ep 01.mkv", matched[301][0].Name)
	assert.Equal(t, "Show Complete/Season 2/Ep 02.mkv", matched[302][0].Name)
}

func TestMatchBatchFilesToEpisodes_EraiRaws12EpisodesAnimeAndStandardFallback(t *testing.T) {
	episodes := make([]model.Episode, 0, 12)
	for i := 1; i <= 12; i++ {
		episodes = append(episodes, model.Episode{
			ID:     int64(400 + i),
			Season: 1,
			Number: i,
		})
	}

	dir := "[Erai-raws] Fool Night - 01 ~ 12 [1080p NF WEB-DL HEVC EAC3][MultiSub]"
	rawContents := []epContentModel.EpisodeContent{
		{Name: dir + "/[Erai-raws] Fool Night - 01 [1080p NF WEB-DL HEVC EAC3][MultiSub][23DA25A3].mkv", Size: 500_000_000},
		{Name: dir + "/[Erai-raws] Fool Night - 02 [1080p NF WEB-DL HEVC EAC3][MultiSub][16285FAA].mkv", Size: 500_000_000},
		{Name: dir + "/[Erai-raws] Fool Night - 03 [1080p NF WEB-DL HEVC EAC3][MultiSub][E370EA0D].mkv", Size: 500_000_000},
		{Name: dir + "/[Erai-raws] Fool Night - 04 [1080p NF WEB-DL HEVC EAC3][MultiSub][E07E04E7].mkv", Size: 500_000_000},
		{Name: dir + "/[Erai-raws] Fool Night - 05 [1080p NF WEB-DL HEVC EAC3][MultiSub][38DEC722].mkv", Size: 500_000_000},
		{Name: dir + "/[Erai-raws] Fool Night - 06 [1080p NF WEB-DL HEVC EAC3][MultiSub][F5353C0A].mkv", Size: 500_000_000},
		{Name: dir + "/[Erai-raws] Fool Night - 07 [1080p NF WEB-DL HEVC EAC3][MultiSub][9725D5AB].mkv", Size: 500_000_000},
		{Name: dir + "/[Erai-raws] Fool Night - 08 [1080p NF WEB-DL HEVC EAC3][MultiSub][72109FBD].mkv", Size: 500_000_000},
		{Name: dir + "/[Erai-raws] Fool Night - 09 [1080p NF WEB-DL HEVC EAC3][MultiSub][24A61159].mkv", Size: 500_000_000},
		{Name: dir + "/[Erai-raws] Fool Night - 10 [1080p NF WEB-DL HEVC EAC3][MultiSub][CCCC731F].mkv", Size: 500_000_000},
		{Name: dir + "/[Erai-raws] Fool Night - 11 [1080p NF WEB-DL HEVC EAC3][MultiSub][2B5F4960].mkv", Size: 500_000_000},
		{Name: dir + "/[Erai-raws] Fool Night - 12 [1080p NF WEB-DL HEVC EAC3][MultiSub][653FBE43].mkv", Size: 500_000_000},
	}

	for _, showType := range []string{"anime", "standard"} {
		t.Run("showType="+showType, func(t *testing.T) {
			matched := MatchBatchFilesToEpisodes(rawContents, episodes, showType)
			require.Len(t, matched, 12, "all 12 episodes must match for showType=%s", showType)
			for i := 1; i <= 12; i++ {
				epID := int64(400 + i)
				require.Len(t, matched[epID], 1)
				assert.Equal(t, rawContents[i-1].Name, matched[epID][0].Name)
			}
		})
	}
}

func TestMatchBatchFilesToEpisodes_SeasonFolderWithEpisodeRangeDoesNotHijack(t *testing.T) {
	episodes := []model.Episode{
		{ID: 501, Season: 2, Number: 1},
		{ID: 502, Season: 2, Number: 2},
		{ID: 503, Season: 2, Number: 3},
	}

	dir := "[Erai-raws] Show Season 2 - 01 ~ 03 [1080p]"
	rawContents := []epContentModel.EpisodeContent{
		{Name: dir + "/[Erai-raws] Show - 01 [1080p][11111111].mkv", Size: 400_000_000},
		{Name: dir + "/[Erai-raws] Show - 02 [1080p][22222222].mkv", Size: 400_000_000},
		{Name: dir + "/[Erai-raws] Show - 03 [1080p][33333333].mkv", Size: 400_000_000},
	}

	matched := MatchBatchFilesToEpisodes(rawContents, episodes, "anime")
	require.Len(t, matched, 3)
	assert.Equal(t, rawContents[0].Name, matched[501][0].Name)
	assert.Equal(t, rawContents[1].Name, matched[502][0].Name)
	assert.Equal(t, rawContents[2].Name, matched[503][0].Name)
}

func TestPartialBatchImportEligibilityAndDiskReadiness(t *testing.T) {
	assert.True(t, isTorrentEligibleForPartialBatchImport(schema.CheckTorrentResponse{
		Progress: 0.25,
		State:    "downloading",
	}))
	assert.False(t, isTorrentEligibleForPartialBatchImport(schema.CheckTorrentResponse{
		Progress: 0.0,
		State:    "downloading",
	}))
	assert.False(t, isTorrentEligibleForPartialBatchImport(schema.CheckTorrentResponse{
		Progress: 1.0,
		State:    "uploading",
	}))
	assert.False(t, isTorrentEligibleForPartialBatchImport(schema.CheckTorrentResponse{
		Progress: 0.5,
		State:    "metaDL",
	}))
	assert.False(t, isTorrentEligibleForPartialBatchImport(schema.CheckTorrentResponse{
		Progress: 0.5,
		State:    "moving",
	}))

	dlDir := filepath.Join(t.TempDir(), "downloads")
	readyFile := "batch/ep01.mkv"
	readySub := "batch/ep01.en.srt"
	missingFile := "batch/ep02.mkv"
	require.NoError(t, os.MkdirAll(filepath.Join(dlDir, "batch"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dlDir, readyFile), []byte("video"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dlDir, readySub), []byte("sub"), 0o644))

	// Both video and subtitle at 100% and present on disk -> ready
	assert.True(t, areBatchEpisodeFilesReadyOnDisk(dlDir, []epContentModel.EpisodeContent{
		{Name: readyFile, Progress: 1.0},
		{Name: readySub, Progress: 1.0},
	}))

	// Video at 100% but subtitle still downloading -> not ready
	assert.False(t, areBatchEpisodeFilesReadyOnDisk(dlDir, []epContentModel.EpisodeContent{
		{Name: readyFile, Progress: 1.0},
		{Name: readySub, Progress: 0.8},
	}))

	// Progress 100% reported, but file not yet at final path (e.g. .!qB or temp incomplete dir) -> not ready
	assert.False(t, areBatchEpisodeFilesReadyOnDisk(dlDir, []epContentModel.EpisodeContent{
		{Name: missingFile, Progress: 1.0},
	}))
}

func TestMatchBatchFilesToEpisodes_SeveralSeasons(t *testing.T) {
	var episodes []model.Episode
	for season := 1; season <= 3; season++ {
		for number := 1; number <= 2; number++ {
			episodes = append(episodes, model.Episode{ID: int64(season*100 + number), Season: season, Number: number})
		}
	}
	files := map[int64]string{
		101: "Show S01-S03/Season 1/Show - 01.mkv",
		102: "Show S01-S03/Season 1/Show - 02.mkv",
		201: "Show S01-S03/S02/01.mkv",
		202: "Show S01-S03/S02/02.mkv",
		301: "Show S01-S03/Show S03E01.mkv",
	}
	rawContents := []epContentModel.EpisodeContent{
		// Bigger than the real files, so a wrong match would win.
		{Name: "Show S01-S03/Show 3/Show - 01.mkv", Size: 9_000_000_000},
		{Name: "Show S01-S03/Show - 02.mkv", Size: 9_000_000_000},
	}
	for _, name := range files {
		rawContents = append(rawContents, epContentModel.EpisodeContent{Name: name, Size: 1_000_000_000})
	}

	matched := MatchBatchFilesToEpisodes(rawContents, episodes, "anime")
	require.Len(t, matched, len(files))
	for id, name := range files {
		require.Len(t, matched[id], 1)
		assert.Equal(t, name, matched[id][0].Name)
	}
}
