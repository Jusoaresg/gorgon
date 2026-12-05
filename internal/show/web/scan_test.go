package web

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/jusoaresg/gorgon/config"
	configRepo "github.com/jusoaresg/gorgon/internal/config/repository"
	configService "github.com/jusoaresg/gorgon/internal/config/service"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	"github.com/jusoaresg/gorgon/internal/show"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScanShowLibraryHTMX_InvalidID(t *testing.T) {
	db := testutils.GetTestDB()
	deps := show.NewDependencies(db, slog.Default())
	h := NewHandler(deps)

	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/front/shows/abc/scan", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues("abc")

	require.NoError(t, h.ScanShowLibraryHTMX(c))
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "Invalid show ID")
}

func TestScanShowLibraryHTMX_DryRunAndApply(t *testing.T) {
	db := testutils.GetTestDB()
	showsDir := t.TempDir()

	cfgSvc, err := configService.NewConfigService(configRepo.NewAppConfigRepository(db, false), slog.Default())
	require.NoError(t, err)
	require.NoError(t, cfgSvc.Save(&schemas.ConfigFile{ShowsFolder: showsDir}))
	config.SetConfigService(cfgSvc)
	t.Cleanup(func() { config.SetConfigService(nil) })

	showRepo := showRepository.NewShowRepository(db)
	seasonRepo := seasonRepository.NewSeasonRepository(db)
	epRepo := episodeRepository.NewEpisodeRepository(db)

	sh := testutils.MakeFakeShow()
	sh.Name = "The Bear"
	showID, err := showRepo.Create(sh)
	require.NoError(t, err)

	s1 := testutils.MakeFakeSeason()
	s1.ShowID = showID
	s1.Number = 1
	s1ID, err := seasonRepo.Create(s1)
	require.NoError(t, err)

	ep := testutils.MakeFakeEpisode()
	ep.ShowID = showID
	ep.SeasonID = s1ID
	ep.Season = 1
	ep.Number = 1
	ep.Tracking = episodeModel.TrackingWanted
	epID, err := epRepo.Create(ep)
	require.NoError(t, err)

	epFile := filepath.Join(showsDir, "The Bear", "Season 1", "The.Bear.S01E01.1080p.mkv")
	require.NoError(t, os.MkdirAll(filepath.Dir(epFile), 0755))
	require.NoError(t, os.WriteFile(epFile, []byte("video"), 0644))

	deps := show.NewDependencies(db, slog.Default())
	h := NewHandler(deps)
	e := echo.New()

	// Dry run first
	reqDry := httptest.NewRequest(http.MethodPost, "/front/shows/"+strconv.FormatInt(showID, 10)+"/scan?dry_run=true", nil)
	recDry := httptest.NewRecorder()
	cDry := e.NewContext(reqDry, recDry)
	cDry.SetParamNames("id")
	cDry.SetParamValues(strconv.FormatInt(showID, 10))

	require.NoError(t, h.ScanShowLibraryHTMX(cDry))
	assert.Equal(t, http.StatusOK, recDry.Code)
	assert.Contains(t, recDry.Body.String(), "Dry run: 1 episode(s) matched")

	gotEp, err := epRepo.GetByID(epID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingWanted, gotEp.Tracking)

	// Apply scan
	reqApply := httptest.NewRequest(http.MethodPost, "/front/shows/"+strconv.FormatInt(showID, 10)+"/scan", nil)
	recApply := httptest.NewRecorder()
	cApply := e.NewContext(reqApply, recApply)
	cApply.SetParamNames("id")
	cApply.SetParamValues(strconv.FormatInt(showID, 10))

	require.NoError(t, h.ScanShowLibraryHTMX(cApply))
	assert.Equal(t, http.StatusOK, recApply.Code)

	var resp map[string]any
	require.NoError(t, json.Unmarshal(recApply.Body.Bytes(), &resp))
	assert.Contains(t, recApply.Body.String(), "Registered 1 existing episode(s) from disk")

	gotEp, err = epRepo.GetByID(epID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingDownloaded, gotEp.Tracking)
}
