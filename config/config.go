package config

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
	_ "time/tzdata"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/internal/config/repository"
	"github.com/jusoaresg/gorgon/internal/config/service"
	"github.com/jusoaresg/gorgon/internal/logging"
	"github.com/jusoaresg/gorgon/pkg/schemas"
)

type SafeDB struct {
	Db    *sqlx.DB
	Write *sync.Mutex
}

var (
	InDocker            = false
	BaseDir             = "."
	ConfigFolder string = "./configs"

	LogsPath              string = filepath.Join(ConfigFolder, "logs")
	Port                  string = "8181"
	safeDB                SafeDB
	logger                *slog.Logger
	logManager            *logging.Manager
	loggerMu              sync.Mutex
	appConfigService      service.ConfigServiceInterface
	ProwlarrCooldownCache sync.Map
)

func Init() error {
	InDocker = os.Getenv("IN_DOCKER") == "true"

	if dataDirEnv := os.Getenv("GORGON_DATA_DIR"); dataDirEnv != "" {
		ConfigFolder = dataDirEnv
		BaseDir = dataDirEnv
	} else if baseDirEnv := os.Getenv("GORGON_BASE_DIR"); baseDirEnv != "" {
		BaseDir = baseDirEnv
		ConfigFolder = filepath.Join(BaseDir, "configs")
	} else if InDocker {
		ConfigFolder = "/configs"
		BaseDir = "/"
	} else {
		ConfigFolder = "./configs"
		BaseDir = "."
	}

	LogsPath = filepath.Join(ConfigFolder, "logs")

	if portEnv := os.Getenv("GORGON_PORT"); portEnv != "" {
		Port = portEnv
	}

	if err := ReloadFolders(); err != nil {
		return err
	}

	loggerMu.Lock()
	initLogger := newLoggerLocked()
	loggerMu.Unlock()

	dbInstance, err := InitializeDb()
	if err != nil {
		return err
	}
	safeDB = SafeDB{
		Db:    dbInstance,
		Write: &sync.Mutex{},
	}

	// Initialize SQLite Key-Value AppConfig Repository & Service
	appConfigRepo := repository.NewAppConfigRepository(dbInstance, InDocker)
	svc, err := service.NewConfigService(appConfigRepo, initLogger)
	if err != nil {
		return fmt.Errorf("failed to initialize config service: %w", err)
	}
	appConfigService = svc

	// Migrate legacy config.json if present
	legacyConfigPath := filepath.Join(ConfigFolder, "config.json")
	if err := appConfigService.MigrateLegacyConfigFile(legacyConfigPath); err != nil {
		initLogger.Warn("Failed to run legacy config migration", slog.String("error", err.Error()))
	}

	return nil
}

func ReloadFolders() error {
	LogsPath = filepath.Join(ConfigFolder, "logs")

	dirs := []string{
		ConfigFolder,
		LogsPath,
		filepath.Join(BaseDir, "downloads"),
	}

	for _, dir := range dirs {
		err := os.MkdirAll(dir, 0755)
		if err != nil {
			return fmt.Errorf("failed to create directory %s: %w", dir, err)
		}
	}

	return nil
}

func GetLogger() *slog.Logger {
	loggerMu.Lock()
	defer loggerMu.Unlock()
	if logger == nil {
		return newLoggerLocked()
	}
	return logger
}

// GetLogManager returns the active logging.Manager, initializing it if needed.
func GetLogManager() *logging.Manager {
	loggerMu.Lock()
	defer loggerMu.Unlock()
	if logManager == nil {
		newLoggerLocked()
	}
	return logManager
}

// CloseLogStreams terminates active SSE live-tail streams so HTTP servers can
// complete graceful shutdown immediately without waiting for client disconnects.
func CloseLogStreams() {
	loggerMu.Lock()
	mgr := logManager
	loggerMu.Unlock()
	if mgr != nil {
		mgr.CloseStreams()
	}
}

// CloseLogger flushes pending batched logs and closes logs.db cleanly.
func CloseLogger() error {
	loggerMu.Lock()
	mgr := logManager
	logManager = nil
	logger = nil
	loggerMu.Unlock()
	if mgr != nil {
		return mgr.Close()
	}
	return nil
}

func GetSQLite() *sqlx.DB {
	if safeDB.Db == nil {
		panic("database is not initialized")
	}
	return safeDB.Db
}

func SetSQLite(db *sqlx.DB) {
	safeDB = SafeDB{
		Db:    db,
		Write: &sync.Mutex{},
	}
}

func GetSafeDB() *SafeDB {
	if safeDB.Db == nil {
		panic("database is not initialized")
	}
	return &safeDB
}

func GetAppConfig() schemas.ConfigFile {
	if appConfigService != nil {
		return appConfigService.Get()
	}
	return repository.DefaultConfigFile(InDocker)
}

func GetConfigService() service.ConfigServiceInterface {
	return appConfigService
}

func SetConfigService(svc service.ConfigServiceInterface) {
	appConfigService = svc
}

func GetAppLocation() *time.Location {
	cfg := GetAppConfig()
	if cfg.Timezone != "" {
		if loc, err := time.LoadLocation(cfg.Timezone); err == nil && loc != nil {
			return loc
		}
	}
	return time.Local
}

func GetAppTimezoneName() string {
	return GetAppLocation().String()
}
