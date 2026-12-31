package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/jusoaresg/gorgon/internal/auth"
	"github.com/jusoaresg/gorgon/internal/config/repository"
	"github.com/jusoaresg/gorgon/pkg/schemas"
)

var ErrValidation = errors.New("invalid configuration")

// ErrBackupRestored is returned to a save that started before a backup was restored.
var ErrBackupRestored = errors.New("a backup was restored while these settings were being saved")

type ConfigServiceInterface interface {
	Get() schemas.ConfigFile
	Update(input *schemas.UpdateConfigInput) (*schemas.ConfigFile, error)
	Save(cfg *schemas.ConfigFile) error
	MigrateLegacyConfigFile(legacyPath string) error
	Reload() error
	MarkRestored()
}

type ConfigService struct {
	repo   repository.AppConfigRepositoryInterface
	logger *slog.Logger
	mu     sync.Mutex // Serialize writers, including read-modify-write updates.
	cached atomic.Pointer[snapshot]
	// restores counts the restored backups. A snapshot with an older count does
	// not match the database anymore.
	restores atomic.Uint64
}

type snapshot struct {
	cfg      schemas.ConfigFile
	restores uint64
}

func NewConfigService(repo repository.AppConfigRepositoryInterface, logger *slog.Logger) (*ConfigService, error) {
	cfg, err := repo.GetConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to load initial app config from repository: %w", err)
	}

	s := &ConfigService{repo: repo, logger: logger}
	s.publish(*cfg, 0)
	return s, nil
}

func (s *ConfigService) Get() schemas.ConfigFile {
	// Logs can read the timezone while a writer waits for their transaction.
	return s.cached.Load().cfg
}

// ConfigFile contains only value fields. Keep the published copy private.
func (s *ConfigService) publish(cfg schemas.ConfigFile, restores uint64) {
	s.cached.Store(&snapshot{cfg: cfg, restores: restores})
}

// MarkRestored makes saves that already started fail instead of replacing the settings
// of a restored backup. Call it while still holding the database connection used for the
// restore. It never waits, so it cannot block a save that is waiting for that connection.
func (s *ConfigService) MarkRestored() {
	s.restores.Add(1)
}

// saveLocked needs s.mu. The count is the one read when the save started.
func (s *ConfigService) saveLocked(cfg schemas.ConfigFile, restores uint64) error {
	err := s.repo.SaveConfigIf(&cfg, func() error {
		if s.restores.Load() != restores {
			return ErrBackupRestored
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.publish(cfg, restores)
	return nil
}

func (s *ConfigService) Update(input *schemas.UpdateConfigInput) (*schemas.ConfigFile, error) {
	updated, err := s.update(input)
	if err == nil && s.logger != nil {
		s.logger.Info("App config updated successfully in SQLite app_settings table")
	}
	return updated, err
}

func (s *ConfigService) update(input *schemas.UpdateConfigInput) (*schemas.ConfigFile, error) {
	restores := s.restores.Load()
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cached.Load().restores != restores {
		// The restore is done but its settings were not loaded yet.
		if err := s.reloadLocked(); err != nil {
			return nil, fmt.Errorf("failed to load restored config: %w", err)
		}
	}
	updated := s.Get()
	updated.Apply(input)

	if input.AuthPassword != nil && strings.TrimSpace(*input.AuthPassword) != "" {
		hash, err := auth.HashPassword(*input.AuthPassword)
		if err != nil {
			return nil, fmt.Errorf("%w: failed to hash password: %v", ErrValidation, err)
		}
		updated.AuthPasswordHash = hash
	}

	if updated.AuthEnabled {
		updated.AuthUsername = strings.TrimSpace(updated.AuthUsername)
		if updated.AuthUsername == "" {
			return nil, fmt.Errorf("%w: username is required when authentication is enabled", ErrValidation)
		}
		if updated.AuthPasswordHash == "" {
			return nil, fmt.Errorf("%w: password must be set before enabling authentication", ErrValidation)
		}
		if updated.AuthSessionSecret == "" {
			secret, err := auth.GenerateRandomHex(32)
			if err != nil {
				return nil, fmt.Errorf("failed to generate session secret: %w", err)
			}
			updated.AuthSessionSecret = secret
		}
		if updated.AuthApiKey == "" {
			apiKey, err := auth.GenerateRandomHex(32)
			if err != nil {
				return nil, fmt.Errorf("failed to generate API key: %w", err)
			}
			updated.AuthApiKey = apiKey
		}
	}

	if err := s.saveLocked(updated, restores); err != nil {
		return nil, fmt.Errorf("failed to save updated config to repository: %w", err)
	}
	return &updated, nil
}

func (s *ConfigService) Save(cfg *schemas.ConfigFile) error {
	restores := s.restores.Load()
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cached.Load().restores != restores {
		// The caller changed a copy of settings that were replaced by a restore.
		return errors.Join(ErrBackupRestored, s.reloadLocked())
	}
	if err := s.saveLocked(*cfg, restores); err != nil {
		return fmt.Errorf("failed to save config to repository: %w", err)
	}
	return nil
}

func (s *ConfigService) Reload() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reloadLocked()
}

func (s *ConfigService) reloadLocked() error {
	restores := s.restores.Load()
	cfg, err := s.repo.GetConfig()
	if err != nil {
		return err
	}
	s.publish(*cfg, restores)
	return nil
}

func (s *ConfigService) MigrateLegacyConfigFile(legacyPath string) error {
	if _, err := os.Stat(legacyPath); os.IsNotExist(err) {
		return nil
	}

	if s.logger != nil {
		s.logger.Info("Legacy config file found, checking migration to SQLite database", slog.String("path", legacyPath))
	}

	file, err := os.Open(legacyPath)
	if err != nil {
		return fmt.Errorf("failed to open legacy config file: %w", err)
	}
	defer file.Close()

	var legacyConfig schemas.ConfigFile
	decoder := json.NewDecoder(file)
	if err := decoder.Decode(&legacyConfig); err != nil {
		return fmt.Errorf("failed to decode legacy config.json: %w", err)
	}
	file.Close()

	restores := s.restores.Load()
	s.mu.Lock()
	updated := s.Get()
	if legacyConfig.ProwlarrApiKey != "" {
		updated.ProwlarrApiKey = legacyConfig.ProwlarrApiKey
	}
	if legacyConfig.ProwlarrHost != "" {
		updated.ProwlarrHost = legacyConfig.ProwlarrHost
	}
	if legacyConfig.ProwlarrPort != "" {
		updated.ProwlarrPort = legacyConfig.ProwlarrPort
	}
	if legacyConfig.QBittorrentHost != "" {
		updated.QBittorrentHost = legacyConfig.QBittorrentHost
	}
	if legacyConfig.QBittorrentPort != "" {
		updated.QBittorrentPort = legacyConfig.QBittorrentPort
	}
	if legacyConfig.QBittorrentUsername != "" {
		updated.QBittorrentUsername = legacyConfig.QBittorrentUsername
	}
	if legacyConfig.QBittorrentPassword != "" {
		updated.QBittorrentPassword = legacyConfig.QBittorrentPassword
	}
	if legacyConfig.QBittorrentDownloadFolder != "" {
		updated.QBittorrentDownloadFolder = legacyConfig.QBittorrentDownloadFolder
	}
	if legacyConfig.ShowsFolder != "" {
		updated.ShowsFolder = legacyConfig.ShowsFolder
	}
	if legacyConfig.DefaultShowInfoFolder != "" {
		updated.DefaultShowInfoFolder = legacyConfig.DefaultShowInfoFolder
	}
	if legacyConfig.LinkMode != "" {
		updated.LinkMode = legacyConfig.LinkMode
	}
	if legacyConfig.TelegramBotApiKey != "" {
		updated.TelegramBotApiKey = legacyConfig.TelegramBotApiKey
	}
	if legacyConfig.TelegramChatID != "" {
		updated.TelegramChatID = legacyConfig.TelegramChatID
	}
	if legacyConfig.TelegramDailySummaryTime != "" {
		updated.TelegramDailySummaryTime = legacyConfig.TelegramDailySummaryTime
	}
	updated.TelegramDailySummaryEnabled = legacyConfig.TelegramDailySummaryEnabled
	updated.TelegramNotifyEmptySummary = legacyConfig.TelegramNotifyEmptySummary

	err = s.saveLocked(updated, restores)
	s.mu.Unlock()
	if err != nil {
		return fmt.Errorf("failed to save migrated config to database: %w", err)
	}

	if s.logger != nil {
		s.logger.Info("Successfully migrated legacy config.json to SQLite database")
	}

	bakPath := legacyPath + ".bak"
	if err := os.Rename(legacyPath, bakPath); err != nil {
		if s.logger != nil {
			s.logger.Warn("Could not rename legacy config.json to .bak", slog.String("error", err.Error()))
		}
	} else if s.logger != nil {
		s.logger.Info("Renamed legacy config.json to .bak", slog.String("bakPath", bakPath))
	}

	return nil
}

var _ ConfigServiceInterface = (*ConfigService)(nil)
