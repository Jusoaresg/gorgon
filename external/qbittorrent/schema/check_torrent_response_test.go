package schema

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckTorrentResponse_JSONTags(t *testing.T) {
	raw := `{
		"name": "Show.S01E01.1080p.mkv",
		"progress": 1.0,
		"state": "uploading",
		"completion_on": 1700000123,
		"content_path": "/downloads/Show.S01E01.1080p.mkv",
		"save_path": "/downloads",
		"hash": "abcdef123456"
	}`

	var resp CheckTorrentResponse
	require.NoError(t, json.Unmarshal([]byte(raw), &resp))

	assert.Equal(t, 1700000123, resp.CompletedOn)
	assert.Equal(t, "/downloads/Show.S01E01.1080p.mkv", resp.ContentPath)
	assert.Equal(t, "/downloads", resp.SavePath)
	assert.Equal(t, float32(1.0), resp.Progress)
	assert.Equal(t, "uploading", resp.State)
}
