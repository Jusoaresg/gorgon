package web_test

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/internal/blacklist"
	"github.com/jusoaresg/gorgon/internal/blacklist/model"
	"github.com/jusoaresg/gorgon/internal/blacklist/repository"
	"github.com/jusoaresg/gorgon/internal/blacklist/web"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/jusoaresg/gorgon/views"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBlacklistWeb_PartialsAndDelete(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	showRepo := showRepository.NewShowRepository(db)
	show := testutils.MakeFakeShow()
	show.Name = "Fallout"
	showID, err := showRepo.Create(show)
	require.NoError(t, err)

	repo := repository.NewBlacklistRepository(db)
	entryID, err := repo.Create(model.ReleaseBlacklist{
		ShowID:       showID,
		InfoHash:     "DEADBEEF12345678",
		ReleaseTitle: "Fallout.S01E01.1080p.WEB-DL",
		Indexer:      "1337x",
		Reason:       "stalledDL",
		CreatedAt:    time.Now().Unix(),
	})
	require.NoError(t, err)

	e := echo.New()
	e.Renderer = views.NewTemplate()
	web.RegisterBlacklistRoutes(e, blacklist.NewDependencies(db, nil))

	// 1. Table partial renders entry
	req := httptest.NewRequest(http.MethodGet, "/front/blacklist/table", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "Fallout.S01E01.1080p.WEB-DL")
	assert.Contains(t, rec.Body.String(), "DEADBEEF")
	assert.Contains(t, rec.Body.String(), "stalledDL")

	// 2. Show partial renders entry
	req = httptest.NewRequest(http.MethodGet, "/front/show/"+strconv.FormatInt(showID, 10)+"/blacklist", nil)
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "Blacklisted Releases")
	assert.Contains(t, rec.Body.String(), "Fallout.S01E01.1080p.WEB-DL")

	// 3. Delete entry via HTMX
	req = httptest.NewRequest(http.MethodDelete, "/front/blacklist/"+strconv.FormatInt(entryID, 10), nil)
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "No blacklisted releases found.")
}
