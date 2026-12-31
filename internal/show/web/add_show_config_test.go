package web

import (
	"fmt"
	"html"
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

	"github.com/jusoaresg/gorgon/config"
	tvMazeService "github.com/jusoaresg/gorgon/external/tvmaze/service"
	configRepo "github.com/jusoaresg/gorgon/internal/config/repository"
	configService "github.com/jusoaresg/gorgon/internal/config/service"
	filterProfileModel "github.com/jusoaresg/gorgon/internal/filter_profile/model"
	filterProfileRepository "github.com/jusoaresg/gorgon/internal/filter_profile/repository"
	filterSettingsModel "github.com/jusoaresg/gorgon/internal/filter_settings/model"
	filterSettingsRepository "github.com/jusoaresg/gorgon/internal/filter_settings/repository"
	"github.com/jusoaresg/gorgon/internal/show"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	showSettingsModel "github.com/jusoaresg/gorgon/internal/show_settings/model"
	showSettingsRepository "github.com/jusoaresg/gorgon/internal/show_settings/repository"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/jusoaresg/gorgon/utils"
	"github.com/jusoaresg/gorgon/views"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupTestConfig(t *testing.T, db *show.Dependencies, showsFolder string) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfgSvc, err := configService.NewConfigService(configRepo.NewAppConfigRepository(db.DB, false), logger)
	require.NoError(t, err)
	require.NoError(t, cfgSvc.Save(&schemas.ConfigFile{ShowsFolder: showsFolder}))
	config.SetConfigService(cfgSvc)
	t.Cleanup(func() { config.SetConfigService(nil) })
}

func TestAddShowConfigRoute_NetworkVariantsAndNoFakeData(t *testing.T) {
	tests := []struct {
		name            string
		tvMazePayload   string
		wantContains    []string
		wantNotContains []string
	}{
		{
			name: "broadcast network",
			tvMazePayload: `{
				"id": 169,
				"name": "Breaking Bad",
				"language": "English",
				"status": "Ended",
				"premiered": "2008-01-20",
				"network": {"id": 20, "name": "AMC"},
				"webChannel": null
			}`,
			wantContains:    []string{"Breaking Bad", `<span class="label">Network</span>`, `<span class="val">AMC</span>`, "2008"},
			wantNotContains: []string{"HBO", "/data/media/tv", "/data/media/anime", "1.2 TB Free", "HD 1080p", `name="root_folder"`},
		},
		{
			name: "streaming webChannel only",
			tvMazePayload: `{
				"id": 2993,
				"name": "Stranger Things",
				"language": "English",
				"status": "Running",
				"premiered": "2016-07-15",
				"network": null,
				"webChannel": {"id": 1, "name": "Netflix"}
			}`,
			wantContains:    []string{"Stranger Things", `<span class="label">Network</span>`, `<span class="val">Netflix</span>`},
			wantNotContains: []string{"HBO", "/data/media/tv", "/data/media/anime", "1.2 TB Free", "HD 1080p", `name="root_folder"`},
		},
		{
			name: "neither network nor webChannel",
			tvMazePayload: `{
				"id": 88888,
				"name": "Original OVA",
				"language": "Japanese",
				"status": "Ended",
				"premiered": "2022-04-01",
				"network": null,
				"webChannel": null
			}`,
			wantContains:    []string{"Original OVA", "Japanese"},
			wantNotContains: []string{`<span class="label">Network</span>`, "HBO", "/data/media/tv", "/data/media/anime", "1.2 TB Free", "HD 1080p", `name="root_folder"`},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(tc.tvMazePayload))
			}))
			defer server.Close()

			db := testutils.GetTestDB()
			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			deps := show.NewDependencies(db, logger)
			showsDir := t.TempDir()
			setupTestConfig(t, deps, showsDir)

			h := NewHandler(deps)
			h.TvMazeService = *tvMazeService.NewTvMazeSearchServiceWithURL(server.URL, logger)

			e := echo.New()
			e.Renderer = views.NewTemplate()
			req := httptest.NewRequest(http.MethodGet, "/add-show/169/config", nil)
			rec := httptest.NewRecorder()
			c := e.NewContext(req, rec)
			c.SetParamNames("tvmaze-id")
			c.SetParamValues("169")

			require.NoError(t, h.AddShowConfigRoute(c))
			assert.Equal(t, http.StatusOK, rec.Code)

			body := rec.Body.String()
			for _, want := range tc.wantContains {
				assert.Contains(t, body, want)
			}
			for _, notWant := range tc.wantNotContains {
				assert.NotContains(t, body, notWant)
			}
		})
	}
}

func TestAddShowConfigRoute_RealDestinationDiskAndProfiles(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{
			"id": 500,
			"name": "Frieren: Beyond Journey's End",
			"language": "Japanese",
			"status": "Running",
			"premiered": "2023-09-29",
			"network": {"name": "Nippon TV"}
		}`))
	}))
	defer server.Close()

	db := testutils.GetTestDB()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	deps := show.NewDependencies(db, logger)
	showsDir := t.TempDir()
	setupTestConfig(t, deps, showsDir)

	profileRepo := filterProfileRepository.NewFilterProfileRepository(db)
	animeID, err := profileRepo.Create(filterProfileModel.FilterProfile{Name: "Anime 1080p"}, nil)
	require.NoError(t, err)
	standardID, err := profileRepo.Create(filterProfileModel.FilterProfile{Name: "Web 1080p"}, nil)
	require.NoError(t, err)

	settingsRepo := filterSettingsRepository.NewFilterSettingsRepository(db)
	require.NoError(t, settingsRepo.Save(filterSettingsModel.FilterSettings{
		DefaultFilterProfileID: &standardID,
		UseAliases:             true,
		OnlyLatin:              true,
	}))

	h := NewHandler(deps)
	h.TvMazeService = *tvMazeService.NewTvMazeSearchServiceWithURL(server.URL, logger)

	e := echo.New()
	e.Renderer = views.NewTemplate()
	req := httptest.NewRequest(http.MethodGet, "/add-show/500/config", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("tvmaze-id")
	c.SetParamValues("500")

	require.NoError(t, h.AddShowConfigRoute(c))
	assert.Equal(t, http.StatusOK, rec.Code)

	expectedPath, err := utils.ShowFolderPath(showsDir, "Frieren: Beyond Journey's End")
	require.NoError(t, err)

	body := rec.Body.String()
	assert.Contains(t, body, html.EscapeString(expectedPath))
	assert.Contains(t, body, `<span class="storage-info">`)
	assert.Contains(t, body, `free</span>`)
	assert.Contains(t, body, `name="filter_profile_id"`)
	assert.Contains(t, body, fmt.Sprintf(`<option value="%d" selected>Web 1080p (Default)</option>`, standardID))
	assert.Contains(t, body, fmt.Sprintf(`<option value="%d">Anime 1080p</option>`, animeID))
}

func TestAddShowConfigRoute_HidesMissingDiskAndEmptyProfiles(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{
			"id": 12,
			"name": "Andor",
			"webChannel": {"name": "Disney+"}
		}`))
	}))
	defer server.Close()

	db := testutils.GetTestDB()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	deps := show.NewDependencies(db, logger)
	missingShowsDir := filepath.Join(t.TempDir(), "does-not-exist")
	setupTestConfig(t, deps, missingShowsDir)

	h := NewHandler(deps)
	h.TvMazeService = *tvMazeService.NewTvMazeSearchServiceWithURL(server.URL, logger)

	e := echo.New()
	e.Renderer = views.NewTemplate()
	req := httptest.NewRequest(http.MethodGet, "/add-show/12/config", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("tvmaze-id")
	c.SetParamValues("12")

	require.NoError(t, h.AddShowConfigRoute(c))
	assert.Equal(t, http.StatusOK, rec.Code)

	expectedPath, err := utils.ShowFolderPath(missingShowsDir, "Andor")
	require.NoError(t, err)

	body := rec.Body.String()
	assert.Contains(t, body, html.EscapeString(expectedPath))
	assert.NotContains(t, body, `class="storage-info"`)
	assert.NotContains(t, body, `name="filter_profile_id"`)
	assert.NotContains(t, body, "HD 1080p")
}

func TestAddShowConfigRoute_ProfilesWithoutDefaultShowsNoneOption(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id": 15, "name": "Dark", "webChannel": {"name": "Netflix"}}`))
	}))
	defer server.Close()

	db := testutils.GetTestDB()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	deps := show.NewDependencies(db, logger)
	setupTestConfig(t, deps, t.TempDir())

	profileRepo := filterProfileRepository.NewFilterProfileRepository(db)
	profileID, err := profileRepo.Create(filterProfileModel.FilterProfile{Name: "Compact 720p"}, nil)
	require.NoError(t, err)

	h := NewHandler(deps)
	h.TvMazeService = *tvMazeService.NewTvMazeSearchServiceWithURL(server.URL, logger)

	e := echo.New()
	e.Renderer = views.NewTemplate()
	req := httptest.NewRequest(http.MethodGet, "/add-show/15/config", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("tvmaze-id")
	c.SetParamValues("15")

	require.NoError(t, h.AddShowConfigRoute(c))
	body := rec.Body.String()
	assert.Contains(t, body, `<option value="" selected>None</option>`)
	assert.Contains(t, body, fmt.Sprintf(`<option value="%d">Compact 720p</option>`, profileID))
}

func TestAddShowConfigRoute_DestinationEdgeCasesAndOrphanDefaultProfile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id": 22, "name": "Pluto", "webChannel": {"name": "Netflix"}}`))
	}))
	defer server.Close()

	t.Run("orphan default profile falls back to None option", func(t *testing.T) {
		db := testutils.GetTestDB()
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		deps := show.NewDependencies(db, logger)
		setupTestConfig(t, deps, t.TempDir())

		profileRepo := filterProfileRepository.NewFilterProfileRepository(db)
		existingID, err := profileRepo.Create(filterProfileModel.FilterProfile{Name: "HD"}, nil)
		require.NoError(t, err)

		orphanID := int64(99999)
		settingsRepo := filterSettingsRepository.NewFilterSettingsRepository(db)
		require.NoError(t, settingsRepo.Save(filterSettingsModel.FilterSettings{
			DefaultFilterProfileID: &orphanID,
			UseAliases:             true,
			OnlyLatin:              true,
		}))

		h := NewHandler(deps)
		h.TvMazeService = *tvMazeService.NewTvMazeSearchServiceWithURL(server.URL, logger)

		e := echo.New()
		e.Renderer = views.NewTemplate()
		req := httptest.NewRequest(http.MethodGet, "/add-show/22/config", nil)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		c.SetParamNames("tvmaze-id")
		c.SetParamValues("22")

		require.NoError(t, h.AddShowConfigRoute(c))
		body := rec.Body.String()
		assert.Contains(t, body, `<option value="" selected>None</option>`)
		assert.Contains(t, body, fmt.Sprintf(`<option value="%d">HD</option>`, existingID))
		assert.NotContains(t, body, "(Default)")
	})

	t.Run("blank ShowsFolder shows empty destination hint", func(t *testing.T) {
		db := testutils.GetTestDB()
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		deps := show.NewDependencies(db, logger)
		setupTestConfig(t, deps, "   ")

		h := NewHandler(deps)
		h.TvMazeService = *tvMazeService.NewTvMazeSearchServiceWithURL(server.URL, logger)

		e := echo.New()
		e.Renderer = views.NewTemplate()
		req := httptest.NewRequest(http.MethodGet, "/add-show/22/config", nil)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		c.SetParamNames("tvmaze-id")
		c.SetParamValues("22")

		require.NoError(t, h.AddShowConfigRoute(c))
		body := rec.Body.String()
		assert.Contains(t, body, "No library folder set yet.")
		assert.NotContains(t, body, `class="storage-info"`)
	})

	t.Run("relative ShowsFolder resolves against config.BaseDir", func(t *testing.T) {
		db := testutils.GetTestDB()
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		deps := show.NewDependencies(db, logger)

		baseDir := t.TempDir()
		relShows := "my-shows"
		absShows := filepath.Join(baseDir, relShows)
		require.NoError(t, os.MkdirAll(absShows, 0755))

		prevBaseDir := config.BaseDir
		config.BaseDir = baseDir
		t.Cleanup(func() { config.BaseDir = prevBaseDir })

		setupTestConfig(t, deps, relShows)

		h := NewHandler(deps)
		h.TvMazeService = *tvMazeService.NewTvMazeSearchServiceWithURL(server.URL, logger)

		e := echo.New()
		e.Renderer = views.NewTemplate()
		req := httptest.NewRequest(http.MethodGet, "/add-show/22/config", nil)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		c.SetParamNames("tvmaze-id")
		c.SetParamValues("22")

		require.NoError(t, h.AddShowConfigRoute(c))
		expectedPath, err := utils.ShowFolderPath(absShows, "Pluto")
		require.NoError(t, err)
		body := rec.Body.String()
		assert.Contains(t, body, expectedPath)
		assert.Contains(t, body, `<span class="storage-info">`)
	})
}

func TestSelectedFilterProfile_ParseAndApply(t *testing.T) {
	db := testutils.GetTestDB()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	deps := show.NewDependencies(db, logger)
	h := NewHandler(deps)

	profileRepo := filterProfileRepository.NewFilterProfileRepository(db)
	defaultID, err := profileRepo.Create(filterProfileModel.FilterProfile{Name: "Default Profile"}, nil)
	require.NoError(t, err)
	customID, err := profileRepo.Create(filterProfileModel.FilterProfile{Name: "Anime Profile"}, nil)
	require.NoError(t, err)

	gotEmpty, err := h.parseSelectedFilterProfile("")
	require.NoError(t, err)
	assert.Nil(t, gotEmpty)

	gotSpaces, err := h.parseSelectedFilterProfile("   ")
	require.NoError(t, err)
	assert.Nil(t, gotSpaces)

	gotValid, err := h.parseSelectedFilterProfile(strconv.FormatInt(customID, 10))
	require.NoError(t, err)
	require.NotNil(t, gotValid)
	assert.Equal(t, customID, *gotValid)

	gotTrimmed, err := h.parseSelectedFilterProfile(" " + strconv.FormatInt(customID, 10) + " ")
	require.NoError(t, err)
	require.NotNil(t, gotTrimmed)
	assert.Equal(t, customID, *gotTrimmed)

	for _, bad := range []string{"0", "-1", "not-a-number", "99999"} {
		_, err = h.parseSelectedFilterProfile(bad)
		require.Error(t, err, "expected error for %q", bad)
		var httpErr *echo.HTTPError
		require.ErrorAs(t, err, &httpErr)
		assert.Equal(t, http.StatusBadRequest, httpErr.Code)
	}

	showRepo := showRepository.NewShowRepository(db)
	showID, err := showRepo.Create(testutils.MakeFakeShow())
	require.NoError(t, err)

	showSettingsRepo := showSettingsRepository.NewShowSettingsRepository(db)
	require.NoError(t, showSettingsRepo.Upsert(showSettingsModel.ShowSettings{
		ShowID:          showID,
		FilterProfileID: &defaultID,
		ShowType:        showSettingsModel.ShowTypeAnime,
		UseAliases:      true,
		OnlyLatin:       false,
	}))

	require.NoError(t, h.applySelectedFilterProfile(showID, customID))

	updated, err := showSettingsRepo.GetByShowID(showID)
	require.NoError(t, err)
	require.NotNil(t, updated.FilterProfileID)
	assert.Equal(t, customID, *updated.FilterProfileID)
	assert.Equal(t, showSettingsModel.ShowTypeAnime, updated.ShowType)
	assert.True(t, updated.UseAliases)
	assert.False(t, updated.OnlyLatin)
}

func TestAddShowHTMX_RejectsInvalidFilterProfile(t *testing.T) {
	e := echo.New()
	form := url.Values{}
	form.Set("id", "10")
	form.Set("monitor", "none")
	form.Set("filter_profile_id", "99999")

	req := httptest.NewRequest(http.MethodPost, "/front/add-show", strings.NewReader(form.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	db := testutils.GetTestDB()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	deps := show.NewDependencies(db, logger)
	h := NewHandler(deps)

	err := h.AddShowHTMX(c)
	require.Error(t, err)
	var httpErr *echo.HTTPError
	require.ErrorAs(t, err, &httpErr)
	assert.Equal(t, http.StatusBadRequest, httpErr.Code)
}
