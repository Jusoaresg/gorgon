package handler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/jusoaresg/gorgon/config"
	configRepository "github.com/jusoaresg/gorgon/internal/config/repository"
	configService "github.com/jusoaresg/gorgon/internal/config/service"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	showAliasModel "github.com/jusoaresg/gorgon/internal/show_aliases/model"
	showAliasRepository "github.com/jusoaresg/gorgon/internal/show_aliases/repository"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The API sends the same names as the automatic and the manual search, once each.
func TestSearchShowsEpisodes_Queries(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query().Get("query"))
		_, _ = w.Write([]byte("[]"))
	}))
	defer server.Close()
	address, err := url.Parse(server.URL)
	require.NoError(t, err)
	host, port := "http://"+address.Hostname(), address.Port()
	service, err := configService.NewConfigService(configRepository.NewAppConfigRepository(db, false), nil)
	require.NoError(t, err)
	_, err = service.Update(&schemas.UpdateConfigInput{ProwlarrHost: &host, ProwlarrPort: &port})
	require.NoError(t, err)
	config.SetConfigService(service)
	defer config.SetConfigService(nil)

	show := testutils.MakeFakeShow()
	show.Name = "S.W.A.T."
	showID, err := showRepository.NewShowRepository(db).Create(show)
	require.NoError(t, err)
	aliasRepo := showAliasRepository.NewShowAliasesRepository(db)
	for _, alias := range []string{"SWAT", "???", "Law - & - Order"} {
		_, err := aliasRepo.Create(showAliasModel.ShowAlias{ShowID: showID, Alias: alias, Source: "user"})
		require.NoError(t, err)
	}
	season := testutils.MakeFakeSeason()
	season.ShowID = showID
	seasonID, err := seasonRepository.NewSeasonRepository(db).Create(season)
	require.NoError(t, err)
	episode := testutils.MakeFakeEpisode()
	episode.ShowID, episode.SeasonID, episode.Season, episode.Number = showID, seasonID, 1, 2
	episodeID, err := episodeRepository.NewEpisodeRepository(db).Create(episode)
	require.NoError(t, err)

	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"id": `+strconv.FormatInt(episodeID, 10)+`}`))
	request.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	require.NoError(t, searchShowsEpisodesHandler(echo.New().NewContext(request, httptest.NewRecorder()), db))
	assert.Equal(t, []string{"SWAT {Season:1}{Episode:2}", "Law and Order {Season:1}{Episode:2}"}, queries)
}
