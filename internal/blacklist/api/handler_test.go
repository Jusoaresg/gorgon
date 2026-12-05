package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/internal/blacklist"
	"github.com/jusoaresg/gorgon/internal/blacklist/api"
	"github.com/jusoaresg/gorgon/internal/blacklist/model"
	"github.com/jusoaresg/gorgon/internal/blacklist/repository"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBlacklistAPI_ListFilterAndDelete(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	showRepo := showRepository.NewShowRepository(db)
	show1 := testutils.MakeFakeShow()
	show1.Name = "Severance"
	show1ID, err := showRepo.Create(show1)
	require.NoError(t, err)

	show2 := testutils.MakeFakeShow()
	show2.Name = "Andor"
	show2.TvMazeID = 99999
	show2ID, err := showRepo.Create(show2)
	require.NoError(t, err)

	repo := repository.NewBlacklistRepository(db)
	now := time.Now().Unix()
	past := now - 7200
	future := now + 7200

	id1, err := repo.Create(model.ReleaseBlacklist{
		ShowID:       show1ID,
		InfoHash:     "AABBCCDD11223344",
		ReleaseTitle: "Severance.S02E01.1080p.WEB-DL",
		Indexer:      "1337x",
		Reason:       "stalledDL",
		CreatedAt:    now,
		ExpiresAt:    &future,
	})
	require.NoError(t, err)

	_, err = repo.Create(model.ReleaseBlacklist{
		ShowID:       show1ID,
		InfoHash:     "EXPIREDHASH9999",
		ReleaseTitle: "Severance.S02E01.720p.OLD",
		Indexer:      "Nyaa",
		Reason:       "metaDL",
		CreatedAt:    past - 60,
		ExpiresAt:    &past,
	})
	require.NoError(t, err)

	_, err = repo.Create(model.ReleaseBlacklist{
		ShowID:       show2ID,
		InfoHash:     "ANDORHASH5555",
		ReleaseTitle: "Andor.S02E01.2160p.WEB-DL",
		Indexer:      "TorrentGalaxy",
		Reason:       "manual blacklist",
		CreatedAt:    now,
	})
	require.NoError(t, err)

	e := echo.New()
	h := api.NewHandler(blacklist.NewDependencies(db, nil))

	// 1. List active only (default)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/database/blacklist", nil)
	rec := httptest.NewRecorder()
	require.NoError(t, h.ListBlacklist(e.NewContext(req, rec)))
	assert.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Data []model.BlacklistEntryView `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Len(t, resp.Data, 2)

	// 2. Include expired
	req = httptest.NewRequest(http.MethodGet, "/api/v1/database/blacklist?include_expired=true", nil)
	rec = httptest.NewRecorder()
	require.NoError(t, h.ListBlacklist(e.NewContext(req, rec)))
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Len(t, resp.Data, 3)

	// 3. Search filter
	req = httptest.NewRequest(http.MethodGet, "/api/v1/database/blacklist?search=andor", nil)
	rec = httptest.NewRecorder()
	require.NoError(t, h.ListBlacklist(e.NewContext(req, rec)))
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Len(t, resp.Data, 1)
	assert.Equal(t, "Andor", resp.Data[0].ShowName)

	// 4. Clear expired
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/database/blacklist/expired", nil)
	rec = httptest.NewRecorder()
	require.NoError(t, h.ClearExpiredBlacklist(e.NewContext(req, rec)))
	assert.Equal(t, http.StatusOK, rec.Code)

	req = httptest.NewRequest(http.MethodGet, "/api/v1/database/blacklist?include_expired=true", nil)
	rec = httptest.NewRecorder()
	require.NoError(t, h.ListBlacklist(e.NewContext(req, rec)))
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Len(t, resp.Data, 2)

	// 5. Delete single entry
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/database/blacklist/"+strconv.FormatInt(id1, 10), nil)
	rec = httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues(strconv.FormatInt(id1, 10))
	require.NoError(t, h.DeleteBlacklistEntry(c))
	assert.Equal(t, http.StatusOK, rec.Code)

	// 6. Clear show blacklist
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/database/blacklist/show/"+strconv.FormatInt(show2ID, 10), nil)
	rec = httptest.NewRecorder()
	c = e.NewContext(req, rec)
	c.SetParamNames("showId")
	c.SetParamValues(strconv.FormatInt(show2ID, 10))
	require.NoError(t, h.ClearShowBlacklist(c))
	assert.Equal(t, http.StatusOK, rec.Code)

	// All entries should now be gone
	entries, err := repo.ListAll(model.BlacklistFilter{IncludeExpired: true}, now)
	require.NoError(t, err)
	assert.Empty(t, entries)
}
