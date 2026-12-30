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

// Nothing is picked when the modal opens on a season or on a downloaded episode,
// so Save must wait for a choice.
func TestTrackingModals_SaveWaitsForAChoice(t *testing.T) {
	tmpl := NewTemplate()
	render := func(name string, data map[string]any) string {
		var out bytes.Buffer
		require.NoError(t, tmpl.Render(&out, name, data, nil))
		return out.String()
	}
	episode := func(tracking string) string {
		return render("episode-tracking-modal", map[string]any{"ID": 4, "Name": "Pilot", "Season": 1, "Number": 1, "Tracking": tracking})
	}
	const waiting = `id="tracking-save" disabled`
	const release = `onchange="document.getElementById('tracking-save').disabled = false"`

	season := render("season-tracking-modal", map[string]any{"Season": seasonModel.Season{Number: 1}, "EpisodeIds": []int{4}})
	assert.Contains(t, season, waiting)
	assert.Contains(t, season, release)
	assert.Contains(t, episode("downloaded"), release)
	assert.Contains(t, episode("downloaded"), waiting)
	assert.Contains(t, episode("snatched"), waiting)
	assert.NotContains(t, episode("wanted"), waiting)
	assert.NotContains(t, episode("skipped"), waiting)
}
