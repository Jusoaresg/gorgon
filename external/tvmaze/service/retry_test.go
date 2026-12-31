package service

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newFlakyService answers with status for the first failures requests and then works.
func newFlakyService(t *testing.T, status int, failures int32) (*TvMazeSearchService, *atomic.Int32) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) <= failures {
			w.WriteHeader(status)
			return
		}
		_, _ = io.WriteString(w, `{"id": 1, "name": "Show"}`)
	}))
	t.Cleanup(server.Close)
	svc := NewTvMazeSearchServiceWithURL(server.URL, slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc.RetryDelay = time.Millisecond
	return svc, &hits
}

func TestRetry_RecoversFromServerError(t *testing.T) {
	svc, hits := newFlakyService(t, http.StatusBadGateway, 2)
	show, err := svc.SearchByTvMazeId(1)
	require.NoError(t, err)
	assert.Equal(t, "Show", show.Name)
	assert.Equal(t, int32(3), hits.Load())
}

func TestRetry_ReportsUnavailable(t *testing.T) {
	svc, hits := newFlakyService(t, http.StatusServiceUnavailable, 100)
	_, err := svc.SearchByTvMazeId(1)
	assert.True(t, IsUnavailable(err))
	assert.Equal(t, UnavailableMessage, UserMessage(err, "other"))
	assert.Equal(t, int32(3), hits.Load())
}

func TestRetry_DoesNotRepeatNotFound(t *testing.T) {
	svc, hits := newFlakyService(t, http.StatusNotFound, 100)
	_, err := svc.SearchByTvMazeId(1)
	require.Error(t, err)
	assert.False(t, IsUnavailable(err))
	assert.Equal(t, int32(1), hits.Load())
}

func TestReuseRecent_OnlyWhenAsked(t *testing.T) {
	svc, hits := newFlakyService(t, 0, 0)
	for range 2 {
		show, err := svc.ReuseRecent().SearchByTvMazeId(1)
		require.NoError(t, err)
		assert.Equal(t, "Show", show.Name)
		show.Name = "changed by the caller"
	}
	assert.Equal(t, int32(1), hits.Load())

	_, err := svc.SearchByTvMazeId(1)
	require.NoError(t, err)
	assert.Equal(t, int32(2), hits.Load(), "a normal request must always ask TVMaze")
}

func TestRetry_TooManyRequestsAndConnectionFailure(t *testing.T) {
	svc, hits := newFlakyService(t, http.StatusTooManyRequests, 1)
	_, err := svc.SearchByTvMazeId(1)
	require.NoError(t, err)
	assert.Equal(t, int32(2), hits.Load())

	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	svc = NewTvMazeSearchServiceWithURL(closed.URL, svc.Logger)
	svc.RetryDelay = time.Millisecond
	_, err = svc.SearchByName("x")
	assert.True(t, IsUnavailable(err))
}

func TestRetry_TimeoutIsTriedTwice(t *testing.T) {
	var hits atomic.Int32
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		hits.Add(1)
		<-release
	}))
	defer server.Close()
	defer close(release)
	svc := NewTvMazeSearchServiceWithURL(server.URL, slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc.RetryDelay = time.Millisecond
	svc.APIService.Client.Timeout = 50 * time.Millisecond

	_, err := svc.SearchByName("x")
	assert.True(t, IsUnavailable(err))
	assert.Equal(t, int32(2), hits.Load())
}

func TestWithContext_StopsRequestAndWait(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer server.Close()
	defer close(release)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	flaky, _ := newFlakyService(t, http.StatusBadGateway, 100)
	flaky.RetryDelay = time.Minute

	for _, svc := range []*TvMazeSearchService{NewTvMazeSearchServiceWithURL(server.URL, logger), flaky} {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		start := time.Now()
		_, err := svc.WithContext(ctx).SearchByTvMazeId(1)
		cancel()
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		assert.False(t, IsUnavailable(err))
		assert.Less(t, time.Since(start), 5*time.Second)
	}
}

func TestReuseRecent_DoesNotKeepBrokenAnswers(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			_, _ = io.WriteString(w, "<html>maintenance</html>")
			return
		}
		_, _ = io.WriteString(w, `{"id": 1, "name": "Show"}`)
	}))
	defer server.Close()
	svc := NewTvMazeSearchServiceWithURL(server.URL, slog.New(slog.NewTextHandler(io.Discard, nil))).ReuseRecent()

	_, err := svc.SearchByTvMazeId(1)
	require.Error(t, err)
	_, err = svc.SearchByTvMazeId(1)
	require.NoError(t, err)
}

func TestResponseCache_Expires(t *testing.T) {
	cache := &responseCache{entries: map[string]cachedResponse{"old": {expires: time.Now().Add(-time.Second)}}}
	_, ok := cache.get("old")
	assert.False(t, ok)
}
