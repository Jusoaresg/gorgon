package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	showSeasonMappingsModel "github.com/jusoaresg/gorgon/internal/show_season_mappings/model"
	showSeasonMappingsRepository "github.com/jusoaresg/gorgon/internal/show_season_mappings/repository"
	showSettingsModel "github.com/jusoaresg/gorgon/internal/show_settings/model"
	showSettingsRepository "github.com/jusoaresg/gorgon/internal/show_settings/repository"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupMagnetTestHandler(t *testing.T) (*Handler, int64, []int64, *episodeRepository.EpisodeRepository, *episodeTorrentRepository.EpisodeTorrentRepository) {
	t.Helper()
	db := testutils.GetTestDB()

	showRepo := showRepository.NewShowRepository(db)
	seasonRepo := seasonRepository.NewSeasonRepository(db)
	epRepo := episodeRepository.NewEpisodeRepository(db)
	etRepo := episodeTorrentRepository.NewEpisodeTorrentRepository(db)

	show := testutils.MakeFakeShow()
	show.Name = "Frieren"
	showID, err := showRepo.Create(show)
	require.NoError(t, err)

	season := testutils.MakeFakeSeason()
	season.ShowID = showID
	season.Number = 1
	seasonID, err := seasonRepo.Create(season)
	require.NoError(t, err)

	var epIDs []int64
	for i := 1; i <= 3; i++ {
		ep := testutils.MakeFakeEpisode()
		ep.ShowID = showID
		ep.SeasonID = seasonID
		ep.Season = 1
		ep.Number = i
		ep.Tracking = episodeModel.TrackingWanted
		epID, err := epRepo.Create(ep)
		require.NoError(t, err)
		epIDs = append(epIDs, epID)
	}

	h := &Handler{
		ShowRepo:    showRepo,
		SeasonRepo:  seasonRepo,
		EpisodeRepo: epRepo,
		DB:          db,
	}
	return h, showID, epIDs, epRepo, etRepo
}

func TestParseMagnetHTMX_AutoDetection(t *testing.T) {
	h, showID, epIDs, _, _ := setupMagnetTestHandler(t)
	e := echo.New()

	t.Run("detects single episode", func(t *testing.T) {
		body, _ := json.Marshal(map[string]string{
			"magnet": "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=Frieren.S01E02.1080p.WEB-DL",
		})
		req := httptest.NewRequest(http.MethodPost, "/front/show/"+strconv.FormatInt(showID, 10)+"/magnet/parse", bytes.NewReader(body))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		c.SetParamNames("id")
		c.SetParamValues(strconv.FormatInt(showID, 10))

		require.NoError(t, h.ParseMagnetHTMX(c))
		assert.Equal(t, http.StatusOK, rec.Code)

		var resp ParseMagnetResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.True(t, resp.Valid)
		assert.True(t, resp.Detected)
		assert.Equal(t, "episode", resp.Mode)
		assert.Equal(t, 1, resp.Season)
		assert.Equal(t, 2, resp.Episode)
		assert.Equal(t, epIDs[1], resp.EpisodeID)
	})

	t.Run("detects batch season pack", func(t *testing.T) {
		body, _ := json.Marshal(map[string]string{
			"magnet": "magnet:?xt=urn:btih:fedcba9876543210fedcba9876543210fedcba98&dn=%5BErai-raws%5D%20Frieren%20-%2001~03%20%5B1080p%5D%5BBatch%5D",
		})
		req := httptest.NewRequest(http.MethodPost, "/front/show/"+strconv.FormatInt(showID, 10)+"/magnet/parse", bytes.NewReader(body))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		c.SetParamNames("id")
		c.SetParamValues(strconv.FormatInt(showID, 10))

		require.NoError(t, h.ParseMagnetHTMX(c))
		var resp ParseMagnetResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.True(t, resp.Valid)
		assert.True(t, resp.Detected)
		assert.Equal(t, "batch", resp.Mode)
		assert.Equal(t, 1, resp.StartEp)
		assert.Equal(t, 3, resp.EndEp)
	})

	t.Run("applies season part mapping for single episode and batch magnets", func(t *testing.T) {
		s2 := testutils.MakeFakeSeason()
		s2.ShowID = showID
		s2.Number = 2
		s2ID, err := h.SeasonRepo.Create(s2)
		require.NoError(t, err)

		ep21 := testutils.MakeFakeEpisode()
		ep21.ShowID = showID
		ep21.SeasonID = s2ID
		ep21.Season = 2
		ep21.Number = 21
		ep21ID, err := h.EpisodeRepo.Create(ep21)
		require.NoError(t, err)

		settingsRepo := showSettingsRepository.NewShowSettingsRepository(h.DB)
		require.NoError(t, settingsRepo.Upsert(showSettingsModel.ShowSettings{
			ShowID:     showID,
			ShowType:   showSettingsModel.ShowTypeAnime,
			UseAliases: true,
			OnlyLatin:  true,
		}))
		mappingsRepo := showSeasonMappingsRepository.NewShowSeasonMappingsRepository(h.DB)
		require.NoError(t, mappingsRepo.Replace(showID, []showSeasonMappingsModel.ShowSeasonMapping{
			{
				TVMazeSeason:        2,
				StartEpisode:        13,
				EndEpisode:          24,
				ReleaseSeason:       2,
				ReleasePart:         2,
				ReleaseStartEpisode: 1,
			},
		}))

		// Single Part 2 - 09 -> S02E21
		body, _ := json.Marshal(map[string]string{
			"magnet": "magnet:?xt=urn:btih:1111111111111111111111111111111111111111&dn=%5BErai-raws%5D%20Yozakura-san%20Chi%20no%20Daisakusen%202nd%20Season%20Part%202%20-%2009%20%5B720p%5D",
		})
		req := httptest.NewRequest(http.MethodPost, "/front/show/"+strconv.FormatInt(showID, 10)+"/magnet/parse", bytes.NewReader(body))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		c.SetParamNames("id")
		c.SetParamValues(strconv.FormatInt(showID, 10))

		require.NoError(t, h.ParseMagnetHTMX(c))
		var resp ParseMagnetResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.True(t, resp.Detected)
		assert.Equal(t, "episode", resp.Mode)
		assert.Equal(t, 2, resp.Season)
		assert.Equal(t, 21, resp.Episode)
		assert.Equal(t, ep21ID, resp.EpisodeID)

		// Batch 2nd Season Part 2 [01-12] -> S02 E13..24
		batchBody, _ := json.Marshal(map[string]string{
			"magnet": "magnet:?xt=urn:btih:2222222222222222222222222222222222222222&dn=%5BErai-raws%5D%20Yozakura-san%20Chi%20no%20Daisakusen%202nd%20Season%20Part%202%20%5B01-12%5D%20%5B1080p%5D",
		})
		batchReq := httptest.NewRequest(http.MethodPost, "/front/show/"+strconv.FormatInt(showID, 10)+"/magnet/parse", bytes.NewReader(batchBody))
		batchReq.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		batchRec := httptest.NewRecorder()
		batchCtx := e.NewContext(batchReq, batchRec)
		batchCtx.SetParamNames("id")
		batchCtx.SetParamValues(strconv.FormatInt(showID, 10))

		require.NoError(t, h.ParseMagnetHTMX(batchCtx))
		var batchResp ParseMagnetResponse
		require.NoError(t, json.Unmarshal(batchRec.Body.Bytes(), &batchResp))
		assert.True(t, batchResp.Detected)
		assert.Equal(t, "batch", batchResp.Mode)
		assert.Equal(t, 2, batchResp.Season)
		assert.Equal(t, 13, batchResp.StartEp)
		assert.Equal(t, 24, batchResp.EndEp)
	})

	t.Run("handles missing dn gracefully for manual override", func(t *testing.T) {
		body, _ := json.Marshal(map[string]string{
			"magnet": "magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		})
		req := httptest.NewRequest(http.MethodPost, "/front/show/"+strconv.FormatInt(showID, 10)+"/magnet/parse", bytes.NewReader(body))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		c.SetParamNames("id")
		c.SetParamValues(strconv.FormatInt(showID, 10))

		require.NoError(t, h.ParseMagnetHTMX(c))
		var resp ParseMagnetResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.True(t, resp.Valid)
		assert.False(t, resp.Detected)
		assert.Equal(t, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", resp.InfoHash)
	})
}

func TestAddMagnetHTMX_SingleAndBatchModes(t *testing.T) {
	h, showID, epIDs, epRepo, etRepo := setupMagnetTestHandler(t)
	e := echo.New()

	var addedMagnets []string
	h.AddTorrentFunc = func(magnetURL string) error {
		addedMagnets = append(addedMagnets, magnetURL)
		return nil
	}

	t.Run("single episode mode snatches selected episode", func(t *testing.T) {
		magnet := "magnet:?xt=urn:btih:1111111111111111111111111111111111111111&dn=Frieren.S01E01.1080p"
		body, _ := json.Marshal(addMagnetRequest{
			Magnet:    magnet,
			Mode:      "episode",
			Season:    1,
			EpisodeID: epIDs[0],
		})
		req := httptest.NewRequest(http.MethodPost, "/front/show/"+strconv.FormatInt(showID, 10)+"/magnet", bytes.NewReader(body))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		c.SetParamNames("id")
		c.SetParamValues(strconv.FormatInt(showID, 10))

		require.NoError(t, h.AddMagnetHTMX(c))
		assert.Equal(t, http.StatusOK, rec.Code)
		require.Len(t, addedMagnets, 1)

		ep, err := epRepo.GetByID(epIDs[0])
		require.NoError(t, err)
		assert.Equal(t, episodeModel.TrackingSnatched, ep.Tracking)

		et, err := etRepo.GetByEpisodeID(epIDs[0])
		require.NoError(t, err)
		assert.Equal(t, "1111111111111111111111111111111111111111", et.Hash)
		assert.True(t, et.IsManual)
		assert.False(t, et.IsBatch)
	})

	t.Run("batch mode snatches all episodes in season", func(t *testing.T) {
		magnet := "magnet:?xt=urn:btih:2222222222222222222222222222222222222222&dn=Frieren.S01.Batch"
		body, _ := json.Marshal(addMagnetRequest{
			Magnet: magnet,
			Mode:   "batch",
			Season: 1,
		})
		req := httptest.NewRequest(http.MethodPost, "/front/show/"+strconv.FormatInt(showID, 10)+"/magnet", bytes.NewReader(body))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		c.SetParamNames("id")
		c.SetParamValues(strconv.FormatInt(showID, 10))

		require.NoError(t, h.AddMagnetHTMX(c))
		assert.Equal(t, http.StatusOK, rec.Code)

		linked, err := etRepo.ListByHash("2222222222222222222222222222222222222222")
		require.NoError(t, err)
		require.Len(t, linked, 3)
		for _, item := range linked {
			assert.True(t, item.IsBatch)
			assert.True(t, item.IsManual)
			ep, err := epRepo.GetByID(item.EpisodeId)
			require.NoError(t, err)
			assert.Equal(t, episodeModel.TrackingSnatched, ep.Tracking)
		}
	})
}
