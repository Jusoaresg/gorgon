package views

import (
	"bytes"
	"testing"

	seasonModel "github.com/jusoaresg/gorgon/internal/season/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Only the season modal asks to keep downloads. In the episode modal, Wanted
// means discard and search again.
func TestTrackingModals_KeepExistingFlag(t *testing.T) {
	tmpl := NewTemplate()

	var season bytes.Buffer
	require.NoError(t, tmpl.Render(&season, "season-tracking-modal", map[string]any{
		"Season":     seasonModel.Season{Number: 1},
		"EpisodeIds": []int{4, 5},
	}, nil))
	assert.Contains(t, season.String(), `{"episode_ids": [4,5], "keep_existing": true}`)

	var episode bytes.Buffer
	require.NoError(t, tmpl.Render(&episode, "episode-tracking-modal", map[string]any{
		"ID": 4, "Name": "Pilot", "Season": 1, "Number": 1, "Tracking": "downloaded",
	}, nil))
	assert.NotContains(t, episode.String(), "keep_existing")
}
