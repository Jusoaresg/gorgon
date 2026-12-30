package views

import (
	"bytes"
	"testing"

	"github.com/jusoaresg/gorgon/external/prowlarr/schema"
	"github.com/jusoaresg/gorgon/internal/episode/service"
	"github.com/jusoaresg/gorgon/internal/filter"
	seasonModel "github.com/jusoaresg/gorgon/internal/season/model"
	showModel "github.com/jusoaresg/gorgon/internal/show/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderBatchSeasons(t *testing.T) {
	tmpl := NewTemplate()
	render := func(name string, data any) string {
		var buf bytes.Buffer
		require.NoError(t, tmpl.templates.ExecuteTemplate(&buf, name, data))
		return buf.String()
	}

	var results []service.EvaluatedResult
	for _, title := range []string{"Show S01-S03 1080p", "Show Complete Series"} {
		results = append(results, service.EvaluateResponse(
			schema.SearchResponse{Title: title, Filename: title}, nil, filter.Context{Show: "Show", Season: 1, Episode: 1}))
	}
	out := render("search-alias-results", map[string]any{
		"Alias": "Show", "Results": results, "EpisodeID": 1, "TopScore": 0, "MatchCount": 0,
	})
	assert.Contains(t, out, "BATCH (S01-S03)")
	assert.Contains(t, out, `data-batch-seasons="1,2,3"`)
	assert.Contains(t, out, "BATCH (All seasons)")
	assert.Contains(t, out, `data-batch-all-seasons="true"`)

	out = render("interactive-search-modal", map[string]any{
		"EpisodeID": 1, "EpisodeName": "Pilot", "Season": 2, "Number": 1, "AutoSearch": false, "Seasons": []int{0, 1, 2},
	})
	assert.Contains(t, out, `data-show-seasons="0,1,2"`)
	assert.Contains(t, out, `data-episode-season="2"`)
	assert.Contains(t, out, "createSeasonPicker = function")

	out = render("add-magnet-modal", map[string]any{
		"Show": showModel.Show{ID: 1, Name: "Show"}, "Seasons": []seasonModel.Season{{Number: 1}, {Number: 2}},
		"EpisodesJSON": "[]", "ShowType": "standard",
	})
	assert.Contains(t, out, `id="magnet-batch-seasons"`)
	assert.Contains(t, out, "createSeasonPicker = function")
}
