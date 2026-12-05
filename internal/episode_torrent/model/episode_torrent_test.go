package model

import (
	"testing"

	prowlarrSchema "github.com/jusoaresg/gorgon/external/prowlarr/schema"
	qbittorrentSchema "github.com/jusoaresg/gorgon/external/qbittorrent/schema"
	"github.com/stretchr/testify/assert"
)

func TestFromSearchResponse_NormalizesHash(t *testing.T) {
	et := FromSearchResponse(42, prowlarrSchema.SearchResponse{
		InfoHash: "  ABCDEF123456  ",
		Title:    "Episode 1",
	}, 10)
	assert.Equal(t, "abcdef123456", et.Hash)

	etFromMagnet := FromSearchResponse(42, prowlarrSchema.SearchResponse{
		MagnetUrl: "magnet:?xt=urn:btih:0123456789ABCDEF0123456789ABCDEF01234567",
	})
	assert.Equal(t, "0123456789abcdef0123456789abcdef01234567", etFromMagnet.Hash)
}

func TestFromAddTorrentRequest_NormalizesHash(t *testing.T) {
	et := FromAddTorrentRequest(42, qbittorrentSchema.AddEpisodeTorrentRequest{
		InfoHash: "  DEADbeef  ",
		Title:    "Episode 1",
	})
	assert.Equal(t, "deadbeef", et.Hash)
}
