package web

import (
	"context"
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

	"github.com/jusoaresg/gorgon/internal/logging"
	"github.com/jusoaresg/gorgon/views"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLogsWebActionsAndValidation(t *testing.T) {
	dir := t.TempDir()
	mgr, err := logging.NewManager(logging.ManagerOptions{
		LogsDir:      dir,
		InitialLevel: slog.LevelInfo,
		Stdout:       io.Discard,
		LocationFn:   func() *time.Location { return time.UTC },
	})
	require.NoError(t, err)
	defer mgr.Close()

	e := echo.New()
	e.Renderer = views.NewTemplate()
	RegisterLogsRoutes(e, mgr, dir, func() *time.Location { return time.UTC })

	// 1. Invalid level returns 400 Bad Request
	badForm := url.Values{}
	badForm.Set("level", "NOTALEVEL")
	req := httptest.NewRequest(http.MethodPost, "/logs/level", strings.NewReader(badForm.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// 2. Update runtime log level to DEBUG with 15 min TTL
	form := url.Values{}
	form.Set("level", "DEBUG")
	form.Set("ttl_minutes", "15")
	req = httptest.NewRequest(http.MethodPost, "/logs/level", strings.NewReader(form.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var status logging.LevelStatus
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &status))
	assert.Equal(t, "DEBUG", status.Level)
	assert.Greater(t, status.RemainingSeconds, 0)

	// 3. Switching to WARN with ttl_minutes=60 records effective ttl_minutes=0 in audit
	warnForm := url.Values{}
	warnForm.Set("level", "WARN")
	warnForm.Set("ttl_minutes", "60")
	req = httptest.NewRequest(http.MethodPost, "/logs/level", strings.NewReader(warnForm.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	auditRes, err := mgr.Store.Query(logging.QueryFilter{Component: "logging", Search: "Runtime log level updated"}, time.UTC)
	require.NoError(t, err)
	require.Equal(t, 2, auditRes.TotalEntries)
	assert.Contains(t, auditRes.Entries[0].Context, `"ttl_minutes":0`)

	// Restore INFO for subsequent tests
	mgr.Level.Set(slog.LevelInfo, 0)

	// 4. Full LogsPage + view=log-more cursor partial
	mgr.Logger.With("component", "prowlarr").Info("Export test", slog.String("apikey", "supersecret"))
	mgr.Logger.With("component", "scheduler").Info("Second entry")
	mgr.Store.Flush()

	req = httptest.NewRequest(http.MethodGet, "/logs?pageSize=2", nil)
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "Second entry")
	assert.Contains(t, rec.Body.String(), "logs-load-more")

	all, err := mgr.Store.Query(logging.QueryFilter{PageSize: 10}, time.UTC)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(all.Entries), 3)

	req = httptest.NewRequest(http.MethodGet, "/logs?view=log-more&before_id="+strconv.FormatInt(all.Entries[0].ID, 10)+"&pageSize=2", nil)
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "Export test")

	// 5. Export sanitizes secrets
	req = httptest.NewRequest(http.MethodGet, "/logs/export?format=jsonl", nil)
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "Export test")
	assert.NotContains(t, rec.Body.String(), "supersecret")

	// 6. Clear logs
	req = httptest.NewRequest(http.MethodPost, "/logs/clear", nil)
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	// 7. Cleanup legacy files
	require.NoError(t, os.WriteFile(filepath.Join(dir, "gorgon-2026-01-01.log.gz"), []byte("old"), 0644))
	req = httptest.NewRequest(http.MethodPost, "/logs/legacy-cleanup", nil)
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, 0, logging.LegacyLogFilesStats(dir).Count)
}

func TestStreamLogsDeliveryFilteringAndShutdown(t *testing.T) {
	dir := t.TempDir()
	mgr, err := logging.NewManager(logging.ManagerOptions{
		LogsDir:      dir,
		InitialLevel: slog.LevelInfo,
		Stdout:       io.Discard,
		LocationFn:   func() *time.Location { return time.UTC },
	})
	require.NoError(t, err)
	defer mgr.Close()

	e := echo.New()
	RegisterLogsRoutes(e, mgr, dir, func() *time.Location { return time.UTC })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodGet, "/logs/stream?episode_id=99&search=alpha+beta", nil).WithContext(ctx)
	rec := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		defer close(done)
		e.ServeHTTP(rec, req)
	}()

	// Wait until subscriber is registered
	require.Eventually(t, func() bool {
		return mgr.Broadcaster.SubscriberCount() == 1
	}, time.Second, 10*time.Millisecond)

	// Non-matching episode_id (filtered out)
	mgr.Logger.Info("alpha beta wrong ep", slog.Int64("episode_id", 10))
	// Matching episode_id + multi-token search (passes)
	mgr.Logger.Info("beta matched with alpha", slog.Int64("episode_id", 99))

	// Give SSE loop a moment to write, then close streams (simulating graceful shutdown)
	time.Sleep(40 * time.Millisecond)
	mgr.CloseStreams()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("StreamLogs did not exit promptly when Broadcaster closed")
	}

	body := rec.Body.String()
	assert.Contains(t, body, "beta matched with alpha")
	assert.NotContains(t, body, "wrong ep")
}
