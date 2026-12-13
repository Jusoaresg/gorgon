package logging

import (
	"context"
	"io"
	"log/slog"
	"os"
	"time"
)

// Manager owns the logging lifecycle: dynamic level control, SQLite store,
// live-tail broadcaster, and the root *slog.Logger.
type Manager struct {
	Level       *LevelController
	Store       *Store
	Broadcaster *Broadcaster
	Logger      *slog.Logger
	handler     *Handler
}

// ManagerOptions configures a new logging Manager.
type ManagerOptions struct {
	LogsDir          string
	InitialLevel     slog.Level
	MaxRetentionDays int
	MaxRetentionRows int
	Stdout           io.Writer
	LocationFn       func() *time.Location
}

// NewManager initializes the SQLite log store, broadcaster, dynamic level
// controller, and root slog.Logger.
func NewManager(opts ManagerOptions) (*Manager, error) {
	if opts.Stdout == nil {
		opts.Stdout = os.Stdout
	}
	if opts.LocationFn == nil {
		opts.LocationFn = func() *time.Location { return time.Local }
	}

	store, err := NewStore(StoreOptions{
		LogsDir:          opts.LogsDir,
		MaxRetentionDays: opts.MaxRetentionDays,
		MaxRetentionRows: opts.MaxRetentionRows,
	})
	if err != nil {
		return nil, err
	}

	levelCtrl := NewLevelController(opts.InitialLevel)
	broadcaster := NewBroadcaster()
	handler := NewHandler(levelCtrl, opts.Stdout, store, broadcaster, opts.LocationFn)
	logger := slog.New(handler)

	mgr := &Manager{
		Level:       levelCtrl,
		Store:       store,
		Broadcaster: broadcaster,
		Logger:      logger,
		handler:     handler,
	}

	levelCtrl.SetOnRevert(func(from slog.Level) {
		mgr.EmitSystemEvent("Log level automatically reverted to INFO after temporary window expired",
			slog.String("component", "logging"),
			slog.String("previous_level", LevelName(from)),
		)
	})

	return mgr, nil
}

// EmitSystemEvent records an INFO-level system audit entry (such as a runtime
// log-level change) to stdout, logs.db, and live-tail subscribers regardless of
// the currently active level threshold.
func (m *Manager) EmitSystemEvent(msg string, attrs ...slog.Attr) {
	if m == nil || m.handler == nil {
		return
	}
	rec := slog.NewRecord(time.Now(), slog.LevelInfo, msg, 0)
	rec.AddAttrs(attrs...)
	_ = m.handler.EmitRecord(context.Background(), rec, true)
}

// CloseStreams closes all active SSE/live-tail subscriptions so HTTP streaming
// handlers return immediately before Echo graceful shutdown begins.
func (m *Manager) CloseStreams() {
	if m != nil && m.Broadcaster != nil {
		m.Broadcaster.Close()
	}
}

// Close stops active streams and level timers, then flushes and closes logs.db.
func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	m.CloseStreams()
	if m.Level != nil {
		m.Level.Stop()
	}
	if m.Store != nil {
		return m.Store.Close()
	}
	return nil
}
