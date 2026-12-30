package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const packHash = "3333333333333333333333333333333333333333"

func packMagnet(title string) string {
	return "magnet:?xt=urn:btih:" + packHash + "&dn=" + url.QueryEscape(title)
}

func postMagnet(t *testing.T, showID int64, handler echo.HandlerFunc, payload any) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues(fmt.Sprint(showID))
	require.NoError(t, handler(c))
	return rec
}

// setupMultiSeasonMagnet adds specials and seasons 2 and 3 (two episodes each) to the show,
// which already has three episodes in season 1.
func setupMultiSeasonMagnet(t *testing.T) (*Handler, int64) {
	t.Helper()
	h, showID, _, epRepo, _ := setupMagnetTestHandler(t)
	h.AddTorrentFunc = func(string) error { return nil }
	for _, number := range []int{0, 2, 3} {
		season := testutils.MakeFakeSeason()
		season.ShowID, season.Number = showID, number
		seasonID, err := h.SeasonRepo.Create(season)
		require.NoError(t, err)
		for i := 1; i <= 2; i++ {
			ep := testutils.MakeFakeEpisode()
			ep.ShowID, ep.SeasonID, ep.Season, ep.Number = showID, seasonID, number, i
			ep.Tracking = episodeModel.TrackingWanted
			_, err := epRepo.Create(ep)
			require.NoError(t, err)
		}
	}
	return h, showID
}

func TestParseMagnetHTMX_ReturnsEverySeason(t *testing.T) {
	h, showID := setupMultiSeasonMagnet(t)
	for title, want := range map[string][]int{
		"Frieren S01-S03 1080p":   {1, 2, 3},
		"Frieren S01+S03":         {1, 3},
		"Frieren Complete Series": {1, 2, 3},
		"Frieren S02 1080p":       {2},
		"Frieren [Batch]":         {1},
	} {
		rec := postMagnet(t, showID, h.ParseMagnetHTMX, map[string]string{"magnet": packMagnet(title)})
		var resp ParseMagnetResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Equal(t, "batch", resp.Mode, title)
		assert.Equal(t, want, resp.Seasons, title)
		assert.Equal(t, want[0], resp.Season, title)
	}
}

func TestAddMagnetHTMX_BatchSeasons(t *testing.T) {
	tests := []struct {
		name string
		req  addMagnetRequest
		want map[int]int // season -> snatched episodes
	}{
		{"several seasons", addMagnetRequest{Seasons: []int{1, 3}}, map[int]int{1: 3, 3: 2}},
		{"range is ignored for several seasons", addMagnetRequest{Seasons: []int{1, 2}, StartEp: 2, EndEp: 2}, map[int]int{1: 3, 2: 2}},
		{"range applies to one season", addMagnetRequest{Seasons: []int{1}, StartEp: 2, EndEp: 3}, map[int]int{1: 2}},
		{"old request with one season", addMagnetRequest{Season: 2}, map[int]int{2: 2}},
		{"old request without a season", addMagnetRequest{StartEp: 2}, map[int]int{0: 1, 1: 2, 2: 1, 3: 1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, showID := setupMultiSeasonMagnet(t)
			tc.req.Magnet, tc.req.Mode = packMagnet("Frieren S01-S03"), "batch"
			rec := postMagnet(t, showID, h.AddMagnetHTMX, tc.req)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

			episodes, err := h.EpisodeRepo.ListByShowID(showID)
			require.NoError(t, err)
			got := map[int]int{}
			for _, ep := range episodes {
				if ep.Tracking == episodeModel.TrackingSnatched {
					got[ep.Season]++
				}
			}
			assert.Equal(t, tc.want, got)
		})
	}
}
