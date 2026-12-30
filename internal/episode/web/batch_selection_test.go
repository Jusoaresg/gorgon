package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	showSeasonMappingsModel "github.com/jusoaresg/gorgon/internal/show_season_mappings/model"
	showSeasonMappingsRepository "github.com/jusoaresg/gorgon/internal/show_season_mappings/repository"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupMultiSeasonDownload creates a show with seasons 0 to 3, two episodes each.
// The clicked episode is S01E01.
func setupMultiSeasonDownload(t *testing.T) (*Handler, *spyDownloader, episodeModel.Episode) {
	t.Helper()
	h, spy, epID := setupManualDownloadHandler(t, episodeModel.TrackingWanted, "")
	clicked, err := h.EpisodeRepo.GetByID(epID)
	require.NoError(t, err)
	clicked.Season, clicked.Number = 1, 1
	require.NoError(t, h.EpisodeRepo.Update(clicked))

	for season := 0; season <= 3; season++ {
		for number := 1; number <= 2; number++ {
			if season == 1 && number == 1 {
				continue
			}
			ep := testutils.MakeFakeEpisode()
			ep.ShowID, ep.SeasonID = clicked.ShowID, clicked.SeasonID
			ep.Season, ep.Number = season, number
			ep.Tracking = episodeModel.TrackingWanted
			_, err := h.EpisodeRepo.Create(ep)
			require.NoError(t, err)
		}
	}
	return h, spy, clicked
}

func postBatchDownload(t *testing.T, h *Handler, epID int64, payload map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	payload["asBatch"] = true
	payload["infoHash"] = "packhash"
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/front/episode/%d/download", epID), bytes.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues(fmt.Sprint(epID))
	require.NoError(t, h.DownloadEpisodeTorrent(c))
	return rec
}

func episodeCodes(episodes []episodeModel.Episode) []string {
	var codes []string
	for _, ep := range episodes {
		codes = append(codes, fmt.Sprintf("S%dE%d", ep.Season, ep.Number))
	}
	return codes
}

func TestDownloadEpisodeTorrent_BatchSeasons(t *testing.T) {
	tests := []struct {
		name    string
		payload map[string]any
		want    []string
	}{
		{
			"seasons picked in the dialog",
			map[string]any{"title": "Show S01-S03", "batchSeasons": []int{1, 3}},
			[]string{"S1E1", "S1E2", "S3E1", "S3E2"},
		},
		{
			"episode range is ignored for several seasons",
			map[string]any{"title": "Show", "batchSeasons": []int{1, 2}, "batchStartEp": 2, "batchEndEp": 2},
			[]string{"S1E1", "S1E2", "S2E1", "S2E2"},
		},
		{
			"episode range applies to one season",
			map[string]any{"title": "Show", "batchSeasons": []int{2}, "batchStartEp": 2, "batchEndEp": 2},
			[]string{"S2E2"},
		},
		{
			"old request with one season",
			map[string]any{"title": "Show S01-S03", "batchSeason": 2},
			[]string{"S2E1", "S2E2"},
		},
		{
			"old request without a season uses the whole title",
			map[string]any{"title": "Show S01-S02"},
			[]string{"S1E1", "S1E2", "S2E1", "S2E2"},
		},
		{
			"complete series skips the specials",
			map[string]any{"title": "Show Complete Series"},
			[]string{"S1E1", "S1E2", "S2E1", "S2E2", "S3E1", "S3E2"},
		},
		{
			"no season anywhere uses the clicked episode",
			map[string]any{"title": "Show [Batch]"},
			[]string{"S1E1", "S1E2"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, spy, clicked := setupMultiSeasonDownload(t)
			rec := postBatchDownload(t, h, clicked.ID, tc.payload)
			assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			assert.ElementsMatch(t, tc.want, episodeCodes(spy.batchEpisodes))
		})
	}
}

func TestDownloadEpisodeTorrent_BatchSeasonsUseMappings(t *testing.T) {
	h, spy, clicked := setupMultiSeasonDownload(t)
	repo := showSeasonMappingsRepository.NewShowSeasonMappingsRepository(h.DB)
	require.NoError(t, repo.Replace(clicked.ShowID, []showSeasonMappingsModel.ShowSeasonMapping{
		{TVMazeSeason: 2, StartEpisode: 1, ReleaseSeason: 1, ReleasePart: 2, ReleaseStartEpisode: 1},
		{TVMazeSeason: 3, StartEpisode: 1, ReleaseSeason: 2, ReleaseStartEpisode: 1},
	}))

	postBatchDownload(t, h, clicked.ID, map[string]any{"title": "Show S01-S02"})
	assert.ElementsMatch(t, []string{"S1E1", "S1E2", "S2E1", "S2E2", "S3E1", "S3E2"}, episodeCodes(spy.batchEpisodes))
}

func TestDownloadEpisodeTorrent_BatchSeasonWithoutEpisodes(t *testing.T) {
	h, spy, clicked := setupMultiSeasonDownload(t)
	rec := postBatchDownload(t, h, clicked.ID, map[string]any{"title": "Show S09", "batchSeasons": []int{9}})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.False(t, spy.downloadBatchCalled)
}

func TestShowSeasonNumbers(t *testing.T) {
	h, _, clicked := setupMultiSeasonDownload(t)
	assert.Equal(t, []int{0, 1, 2, 3}, h.showSeasonNumbers(clicked))
}
