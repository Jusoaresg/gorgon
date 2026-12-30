package web

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/config"
	configRepository "github.com/jusoaresg/gorgon/internal/config/repository"
	configService "github.com/jusoaresg/gorgon/internal/config/service"
	"github.com/jusoaresg/gorgon/internal/downloads/service"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	"github.com/jusoaresg/gorgon/pkg/concurrency"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestManualImportOrphan_WaitsForAutomaticSearch(t *testing.T) {
	h, epRepo, torrentRepo, showRepo, seasonRepo := setupTestHandler(t)
	_, epID := createEpisodeWithDeps(t, epRepo, showRepo, seasonRepo)
	h.Service = service.NewDownloadsService(h.DB, slog.New(slog.NewTextHandler(io.Discard, nil)))

	var deleted []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test"})
		case "/api/v2/torrents/info":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"hash": "orphan", "name": "Orphan", "progress": 1.0, "state": "stalledUP"}})
		case "/api/v2/torrents/files":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"name": "orphan.mkv", "size": 5, "progress": 1.0}})
		case "/api/v2/torrents/delete":
			deleted = append(deleted, r.FormValue("hashes"))
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	downloads, shows := filepath.Join(dir, "downloads"), filepath.Join(dir, "shows")
	require.NoError(t, os.MkdirAll(downloads, 0755))
	require.NoError(t, os.MkdirAll(shows, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(downloads, "orphan.mkv"), []byte("video"), 0644))
	cfg, err := configService.NewConfigService(configRepository.NewAppConfigRepository(testutils.GetTestDB(), false), slog.Default())
	require.NoError(t, err)
	address, err := url.Parse(srv.URL)
	require.NoError(t, err)
	require.NoError(t, cfg.Save(&schemas.ConfigFile{
		QBittorrentHost: "http://" + address.Hostname(), QBittorrentPort: address.Port(),
		QBittorrentDownloadFolder: downloads, ShowsFolder: shows, LinkMode: "symlink",
	}))
	config.SetConfigService(cfg)
	defer config.SetConfigService(nil)

	// The automatic search holds the episode while it talks to qBittorrent.
	unlock := concurrency.LockEpisode(epID)
	rec := httptest.NewRecorder()
	done := make(chan error, 1)
	go func() {
		form := url.Values{"hash": {"orphan"}, "episode_id": {strconv.FormatInt(epID, 10)}}
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
		done <- h.ManualImportOrphan(echo.New().NewContext(req, rec))
	}()
	select {
	case <-done:
		t.Fatalf("import did not wait: %s", rec.Body.String())
	case <-time.After(200 * time.Millisecond):
	}
	ep, err := epRepo.GetByID(epID)
	require.NoError(t, err)
	ep.Tracking = episodeModel.TrackingSnatched
	require.NoError(t, epRepo.Update(ep))
	_, err = torrentRepo.Upsert(episodeTorrentModel.EpisodeTorrent{EpisodeId: epID, Hash: "auto", Score: 50})
	require.NoError(t, err)
	unlock()

	require.NoError(t, <-done)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	torrent, err := torrentRepo.GetByEpisodeID(epID)
	require.NoError(t, err)
	assert.Equal(t, "orphan", torrent.Hash)
	assert.True(t, torrent.IsManual)
	assert.Equal(t, []string{"auto"}, deleted)
}
