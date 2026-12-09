package filter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMatchEpisode_PartAndCourEdgeCases(t *testing.T) {
	tests := []struct {
		name        string
		release     string
		season      int
		episode     int
		showType    string
		expectMatch bool
	}{
		{
			name:        "Yozakura 2nd Season Part 2 - 09 must NOT match episode 2",
			release:     "[Erai-raws] Yozakura-san Chi no Daisakusen 2nd Season Part 2 - 09 [720p DSNP WEB-DL AVC AAC][MultiSub][1C353429]",
			season:      2,
			episode:     2,
			showType:    "anime",
			expectMatch: false,
		},
		{
			name:        "Yozakura 2nd Season Part 2 - 09 matches S2E09 without mapping",
			release:     "[Erai-raws] Yozakura-san Chi no Daisakusen 2nd Season Part 2 - 09 [720p DSNP WEB-DL AVC AAC][MultiSub][1C353429]",
			season:      2,
			episode:     9,
			showType:    "anime",
			expectMatch: true,
		},
		{
			name:        "Mushoku Tensei S2 Part 2 continuous numbering matches S2E13 with zero config",
			release:     "[SubsPlease] Mushoku Tensei S2 Part 2 - 13 (1080p) [ABCD1234].mkv",
			season:      2,
			episode:     13,
			showType:    "anime",
			expectMatch: true,
		},
		{
			name:        "Mushoku Tensei S2 Part 2 - 13 must NOT match S2E02",
			release:     "[SubsPlease] Mushoku Tensei S2 Part 2 - 13 (1080p) [ABCD1234].mkv",
			season:      2,
			episode:     2,
			showType:    "anime",
			expectMatch: false,
		},
		{
			name:        "Cour 2 anime release matches episode 04 not 02",
			release:     "[Erai-raws] Some Anime 2nd Season Cour 2 - 04 [1080p].mkv",
			season:      2,
			episode:     4,
			showType:    "anime",
			expectMatch: true,
		},
		{
			name:        "Standard show episode title containing Part 2 matches Episode 05 not 02",
			release:     "Show.Name.Season.2.Episode.05.Part.2.1080p.mkv",
			season:      2,
			episode:     5,
			showType:    "standard",
			expectMatch: true,
		},
		{
			name:        "Standard show episode title containing Part 2 rejects episode 02",
			release:     "Show.Name.Season.2.Episode.05.Part.2.1080p.mkv",
			season:      2,
			episode:     2,
			showType:    "standard",
			expectMatch: false,
		},
		{
			name:        "Standard show Season 2 Part 2 pack must NOT match episode 02",
			release:     "Show.Name.Season.2.Part.2.1080p.BluRay.x264",
			season:      2,
			episode:     2,
			showType:    "standard",
			expectMatch: false,
		},
		{
			name:        "Standard miniseries Chernobyl Part 01 still matches S1E01",
			release:     "Chernobyl.Part.01.1080p.WEB-DL.x264-GRP.mkv",
			season:      1,
			episode:     1,
			showType:    "standard",
			expectMatch: true,
		},
		{
			name:        "Standard miniseries Chernobyl Part 01 still rejects S2E01",
			release:     "Chernobyl.Part.01.1080p.WEB-DL.x264-GRP.mkv",
			season:      2,
			episode:     1,
			showType:    "standard",
			expectMatch: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := MatchEpisode(tc.release, tc.season, tc.episode, tc.showType)
			assert.Equal(t, tc.expectMatch, got)
		})
	}
}

func TestExtractExplicitPart(t *testing.T) {
	tests := []struct {
		release  string
		wantOK   bool
		wantPart int
	}{
		{"[Erai-raws] Yozakura-san Chi no Daisakusen 2nd Season Part 2 - 09 [720p DSNP WEB-DL AVC AAC][MultiSub][1C353429]", true, 2},
		{"[SubsPlease] Spy x Family Part 2 - 05 (1080p) [ABCD1234].mkv", true, 2},
		{"[SubsPlease] Show S2 Pt. 2 - 05 (1080p).mkv", true, 2},
		{"[Erai-raws] Show 2nd Season Cour 2 - 04 [1080p].mkv", true, 2},
		{"[Erai-raws] Show 2nd Cour - 04 [1080p].mkv", true, 2},
		{"[Erai-raws] Show 3rd Part - 04 [1080p].mkv", true, 3},
		{"[Group] Show Season 2 Part II - 04 [1080p].mkv", true, 2},
		{"[Group] Show Season 2 Cour III - 04 [1080p].mkv", true, 3},
		{"[Group] Show 2nd Season Part 2 S02E09 [1080p].mkv", true, 2},
		{"[Group] Show 2nd Season Part 2 [1080p]", true, 2},
		// Must NOT false-positive on episode title or language tags
		{"[SubsPlease] Show - 05 - The Final Battle Part 2 (1080p).mkv", false, 0},
		{"Show.S01E05.Battle.Part.2.1080p.mkv", false, 0},
		{"[Group] Show - 05 [1080p][PT-BR].mkv", false, 0},
		{"[Group] Show 2nd Season - 09 [1080p].mkv", false, 0},
	}

	for _, tc := range tests {
		t.Run(tc.release, func(t *testing.T) {
			ok, part := ExtractExplicitPart(tc.release)
			assert.Equal(t, tc.wantOK, ok)
			assert.Equal(t, tc.wantPart, part)
		})
	}
}

func TestExtractAbsoluteEpisode_RejectsPart2(t *testing.T) {
	ep, ok := ExtractAbsoluteEpisode("[Erai-raws] Spy x Family Part 2 - 05 [1080p].mkv")
	assert.False(t, ok)
	assert.Equal(t, 0, ep)

	// Regular anime without season or part still extracts absolute episode
	ep, ok = ExtractAbsoluteEpisode("[SubsPlease] Naruto - 105 (1080p) [12345678].mkv")
	assert.True(t, ok)
	assert.Equal(t, 105, ep)
}

func TestMatchEpisodeWithMappings_YozakuraSplitCour(t *testing.T) {
	mappings := []SeasonMapping{
		{
			TVMazeSeason:        2,
			StartEpisode:        13,
			EndEpisode:          24,
			ReleaseSeason:       2,
			ReleasePart:         2,
			ReleaseStartEpisode: 1,
		},
	}

	part2Ep09 := "[Erai-raws] Yozakura-san Chi no Daisakusen 2nd Season Part 2 - 09 [720p DSNP WEB-DL AVC AAC][MultiSub][1C353429]"
	part1Ep09 := "[Erai-raws] Yozakura-san Chi no Daisakusen 2nd Season - 09 [720p DSNP WEB-DL AVC AAC][MultiSub][ABCD1234]"
	part1ExplicitEp09 := "[Erai-raws] Yozakura-san Chi no Daisakusen 2nd Season Part 1 - 09 [720p].mkv"
	canonicalEp21 := "Mission.Yozakura.Family.S02E21.1080p.DSNP.WEB-DL.mkv"
	canonicalEp09 := "Mission.Yozakura.Family.S02E09.1080p.DSNP.WEB-DL.mkv"

	// Target S02E21 (mapped to S2 Part 2 Ep 09)
	assert.True(t, MatchEpisodeWithMappings(part2Ep09, 2, 21, "anime", mappings))
	assert.True(t, MatchEpisodeWithMappings(canonicalEp21, 2, 21, "anime", mappings))
	assert.False(t, MatchEpisodeWithMappings(part1Ep09, 2, 21, "anime", mappings))
	assert.False(t, MatchEpisodeWithMappings(canonicalEp09, 2, 21, "anime", mappings))

	// Target S02E09 (Part 1 — must NOT collide with Part 2 - 09!)
	assert.False(t, MatchEpisodeWithMappings(part2Ep09, 2, 9, "anime", mappings))
	assert.True(t, MatchEpisodeWithMappings(part1Ep09, 2, 9, "anime", mappings))
	assert.True(t, MatchEpisodeWithMappings(part1ExplicitEp09, 2, 9, "anime", mappings))
	assert.True(t, MatchEpisodeWithMappings(canonicalEp09, 2, 9, "anime", mappings))

	// Must never match S02E02
	assert.False(t, MatchEpisodeWithMappings(part2Ep09, 2, 2, "anime", mappings))
}

func TestMatchEpisodeWithMappings_BleachSeparateTVMazeSeason(t *testing.T) {
	// TVMaze puts TYBW Part 2 ("The Separation") as Season 2 E01..13,
	// while a fansub releases it as "Part 2 - 04" (no "Season 2" token).
	mappings := []SeasonMapping{
		{
			TVMazeSeason:        2,
			StartEpisode:        1,
			EndEpisode:          13,
			ReleaseSeason:       1,
			ReleasePart:         2,
			ReleaseStartEpisode: 1,
		},
	}

	part2Ep04 := "[Erai-raws] Bleach - Thousand-Year Blood War Part 2 - 04 [1080p].mkv"
	part1Ep04 := "[Erai-raws] Bleach - Thousand-Year Blood War - 04 [1080p].mkv"
	canonicalS2E04 := "Bleach.Thousand.Year.Blood.War.S02E04.1080p.WEB-DL.mkv"

	assert.True(t, MatchEpisodeWithMappings(part2Ep04, 2, 4, "anime", mappings))
	assert.True(t, MatchEpisodeWithMappings(canonicalS2E04, 2, 4, "anime", mappings))
	assert.False(t, MatchEpisodeWithMappings(part1Ep04, 2, 4, "anime", mappings))

	// Ownership protection: Part 2 - 04 must NOT match S01E04
	assert.False(t, MatchEpisodeWithMappings(part2Ep04, 1, 4, "anime", mappings))
	assert.True(t, MatchEpisodeWithMappings(part1Ep04, 1, 4, "anime", mappings))
}

func TestMatchEpisodeWithMappings_ThreeCourSeason(t *testing.T) {
	mappings := []SeasonMapping{
		{TVMazeSeason: 4, StartEpisode: 13, EndEpisode: 24, ReleaseSeason: 4, ReleasePart: 2, ReleaseStartEpisode: 1},
		{TVMazeSeason: 4, StartEpisode: 25, EndEpisode: 0, ReleaseSeason: 4, ReleasePart: 3, ReleaseStartEpisode: 1},
	}

	p1 := "[Group] Show 4th Season - 05 [1080p].mkv"
	p2 := "[Group] Show 4th Season Part 2 - 05 [1080p].mkv"
	p3 := "[Group] Show 4th Season Part 3 - 05 [1080p].mkv"

	// S04E05 -> only p1
	assert.True(t, MatchEpisodeWithMappings(p1, 4, 5, "anime", mappings))
	assert.False(t, MatchEpisodeWithMappings(p2, 4, 5, "anime", mappings))
	assert.False(t, MatchEpisodeWithMappings(p3, 4, 5, "anime", mappings))

	// S04E17 -> only p2
	assert.False(t, MatchEpisodeWithMappings(p1, 4, 17, "anime", mappings))
	assert.True(t, MatchEpisodeWithMappings(p2, 4, 17, "anime", mappings))
	assert.False(t, MatchEpisodeWithMappings(p3, 4, 17, "anime", mappings))

	// S04E29 -> only p3
	assert.False(t, MatchEpisodeWithMappings(p1, 4, 29, "anime", mappings))
	assert.False(t, MatchEpisodeWithMappings(p2, 4, 29, "anime", mappings))
	assert.True(t, MatchEpisodeWithMappings(p3, 4, 29, "anime", mappings))
}

func TestMatchEpisodeWithMappings_RemappedSeasonWithoutPart(t *testing.T) {
	// TVMaze S2 E13..24 released by a fansub as "3rd Season - 01..12"
	mappings := []SeasonMapping{
		{TVMazeSeason: 2, StartEpisode: 13, EndEpisode: 24, ReleaseSeason: 3, ReleasePart: 0, ReleaseStartEpisode: 1},
	}

	s3Ep05 := "[Erai-raws] Show 3rd Season - 05 [1080p].mkv"
	assert.True(t, MatchEpisodeWithMappings(s3Ep05, 2, 17, "anime", mappings))
	assert.False(t, MatchEpisodeWithMappings(s3Ep05, 3, 5, "anime", mappings))
}

func TestBatchAndSingleEpisode_WithPartsAndMappings(t *testing.T) {
	mappings := []SeasonMapping{
		{TVMazeSeason: 2, StartEpisode: 13, EndEpisode: 24, ReleaseSeason: 2, ReleasePart: 2, ReleaseStartEpisode: 1},
	}

	// Standalone 2nd Season Part 2 pack is a batch, not episode 2
	isBatch, s, startEp, endEp := IsBatchRelease("[Erai-raws] Yozakura-san Chi no Daisakusen 2nd Season Part 2 [1080p]")
	assert.True(t, isBatch)
	assert.Equal(t, 2, s)
	assert.Equal(t, 0, startEp)
	assert.Equal(t, 0, endEp)

	// MapBatchToEpisodes translates standalone Part 2 pack to S2 E13..24
	_, part := ExtractExplicitPart("[Erai-raws] Yozakura-san Chi no Daisakusen 2nd Season Part 2 [1080p]")
	ms, mStart, mEnd, mapped := MapBatchToEpisodes(mappings, s, part, startEp, endEp)
	assert.True(t, mapped)
	assert.Equal(t, 2, ms)
	assert.Equal(t, 13, mStart)
	assert.Equal(t, 24, mEnd)

	// Batch with explicit range "Part 2 [01-12]" maps to S2 E13..24
	isBatch, s, startEp, endEp = IsBatchRelease("[Erai-raws] Yozakura-san Chi no Daisakusen 2nd Season Part 2 [01-12] [1080p]")
	assert.True(t, isBatch)
	assert.Equal(t, 2, s)
	assert.Equal(t, 1, startEp)
	assert.Equal(t, 12, endEp)
	_, part = ExtractExplicitPart("[Erai-raws] Yozakura-san Chi no Daisakusen 2nd Season Part 2 [01-12] [1080p]")
	ms, mStart, mEnd, mapped = MapBatchToEpisodes(mappings, s, part, startEp, endEp)
	assert.True(t, mapped)
	assert.Equal(t, 2, ms)
	assert.Equal(t, 13, mStart)
	assert.Equal(t, 24, mEnd)

	// Single episode with Part 2 is NOT a batch and extracts mapped TVMaze S2E21
	singleTitle := "[Erai-raws] Yozakura-san Chi no Daisakusen 2nd Season Part 2 - 09 [720p DSNP WEB-DL AVC AAC][MultiSub][1C353429]"
	isBatch, _, _, _ = IsBatchRelease(singleTitle)
	assert.False(t, isBatch)

	found, fs, fe := ExtractSingleEpisode(singleTitle, "anime")
	assert.True(t, found)
	assert.Equal(t, 2, fs)
	assert.Equal(t, 9, fe)

	found, fs, fe = ExtractSingleEpisodeWithMappings(singleTitle, "anime", mappings)
	assert.True(t, found)
	assert.Equal(t, 2, fs)
	assert.Equal(t, 21, fe)

	// Nested batch folder hints inherit both Season and Part
	assert.True(t, MatchBatchFileToEpisodeWithMappings("Yozakura 2nd Season Part 2/[Erai-raws] Yozakura - 09 [1080p].mkv", 2, 21, "anime", mappings))
	assert.False(t, MatchBatchFileToEpisodeWithMappings("Yozakura 2nd Season Part 2/[Erai-raws] Yozakura - 09 [1080p].mkv", 2, 9, "anime", mappings))
	assert.True(t, MatchBatchFileToEpisodeWithMappings("Season 2/Part 2/Episode 09.mkv", 2, 21, "anime", mappings))
	assert.False(t, MatchBatchFileToEpisodeWithMappings("Season 2/Show - 05.mkv", 1, 5, "anime", nil))
}

func TestValidateSeasonMappings(t *testing.T) {
	// Valid non-overlapping
	require.NoError(t, ValidateSeasonMappings([]SeasonMapping{
		{TVMazeSeason: 2, StartEpisode: 13, EndEpisode: 24, ReleaseSeason: 2, ReleasePart: 2, ReleaseStartEpisode: 1},
		{TVMazeSeason: 2, StartEpisode: 25, EndEpisode: 0, ReleaseSeason: 2, ReleasePart: 3, ReleaseStartEpisode: 1, SearchPattern: "{alias} {season:ord} Season Part {part} - {episode:00}"},
	}))

	// Invalid TVMazeSeason
	assert.Error(t, ValidateSeasonMappings([]SeasonMapping{{TVMazeSeason: 0}}))

	// EndEpisode < StartEpisode
	assert.Error(t, ValidateSeasonMappings([]SeasonMapping{{TVMazeSeason: 2, StartEpisode: 13, EndEpisode: 10}}))

	// Invalid placeholder in search pattern
	assert.Error(t, ValidateSeasonMappings([]SeasonMapping{{TVMazeSeason: 2, SearchPattern: "{alias} {bogus}"}}))

	// Overlapping TVMaze ranges
	assert.Error(t, ValidateSeasonMappings([]SeasonMapping{
		{TVMazeSeason: 2, StartEpisode: 13, EndEpisode: 24, ReleasePart: 2, ReleaseStartEpisode: 1},
		{TVMazeSeason: 2, StartEpisode: 20, EndEpisode: 30, ReleasePart: 3, ReleaseStartEpisode: 1},
	}))

	// Conflicting target release ranges
	assert.Error(t, ValidateSeasonMappings([]SeasonMapping{
		{TVMazeSeason: 2, StartEpisode: 1, EndEpisode: 12, ReleaseSeason: 1, ReleasePart: 2, ReleaseStartEpisode: 1},
		{TVMazeSeason: 3, StartEpisode: 1, EndEpisode: 12, ReleaseSeason: 1, ReleasePart: 2, ReleaseStartEpisode: 5},
	}))
}

func TestPlaceholders_OrdinalAndPart(t *testing.T) {
	ctx := Context{
		Show:    "yozakura-san chi no daisakusen",
		Aliases: []string{"yozakura"},
		Season:  2,
		Part:    2,
		Episode: 9,
	}

	q, err := ExpandQuery("{alias} {season:ord} Season Part {part} - {episode:00}", ctx, "Yozakura-san Chi no Daisakusen")
	require.NoError(t, err)
	assert.Equal(t, "Yozakura-san Chi no Daisakusen 2nd Season Part 2 - 09", q)

	q, err = ExpandQuery("{alias} {season:ord} Season {part:ord} Cour - {episode:00}", ctx, "Show")
	require.NoError(t, err)
	assert.Equal(t, "Show 2nd Season 2nd Cour - 09", q)

	re, err := Compile("{alias} {season:ord} Season Part {part:00}", ctx)
	require.NoError(t, err)
	assert.True(t, re.MatchString("yozakura 2nd Season Part 02"))

	// Ordinal edge cases: 1st, 2nd, 3rd, 4th, 11th, 12th, 13th, 21st, 22nd, 23rd
	assert.Equal(t, "1st", formatOrdinal(1))
	assert.Equal(t, "2nd", formatOrdinal(2))
	assert.Equal(t, "3rd", formatOrdinal(3))
	assert.Equal(t, "4th", formatOrdinal(4))
	assert.Equal(t, "11th", formatOrdinal(11))
	assert.Equal(t, "12th", formatOrdinal(12))
	assert.Equal(t, "13th", formatOrdinal(13))
	assert.Equal(t, "21st", formatOrdinal(21))
	assert.Equal(t, "22nd", formatOrdinal(22))
	assert.Equal(t, "23rd", formatOrdinal(23))

	// {part} returns ErrPartNotSet when Part == 0
	noPartCtx := ctx
	noPartCtx.Part = 0
	_, err = ExpandQuery("{alias} Part {part} - {episode:00}", noPartCtx, "Show")
	assert.ErrorIs(t, err, ErrPartNotSet)
}
