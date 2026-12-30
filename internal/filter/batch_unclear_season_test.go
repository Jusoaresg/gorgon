package filter

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPackReleaseSeasons(t *testing.T) {
	twoSeasons := []PackEpisode{{0, 1}, {1, 1}, {1, 2}, {2, 1}}
	assert.Equal(t, []int{1, 2}, PackReleaseSeasons("Show Complete Series", twoSeasons, nil))
	assert.Equal(t, []int{1, 2, 3}, PackReleaseSeasons("Show S01-S03", []PackEpisode{{1, 1}}, nil), "the title counts even if only one season was chosen")
	assert.Equal(t, []int{1}, PackReleaseSeasons("Show S01", []PackEpisode{{0, 1}, {1, 1}}, nil), "specials are not a season of the pack")

	// TVMaze splits in two what the release calls one season.
	split := []SeasonMapping{{TVMazeSeason: 2, StartEpisode: 1, EndEpisode: 12, ReleaseSeason: 1, ReleaseStartEpisode: 13}}
	assert.Equal(t, []int{1}, PackReleaseSeasons("Show", twoSeasons, split))
}

func TestUnclearSeasonFiles(t *testing.T) {
	cases := map[string]struct {
		videos, subtitles, unclear []string
		seasons                    []int
	}{
		"numbered folder is not season 1": {
			videos:    []string{"Show/Show/Show - 05.mkv", "Show/Show 2/Show - 05.mkv", "Show/Show 3 [1080p]/Show - 05.mkv"},
			subtitles: []string{"Show/Show 2/Subs/Show - 05.ass", "Show/Subs/Show - 05.ass"},
			unclear:   []string{"Show/Show 2/Show - 05.mkv", "Show/Show 3 [1080p]/Show - 05.mkv", "Show/Show 2/Subs/Show - 05.ass"},
			seasons:   []int{1, 2, 3},
		},
		"windows paths": {
			videos:  []string{`Show\Show 2\Show - 05.mkv`},
			unclear: []string{`Show\Show 2\Show - 05.mkv`},
			seasons: []int{1, 2},
		},
		"same number in two folders": {
			videos:  []string{"Show/First/Show - 05.mkv", "Show/Second/Show - 05.mkv", "Show/Second/Show - 06.mkv"},
			unclear: []string{"Show/First/Show - 05.mkv", "Show/Second/Show - 05.mkv"},
			seasons: []int{1, 2},
		},
		"extras do not repeat an episode": {
			videos:  []string{"Show/Show - 05.mkv", "Show/Extras/Show - 05.mkv"},
			seasons: []int{1, 2},
		},
		"named seasons are clear": {
			videos:  []string{"Show 2/Season 1/Show - 05.mkv", "Show/S02/05.mkv", "Show/Show 2/Show S02E05.mkv"},
			seasons: []int{1, 2},
		},
		"one flat folder": {
			videos:  []string{"Show/Show - 05.mkv", "Show/Show - 05v2.mkv", "Show/Show - 13.mkv"},
			seasons: []int{1, 2},
		},
		"the number is not a season of the pack": {
			videos:  []string{"Kaiju No. 8/Show - 05.mkv", "Show/Disc 2/Show - 06.mkv"},
			seasons: []int{1, 2},
		},
		"pack with one season": {
			videos:  []string{"Show 2/Show - 05.mkv"},
			seasons: []int{2},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var got []string
			for file := range UnclearSeasonFiles(tc.videos, tc.subtitles, tc.seasons) {
				got = append(got, file)
			}
			assert.ElementsMatch(t, tc.unclear, got)
		})
	}
}
