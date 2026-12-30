package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/external/prowlarr/schema"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	episodeService "github.com/jusoaresg/gorgon/internal/episode/service"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/pkg/concurrency"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type spyDownloader struct {
	downloadCalled        bool
	downloadTorrentCalled bool
	downloadBatchCalled   bool
	batchEpisodes         []episodeModel.Episode
	upgradeCalled         bool
	upgradeInfo           []episodeService.UpgradeInfo
	lastResponse          schema.SearchResponse
	err                   error
}

func (s *spyDownloader) DownloadEpisode(ep episodeModel.Episode, response schema.SearchResponse, score ...int) error {
	s.downloadCalled = true
	s.lastResponse = response
	return s.err
}

func (s *spyDownloader) DownloadEpisodeTorrent(ep episodeModel.Episode, response schema.SearchResponse, score ...int) error {
	s.downloadTorrentCalled = true
	s.lastResponse = response
	return s.err
}

func (s *spyDownloader) DownloadBatchTorrent(episodes []episodeModel.Episode, response schema.SearchResponse, score int, isManual bool) error {
	s.downloadBatchCalled = true
	s.batchEpisodes = episodes
	s.lastResponse = response
	return s.err
}

func (s *spyDownloader) UpgradeEpisode(ep episodeModel.Episode, response schema.SearchResponse, newScore int, upgrade ...episodeService.UpgradeInfo) error {
	s.upgradeCalled = true
	s.lastResponse = response
	s.upgradeInfo = upgrade
	return s.err
}

func setupManualDownloadHandler(t *testing.T, tracking string, existingHash string) (*Handler, *spyDownloader, int64) {
	t.Helper()
	db := testutils.GetTestDB()

	showRepo := showRepository.NewShowRepository(db)
	seasonRepo := seasonRepository.NewSeasonRepository(db)
	epRepo := episodeRepository.NewEpisodeRepository(db)
	epTorrentRepo := episodeTorrentRepository.NewEpisodeTorrentRepository(db)

	showID, err := showRepo.Create(testutils.MakeFakeShow())
	require.NoError(t, err)

	season := testutils.MakeFakeSeason()
	season.ShowID = showID
	seasonID, err := seasonRepo.Create(season)
	require.NoError(t, err)

	ep := testutils.MakeFakeEpisode()
	ep.ShowID = showID
	ep.SeasonID = seasonID
	ep.Tracking = tracking
	epID, err := epRepo.Create(ep)
	require.NoError(t, err)

	if existingHash != "" {
		_, err := epTorrentRepo.Upsert(episodeTorrentModel.EpisodeTorrent{
			EpisodeId: epID,
			Hash:      existingHash,
			Title:     "Old.Release.720p",
			Indexer:   "OldIndexer",
			Score:     20,
		})
		require.NoError(t, err)
	}

	spy := &spyDownloader{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	searchSvc := episodeService.NewEpisodeSearchService(db, logger, nil, spy, epRepo, showRepo)

	h := &Handler{
		ShowRepo:           showRepo,
		EpisodeRepo:        epRepo,
		EpisodeTorrentRepo: epTorrentRepo,
		EpisodeSearchSvc:   searchSvc,
		DB:                 db,
	}
	return h, spy, epID
}

func TestDownloadEpisodeTorrent_DownloadedEpisodeTriggersManualUpgrade(t *testing.T) {
	h, spy, epID := setupManualDownloadHandler(t, episodeModel.TrackingDownloaded, "oldhash123")

	e := echo.New()
	body, _ := json.Marshal(map[string]string{
		"guid":     "magnet:?xt=urn:btih:newhash456",
		"infoHash": "newhash456",
		"title":    "New.Release.1080p",
		"indexer":  "NewIndexer",
	})
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/front/episode/%d/download", epID), bytes.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues(fmt.Sprintf("%d", epID))

	err := h.DownloadEpisodeTorrent(c)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.True(t, spy.upgradeCalled, "expected UpgradeEpisode to be called for already-downloaded episode")
	assert.False(t, spy.downloadTorrentCalled)
	require.Len(t, spy.upgradeInfo, 1)
	assert.True(t, spy.upgradeInfo[0].IsManual)
	assert.Equal(t, 20, spy.upgradeInfo[0].OldScore)
	assert.Equal(t, "Old.Release.720p", spy.upgradeInfo[0].OldReleaseName)
	assert.Contains(t, rec.Body.String(), "Upgrade started")
}

func TestDownloadEpisodeTorrent_DownloadedEpisodeRejectsSameHash(t *testing.T) {
	h, spy, epID := setupManualDownloadHandler(t, episodeModel.TrackingDownloaded, "SAMEHASH123")

	e := echo.New()
	body, _ := json.Marshal(map[string]string{
		"guid":     "magnet:?xt=urn:btih:samehash123",
		"infoHash": "samehash123",
		"title":    "Old.Release.720p",
		"indexer":  "OldIndexer",
	})
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/front/episode/%d/download", epID), bytes.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues(fmt.Sprintf("%d", epID))

	err := h.DownloadEpisodeTorrent(c)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.False(t, spy.upgradeCalled)
	assert.False(t, spy.downloadTorrentCalled)
	assert.Contains(t, rec.Body.String(), "already downloaded")
}

func TestDownloadEpisodeTorrent_WantedEpisodeTriggersManualDownload(t *testing.T) {
	h, spy, epID := setupManualDownloadHandler(t, episodeModel.TrackingWanted, "")

	e := echo.New()
	body, _ := json.Marshal(map[string]string{
		"guid":     "magnet:?xt=urn:btih:freshhash789",
		"infoHash": "freshhash789",
		"title":    "Fresh.Release.1080p",
		"indexer":  "TestIndexer",
	})
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/front/episode/%d/download", epID), bytes.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues(fmt.Sprintf("%d", epID))

	err := h.DownloadEpisodeTorrent(c)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.True(t, spy.downloadTorrentCalled)
	assert.False(t, spy.upgradeCalled)
	assert.Contains(t, rec.Body.String(), "Download started")
}

func TestDownloadEpisodeTorrent_WaitsForAutomaticSearch(t *testing.T) {
	h, spy, epID := setupManualDownloadHandler(t, episodeModel.TrackingWanted, "")
	unlock := concurrency.LockEpisode(epID)

	done := make(chan error, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader([]byte(`{"guid":"magnet:?xt=urn:btih:picked","infoHash":"picked","title":"My pick"}`)))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		c := echo.New().NewContext(req, httptest.NewRecorder())
		c.SetParamNames("id")
		c.SetParamValues(fmt.Sprint(epID))
		done <- h.DownloadEpisodeTorrent(c)
	}()
	select {
	case <-done:
		t.Fatal("pick was handled while the automatic search held the episode")
	case <-time.After(100 * time.Millisecond):
	}

	ep, err := h.EpisodeRepo.GetByID(epID)
	require.NoError(t, err)
	require.NoError(t, episodeService.SnatchEpisode(&ep, schema.SearchResponse{Title: "Auto", InfoHash: "auto"}, 50))
	unlock()

	require.NoError(t, <-done)
	assert.True(t, spy.upgradeCalled, "the pick must replace what the search just added")
	assert.False(t, spy.downloadTorrentCalled)
	require.Len(t, spy.upgradeInfo, 1)
	assert.Equal(t, "Auto", spy.upgradeInfo[0].OldReleaseName)
}

func TestDownloadEpisodeTorrent_BlacklistChangesOnlyOnSuccess(t *testing.T) {
	for name, tc := range map[string]struct{ tracking, hash, extra string }{
		"download": {episodeModel.TrackingWanted, "", ""},
		"upgrade":  {episodeModel.TrackingDownloaded, "old", ""},
		"batch":    {episodeModel.TrackingWanted, "", `,"asBatch":true,"batchSeason":1`},
	} {
		t.Run(name, func(t *testing.T) {
			h, spy, epID := setupManualDownloadHandler(t, tc.tracking, tc.hash)
			ep, err := h.EpisodeRepo.GetByID(epID)
			require.NoError(t, err)
			ep.Season = 1
			require.NoError(t, h.EpisodeRepo.Update(ep))
			h.DB.MustExec(`INSERT INTO release_blacklist (show_id, info_hash, release_title, created_at) VALUES (?, 'picked', 'My pick', 1)`, ep.ShowID)

			for _, step := range []struct {
				err  error
				code int
				left int
			}{{errors.New("client offline"), http.StatusInternalServerError, 1}, {nil, http.StatusOK, 0}} {
				spy.err = step.err
				req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader([]byte(`{"guid":"g","infoHash":"picked","title":"My pick"`+tc.extra+`}`)))
				req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
				rec := httptest.NewRecorder()
				c := echo.New().NewContext(req, rec)
				c.SetParamNames("id")
				c.SetParamValues(fmt.Sprint(epID))
				require.NoError(t, h.DownloadEpisodeTorrent(c))
				require.Equal(t, step.code, rec.Code, rec.Body.String())
				var left int
				require.NoError(t, h.DB.Get(&left, "SELECT COUNT(*) FROM release_blacklist"))
				assert.Equal(t, step.left, left)
			}
		})
	}
}
