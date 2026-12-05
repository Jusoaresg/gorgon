package utils

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseMagnetLink(t *testing.T) {
	t.Run("valid 40-char hex hash with display name", func(t *testing.T) {
		magnet := "magnet:?xt=urn:btih:AABBCCDDEEFF00112233445566778899AABBCCDD&dn=Show.S01E05.1080p.WEB-DL"
		hash, dn, err := ParseMagnetLink(magnet)
		require.NoError(t, err)
		assert.Equal(t, "aabbccddeeff00112233445566778899aabbccdd", hash)
		assert.Equal(t, "Show.S01E05.1080p.WEB-DL", dn)
	})

	t.Run("valid 32-char base32 hash", func(t *testing.T) {
		// 20 zero bytes in base32 is 32 'A's -> 40 '0's in hex
		magnet := "magnet:?xt=urn:btih:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&dn=%5BGroup%5D%20Anime%2001-12%20%5BBatch%5D"
		hash, dn, err := ParseMagnetLink(magnet)
		require.NoError(t, err)
		assert.Equal(t, "0000000000000000000000000000000000000000", hash)
		assert.Equal(t, "[Group] Anime 01-12 [Batch]", dn)
	})

	t.Run("missing display name is still valid", func(t *testing.T) {
		magnet := "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"
		hash, dn, err := ParseMagnetLink(magnet)
		require.NoError(t, err)
		assert.Equal(t, "0123456789abcdef0123456789abcdef01234567", hash)
		assert.Empty(t, dn)
	})

	t.Run("invalid scheme returns error", func(t *testing.T) {
		_, _, err := ParseMagnetLink("https://example.com/file.torrent")
		assert.ErrorIs(t, err, ErrInvalidMagnetURL)
	})

	t.Run("missing btih returns error", func(t *testing.T) {
		_, _, err := ParseMagnetLink("magnet:?dn=NoHashHere")
		assert.ErrorIs(t, err, ErrMissingInfoHash)
	})
}
