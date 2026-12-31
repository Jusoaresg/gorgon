package workers

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/config"
	qbittorrent "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	"github.com/jusoaresg/gorgon/internal/config/repository"
	"github.com/jusoaresg/gorgon/internal/config/service"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func useTestSettings(t *testing.T) *service.ConfigService {
	t.Helper()
	db := testutils.GetTestDB()
	t.Cleanup(func() { db.Close() })
	qbittorrent.ResetSessionCache()
	t.Cleanup(qbittorrent.ResetSessionCache)
	settings, err := service.NewConfigService(repository.NewAppConfigRepository(db, false), nil)
	require.NoError(t, err)
	previous := config.GetConfigService()
	t.Cleanup(func() { config.SetConfigService(previous) })
	config.SetConfigService(settings)
	return settings
}

func useTorrentServer(t *testing.T, settings *service.ConfigService, addr string) {
	t.Helper()
	cfg := settings.Get()
	cfg.QBittorrentHost, cfg.QBittorrentPort, _ = strings.Cut(addr, ":")
	cfg.QBittorrentUsername, cfg.QBittorrentPassword = "user", "password"
	cfg.Timezone = "UTC"
	require.NoError(t, settings.Save(&cfg))
}

func acceptLogin(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/v2/auth/login" {
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test"})
	}
}

func TestConnectTriesAgainWhenServerComesUp(t *testing.T) {
	settings := useTestSettings(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := listener.Addr().String()
	require.NoError(t, listener.Close())
	useTorrentServer(t, settings, addr)

	var torrents TorrentClient
	for range 2 {
		_, err = torrents.connect(t.Context())
		require.Error(t, err)
		assert.Contains(t, torrentProblem(err), "Could not reach qBittorrent")
		assert.NotContains(t, torrentProblem(err), "password")
	}

	listener, err = net.Listen("tcp", addr)
	require.NoError(t, err)
	server := httptest.NewUnstartedServer(http.HandlerFunc(acceptLogin))
	server.Listener.Close()
	server.Listener = listener
	server.Start()
	defer server.Close()
	_, err = torrents.connect(t.Context())
	require.NoError(t, err, "a server that came up must be used on the next cycle")
}

func TestConnectWaitsOnlyAfterRefusedLogin(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		waits   bool
		message string
	}{
		{"wrong password", http.StatusOK, "Fails.", true, "did not accept the username or password"},
		{"wrong password since 5.2", http.StatusUnauthorized, "", true, "did not accept the username or password"},
		{"forbidden", http.StatusForbidden, "", true, "did not accept the username or password"},
		{"banned", http.StatusForbidden, "Your IP address has been banned after too many failed authentication attempts.", true, "blocked Gorgon"},
		{"starting", http.StatusServiceUnavailable, "", false, "Could not reach qBittorrent"},
		{"broken proxy", http.StatusBadGateway, "Fails.", false, "Could not reach qBittorrent"},
		{"another app", http.StatusOK, "<html></html>", false, "Could not reach qBittorrent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := useTestSettings(t)
			var logins atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				logins.Add(1)
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			useTorrentServer(t, settings, server.Listener.Addr().String())

			var torrents TorrentClient
			for range 3 {
				_, err := torrents.connect(t.Context())
				require.Error(t, err)
				message := torrentProblem(err)
				assert.Contains(t, message, tc.message)
				if tc.waits {
					assert.Contains(t, message, "waits until "+torrents.current.refused.retryAt.UTC().Format("15:04"))
				}
			}
			want := int32(3)
			if tc.waits {
				want = 1
			}
			assert.Equal(t, want, logins.Load())
		})
	}
}

func TestConnectEndsWaitWhenAnotherPartLoggedIn(t *testing.T) {
	settings := useTestSettings(t)
	var accept atomic.Bool
	var logins atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" {
			logins.Add(1)
			if !accept.Load() {
				io.WriteString(w, "Fails.")
				return
			}
		}
		acceptLogin(w, r)
	}))
	defer server.Close()
	useTorrentServer(t, settings, server.Listener.Addr().String())

	var torrents TorrentClient
	_, err := torrents.connect(t.Context())
	require.Error(t, err)

	// The Health page checks qBittorrent with the same session.
	accept.Store(true)
	health, err := qbittorrent.NewQBittorrentServiceFromConfig(settings.Get(), slog.Default())
	require.NoError(t, err)
	require.NoError(t, health.CheckConnection())
	_, err = torrents.connect(t.Context())
	require.NoError(t, err)
	assert.Nil(t, torrents.current.refused)
	assert.EqualValues(t, 2, logins.Load())
}

func TestConnectTriesAgainAfterTheWait(t *testing.T) {
	settings := useTestSettings(t)
	var logins atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" && logins.Add(1) == 1 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		acceptLogin(w, r)
	}))
	defer server.Close()
	useTorrentServer(t, settings, server.Listener.Addr().String())
	var torrents TorrentClient
	_, err := torrents.connect(t.Context())
	require.Error(t, err)
	torrents.current.refused.retryAt = time.Now()
	_, err = torrents.connect(t.Context())
	require.NoError(t, err)
}
