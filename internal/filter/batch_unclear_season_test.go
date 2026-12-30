package filter

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestUnclearSeasonFiles(t *testing.T) {
	oneSeason := []PackEpisode{{1, 5}, {1, 6}, {1, 7}}
	twoSeasons := append([]PackEpisode{{2, 5}, {2, 6}}, oneSeason...)

	cases := map[string]struct {
		title    string
		episodes []PackEpisode
		mappings []SeasonMapping
		clear    []string
		unclear  []string
	}{
		"only files that say their season": {
			title:    "Show Complete Series",
			episodes: twoSeasons,
			clear: []string{
				"Show/Season 1/Show - 05.mkv", "Show/S02/05.mkv", "Show/Season Two/Show - 06.mkv",
				"Show/Show 2/Show S02E05.mkv", "Show/Show Season Two - 05.mkv", `Show\Season 2\Show - 05.ass`,
			},
			unclear: []string{
				"Show/Show 2/Show - 05.mkv", "Show/Show 2 WEB-DL/Show - 07.mkv", "Show/Arc II/Show - 05.mkv",
				"Show/Show/Show - 05.mkv", "Show/Show - 05.mkv", `Show\Show 2\Show - 05.ass`,
			},
		},
		"the title counts when only one season was chosen": {
			title: "Show S01-S03", episodes: oneSeason,
			unclear: []string{"Show/Show 2/Show - 05.mkv"},
		},
		"the files count when only one season was chosen": {
			title: "Show [Batch]", episodes: oneSeason,
			clear:   []string{"Show/S02/06.mkv"},
			unclear: []string{"Show/Show 2/Show - 05.mkv"},
		},
		"one season needs no season in the files": {
			title: "Show [Batch]", episodes: append([]PackEpisode{{0, 1}}, oneSeason...),
			clear: []string{"Show/Show - 05.mkv", "Show 2/Show - 06.mkv", "Show/Specials/Show S00E01.mkv"},
		},
		"extras do not make it a pack of several seasons": {
			title: "Show [Batch]", episodes: oneSeason,
			clear: []string{"Show/Show - 05.mkv", "Show/Extras/Show S02 Trailer.mkv"},
		},
		"two TVMaze seasons that the release calls one": {
			title: "Show [Batch]", episodes: twoSeasons,
			mappings: []SeasonMapping{{TVMazeSeason: 2, StartEpisode: 1, EndEpisode: 12, ReleaseSeason: 1, ReleaseStartEpisode: 13}},
			clear:    []string{"Show/Show - 05.mkv", "Show/Show - 17.mkv"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := UnclearSeasonFiles(append(append([]string{}, tc.clear...), tc.unclear...), nil, tc.title, tc.episodes, tc.mappings)
			var names []string
			for file := range got {
				names = append(names, file)
			}
			assert.ElementsMatch(t, tc.unclear, names)
		})
	}
}

// The Downloads page only knows the videos, so a lone subtitle must not change the answer.
func TestUnclearSeasonFiles_SubtitlesDoNotDecide(t *testing.T) {
	videos, one := []string{"Show/Show - 05.mkv"}, []PackEpisode{{1, 5}}
	assert.Empty(t, UnclearSeasonFiles(videos, []string{"Show/Show S02E05.ass"}, "Show [Batch]", one, nil))

	unclear := UnclearSeasonFiles(videos, []string{"Subs/Show - 05.ass", "Subs/Show S02E05.ass"}, "Show S01-S02", one, nil)
	assert.Equal(t, map[string]bool{"Show/Show - 05.mkv": true, "Subs/Show - 05.ass": true}, unclear)
}
