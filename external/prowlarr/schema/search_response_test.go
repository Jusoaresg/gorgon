package schema

import (
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchResponse_TorrentURL(t *testing.T) {
	t.Run("prefers DownloadUrl over MagnetUrl and Guid", func(t *testing.T) {
		r := SearchResponse{
			DownloadUrl: "  http://prowlarr/download/123  ",
			MagnetUrl:   "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567",
			Guid:        "https://indexer.example/details/123",
		}
		assert.Equal(t, "http://prowlarr/download/123", r.TorrentURL())
	})

	t.Run("falls back to MagnetUrl when DownloadUrl is empty", func(t *testing.T) {
		r := SearchResponse{
			DownloadUrl: "   ",
			MagnetUrl:   "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567",
			Guid:        "https://indexer.example/details/123",
		}
		assert.Equal(t, "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567", r.TorrentURL())
	})

	t.Run("falls back to Guid when DownloadUrl and MagnetUrl are empty", func(t *testing.T) {
		r := SearchResponse{
			Guid: "https://indexer.example/torrent/123.torrent",
		}
		assert.Equal(t, "https://indexer.example/torrent/123.torrent", r.TorrentURL())
	})

	t.Run("unmarshals downloadUrl from JSON", func(t *testing.T) {
		var r SearchResponse
		require.NoError(t, json.Unmarshal([]byte(`{"downloadUrl":"http://prowlarr/1.torrent","guid":"http://site/1"}`), &r))
		assert.Equal(t, "http://prowlarr/1.torrent", r.DownloadUrl)
		assert.Equal(t, "http://prowlarr/1.torrent", r.TorrentURL())
	})
}

func TestSearchResponse_ResolvedInfoHash(t *testing.T) {
	t.Run("normalizes explicit InfoHash to lowercase", func(t *testing.T) {
		r := SearchResponse{InfoHash: "  ABCDEF0123456789ABCDEF0123456789ABCDEF01  "}
		assert.Equal(t, "abcdef0123456789abcdef0123456789abcdef01", r.ResolvedInfoHash())
	})

	t.Run("extracts 40-char hex hash from MagnetUrl", func(t *testing.T) {
		r := SearchResponse{
			MagnetUrl: "magnet:?xt=urn:btih:ABCDEF0123456789ABCDEF0123456789ABCDEF01&dn=Test",
		}
		assert.Equal(t, "abcdef0123456789abcdef0123456789abcdef01", r.ResolvedInfoHash())
	})

	t.Run("extracts 32-char base32 hash from MagnetUrl", func(t *testing.T) {
		rawBytes, err := hex.DecodeString("0123456789abcdef0123456789abcdef01234567")
		require.NoError(t, err)
		b32 := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(rawBytes)
		require.Len(t, b32, 32)

		r := SearchResponse{
			MagnetUrl: "magnet:?xt=urn:btih:" + b32 + "&dn=Test",
		}
		assert.Equal(t, "0123456789abcdef0123456789abcdef01234567", r.ResolvedInfoHash())
	})

	t.Run("returns empty when no hash is available", func(t *testing.T) {
		r := SearchResponse{Guid: "https://indexer.example/details/123"}
		assert.Empty(t, r.ResolvedInfoHash())
	})
}
