package scheduler

import (
	"context"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/artwork"
	"github.com/jusoaresg/gorgon/internal/backup"
	"github.com/jusoaresg/gorgon/internal/scheduler/cron"
	"github.com/jusoaresg/gorgon/internal/scheduler/workers"
)

type ManagerOption func(*Manager)

func WithPollInterval(d time.Duration) ManagerOption {
	return func(m *Manager) {
		m.pollInterval = d
	}
}

func WithUpdateAllShowsFunc(fn func() error) ManagerOption {
	return func(m *Manager) {
		m.updateAllShowsFn = fn
	}
}

func WithVerifyDeletedFunc(fn func()) ManagerOption {
	return func(m *Manager) {
		m.verifyDeletedFn = fn
	}
}

func WithShowsUpdateInterval(d time.Duration) ManagerOption {
	return func(m *Manager) {
		m.showsUpdateInterval = d
	}
}

// WithArtwork keeps the posters of store up to date.
func WithArtwork(store *artwork.Store) ManagerOption {
	return func(m *Manager) {
		m.artwork = store
	}
}

type Manager struct {
	startOnce           sync.Once
	artwork             *artwork.Store
	logger              *slog.Logger
	db                  *sqlx.DB
	wg                  sync.WaitGroup
	pollInterval        time.Duration
	showsUpdateInterval time.Duration
	updateAllShowsFn    func() error
	verifyDeletedFn     func()
}

func NewManager(db *sqlx.DB, opts ...ManagerOption) *Manager {
	m := &Manager{
		logger:              config.GetLogger().WithGroup("scheduler").With("name", "Manager"),
		db:                  db,
		pollInterval:        30 * time.Second,
		showsUpdateInterval: 6 * time.Hour,
		verifyDeletedFn:     func() { VerifyEpisodeWasDeletedWithDB(db) },
	}
	for _, opt := range opts {
		opt(m)
	}
	return m
}

func (m *Manager) recoverPanic(name string) {
	if r := recover(); r != nil {
		m.logger.Error("Recovered from panic in scheduler goroutine",
			slog.String("goroutine", name),
			slog.Any("panic", r),
		)
	}
}

// Start initiates all background tasks, worker pools, and periodic crons under context control.
func (m *Manager) Start(ctx context.Context) {
	m.startOnce.Do(func() { m.start(ctx) })
}

func (m *Manager) start(ctx context.Context) {
	m.logger.Info("Starting scheduler manager")

	m.initWorkers(ctx)

	// Periodic Crons
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer m.recoverPanic("showsUpdate")
		updateFn := m.updateAllShowsFn
		if updateFn == nil {
			updateFn = func() error { return UpdateAllShowsWithContext(ctx, m.db) }
		}
		cron.StartShowsUpdate(ctx, m.db, m.showsUpdateInterval, updateFn)
	}()

	if m.artwork != nil {
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			defer m.recoverPanic("artworkSync")
			m.artwork.StartSync(ctx, 10*time.Minute)
		}()
	}

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer m.recoverPanic("verifyEpisodeWasDeleted")
		cron.StartVerifyEpisodeWasDeleted(ctx, m.verifyDeletedFn)
	}()

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer m.recoverPanic("dailySummary")
		cron.StartDailySummaryCron(ctx, m.db)
	}()

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer m.recoverPanic("orphanCleanup")
		cron.StartOrphanCleanupCron(ctx, m.db, 6*time.Hour)
	}()

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer m.recoverPanic("autoBackup")
		backupSvc := backup.NewService(m.db, filepath.Join(config.ConfigFolder, "backups"), m.logger)
		cron.StartAutoBackupCron(ctx, backupSvc)
	}()

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer m.recoverPanic("seedCleanup")
		cron.StartSeedCleanupCron(ctx, m.db, 30*time.Minute)
	}()
}

func (m *Manager) initWorkers(ctx context.Context) {
	// Register each loop once, even if the user has not set up either service yet.
	torrents := &workers.TorrentClient{}
	m.wg.Go(func() {
		defer m.recoverPanic("rssWorker")
		workers.StartRssEpisodeFetcherWorker(ctx, 5, torrents)
	})
	m.wg.Go(func() {
		defer m.recoverPanic("verifySnatchedDownloads")
		workers.VerifySnatchedDownloadsWorker(ctx, 5, torrents, m.pollInterval)
	})
	m.wg.Go(func() {
		defer m.recoverPanic("episodeSearch")
		workers.StartEpisodeSearchWorker(ctx, 2, torrents)
	})
}

// Wait blocks until all goroutines managed by Manager have exited cleanly.
func (m *Manager) Wait() {
	m.wg.Wait()
	m.logger.Info("All scheduler workers stopped cleanly")
}

// StopWithTimeout waits for all managed goroutines to exit, or logs a warning if timeout is exceeded.
func (m *Manager) StopWithTimeout(timeout time.Duration) bool {
	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		m.logger.Info("All scheduler workers stopped cleanly")
		return true
	case <-time.After(timeout):
		m.logger.Warn("Timed out waiting for scheduler workers to stop", slog.Duration("timeout", timeout))
		return false
	}
}
