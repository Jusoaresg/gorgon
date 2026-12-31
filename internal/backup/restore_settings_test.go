package backup_test

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/backup"
	"github.com/jusoaresg/gorgon/internal/backup/api"
	"github.com/jusoaresg/gorgon/internal/backup/web"
	"github.com/jusoaresg/gorgon/internal/config/repository"
	"github.com/jusoaresg/gorgon/internal/config/service"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/jusoaresg/gorgon/views"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// restoringSettings lets a test act while the restore still holds the only connection.
type restoringSettings struct {
	*service.ConfigService
	beforeMark func()
	reloadErr  error
}

func (s *restoringSettings) MarkRestored() {
	if s.beforeMark != nil {
		s.beforeMark()
	}
	s.ConfigService.MarkRestored()
}

func (s *restoringSettings) Reload() error {
	if s.reloadErr != nil {
		return s.reloadErr
	}
	return s.ConfigService.Reload()
}

// newRestore returns a backup made with the UTC timezone, while the live settings use London.
func newRestore(t *testing.T) (*sqlx.DB, *restoringSettings, *backup.Dependencies, string) {
	t.Helper()
	db := testutils.GetTestDB()
	t.Cleanup(func() { db.Close() })
	folder := config.ConfigFolder
	t.Cleanup(func() { config.ConfigFolder = folder })
	config.ConfigFolder = t.TempDir()

	svc, err := service.NewConfigService(repository.NewAppConfigRepository(db, false), nil)
	require.NoError(t, err)
	settings := &restoringSettings{ConfigService: svc}
	previous := config.GetConfigService()
	t.Cleanup(func() { config.SetConfigService(previous) })
	config.SetConfigService(settings)

	deps := backup.NewDependencies(db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	setTimezone(t, svc, "UTC")
	_, path, err := deps.Service.CreateBackup("manual")
	require.NoError(t, err)
	setTimezone(t, svc, "Europe/London")
	return db, settings, deps, path
}

func setTimezone(t *testing.T, svc *service.ConfigService, zone string) {
	t.Helper()
	_, err := svc.Update(&schemas.UpdateConfigInput{Timezone: &zone})
	require.NoError(t, err)
}

func restore(t *testing.T, deps *backup.Dependencies, path string) error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := deps.Service.RestoreFromFile(path)
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("restore did not finish")
		return nil
	}
}

func TestSaveStartedBeforeRestoreKeepsRestoredSettings(t *testing.T) {
	host := "late-save"
	for name, save := range map[string]func(*service.ConfigService) error{
		"update": func(svc *service.ConfigService) error {
			_, err := svc.Update(&schemas.UpdateConfigInput{ProwlarrHost: &host})
			return err
		},
		"save": func(svc *service.ConfigService) error {
			cfg := svc.Get()
			cfg.ProwlarrHost = host
			return svc.Save(&cfg)
		},
	} {
		t.Run(name, func(t *testing.T) {
			db, settings, deps, path := newRestore(t)
			saved := make(chan error, 1)
			settings.beforeMark = func() {
				waiting := db.Stats().WaitCount
				go func() { saved <- save(settings.ConfigService) }()
				assert.Eventually(t, func() bool { return db.Stats().WaitCount > waiting }, time.Second, time.Millisecond,
					"the save must be waiting for the connection held by the restore")
			}
			require.NoError(t, restore(t, deps, path))
			select {
			case err := <-saved:
				require.ErrorIs(t, err, service.ErrBackupRestored)
			case <-time.After(2 * time.Second):
				t.Fatal("save did not finish")
			}

			assert.Equal(t, "UTC", settings.Get().Timezone)
			stored, err := repository.NewAppConfigRepository(db, false).GetConfig()
			require.NoError(t, err)
			assert.Equal(t, settings.Get(), *stored)
			assert.NotEqual(t, host, stored.ProwlarrHost)

			// A save made after the restore works and starts from the restored settings.
			_, err = settings.Update(&schemas.UpdateConfigInput{ProwlarrHost: &host})
			require.NoError(t, err)
			assert.Equal(t, host, settings.Get().ProwlarrHost)
			assert.Equal(t, "UTC", settings.Get().Timezone)
		})
	}
}

func TestSaveAfterFailedReloadStartsFromRestoredSettings(t *testing.T) {
	_, settings, deps, path := newRestore(t)
	settings.reloadErr = errors.New("database is busy")
	require.ErrorIs(t, restore(t, deps, path), backup.ErrSettingsNotLoaded)
	require.Equal(t, "Europe/London", settings.Get().Timezone)

	host := "new"
	_, err := settings.Update(&schemas.UpdateConfigInput{ProwlarrHost: &host})
	require.NoError(t, err)
	assert.Equal(t, "UTC", settings.Get().Timezone)
	assert.Equal(t, host, settings.Get().ProwlarrHost)
}

type listRenderer struct{ data web.BackupListData }

func (r *listRenderer) Render(_ io.Writer, _ string, data any, _ echo.Context) error {
	r.data = data.(views.PageData).Data.(web.BackupListData)
	return nil
}

func TestRestoreTellsWhenSettingsWereNotLoaded(t *testing.T) {
	const want = "The backup was restored, but Gorgon could not load its settings. Restart Gorgon to use them"
	_, settings, deps, path := newRestore(t)
	settings.reloadErr = errors.New("database is busy")
	filename := filepath.Base(path)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/backup/restore", strings.NewReader(`{"filename":"`+filename+`"}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	require.NoError(t, api.NewHandler(deps).RestoreBackup(echo.New().NewContext(req, rec)))
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	var resp schemas.DefaultResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Contains(t, resp.Message, want)

	page := &listRenderer{}
	e := echo.New()
	e.Renderer = page
	c := e.NewContext(httptest.NewRequest(http.MethodPost, "/", nil), httptest.NewRecorder())
	c.SetParamNames("filename")
	c.SetParamValues(filename)
	require.NoError(t, web.NewHandler(deps).RestoreSavedBackupHTMX(c))
	assert.Empty(t, page.data.Message)
	assert.Contains(t, page.data.Error, want)
	assert.Contains(t, page.data.Error, "gorgon-pre-restore-")
}
