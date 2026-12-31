package scheduler

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
	qbittorrent "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	"github.com/jusoaresg/gorgon/internal/config/repository"
	"github.com/jusoaresg/gorgon/internal/config/service"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	episodes "github.com/jusoaresg/gorgon/internal/episode/repository"
	torrent "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	torrents "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	"github.com/jusoaresg/gorgon/internal/health"
	seasons "github.com/jusoaresg/gorgon/internal/season/repository"
	shows "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func startTestManager(t *testing.T, cfg schemas.ConfigFile) (*sqlx.DB, *service.ConfigService) {
	t.Helper()
	db := testutils.GetTestDB()
	t.Cleanup(func() { db.Close() })
	qbittorrent.ResetSessionCache()
	t.Cleanup(qbittorrent.ResetSessionCache)
	previous := config.GetConfigService()
	t.Cleanup(func() { config.SetConfigService(previous) })
	svc, err := service.NewConfigService(repository.NewAppConfigRepository(db, false), nil)
	require.NoError(t, err)
	cfg.ShowsFolder = t.TempDir()
	cfg.QBittorrentDownloadFolder = t.TempDir()
	require.NoError(t, svc.Save(&cfg))
	config.SetConfigService(svc)
	ctx, cancel := context.WithCancel(t.Context())
	m := NewManager(db, WithUpdateAllShowsFunc(func() error { return nil }), WithVerifyDeletedFunc(func() {}))
	m.Start(ctx)
	t.Cleanup(func() {
		cancel()
		require.True(t, m.StopWithTimeout(3*time.Second))
	})
	return db, svc
}

func workerStatus(key string) health.WorkerStatus {
	for _, status := range health.DefaultTracker().Snapshot() {
		if status.Key == key {
			return status
		}
	}
	return health.WorkerStatus{}
}

func runWorker(t *testing.T, key string) health.WorkerStatus {
	t.Helper()
	require.Eventually(t, func() bool { return workerStatus(key).CanRunNow }, 2*time.Second, time.Millisecond)
	health.RecordWorkerRun(key, "pending", "waiting for this cycle")
	require.NoError(t, health.TriggerRunNow(key))
	require.Eventually(t, func() bool {
		return workerStatus(key).Detail != "waiting for this cycle"
	}, 3*time.Second, time.Millisecond, "worker did not finish its cycle")
	return workerStatus(key)
}

func addTrackedEpisode(t *testing.T, db *sqlx.DB, tracking string) {
	t.Helper()
	show := testutils.MakeFakeShow()
	show.Name = "Severance"
	showID, err := shows.NewShowRepository(db).Create(show)
	require.NoError(t, err)
	season := testutils.MakeFakeSeason()
	season.ShowID, season.Number = showID, 1
	seasonID, err := seasons.NewSeasonRepository(db).Create(season)
	require.NoError(t, err)
	ep := testutils.MakeFakeEpisode()
	ep.ShowID, ep.SeasonID, ep.Season, ep.Number = showID, seasonID, 1, 1
	ep.Tracking = tracking
	id, err := episodes.NewEpisodeRepository(db).Create(ep)
	require.NoError(t, err)
	if tracking == model.TrackingSnatched {
		_, err = torrents.NewEpisodeTorrentRepository(db).Upsert(torrent.EpisodeTorrent{
			EpisodeId: id, Hash: "abc", CreatedAt: time.Now().Unix(),
		})
		require.NoError(t, err)
	}
}

func torrentSettings(server *httptest.Server, password string) schemas.ConfigFile {
	host, port, _ := strings.Cut(server.Listener.Addr().String(), ":")
	return schemas.ConfigFile{
		QBittorrentHost: host, QBittorrentPort: port, QBittorrentUsername: "admin", QBittorrentPassword: password,
	}
}

func TestManagerCorrectedPasswordBypassesLoginDelay(t *testing.T) {
	var failed, successful atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			if r.FormValue("password") != "correct" {
				failed.Add(1)
				io.WriteString(w, "Fails.")
				return
			}
			successful.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test"})
		case "/api/v2/app/version":
			io.WriteString(w, "v5")
		case "/ping":
			io.WriteString(w, `{"status":"OK"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	cfg := torrentSettings(server, "wrong")
	cfg.ProwlarrHost, cfg.ProwlarrPort, cfg.ProwlarrApiKey = cfg.QBittorrentHost, cfg.QBittorrentPort, "key"
	_, svc := startTestManager(t, cfg)
	for range 3 {
		assert.Equal(t, "error", runWorker(t, health.WorkerVerifySnatched).Status)
	}
	assert.EqualValues(t, 1, failed.Load())
	password := "correct"
	_, err := svc.Update(&schemas.UpdateConfigInput{QBittorrentPassword: &password})
	require.NoError(t, err)
	for range 3 {
		require.Equal(t, "ok", runWorker(t, health.WorkerVerifySnatched).Status)
	}
	require.EqualValues(t, 1, successful.Load())
	assert.EqualValues(t, 1, failed.Load())
}

func TestManagerVerifierUsesCurrentAddressAndWaitsForDownloads(t *testing.T) {
	var oldChecks, newChecks atomic.Int32
	var fail atomic.Bool
	newServer := func(checks *atomic.Int32) *httptest.Server {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v2/auth/login":
				http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test"})
			case "/api/v2/app/version":
				io.WriteString(w, "v5")
			case "/api/v2/torrents/info":
				checks.Add(1)
				if fail.Load() {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				io.WriteString(w, "[]")
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(server.Close)
		return server
	}
	first, second := newServer(&oldChecks), newServer(&newChecks)
	db, svc := startTestManager(t, torrentSettings(first, "password"))
	addTrackedEpisode(t, db, model.TrackingSnatched)
	require.Equal(t, "ok", runWorker(t, health.WorkerVerifySnatched).Status)
	require.EqualValues(t, 2, oldChecks.Load())

	cfg := svc.Get()
	cfg.QBittorrentPort = torrentSettings(second, "password").QBittorrentPort
	require.NoError(t, svc.Save(&cfg))
	fail.Store(true)
	assert.Equal(t, "error", runWorker(t, health.WorkerVerifySnatched).Status)
	assert.EqualValues(t, 1, newChecks.Load())
	assert.EqualValues(t, 2, oldChecks.Load())

	cfg.QBittorrentHost = ""
	require.NoError(t, svc.Save(&cfg))
	require.Equal(t, "pending", runWorker(t, health.WorkerVerifySnatched).Status)
	assert.EqualValues(t, 1, newChecks.Load())
	fail.Store(false)
	cfg.QBittorrentHost = torrentSettings(second, "password").QBittorrentHost
	require.NoError(t, svc.Save(&cfg))
	require.Equal(t, "ok", runWorker(t, health.WorkerVerifySnatched).Status)
	require.EqualValues(t, 3, newChecks.Load())
}

func TestManagerRSSNeverFallsBackToPreviousSettings(t *testing.T) {
	var obsolete, current atomic.Int32
	original := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		obsolete.Add(1)
		io.WriteString(w, "[]")
	}))
	t.Cleanup(original.Close)
	replacement := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/search" || r.URL.Query().Get("apikey") != "current" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		current.Add(1)
		io.WriteString(w, "[]")
	}))
	t.Cleanup(replacement.Close)
	host, port, _ := strings.Cut(original.Listener.Addr().String(), ":")
	db, svc := startTestManager(t, schemas.ConfigFile{ProwlarrHost: host, ProwlarrPort: port, ProwlarrApiKey: "old"})
	addTrackedEpisode(t, db, model.TrackingWanted)
	require.Equal(t, "ok", runWorker(t, health.WorkerRSSFeed).Status)
	before := obsolete.Load()
	require.Positive(t, before)

	cfg := svc.Get()
	_, cfg.ProwlarrPort, _ = strings.Cut(replacement.Listener.Addr().String(), ":")
	require.NoError(t, svc.Save(&cfg))
	assert.Equal(t, "error", runWorker(t, health.WorkerRSSFeed).Status)
	cfg.ProwlarrApiKey = "current"
	require.NoError(t, svc.Save(&cfg))
	assert.Equal(t, "ok", runWorker(t, health.WorkerRSSFeed).Status)
	cfg.ProwlarrPort = ""
	require.NoError(t, svc.Save(&cfg))
	assert.Equal(t, "pending", runWorker(t, health.WorkerRSSFeed).Status)
	assert.Equal(t, before, obsolete.Load())
	assert.EqualValues(t, 1, current.Load())
}

func TestManagerEnablesServicesAfterStartup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test"})
		case "/api/v2/app/version":
			io.WriteString(w, "v5")
		default:
			io.WriteString(w, "[]")
		}
	}))
	t.Cleanup(server.Close)
	db, svc := startTestManager(t, schemas.ConfigFile{})
	addTrackedEpisode(t, db, model.TrackingWanted)
	for _, key := range []string{health.WorkerVerifySnatched, health.WorkerRSSFeed} {
		require.Equal(t, "pending", runWorker(t, key).Status)
	}
	cfg := svc.Get()
	addr := torrentSettings(server, "password")
	cfg.QBittorrentHost, cfg.QBittorrentPort = addr.QBittorrentHost, addr.QBittorrentPort
	cfg.QBittorrentUsername, cfg.QBittorrentPassword = addr.QBittorrentUsername, addr.QBittorrentPassword
	cfg.ProwlarrHost, cfg.ProwlarrPort, cfg.ProwlarrApiKey = addr.QBittorrentHost, addr.QBittorrentPort, "key"
	require.NoError(t, svc.Save(&cfg))
	for _, key := range []string{health.WorkerVerifySnatched, health.WorkerRSSFeed} {
		require.Equal(t, "ok", runWorker(t, key).Status)
	}
}

func TestManagerRSSChecksCredentialsWithoutEpisodes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ping" {
			io.WriteString(w, `{"status":"OK"}`)
			return
		}
		if r.URL.Path != "/api/v1/system/status" || r.Header.Get("X-Api-Key") != "valid" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		io.WriteString(w, "{}")
	}))
	t.Cleanup(server.Close)
	host, port, _ := strings.Cut(server.Listener.Addr().String(), ":")
	_, svc := startTestManager(t, schemas.ConfigFile{ProwlarrHost: host, ProwlarrPort: port, ProwlarrApiKey: "invalid"})
	assert.Equal(t, "error", runWorker(t, health.WorkerRSSFeed).Status)
	key := "valid"
	_, err := svc.Update(&schemas.UpdateConfigInput{ProwlarrApiKey: &key})
	require.NoError(t, err)
	require.Equal(t, "ok", runWorker(t, health.WorkerRSSFeed).Status)
}

func TestManagerRSSReportsProcessingFailure(t *testing.T) {
	var downloads, logins atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			logins.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test"})
		case "/api/v2/app/version":
			io.WriteString(w, "v5")
		case "/api/v1/search":
			io.WriteString(w, `[{"title":"Severance.S01E01.1080p.WEB-DL","infoHash":"abc","seeders":10,"magnetUrl":"magnet:?xt=urn:btih:abc"}]`)
		case "/api/v2/torrents/add":
			downloads.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			io.WriteString(w, "[]")
		}
	}))
	t.Cleanup(server.Close)
	cfg := torrentSettings(server, "password")
	cfg.ProwlarrHost, cfg.ProwlarrPort, cfg.ProwlarrApiKey = cfg.QBittorrentHost, cfg.QBittorrentPort, "key"
	db, _ := startTestManager(t, cfg)
	addTrackedEpisode(t, db, model.TrackingWanted)
	_, err := db.Exec("ALTER TABLE show_settings RENAME TO unavailable_settings")
	require.NoError(t, err)
	assert.Equal(t, "error", runWorker(t, health.WorkerRSSFeed).Status)
	_, err = db.Exec("ALTER TABLE unavailable_settings RENAME TO show_settings")
	require.NoError(t, err)

	// A failed download must be retried and must not be marked as seen.
	for range 2 {
		assert.Equal(t, "error", runWorker(t, health.WorkerRSSFeed).Status)
	}
	assert.EqualValues(t, 2, downloads.Load())
	assert.Equal(t, "ok", runWorker(t, health.WorkerVerifySnatched).Status)
	assert.EqualValues(t, 1, logins.Load())
}

func TestManagerStartsOnce(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	var started atomic.Int32
	m := NewManager(db, WithUpdateAllShowsFunc(func() error { return nil }), WithVerifyDeletedFunc(func() { started.Add(1) }))
	ctx, cancel := context.WithCancel(t.Context())
	m.Start(ctx)
	m.Start(ctx)
	cancel()
	require.True(t, m.StopWithTimeout(2*time.Second))
	require.EqualValues(t, 1, started.Load())
}

func TestManagerRunNowWorksAfterServerComesUp(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := listener.Addr().String()
	require.NoError(t, listener.Close())
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test"})
		}
	}))
	server.Listener.Close()
	host, port, _ := strings.Cut(addr, ":")
	startTestManager(t, schemas.ConfigFile{
		QBittorrentHost: host, QBittorrentPort: port, QBittorrentUsername: "admin", QBittorrentPassword: "password",
	})
	status := runWorker(t, health.WorkerVerifySnatched)
	require.Equal(t, "error", status.Status)
	assert.Contains(t, status.Detail, "Could not reach qBittorrent")

	server.Listener, err = net.Listen("tcp", addr)
	require.NoError(t, err)
	server.Start()
	t.Cleanup(server.Close)
	require.Equal(t, "ok", runWorker(t, health.WorkerVerifySnatched).Status)
}

func TestManagerAcceptsPollIntervalOfZero(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	previous := config.GetConfigService()
	defer config.SetConfigService(previous)
	svc, err := service.NewConfigService(repository.NewAppConfigRepository(db, false), nil)
	require.NoError(t, err)
	config.SetConfigService(svc)
	for _, interval := range []time.Duration{0, -time.Second} {
		ctx, cancel := context.WithCancel(t.Context())
		m := NewManager(db, WithPollInterval(interval), WithUpdateAllShowsFunc(func() error { return nil }), WithVerifyDeletedFunc(func() {}))
		m.Start(ctx)
		status := runWorker(t, health.WorkerVerifySnatched)
		cancel()
		require.True(t, m.StopWithTimeout(3*time.Second))
		assert.Equal(t, "pending", status.Status)
		assert.Equal(t, "Set up qBittorrent to check downloads.", status.Detail)
	}
}

func TestManagerRSSMessagesWithoutQBittorrent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `[{"title":"Severance.S01E01.1080p.WEB-DL","infoHash":"abc","seeders":10,"magnetUrl":"magnet:?xt=urn:btih:abc"}]`)
	}))
	t.Cleanup(server.Close)
	host, port, _ := strings.Cut(server.Listener.Addr().String(), ":")
	db, _ := startTestManager(t, schemas.ConfigFile{ProwlarrHost: host, ProwlarrPort: port, ProwlarrApiKey: "key"})
	addTrackedEpisode(t, db, model.TrackingWanted)
	status := runWorker(t, health.WorkerRSSFeed)
	assert.Equal(t, "pending", status.Status)
	assert.Equal(t, "Set up qBittorrent to download new episodes.", status.Detail)

	// Another show that cannot be matched is a failure of its own.
	broken := testutils.MakeFakeShow()
	brokenID, err := shows.NewShowRepository(db).Create(broken)
	require.NoError(t, err)
	season := testutils.MakeFakeSeason()
	season.ShowID, season.Number = brokenID, 1
	seasonID, err := seasons.NewSeasonRepository(db).Create(season)
	require.NoError(t, err)
	ep := testutils.MakeFakeEpisode()
	ep.ShowID, ep.SeasonID, ep.Season, ep.Number, ep.Tracking = brokenID, seasonID, 1, 1, model.TrackingWanted
	_, err = episodes.NewEpisodeRepository(db).Create(ep)
	require.NoError(t, err)
	_, err = db.Exec("UPDATE shows SET rating = 'broken' WHERE id = ?", brokenID)
	require.NoError(t, err)
	status = runWorker(t, health.WorkerRSSFeed)
	assert.Equal(t, "error", status.Status)
	assert.Contains(t, status.Detail, "Could not match releases for all shows.")
	assert.Contains(t, status.Detail, "Set up qBittorrent to download new episodes.")
}
