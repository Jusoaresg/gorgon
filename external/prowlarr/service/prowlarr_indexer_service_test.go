package service

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/jusoaresg/gorgon/external/prowlarr/schema"
	"github.com/jusoaresg/gorgon/pkg/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetIndexersCacheBelongsToServerAndKey(t *testing.T) {
	var requests atomic.Int32
	newServer := func(id int) *httptest.Server {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			if r.URL.Query().Get("apikey") == "wrong" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			fmt.Fprintf(w, `[{"id":%d,"enable":true}]`, id)
		}))
		t.Cleanup(server.Close)
		return server
	}
	first, second := newServer(1), newServer(2)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	get := func(server *httptest.Server, key string) ([]schema.IndexerResponse, error) {
		svc := &ProwlarrIndexerService{ApiKey: key, Logger: logger, APIService: *services.NewAPIService(server.URL, logger)}
		var indexers []schema.IndexerResponse
		err := svc.GetIndexers(&indexers)
		return indexers, err
	}

	for range 2 {
		indexers, err := get(first, "key")
		require.NoError(t, err)
		require.Equal(t, 1, indexers[0].Id)
	}
	assert.EqualValues(t, 1, requests.Load(), "the same server and key use the cache")
	indexers, err := get(second, "key")
	require.NoError(t, err)
	assert.Equal(t, 2, indexers[0].Id)
	_, err = get(second, "wrong")
	require.Error(t, err, "a new key must be checked instead of using the cache")
}
