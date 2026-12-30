package service

import (
	"testing"

	"github.com/jusoaresg/gorgon/external/qbittorrent/schema"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	"github.com/stretchr/testify/assert"
)

func TestEnrichBatchProgress_IgnoresFilesWithUnclearSeason(t *testing.T) {
	info := &EpisodeInfo{IsBatch: true, Title: "Show", BatchEpisodes: []BatchEpisodeStatus{
		{EpisodeID: 1, Season: 1, Number: 5}, {EpisodeID: 2, Season: 2, Number: 5},
	}}
	items := []DownloadItem{{Torrent: schema.CheckTorrentResponse{Hash: "pack"}, Episode: info}}

	(&DownloadsService{}).EnrichBatchProgress(items, func(string) ([]epContentModel.EpisodeContent, error) {
		return []epContentModel.EpisodeContent{
			{Name: "Show/Show 2/Show - 05.mkv", Size: 9_000, Progress: 1},
			{Name: "Show/Show/Show - 05.mkv", Size: 1_000, Progress: 0.25},
		}, nil
	})

	assert.InDelta(t, 0.25, info.BatchEpisodes[0].Progress, 0.001)
	assert.Zero(t, info.BatchEpisodes[1].Progress)
}
