package jobs

import (
	"testing"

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
