package scheduler

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/external/tvmaze/service"
	"github.com/jusoaresg/gorgon/internal/scheduler/cron"
	showModel "github.com/jusoaresg/gorgon/internal/show/model"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdatesPeriod(t *testing.T) {
	now := time.Now()
	assert.Equal(t, "", updatesPeriod(time.Time{}, now))
	assert.Equal(t, "week", updatesPeriod(now.Add(-6*time.Hour), now))
	assert.Equal(t, "month", updatesPeriod(now.AddDate(0, 0, -10), now))
	assert.Equal(t, "", updatesPeriod(now.AddDate(0, 0, -60), now))
}

func TestUpdateAllShows_SavesTimeOnlyOnSuccess(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	repo := showRepository.NewShowRepository(db)
	id, err := repo.Create(showModel.Show{TvMazeID: 5, Name: "Old Name", Updated: 10})
	require.NoError(t, err)

	down := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/updates/shows":
			_, _ = io.WriteString(w, `{"5": 20}`)
		case down:
			w.WriteHeader(http.StatusBadGateway)
		case strings.HasSuffix(r.URL.Path, "/episodes"), strings.HasSuffix(r.URL.Path, "/seasons"):
			_, _ = io.WriteString(w, `[]`)
		default:
			_, _ = io.WriteString(w, `{"id": 5, "name": "New Name", "updated": 20}`)
		}
	}))
	defer server.Close()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := service.NewTvMazeSearchServiceWithURL(server.URL, logger)
	svc.RetryDelay = time.Millisecond

	require.Error(t, updateAllShows(context.Background(), db, svc, logger))
	last, err := cron.GetLastShowsUpdateTime(db)
	require.NoError(t, err)
	assert.True(t, last.IsZero(), "a failed update must be tried again")

	down = false
	require.NoError(t, updateAllShows(context.Background(), db, svc, logger))
	last, err = cron.GetLastShowsUpdateTime(db)
	require.NoError(t, err)
	assert.False(t, last.IsZero())
	show, err := repo.GetById(id)
	require.NoError(t, err)
	assert.Equal(t, "New Name", show.Name)
}

func updateTestShow(t *testing.T, ctx context.Context, handler http.HandlerFunc) (saved bool, err error) {
	db := testutils.GetTestDB()
	defer db.Close()
	_, createErr := showRepository.NewShowRepository(db).Create(showModel.Show{TvMazeID: 5, Name: "Show", Updated: 10})
	require.NoError(t, createErr)
	server := httptest.NewServer(handler)
	defer server.Close()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	err = updateAllShows(ctx, db, service.NewTvMazeSearchServiceWithURL(server.URL, logger), logger)
	last, lastErr := cron.GetLastShowsUpdateTime(db)
	require.NoError(t, lastErr)
	return !last.IsZero(), err
}

func TestUpdateAllShows_NotFound(t *testing.T) {
	respond := func(missing string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/updates/shows":
				_, _ = io.WriteString(w, `{"5": 20}`)
			case missing:
				w.WriteHeader(http.StatusNotFound)
			case "/shows/5":
				_, _ = io.WriteString(w, `{"id": 5, "name": "Show"}`)
			default:
				_, _ = io.WriteString(w, `[]`)
			}
		}
	}

	saved, err := updateTestShow(t, context.Background(), respond("/shows/5"))
	require.NoError(t, err, "a show removed from TVMaze is not a failure")
	assert.True(t, saved)

	for _, path := range []string{"/shows/5/episodes", "/shows/5/seasons"} {
		saved, err = updateTestShow(t, context.Background(), respond(path))
		require.Error(t, err, path)
		assert.False(t, saved, path)
	}
}

func TestUpdateAllShows_CancelledDoesNotSaveTime(t *testing.T) {
	for _, path := range []string{"/updates/shows", "/shows/5/seasons"} {
		ctx, cancel := context.WithCancel(context.Background())
		saved, err := updateTestShow(t, ctx, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == path {
				cancel()
			}
			switch r.URL.Path {
			case "/updates/shows":
				_, _ = io.WriteString(w, `{"5": 20}`)
			case "/shows/5":
				_, _ = io.WriteString(w, `{"id": 5, "name": "Show"}`)
			default:
				_, _ = io.WriteString(w, `[]`)
			}
		})
		cancel()
		assert.ErrorIs(t, err, context.Canceled, path)
		assert.False(t, saved, path)
	}
}
