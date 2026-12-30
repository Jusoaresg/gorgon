package filter

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsBatchRelease_MultiSeasonTitlesNotDetectedBefore(t *testing.T) {
	for _, title := range []string{
		"Show Seasons 1 to 3 [1080p]",
		"Show.S01E01-S03E12.1080p.BluRay",
	} {
		isBatch, season, startEp, endEp := IsBatchRelease(title)
		assert.True(t, isBatch, title)
		assert.Equal(t, 1, season, title)
		assert.Zero(t, startEp, title)
		assert.Zero(t, endEp, title)
	}
}

func TestMatchBatchFileToEpisode_MultiSeasonPack(t *testing.T) {
	tests := []struct {
		path   string
		wantS  int // 0 means the file must not match any season
		wantEp int
	}{
		{"Show S01-S03/Season 2/Show - 05.mkv", 2, 5},
		{"Show S01-S03/Show S02E05.mkv", 2, 5},
		{"Show S01-S03/Show S01-S03 S02E05.mkv", 2, 5},
		{"Show S01-S03/S02/05.mkv", 2, 5},
		{"Show S01-S03/S02/05v2 [1080p].mkv", 2, 5},
		{"Show S01-S03/Season 2/E05.mkv", 2, 5},
		{"Show.S01-S03/Show.S02/Show - 05.mkv", 2, 5},
		{"Show S01-S03/Show S01/Show - 05.mkv", 1, 5},

		// The season is not written anywhere, so the file must stay unmatched.
		{"Show S01-S03/Show 2/Show - 05.mkv", 0, 5},
		{"Show S01-S03/Show - 05.mkv", 0, 5},
		{"Show S01-S03/05.mkv", 0, 5},
		{"Show S01-S03/Show S01-S03 - 05.mkv", 0, 5},
		{"Show S01+S02/Show - 05.mkv", 0, 5},
		{"Show Seasons 1 to 3/Show - 05.mkv", 0, 5},
		{"Show Complete Series/Show 2/Show - 05.mkv", 0, 5},

		// One season packs keep working.
		{"Show Complete Series/Show - 05.mkv", 1, 5},
		{"Show Complete Series/Disc 2/Show - 05.mkv", 1, 5},
		{"Show S02/05.mkv", 2, 5},
		{"Show 2/Show - 05.mkv", 1, 5},
		{"Show S02 01-12/Show - 05.mkv", 2, 5},
	}
	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			for season := 1; season <= 3; season++ {
				got := MatchBatchFileToEpisode(tc.path, season, tc.wantEp, "anime")
				assert.Equal(t, season == tc.wantS, got, "season %d", season)
			}
		})
	}

	// Regular series use the same folder layout.
	assert.True(t, MatchBatchFileToEpisode("Show S01-S03/S02/05.mkv", 2, 5, "standard"))
	assert.False(t, MatchBatchFileToEpisode("Show S01-S03/S02/05.mkv", 1, 5, "standard"))
	assert.False(t, MatchBatchFileToEpisode("Show S01-S03/Show 2/Episode 05.mkv", 1, 5, "standard"))
}

func TestDetectBatch_Seasons(t *testing.T) {
	tests := []struct {
		title   string
		seasons []int
		all     bool
	}{
		{"Show S01-S03", []int{1, 2, 3}, false},
		{"Show.S01-S03.1080p.BluRay.x265-GRP", []int{1, 2, 3}, false},
		{"Show S01 - S03", []int{1, 2, 3}, false},
		{"Show S01-03", []int{1, 2, 3}, false},
		{"Show_S01-S03_1080p", []int{1, 2, 3}, false},
		{"Show Season 1-3", []int{1, 2, 3}, false},
		{"Show Season 1 - Season 3", []int{1, 2, 3}, false},
		{"Show Season 1 ~ 3", []int{1, 2, 3}, false},
		{"Show Seasons 1 - 3", []int{1, 2, 3}, false},
		{"Show Seasons 1 to 3", []int{1, 2, 3}, false},
		{"Show.Seasons.1.to.3.1080p", []int{1, 2, 3}, false},
		{"Show S01 to S03", []int{1, 2, 3}, false},
		{"Show S01+S02", []int{1, 2}, false},
		{"Show S1 + S2", []int{1, 2}, false},
		{"Show S01 S02 S03", []int{1, 2, 3}, false},
		{"Show.S01.S02.S03.1080p", []int{1, 2, 3}, false},
		{"Show S01, S02 and S03", []int{1, 2, 3}, false},
		{"Show Season 1 & 2", []int{1, 2}, false},
		{"Show Season 1 and 2", []int{1, 2}, false},
		{"Show Season 1+2+3 [Batch]", []int{1, 2, 3}, false},
		{"Show Seasons 1, 2, 3", []int{1, 2, 3}, false},
		{"Show S01-S03+S05", []int{1, 2, 3, 5}, false},
		{"Show S01+S03", []int{1, 3}, false},
		{"Show S00-S02", []int{1, 2}, false},
		{"Show S01E01-S03E12", []int{1, 2, 3}, false},
		{"Show S01-S03 Complete Series", []int{1, 2, 3}, false},
		{"Show Complete Series", nil, true},
		{"Show.Complete.Collection.1080p", nil, true},
		{"Show Complete [BD 1080p]", nil, false},
		{"Show S02 Complete", []int{2}, false},
	}
	for _, tc := range tests {
		t.Run(tc.title, func(t *testing.T) {
			got := DetectBatch(tc.title)
			assert.True(t, got.IsBatch)
			assert.Equal(t, tc.seasons, got.Seasons)
			assert.Equal(t, tc.all, got.AllSeasons)
			assert.Zero(t, got.StartEp)
			assert.Zero(t, got.EndEp)
		})
	}
}

func TestDetectBatch_DoesNotInventSeasons(t *testing.T) {
	notBatch := []string{
		"[Group] Show Season 2 - 03 [1080p].mkv",
		"[Group] Show S2 - 03 [1080p].mkv",
		"[Group] Show 2nd Season - 03 [1080p].mkv",
		"[Group] Show 3 - 05 [1080p].mkv",
		"Show.S01E05.1080p.WEB-DL.DDP5.1.mkv",
		"Show S01E05 S02 Recap",
	}
	for _, title := range notBatch {
		assert.False(t, DetectBatch(title).IsBatch, title)
	}

	oneSeason := map[string]int{
		"Show Season 1 + 2 OVAs [1080p]":      1,
		"Show S01 + 3 Movies":                 1,
		"Show Season 3 Part 1+2":              3,
		"Show S02 [1080p][10 bit]":            2,
		"Show S01.DDP5.1.1080p":               1,
		"Show Season 2, 05 [1080p]":           2,
		"Show S01 01-24 [1080p]":              1,
		"Show S02, 01-12 [1080p]":             2,
		"Show S01E01-E12":                     1,
		"Show Season 1 (S01) 1080p":           1,
		"Show Season 1 + Specials [BD 1080p]": 1,
	}
	for title, season := range oneSeason {
		got := DetectBatch(title)
		assert.True(t, got.IsBatch, title)
		assert.Equal(t, []int{season}, got.Seasons, title)
	}

	sameSeason := DetectBatch("Show S01E01-S01E12 1080p")
	assert.Equal(t, BatchRelease{IsBatch: true, Seasons: []int{1}, StartEp: 1, EndEp: 12}, sameSeason)
}

func TestResolveBatchRelease_MapsEverySeason(t *testing.T) {
	splitSeason := []SeasonMapping{
		{TVMazeSeason: 2, StartEpisode: 1, EndEpisode: 0, ReleaseSeason: 1, ReleasePart: 2, ReleaseStartEpisode: 1},
		{TVMazeSeason: 3, StartEpisode: 1, EndEpisode: 0, ReleaseSeason: 2, ReleaseStartEpisode: 1},
	}
	assert.Equal(t, []int{1, 2, 3}, ResolveBatchRelease("Show S01-S02", splitSeason).Seasons)
	assert.Equal(t, []int{3, 4}, MapReleaseSeasons(splitSeason, []int{2, 4}))

	sameSeasonParts := []SeasonMapping{
		{TVMazeSeason: 2, StartEpisode: 13, EndEpisode: 24, ReleaseSeason: 2, ReleasePart: 2, ReleaseStartEpisode: 1},
	}
	assert.Equal(t, []int{1, 2, 3}, ResolveBatchRelease("Show Season 1+2+3", sameSeasonParts).Seasons)

	// One season packs keep the mapped episode range.
	assert.Equal(t,
		BatchRelease{IsBatch: true, Seasons: []int{2}, StartEp: 13, EndEp: 24},
		ResolveBatchRelease("Show 2nd Season Part 2 [01-12]", sameSeasonParts))
	assert.True(t, ResolveBatchRelease("Show Complete Series", sameSeasonParts).AllSeasons)
}

func BenchmarkMatchBatchFileToEpisode(b *testing.B) {
	for i := 0; i < b.N; i++ {
		MatchBatchFileToEpisode("Show S01-S03/Season 2/[Group] Show - 05 [1080p].mkv", 2, 5, "anime")
	}
}
