package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	prowlarrSchema "github.com/jusoaresg/gorgon/external/prowlarr/schema"
	blacklistModel "github.com/jusoaresg/gorgon/internal/blacklist/model"
	blacklistRepository "github.com/jusoaresg/gorgon/internal/blacklist/repository"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	episodeService "github.com/jusoaresg/gorgon/internal/episode/service"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	showSeasonMappingsModel "github.com/jusoaresg/gorgon/internal/show_season_mappings/model"
	showSeasonMappingsRepository "github.com/jusoaresg/gorgon/internal/show_season_mappings/repository"
	showSettingsModel "github.com/jusoaresg/gorgon/internal/show_settings/model"
	showSettingsRepository "github.com/jusoaresg/gorgon/internal/show_settings/repository"
	"github.com/jusoaresg/gorgon/pkg/concurrency"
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

func postPickedMagnet(t *testing.T, h *Handler, showID int64, body addMagnetRequest) *httptest.ResponseRecorder {
	t.Helper()
	payload, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(payload))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues(strconv.FormatInt(showID, 10))
	require.NoError(t, h.AddMagnetHTMX(c))
	return rec
}

const (
	pickedHash   = "3333333333333333333333333333333333333333"
	pickedMagnet = "magnet:?xt=urn:btih:" + pickedHash + "&dn=My.Pick"
)

func trackDeletes(h *Handler) *[]string {
	var deleted []string
	h.AddTorrentFunc = func(string) error { return nil }
	h.DeleteTorrentFunc = func(hash string, deleteFiles bool) error {
		deleted = append(deleted, hash)
		return nil
	}
	return &deleted
}

func TestAddMagnetHTMX_WaitsForAutomaticSearch(t *testing.T) {
	h, showID, epIDs, epRepo, etRepo := setupMagnetTestHandler(t)
	deleted := trackDeletes(h)
	ep, err := epRepo.GetByID(epIDs[0])
	require.NoError(t, err)

	// The automatic search holds the episode while it talks to qBittorrent.
	unlock := concurrency.LockEpisode(ep.ID)
	done := make(chan int, 1)
	go func() {
		done <- postPickedMagnet(t, h, showID, addMagnetRequest{Magnet: pickedMagnet, Mode: "episode", EpisodeID: ep.ID}).Code
	}()
	select {
	case <-done:
		t.Fatal("magnet was added while the automatic search held the episode")
	case <-time.After(100 * time.Millisecond):
	}
	require.NoError(t, episodeService.SnatchEpisode(&ep, prowlarrSchema.SearchResponse{Title: "Auto", InfoHash: "auto"}, 50))
	unlock()

	require.Equal(t, http.StatusOK, <-done)
	et, err := etRepo.GetByEpisodeID(ep.ID)
	require.NoError(t, err)
	assert.Equal(t, pickedHash, et.Hash)
	assert.True(t, et.IsManual)
	assert.Equal(t, []string{"auto"}, *deleted)
}

func TestAddMagnetHTMX_BusyEpisodeAddsNothing(t *testing.T) {
	h, showID, epIDs, _, _ := setupMagnetTestHandler(t)
	added := false
	h.AddTorrentFunc = func(string) error { added = true; return nil }
	oldLimit := episodeService.ManualPickWaitLimit
	episodeService.ManualPickWaitLimit = 50 * time.Millisecond
	defer func() { episodeService.ManualPickWaitLimit = oldLimit }()
	defer concurrency.LockEpisode(epIDs[1])()
	blRepo := blacklistRepository.NewBlacklistRepository(h.DB)
	_, err := blRepo.Create(blacklistModel.ReleaseBlacklist{ShowID: showID, InfoHash: pickedHash, ReleaseTitle: "My.Pick", CreatedAt: 1})
	require.NoError(t, err)

	assert.Equal(t, http.StatusConflict, postPickedMagnet(t, h, showID, addMagnetRequest{Magnet: pickedMagnet, Mode: "episode", EpisodeID: epIDs[1]}).Code)
	assert.Equal(t, http.StatusConflict, postPickedMagnet(t, h, showID, addMagnetRequest{Magnet: pickedMagnet, Mode: "batch", Season: 1}).Code)
	assert.False(t, added)
	var blacklisted int
	require.NoError(t, h.DB.Get(&blacklisted, "SELECT COUNT(*) FROM release_blacklist"))
	assert.Equal(t, 1, blacklisted, "a rejected request must not change the blacklist")
}

func TestAddMagnetHTMX_SupersededTorrents(t *testing.T) {
	setup := func(t *testing.T) (*Handler, int64, []episodeModel.Episode, *[]string, func(tracking string)) {
		h, showID, epIDs, epRepo, _ := setupMagnetTestHandler(t)
		eps, err := epRepo.GetAllByID(epIDs...)
		require.NoError(t, err)
		require.NoError(t, episodeService.SnatchBatchEpisodes(eps, prowlarrSchema.SearchResponse{Title: "Old", InfoHash: "old"}, 10, false))
		setFirst := func(tracking string) {
			ep, err := epRepo.GetByID(epIDs[0])
			require.NoError(t, err)
			ep.Tracking = tracking
			require.NoError(t, epRepo.Update(ep))
		}
		return h, showID, eps, trackDeletes(h), setFirst
	}

	t.Run("kept while other episodes use it", func(t *testing.T) {
		h, showID, eps, deleted, _ := setup(t)
		require.Equal(t, http.StatusOK, postPickedMagnet(t, h, showID, addMagnetRequest{Magnet: pickedMagnet, Mode: "episode", EpisodeID: eps[0].ID}).Code)
		assert.Empty(t, *deleted)
	})
	t.Run("removed once when a batch replaces every use", func(t *testing.T) {
		h, showID, _, deleted, _ := setup(t)
		require.Equal(t, http.StatusOK, postPickedMagnet(t, h, showID, addMagnetRequest{Magnet: pickedMagnet, Mode: "batch", Season: 1}).Code)
		assert.Equal(t, []string{"old"}, *deleted)
	})
	t.Run("kept as fallback of a downloaded episode", func(t *testing.T) {
		h, showID, _, deleted, setFirst := setup(t)
		setFirst(episodeModel.TrackingDownloaded)
		require.Equal(t, http.StatusOK, postPickedMagnet(t, h, showID, addMagnetRequest{Magnet: pickedMagnet, Mode: "batch", Season: 1}).Code)
		assert.Empty(t, *deleted)
	})
}

func TestAddMagnetHTMX_BlacklistChangesOnlyOnSuccess(t *testing.T) {
	h, showID, epIDs, _, _ := setupMagnetTestHandler(t)
	_, err := blacklistRepository.NewBlacklistRepository(h.DB).Create(blacklistModel.ReleaseBlacklist{ShowID: showID, InfoHash: pickedHash, ReleaseTitle: "My.Pick", CreatedAt: 1})
	require.NoError(t, err)
	count := func() (n int) {
		require.NoError(t, h.DB.Get(&n, "SELECT COUNT(*) FROM release_blacklist"))
		return n
	}
	for _, body := range []addMagnetRequest{
		{Magnet: pickedMagnet, Mode: "episode", EpisodeID: epIDs[0]},
		{Magnet: pickedMagnet, Mode: "batch", Season: 1},
	} {
		h.AddTorrentFunc = func(string) error { return errors.New("client offline") }
		assert.Equal(t, http.StatusInternalServerError, postPickedMagnet(t, h, showID, body).Code)
		assert.Equal(t, 1, count())
	}
	h.AddTorrentFunc = func(string) error { return nil }
	assert.Equal(t, http.StatusOK, postPickedMagnet(t, h, showID, addMagnetRequest{Magnet: pickedMagnet, Mode: "episode", EpisodeID: epIDs[0]}).Code)
	assert.Zero(t, count())
}
