package health_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	blacklistModel "github.com/jusoaresg/gorgon/internal/blacklist/model"
	blacklistRepo "github.com/jusoaresg/gorgon/internal/blacklist/repository"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepo "github.com/jusoaresg/gorgon/internal/episode/repository"
	"github.com/jusoaresg/gorgon/internal/health"
	seasonRepo "github.com/jusoaresg/gorgon/internal/season/repository"
	showRepo "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHealthService_ConnectivityDiskWorkersAndAlerts(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	// Mock Prowlarr and qBittorrent servers
	prowlarrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v1/system/status", r.URL.Path)
		assert.Equal(t, "prowlarr-key", r.Header.Get("X-Api-Key"))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"version":"1.0"}`))
	}))
	defer prowlarrSrv.Close()

	var qbitVersionChecks atomic.Int32
	qbitSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			assert.Equal(t, http.MethodPost, r.Method)
			http.SetCookie(w, &http.Cookie{Name: "QBT_SID_9191", Value: "test-session", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/app/version":
			assert.Equal(t, http.MethodGet, r.Method)
			if !assert.Equal(t, "QBT_SID_9191=test-session", r.Header.Get("Cookie")) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			qbitVersionChecks.Add(1)
			_, _ = w.Write([]byte("v5.2.0"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer qbitSrv.Close()

	dlDir := t.TempDir()
	showsDir := t.TempDir()

	svc := health.NewService(db, nil)
	svc.SetConfigProvider(func() schemas.ConfigFile {
		return schemas.ConfigFile{
			ProwlarrHost:              prowlarrSrv.URL,
			ProwlarrApiKey:            "prowlarr-key",
			QBittorrentHost:           qbitSrv.URL,
			QBittorrentUsername:       "admin",
			QBittorrentPassword:       "admin",
			QBittorrentDownloadFolder: dlDir,
			ShowsFolder:               showsDir,
		}
	})

	tracker := health.NewWorkerTracker()
	tracker.Record(health.WorkerRSSFeed, "ok", "12 releases checked", time.Now())
	svc.SetTracker(tracker)

	// Verify real syscall.Statfs disk check returns valid byte metrics
	realDisk := health.CheckDiskUsage("Temp", dlDir, "")
	assert.Greater(t, realDisk.TotalBytes, uint64(0))
	assert.Empty(t, realDisk.Error)
	missingDisk := health.CheckDiskUsage("Missing", "/nonexistent-gorgon-path-xyz", "")
	assert.Equal(t, health.StatusUnhealthy, missingDisk.Status)

	// Use deterministic healthy disk checker for overall status assertions
	svc.SetDiskChecker(func(label, targetPath, _ string) health.DiskUsage {
		return health.DiskUsage{
			Label:       label,
			Path:        targetPath,
			TotalBytes:  1000,
			UsedBytes:   400,
			FreeBytes:   600,
			UsedPercent: 40.0,
			Status:      health.StatusHealthy,
		}
	})

	// Override orphan counter to 0 for healthy baseline
	svc.SetServiceCheckers(nil, nil, nil, func(_ context.Context, _ schemas.ConfigFile) (int, error) {
		return 0, nil
	})

	// 1. Healthy baseline
	status := svc.Check(context.Background())
	assert.Equal(t, health.StatusHealthy, status.OverallStatus)
	assert.Empty(t, status.Alerts)
	require.Len(t, status.Services, 3)
	assert.Equal(t, health.StatusHealthy, status.Services[0].Status) // Prowlarr
	assert.Equal(t, health.StatusHealthy, status.Services[1].Status) // qBittorrent
	assert.Equal(t, int32(1), qbitVersionChecks.Load())
	assert.Equal(t, health.StatusUnconfigured, status.Services[2].Status) // Telegram

	require.Len(t, status.Disks, 2)
	assert.Greater(t, status.Disks[0].TotalBytes, uint64(0))
	assert.Greater(t, status.Disks[1].TotalBytes, uint64(0))

	// Worker snapshot includes recorded RSS run
	foundRSS := false
	for _, w := range status.Workers {
		if w.Key == health.WorkerRSSFeed {
			foundRSS = true
			assert.Equal(t, "ok", w.Status)
			assert.Greater(t, w.LastRunAt, int64(0))
		}
	}
	assert.True(t, foundRSS)

	// 2. Insert a SNATCHED episode with 2 active blacklist entries -> degraded alert
	sRepo := showRepo.NewShowRepository(db)
	showID, err := sRepo.Create(testutils.MakeFakeShow())
	require.NoError(t, err)

	seRepo := seasonRepo.NewSeasonRepository(db)
	season := testutils.MakeFakeSeason()
	season.ShowID = showID
	seasonID, err := seRepo.Create(season)
	require.NoError(t, err)

	eRepo := episodeRepo.NewEpisodeRepository(db)
	ep := testutils.MakeFakeEpisode()
	ep.ShowID = showID
	ep.SeasonID = seasonID
	ep.Tracking = episodeModel.TrackingSnatched
	epID, err := eRepo.Create(ep)
	require.NoError(t, err)

	bRepo := blacklistRepo.NewBlacklistRepository(db)
	for i := 0; i < 2; i++ {
		_, err = bRepo.Create(blacklistModel.ReleaseBlacklist{
			ShowID:       showID,
			EpisodeID:    &epID,
			ReleaseTitle: "Bad.Release.1080p",
			Reason:       "stalledDL",
		})
		require.NoError(t, err)
	}

	// Also simulate accumulated orphans >= threshold
	svc.SetServiceCheckers(nil, nil, nil, func(_ context.Context, _ schemas.ConfigFile) (int, error) {
		return health.OrphanAlertThreshold + 2, nil
	})

	degraded := svc.Check(context.Background())
	assert.Equal(t, health.StatusDegraded, degraded.OverallStatus)
	assert.Equal(t, 1, degraded.SnatchedStuck)
	assert.Equal(t, health.OrphanAlertThreshold+2, degraded.OrphanCount)
	assert.Equal(t, 2, degraded.ActiveBlacklist)
	assert.Len(t, degraded.Alerts, 2)

	// 3. Unreachable Prowlarr -> unhealthy
	svc.SetServiceCheckers(
		func(_ context.Context, _ schemas.ConfigFile) health.ServiceCheck {
			return health.ServiceCheck{Name: "Prowlarr", Status: health.StatusUnhealthy, Message: "connection refused"}
		},
		nil, nil, nil,
	)
	unhealthy := svc.Check(context.Background())
	assert.Equal(t, health.StatusUnhealthy, unhealthy.OverallStatus)
}

func TestHealthService_AlertsWhenDeletionCheckIsPaused(t *testing.T) {
	svc := health.NewService(nil, nil)
	svc.SetConfigProvider(func() schemas.ConfigFile { return schemas.ConfigFile{} })
	svc.SetDiskChecker(func(string, string, string) health.DiskUsage {
		return health.DiskUsage{Status: health.StatusHealthy}
	})
	tracker := health.NewWorkerTracker()
	svc.SetTracker(tracker)
	const detail = "Check your drives first."
	tracker.Record(health.WorkerVerifyDeleted, health.StatusDegraded, detail, time.Now())
	status := svc.Check(context.Background())
	require.Len(t, status.Alerts, 1)
	assert.Equal(t, "warning", status.Alerts[0].Severity)
	assert.Equal(t, "Library File Check Needs Attention", status.Alerts[0].Title)
	assert.Equal(t, detail, status.Alerts[0].Detail)
	assert.Equal(t, health.StatusDegraded, status.OverallStatus)
	tracker.Record(health.WorkerVerifyDeleted, "ok", "", time.Now())
	assert.Empty(t, svc.Check(context.Background()).Alerts)
}
