package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/internal/history"
	"github.com/jusoaresg/gorgon/views"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jusoaresg/gorgon/testutils"
)

func setupHistoryTestEcho(t *testing.T) (*echo.Echo, *history.Dependencies) {
	t.Helper()
	db := testutils.GetTestDB()
	t.Cleanup(func() { _ = db.Close() })

	deps := history.NewDependencies(db, nil)
	e := echo.New()
	e.Renderer = views.NewTemplate()
	RegisterHistoryRoutes(e, deps)
	return e, deps
}

func TestHistoryRoute_RendersPageAndBadges(t *testing.T) {
	e, deps := setupHistoryTestEcho(t)

	now := time.Now()
	deps.Service.SetNowFunc(func() time.Time { return now.Add(-10 * time.Minute) })
	_, err := deps.Service.RecordUpgraded(7, 70, "Severance", 2, 1, "Severance.S02E01.720p", "Severance.S02E01.2160p", "abcdef1234567890abcdef1234567890abcdef12", "Nyaa", "hardlink", 100, 220)
	require.NoError(t, err)

	deps.Service.SetNowFunc(func() time.Time { return now.Add(-5 * time.Minute) })
	_, err = deps.Service.RecordImportFailed(8, 80, "Dandadan", 1, 5, "[SubsPlease] Dandadan - 05", "9876543210abcdef9876543210abcdef98765432", "Nyaa", "file name too long")
	require.NoError(t, err)
	deps.Service.SetNowFunc(func() time.Time { return now.Add(-4 * time.Minute) })
	_, err = deps.Service.RecordImportFailed(8, 80, "Dandadan", 1, 5, "[SubsPlease] Dandadan - 05", "9876543210abcdef9876543210abcdef98765432", "Nyaa", "file name too long")
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodGet, "/history", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "<h1>History</h1>")
	assert.Contains(t, body, `href="/show/7"`)
	assert.Contains(t, body, `href="/show/8"`)
	assert.Contains(t, body, "Severance")
	assert.Contains(t, body, "Dandadan")
	assert.Contains(t, body, "S02E01")
	assert.Contains(t, body, "S01E05")
	assert.Contains(t, body, "abcdef12")
	assert.Contains(t, body, "copyTorrentHash")
	assert.Contains(t, body, "file name too long")
	assert.Contains(t, body, "×2")
	assert.Contains(t, body, "Score: 100 → 220")
	assert.Equal(t, 1, strings.Count(body, `id="history-total-pill"`), "total pill should only appear once in the page header")
}

func TestHistoryItemsHTMX_FilterAndPagination(t *testing.T) {
	e, deps := setupHistoryTestEcho(t)

	_, err := deps.Service.RecordSnatched(1, 10, "Show Alpha", 1, 1, "Alpha.S01E01", "hash1111", "Nyaa", 50, false)
	require.NoError(t, err)
	_, err = deps.Service.RecordImportFailed(2, 20, "Show Beta", 1, 2, "Beta.S01E02", "hash2222", "Nyaa", "no importable media files")
	require.NoError(t, err)
	_, err = deps.Service.RecordImported(1, 11, "Show Alpha", 1, 2, "Alpha.S01E02", "hash3333", "Nyaa", "symlink", 60)
	require.NoError(t, err)

	// Filter by event_type=import_failed
	req := httptest.NewRequest(http.MethodGet, "/front/history/items?event_type=import_failed", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "/history?event_type=import_failed", rec.Header().Get("HX-Replace-Url"))
	body := rec.Body.String()
	assert.Contains(t, body, "Show Beta")
	assert.Contains(t, body, "no importable media files")
	assert.NotContains(t, body, "Show Alpha")
	assert.Contains(t, body, `hx-swap-oob="true"`)

	// Pagination with limit=1 and append=1
	reqPage1 := httptest.NewRequest(http.MethodGet, "/front/history/items?limit=1&offset=0", nil)
	recPage1 := httptest.NewRecorder()
	e.ServeHTTP(recPage1, reqPage1)
	require.Equal(t, http.StatusOK, recPage1.Code)
	assert.Contains(t, recPage1.Body.String(), "Load More")
	assert.Contains(t, recPage1.Body.String(), "offset=1")

	reqPage3 := httptest.NewRequest(http.MethodGet, "/front/history/items?limit=1&offset=2&append=1", nil)
	recPage3 := httptest.NewRecorder()
	e.ServeHTTP(recPage3, reqPage3)
	require.Equal(t, http.StatusOK, recPage3.Code)
	assert.NotContains(t, recPage3.Body.String(), "Load More")
	assert.Contains(t, recPage3.Body.String(), "Alpha.S01E01")
}
