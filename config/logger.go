package config

import (
	"log"
	"log/slog"
	"os"

	"github.com/jusoaresg/gorgon/internal/logging"
)

// newLoggerLocked initializes a fresh logging.Manager, closing any previous
// manager cleanly. Caller must hold loggerMu.
func newLoggerLocked() *slog.Logger {
	if logManager != nil {
		_ = logManager.Close()
		logManager = nil
	}
	initialLevel := logging.ParseLevel(os.Getenv("GORGON_LOG_LEVEL"))

	mgr, err := logging.NewManager(logging.ManagerOptions{
		LogsDir:      LogsPath,
		InitialLevel: initialLevel,
		Stdout:       os.Stdout,
		LocationFn:   GetAppLocation,
	})
	if err != nil {
		log.Fatalf("failed to initialize logging manager: %v", err)
	}
	logManager = mgr
	logger = mgr.Logger
	return logger
}

// NewLogger safely replaces the active logging manager and returns its *slog.Logger.
func NewLogger() *slog.Logger {
	loggerMu.Lock()
	defer loggerMu.Unlock()
	return newLoggerLocked()
}
