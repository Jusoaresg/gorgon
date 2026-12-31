package service_test

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/config/repository"
	"github.com/jusoaresg/gorgon/internal/config/service"
	"github.com/jusoaresg/gorgon/internal/logging"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigService_GetAndInitialState(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	repo := repository.NewAppConfigRepository(db, false)
	svc, err := service.NewConfigService(repo, nil)
	require.NoError(t, err)

	cfg := svc.Get()
	assert.Equal(t, "/home/user/Videos/shows", cfg.ShowsFolder)
	assert.True(t, cfg.TelegramDailySummaryEnabled)
	assert.Equal(t, "08:00", cfg.TelegramDailySummaryTime)
}

func TestConfigService_Update(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	repo := repository.NewAppConfigRepository(db, false)
	svc, err := service.NewConfigService(repo, nil)
	require.NoError(t, err)

	newHost := "http://prowlarr.local"
	newPort := "9696"
	newSummaryTime := "12:00"
	var falseFlex schemas.FlexBool = false

	updated, err := svc.Update(&schemas.UpdateConfigInput{
		ProwlarrHost:                &newHost,
		ProwlarrPort:                &newPort,
		TelegramDailySummaryTime:    &newSummaryTime,
		TelegramDailySummaryEnabled: &falseFlex,
	})
	require.NoError(t, err)
	assert.Equal(t, "http://prowlarr.local", updated.ProwlarrHost)
	assert.Equal(t, "9696", updated.ProwlarrPort)
	assert.Equal(t, "12:00", updated.TelegramDailySummaryTime)
	assert.False(t, updated.TelegramDailySummaryEnabled)

	// Verify persistence in repository / new service instance
	svc2, err := service.NewConfigService(repo, nil)
	require.NoError(t, err)
	cfg2 := svc2.Get()
	assert.Equal(t, "http://prowlarr.local", cfg2.ProwlarrHost)
	assert.Equal(t, "9696", cfg2.ProwlarrPort)
	assert.False(t, cfg2.TelegramDailySummaryEnabled)
}

func TestConfigService_UpdateReturnsCopy(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	repo := repository.NewAppConfigRepository(db, false)
	svc, err := service.NewConfigService(repo, nil)
	require.NoError(t, err)

	host := "http://prowlarr.local"
	updated, err := svc.Update(&schemas.UpdateConfigInput{
		ProwlarrHost: &host,
	})
	require.NoError(t, err)

	// Mutating the returned pointer must not affect internal cached config.
	updated.ProwlarrHost = "http://mutated.invalid"
	assert.Equal(t, "http://prowlarr.local", svc.Get().ProwlarrHost)
}

func TestConfigService_ConcurrentReadWrite(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	repo := repository.NewAppConfigRepository(db, false)
	svc, err := service.NewConfigService(repo, nil)
	require.NoError(t, err)

	var wg sync.WaitGroup
	// 50 concurrent readers
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_ = svc.Get()
			}
		}()
	}

	// 5 concurrent writers
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			token := "token"
			_, _ = svc.Update(&schemas.UpdateConfigInput{
				TelegramBotApiKey: &token,
			})
		}(i)
	}

	wg.Wait()
}

func TestConfigService_MigrateLegacyConfigFile(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	repo := repository.NewAppConfigRepository(db, false)
	svc, err := service.NewConfigService(repo, nil)
	require.NoError(t, err)

	// Create a temporary legacy config.json
	tempDir := t.TempDir()
	legacyFile := filepath.Join(tempDir, "config.json")
	legacyData := schemas.ConfigFile{
		TelegramBotApiKey: "legacy-bot-key-12345",
		TelegramChatID:    "987654321",
		ProwlarrHost:      "http://legacy-prowlarr:9696",
	}
	bytes, err := json.Marshal(legacyData)
	require.NoError(t, err)
	err = os.WriteFile(legacyFile, bytes, 0644)
	require.NoError(t, err)

	// Migrate
	err = svc.MigrateLegacyConfigFile(legacyFile)
	require.NoError(t, err)

	// Config should now be loaded in service
	cfg := svc.Get()
	assert.Equal(t, "legacy-bot-key-12345", cfg.TelegramBotApiKey)
	assert.Equal(t, "987654321", cfg.TelegramChatID)
	assert.Equal(t, "http://legacy-prowlarr:9696", cfg.ProwlarrHost)

	// config.json should be moved to config.json.bak
	_, err = os.Stat(legacyFile)
	assert.True(t, os.IsNotExist(err))

	_, err = os.Stat(legacyFile + ".bak")
	assert.NoError(t, err)
}

func TestUpdateWithLogTimezoneLookup(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	defer config.SetConfigService(config.GetConfigService())

	var loggedZone string
	logger := slog.New(logging.NewHandler(logging.NewLevelController(slog.LevelInfo), nil, nil, nil, func() *time.Location {
		loc := config.GetAppLocation()
		loggedZone = loc.String()
		return loc
	}))
	svc, err := service.NewConfigService(repository.NewAppConfigRepository(db, false), logger)
	require.NoError(t, err)
	config.SetConfigService(svc)

	done := make(chan error, 1)
	go func() {
		zone := "America/Sao_Paulo"
		_, err := svc.Update(&schemas.UpdateConfigInput{Timezone: &zone})
		done <- err
	}()
	select {
	case err := <-done:
		require.NoError(t, err)
		require.Equal(t, "America/Sao_Paulo", loggedZone)
	case <-time.After(2 * time.Second):
		t.Fatal("saving settings blocked during log timezone lookup")
	}
}

func TestReadConfigWhileSaveWaitsForTransaction(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	svc, err := service.NewConfigService(repository.NewAppConfigRepository(db, false), nil)
	require.NoError(t, err)
	before := svc.Get()
	next := before
	next.Timezone = "UTC"

	tx, err := db.Begin()
	require.NoError(t, err)
	defer tx.Rollback()
	waitCount := db.Stats().WaitCount
	saved := make(chan error, 1)
	go func() { saved <- svc.Save(&next) }()
	require.Eventually(t, func() bool { return db.Stats().WaitCount > waitCount }, 2*time.Second, time.Millisecond)

	// A show refresh logs inside its transaction and needs the last committed timezone.
	read := make(chan schemas.ConfigFile, 1)
	go func() { read <- svc.Get() }()
	select {
	case cfg := <-read:
		require.Equal(t, before, cfg)
	case <-time.After(2 * time.Second):
		t.Fatal("config reader blocked behind a save waiting for the only connection")
	}
	require.NoError(t, tx.Rollback())
	select {
	case err := <-saved:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("save did not finish after releasing the connection")
	}
	next.Timezone = "changed by caller"
	require.Equal(t, "UTC", svc.Get().Timezone)
}

func TestFailedMigrationKeepsCommittedSettings(t *testing.T) {
	db := testutils.GetTestDB()
	svc, err := service.NewConfigService(repository.NewAppConfigRepository(db, false), nil)
	require.NoError(t, err)
	before := svc.Get()
	legacy := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(legacy, []byte(`{"prowlarrHost":"unsaved"}`), 0600))
	require.NoError(t, db.Close())
	require.Error(t, svc.MigrateLegacyConfigFile(legacy))
	require.Equal(t, before, svc.Get())
}

func TestFailedReloadKeepsCommittedSettings(t *testing.T) {
	db := testutils.GetTestDB()
	svc, err := service.NewConfigService(repository.NewAppConfigRepository(db, false), nil)
	require.NoError(t, err)
	cfg := svc.Get()
	cfg.QBittorrentHost = "saved"
	require.NoError(t, svc.Save(&cfg))
	require.NoError(t, db.Close())
	require.Error(t, svc.Reload())
	require.Equal(t, cfg, svc.Get())
}
