package workers

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/config/service"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func addWantedEpisode(t *testing.T) {
	t.Helper()
	db := config.GetSQLite()
	show := testutils.MakeFakeShow()
	show.Name = "Severance"
	showID, err := showRepository.NewShowRepository(db).Create(show)
	require.NoError(t, err)
	season := testutils.MakeFakeSeason()
	season.ShowID, season.Number = showID, 1
	seasonID, err := seasonRepository.NewSeasonRepository(db).Create(season)
	require.NoError(t, err)
	ep := testutils.MakeFakeEpisode()
	ep.ShowID, ep.SeasonID, ep.Season, ep.Number = showID, seasonID, 1, 1
	ep.Tracking = model.TrackingWanted
	_, err = episodeRepository.NewEpisodeRepository(db).Create(ep)
	require.NoError(t, err)
}

// makeSearchDue forgets the last search, so the next cycle does not skip the episode.
func makeSearchDue(t *testing.T) {
	t.Helper()
	_, err := config.GetSQLite().Exec("UPDATE episodes SET last_searched_at = 0")
	require.NoError(t, err)
	config.ProwlarrCooldownCache.Clear()
}

type fakeProwlarr struct {
	*httptest.Server
	searches atomic.Int32
	other    atomic.Int32 // searches for indexers this server does not have
}

func newFakeProwlarr(t *testing.T, apiKey, indexerID string) *fakeProwlarr {
	fake := &fakeProwlarr{}
	fake.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("apikey") != apiKey && r.Header.Get("X-Api-Key") != apiKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/indexer":
			io.WriteString(w, `[{"id":`+indexerID+`,"enable":true}]`)
		case "/api/v1/search":
			fake.searches.Add(1)
			if ids := r.URL.Query()["indexerIds"]; len(ids) != 1 || ids[0] != indexerID {
				fake.other.Add(1)
			}
			io.WriteString(w, "[]")
		default:
			io.WriteString(w, "{}")
		}
	}))
	t.Cleanup(fake.Close)
	return fake
}

func useProwlarr(t *testing.T, settings *service.ConfigService, fake *fakeProwlarr, apiKey string) {
	t.Helper()
	cfg := settings.Get()
	cfg.ProwlarrHost, cfg.ProwlarrPort, _ = strings.Cut(fake.Listener.Addr().String(), ":")
	cfg.ProwlarrApiKey = apiKey
	require.NoError(t, settings.Save(&cfg))
}

func TestEpisodeSearchCycleUsesCurrentSettings(t *testing.T) {
	settings := useTestSettings(t)
	addWantedEpisode(t)
	var torrents TorrentClient
	cycle := func() error {
		makeSearchDue(t)
		return searchWantedEpisodes(t.Context(), 2, &torrents)
	}
	require.ErrorIs(t, cycle(), errProwlarrNotConfigured)

	// Added
	first, second := newFakeProwlarr(t, "key", "1"), newFakeProwlarr(t, "key", "2")
	useProwlarr(t, settings, first, "key")
	require.ErrorIs(t, cycle(), errTorrentNotConfigured)
	require.Zero(t, first.searches.Load())
	qbit := httptest.NewServer(http.HandlerFunc(acceptLogin))
	defer qbit.Close()
	useTorrentServer(t, settings, qbit.Listener.Addr().String())
	require.NoError(t, cycle())
	before := first.searches.Load()
	require.Positive(t, before)

	// Changed address: the indexers of the first server must not be used on the second.
	useProwlarr(t, settings, second, "key")
	require.NoError(t, cycle())
	assert.Positive(t, second.searches.Load())
	assert.Zero(t, second.other.Load(), "searched with the indexers of the previous server")
	assert.Equal(t, before, first.searches.Load())

	// Changed key
	useProwlarr(t, settings, second, "wrong")
	require.Error(t, cycle())

	// Cleared
	cfg := settings.Get()
	cfg.ProwlarrApiKey = "key"
	cfg.QBittorrentHost = ""
	require.NoError(t, settings.Save(&cfg))
	searches := second.searches.Load()
	require.ErrorIs(t, cycle(), errTorrentNotConfigured)
	cfg.ProwlarrHost = ""
	require.NoError(t, settings.Save(&cfg))
	require.ErrorIs(t, cycle(), errProwlarrNotConfigured)
	assert.Equal(t, searches, second.searches.Load())
	assert.Equal(t, before, first.searches.Load())
}

func TestEpisodeSearchLogs(t *testing.T) {
	settings := useTestSettings(t)
	addWantedEpisode(t)
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	var torrents TorrentClient
	runEpisodeSearch(t.Context(), 1, &torrents, logger)
	require.Empty(t, logs.String(), "missing settings are not a problem to report")

	ctx, cancel := context.WithCancel(t.Context())
	var stopping atomic.Bool
	qbit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if stopping.Load() {
			// The server only notices that the client left after reading the body.
			io.Copy(io.Discard, r.Body)
			cancel()
			<-r.Context().Done()
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer qbit.Close()
	useProwlarr(t, settings, newFakeProwlarr(t, "key", "1"), "key")
	useTorrentServer(t, settings, qbit.Listener.Addr().String())
	runEpisodeSearch(ctx, 1, &torrents, logger)
	require.Contains(t, logs.String(), "Backfill search failed")

	logs.Reset()
	stopping.Store(true)
	runEpisodeSearch(ctx, 1, &torrents, logger)
	require.Error(t, ctx.Err())
	require.Empty(t, logs.String(), "stopping the app is not a problem to report")
}
