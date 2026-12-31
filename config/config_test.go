package config

import (
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockConfigService struct {
	cfg schemas.ConfigFile
}

func (m *mockConfigService) Get() schemas.ConfigFile {
	return m.cfg
}

func (m *mockConfigService) Update(input *schemas.UpdateConfigInput) (*schemas.ConfigFile, error) {
	m.cfg.Apply(input)
	return &m.cfg, nil
}

func (m *mockConfigService) Save(cfg *schemas.ConfigFile) error {
	m.cfg = *cfg
	return nil
}

func (m *mockConfigService) MigrateLegacyConfigFile(legacyPath string) error {
	return nil
}

func (m *mockConfigService) Reload() error {
	return nil
}

func (m *mockConfigService) MarkRestored() {}

func TestGetAppLocation(t *testing.T) {
	oldService := GetConfigService()
	defer SetConfigService(oldService)

	t.Run("defaults to time.Local when timezone is empty", func(t *testing.T) {
		SetConfigService(&mockConfigService{
			cfg: schemas.ConfigFile{Timezone: ""},
		})

		loc := GetAppLocation()
		assert.Equal(t, time.Local, loc)
	})

	t.Run("loads valid IANA timezone", func(t *testing.T) {
		SetConfigService(&mockConfigService{
			cfg: schemas.ConfigFile{Timezone: "America/Sao_Paulo"},
		})

		loc := GetAppLocation()
		assert.Equal(t, "America/Sao_Paulo", loc.String())
		assert.Equal(t, "America/Sao_Paulo", GetAppTimezoneName())
	})

	t.Run("loads UTC timezone", func(t *testing.T) {
		SetConfigService(&mockConfigService{
			cfg: schemas.ConfigFile{Timezone: "UTC"},
		})

		loc := GetAppLocation()
		assert.Equal(t, time.UTC, loc)
	})

	t.Run("falls back to time.Local on invalid timezone", func(t *testing.T) {
		SetConfigService(&mockConfigService{
			cfg: schemas.ConfigFile{Timezone: "Invalid/Not_A_Real_Timezone"},
		})

		loc := GetAppLocation()
		assert.Equal(t, time.Local, loc)
	})
}

func TestGetLogger_ConcurrentAccess(t *testing.T) {
	oldLogsPath := LogsPath
	LogsPath = t.TempDir()
	defer func() { LogsPath = oldLogsPath }()

	loggerMu.Lock()
	oldLogger := logger
	logger = nil
	loggerMu.Unlock()
	defer func() {
		loggerMu.Lock()
		logger = oldLogger
		loggerMu.Unlock()
	}()

	const goroutines = 16
	results := make([]*slog.Logger, goroutines)
	var wg sync.WaitGroup
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func(idx int) {
			defer wg.Done()
			results[idx] = GetLogger()
		}(i)
	}
	wg.Wait()

	require.NotNil(t, results[0])
	for i := 1; i < goroutines; i++ {
		assert.Same(t, results[0], results[i])
	}
}

func TestInitializeDb_PragmaAndPool(t *testing.T) {
	oldConfigFolder := ConfigFolder
	ConfigFolder = t.TempDir()
	defer func() { ConfigFolder = oldConfigFolder }()

	db, err := InitializeDb()
	require.NoError(t, err)
	defer db.Close()

	assert.Equal(t, 1, db.Stats().MaxOpenConnections)

	var busyTimeout int
	err = db.Get(&busyTimeout, "PRAGMA busy_timeout")
	require.NoError(t, err)
	assert.Equal(t, 5000, busyTimeout)
}
