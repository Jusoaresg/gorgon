package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	showAliasModel "github.com/jusoaresg/gorgon/internal/show_aliases/model"
	showAliasRepository "github.com/jusoaresg/gorgon/internal/show_aliases/repository"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type captureRenderer struct{ data any }

func (r *captureRenderer) Render(_ io.Writer, _ string, data any, _ echo.Context) error {
	r.data = data
	return nil
}

func searchTitles(t *testing.T, name string, aliases ...string) []aliasProgressItem {
	t.Helper()
	db := testutils.GetTestDB()
	defer db.Close()

	aliasRepo := showAliasRepository.NewShowAliasesRepository(db)
	h := &Handler{
		ShowRepo:        showRepository.NewShowRepository(db),
		EpisodeRepo:     episodeRepository.NewEpisodeRepository(db),
		ShowAliasesRepo: &aliasRepo,
	}
	show := testutils.MakeFakeShow()
	show.Name = name
	showID, err := h.ShowRepo.Create(show)
	require.NoError(t, err)
	for _, alias := range aliases {
		_, err := aliasRepo.Create(showAliasModel.ShowAlias{ShowID: showID, Alias: alias, Source: "user"})
		require.NoError(t, err)
	}
	season := testutils.MakeFakeSeason()
	season.ShowID = showID
	seasonID, err := seasonRepository.NewSeasonRepository(db).Create(season)
	require.NoError(t, err)
	episode := testutils.MakeFakeEpisode()
	episode.ShowID, episode.SeasonID = showID, seasonID
	episodeID, err := h.EpisodeRepo.Create(episode)
	require.NoError(t, err)

	renderer := &captureRenderer{}
	e := echo.New()
	e.Renderer = renderer
	c := e.NewContext(httptest.NewRequest(http.MethodGet, "/", nil), httptest.NewRecorder())
	c.SetParamNames("id")
	c.SetParamValues(strconv.FormatInt(episodeID, 10))
	require.NoError(t, h.SearchEpisodeResults(c))
	return renderer.data.(searchProgressData).Titles
}

// The saved name keeps the ":" that tells "Re:Zero" is two words. Without it the query is "rezero".
func TestSearchEpisodeResults_SendsTheSavedShowName(t *testing.T) {
	titles := searchTitles(t, "Re:Zero")
	require.Len(t, titles, 1)
	name, err := url.QueryUnescape(titles[0].Encoded)
	require.NoError(t, err)
	assert.Equal(t, "Re:Zero", name)
}

func TestSearchEpisodeResults_SkipsRepeatedNames(t *testing.T) {
	titles := searchTitles(t, "Law & Order", "Law and Order", "???", "Law & Order (US)", "法と秩序")
	require.Len(t, titles, 3)
	assert.Equal(t, "Law & Order (US)", titles[1].Name)
	assert.Empty(t, titles[1].Delay, "same latin rule as the automatic search")
	assert.NotEmpty(t, titles[2].Delay)
}
