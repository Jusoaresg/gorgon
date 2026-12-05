package service

import (
	"testing"

	"github.com/jusoaresg/gorgon/external/prowlarr/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPrepareSearchResponseForDownload(t *testing.T) {
	t.Run("prefers DownloadUrl and normalizes hash", func(t *testing.T) {
		resp := schema.SearchResponse{
			DownloadUrl: "http://prowlarr/download/1",
			Guid:        "https://indexer/details/1",
			InfoHash:    "  AABBCCDD  ",
		}
		torrentURL, err := prepareSearchResponseForDownload(&resp)
		require.NoError(t, err)
		assert.Equal(t, "http://prowlarr/download/1", torrentURL)
		assert.Equal(t, "aabbccdd", resp.InfoHash)
	})

	t.Run("extracts hash from MagnetUrl when InfoHash is empty", func(t *testing.T) {
		resp := schema.SearchResponse{
			MagnetUrl: "magnet:?xt=urn:btih:0123456789ABCDEF0123456789ABCDEF01234567&dn=Episode",
		}
		torrentURL, err := prepareSearchResponseForDownload(&resp)
		require.NoError(t, err)
		assert.Equal(t, resp.MagnetUrl, torrentURL)
		assert.Equal(t, "0123456789abcdef0123456789abcdef01234567", resp.InfoHash)
	})

	t.Run("fails when no download URL is present", func(t *testing.T) {
		resp := schema.SearchResponse{InfoHash: "aabbccdd"}
		_, err := prepareSearchResponseForDownload(&resp)
		require.Error(t, err)
	})

	t.Run("fails when no info hash can be resolved", func(t *testing.T) {
		resp := schema.SearchResponse{DownloadUrl: "http://prowlarr/download/1"}
		_, err := prepareSearchResponseForDownload(&resp)
		require.Error(t, err)
	})
}
