package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/views"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestManualImportOrphan_Validation(t *testing.T) {
	config.InDocker = false
	config.SetConfigService(nil)

	h, epRepo, _, showRepo, seasonRepo := setupTestHandler(t)
	_, epID := createEpisodeWithDeps(t, epRepo, showRepo, seasonRepo)

	t.Run("missing hash", func(t *testing.T) {
		e := echo.New()
		req := httptest.NewRequest(http.MethodPost, "/front/downloads/orphans/import", nil)
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		require.NoError(t, h.ManualImportOrphan(c))
		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Contains(t, rec.Body.String(), "Missing torrent hash")
	})

	t.Run("missing episode_id", func(t *testing.T) {
		e := echo.New()
		form := url.Values{}
		form.Set("hash", "deadbeef")
		req := httptest.NewRequest(http.MethodPost, "/front/downloads/orphans/import", strings.NewReader(form.Encode()))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		require.NoError(t, h.ManualImportOrphan(c))
		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Contains(t, rec.Body.String(), "Please select a valid episode")
	})

	t.Run("episode not found", func(t *testing.T) {
		e := echo.New()
		form := url.Values{}
		form.Set("hash", "deadbeef")
		form.Set("episode_id", "999999")
		req := httptest.NewRequest(http.MethodPost, "/front/downloads/orphans/import", strings.NewReader(form.Encode()))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		require.NoError(t, h.ManualImportOrphan(c))
		assert.Equal(t, http.StatusNotFound, rec.Code)
		assert.Contains(t, rec.Body.String(), "Episode not found")
	})

	t.Run("torrent client unavailable", func(t *testing.T) {
		e := echo.New()
		form := url.Values{}
		form.Set("hash", "deadbeef")
		form.Set("episode_id", strconv.FormatInt(epID, 10))
		req := httptest.NewRequest(http.MethodPost, "/front/downloads/orphans/import", strings.NewReader(form.Encode()))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		require.NoError(t, h.ManualImportOrphan(c))
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.Contains(t, rec.Body.String(), "Torrent client not available")
	})
}

func TestOrphanImportEpisodesHTMX(t *testing.T) {
	h, epRepo, _, showRepo, seasonRepo := setupTestHandler(t)
	showID, epID := createEpisodeWithDeps(t, epRepo, showRepo, seasonRepo)
	ep, err := epRepo.GetByID(epID)
	require.NoError(t, err)
	ep.Season = 1
	ep.Number = 1
	require.NoError(t, epRepo.Update(ep))

	e := echo.New()
	e.Renderer = views.NewTemplate()
	req := httptest.NewRequest(http.MethodGet, "/front/downloads/orphans/episodes?show_id="+strconv.FormatInt(showID, 10)+"&torrent_name=Show.S01E01.1080p", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	require.NoError(t, h.OrphanImportEpisodesHTMX(c))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "S01E01")
	assert.Contains(t, rec.Body.String(), "selected")
}
