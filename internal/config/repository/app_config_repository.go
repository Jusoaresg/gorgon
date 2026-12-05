package repository

import (
	"strconv"
	"strings"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/utils"
)

const (
	KeyProwlarrApiKey              = "prowlarr.api_key"
	KeyProwlarrHost                = "prowlarr.host"
	KeyProwlarrPort                = "prowlarr.port"
	KeyQBittorrentHost             = "qbittorrent.host"
	KeyQBittorrentPort             = "qbittorrent.port"
	KeyQBittorrentUsername         = "qbittorrent.username"
	KeyQBittorrentPassword         = "qbittorrent.password"
	KeyQBittorrentDownloadFolder   = "qbittorrent.download_folder"
	KeyQBittorrentAutoCleanOrphans  = "qbittorrent.auto_clean_orphaned_torrents"
	KeyQBittorrentOrphanCleanupAge  = "qbittorrent.orphan_cleanup_age_hours"
	KeyQBittorrentAutoRemoveSeeded  = "qbittorrent.auto_remove_seeded_torrents"
	KeyQBittorrentSeedRatioLimit    = "qbittorrent.seed_ratio_limit"
	KeyQBittorrentSeedTimeMinutes   = "qbittorrent.seed_time_minutes"
	KeyStorageShowsFolder           = "storage.shows_folder"
	KeyStorageDefaultShowInfo       = "storage.default_show_info_folder"
	KeyStorageLinkMode              = "storage.link_mode"
	KeyStorageEpisodeNamingTemplate = "storage.episode_naming_template"
	KeyTelegramBotApiKey           = "telegram.bot_api_key"
	KeyTelegramChatID              = "telegram.chat_id"
	KeyTelegramDailySummaryEnabled = "telegram.daily_summary_enabled"
	KeyTelegramDailySummaryTime    = "telegram.daily_summary_time"
	KeyTelegramNotifyEmptySummary  = "telegram.notify_empty_summary"
	KeyGeneralTimezone             = "general.timezone"
)

const (
	CategoryGeneral     = "general"
	CategoryProwlarr    = "prowlarr"
	CategoryQBittorrent = "qbittorrent"
	CategoryStorage     = "storage"
	CategoryTelegram    = "telegram"
)

var KeyCategoryMap = map[string]string{
	KeyProwlarrApiKey:              CategoryProwlarr,
	KeyProwlarrHost:                CategoryProwlarr,
	KeyProwlarrPort:                CategoryProwlarr,
	KeyQBittorrentHost:             CategoryQBittorrent,
	KeyQBittorrentPort:             CategoryQBittorrent,
	KeyQBittorrentUsername:         CategoryQBittorrent,
	KeyQBittorrentPassword:         CategoryQBittorrent,
	KeyQBittorrentDownloadFolder:   CategoryQBittorrent,
	KeyQBittorrentAutoCleanOrphans:  CategoryQBittorrent,
	KeyQBittorrentOrphanCleanupAge:  CategoryQBittorrent,
	KeyQBittorrentAutoRemoveSeeded:  CategoryQBittorrent,
	KeyQBittorrentSeedRatioLimit:    CategoryQBittorrent,
	KeyQBittorrentSeedTimeMinutes:   CategoryQBittorrent,
	KeyStorageShowsFolder:           CategoryStorage,
	KeyStorageDefaultShowInfo:       CategoryStorage,
	KeyStorageLinkMode:              CategoryStorage,
	KeyStorageEpisodeNamingTemplate: CategoryStorage,
	KeyTelegramBotApiKey:           CategoryTelegram,
	KeyTelegramChatID:              CategoryTelegram,
	KeyTelegramDailySummaryEnabled: CategoryTelegram,
	KeyTelegramDailySummaryTime:    CategoryTelegram,
	KeyTelegramNotifyEmptySummary:  CategoryTelegram,
	KeyGeneralTimezone:             CategoryGeneral,
}

type SettingRow struct {
	Key       string `db:"key"`
	Value     string `db:"value"`
	Category  string `db:"category"`
	UpdatedAt int64  `db:"updated_at"`
}

type AppConfigRepositoryInterface interface {
	GetAll() (map[string]string, error)
	GetConfig() (*schemas.ConfigFile, error)
	SaveConfig(config *schemas.ConfigFile) error
	SaveKey(key, value, category string) error
	HasAnyConfig() (bool, error)
}

type AppConfigRepository struct {
	db       *sqlx.DB
	inDocker bool
}

func NewAppConfigRepository(db *sqlx.DB, inDocker bool) *AppConfigRepository {
	return &AppConfigRepository{
		db:       db,
		inDocker: inDocker,
	}
}

func (r *AppConfigRepository) GetAll() (map[string]string, error) {
	var rows []SettingRow
	err := r.db.Select(&rows, "SELECT key, value, category, updated_at FROM app_settings")
	if err != nil {
		return nil, err
	}

	result := make(map[string]string, len(rows))
	for _, row := range rows {
		result[row.Key] = row.Value
	}
	return result, nil
}

func (r *AppConfigRepository) HasAnyConfig() (bool, error) {
	var count int
	err := r.db.Get(&count, `
		SELECT COUNT(*) FROM app_settings
		WHERE key IN (
			'prowlarr.api_key', 'prowlarr.host', 'telegram.bot_api_key', 'qbittorrent.host'
		)
	`)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *AppConfigRepository) GetConfig() (*schemas.ConfigFile, error) {
	cfg := DefaultConfigFile(r.inDocker)
	m, err := r.GetAll()
	if err != nil {
		return &cfg, nil
	}

	if val, ok := m[KeyProwlarrApiKey]; ok {
		cfg.ProwlarrApiKey = val
	}
	if val, ok := m[KeyProwlarrHost]; ok {
		cfg.ProwlarrHost = val
	}
	if val, ok := m[KeyProwlarrPort]; ok {
		cfg.ProwlarrPort = val
	}
	if val, ok := m[KeyQBittorrentHost]; ok {
		cfg.QBittorrentHost = val
	}
	if val, ok := m[KeyQBittorrentPort]; ok {
		cfg.QBittorrentPort = val
	}
	if val, ok := m[KeyQBittorrentUsername]; ok {
		cfg.QBittorrentUsername = val
	}
	if val, ok := m[KeyQBittorrentPassword]; ok {
		cfg.QBittorrentPassword = val
	}
	if val, ok := m[KeyQBittorrentDownloadFolder]; ok {
		cfg.QBittorrentDownloadFolder = val
	}
	if val, ok := m[KeyQBittorrentAutoCleanOrphans]; ok {
		cfg.AutoCleanOrphanedTorrents = parseBool(val, false)
	}
	if val, ok := m[KeyQBittorrentOrphanCleanupAge]; ok {
		if n, err := strconv.Atoi(val); err == nil {
			if n < 1 {
				n = 1
			}
			cfg.OrphanCleanupAgeHours = n
		}
	}
	if val, ok := m[KeyQBittorrentAutoRemoveSeeded]; ok {
		cfg.AutoRemoveSeededTorrents = parseBool(val, false)
	}
	if val, ok := m[KeyQBittorrentSeedRatioLimit]; ok {
		if r, err := strconv.ParseFloat(val, 64); err == nil {
			if r < 0 {
				r = 0
			}
			cfg.SeedRatioLimit = r
		}
	}
	if val, ok := m[KeyQBittorrentSeedTimeMinutes]; ok {
		if mins, err := strconv.Atoi(val); err == nil {
			if mins < 0 {
				mins = 0
			}
			cfg.SeedTimeMinutes = mins
		}
	}
	if val, ok := m[KeyStorageShowsFolder]; ok {
		cfg.ShowsFolder = val
	}
	if val, ok := m[KeyStorageDefaultShowInfo]; ok {
		cfg.DefaultShowInfoFolder = val
	}
	if val, ok := m[KeyStorageLinkMode]; ok && (val == "hardlink" || val == "symlink") {
		cfg.LinkMode = val
	}
	if val, ok := m[KeyStorageEpisodeNamingTemplate]; ok && strings.TrimSpace(val) != "" {
		cfg.EpisodeNamingTemplate = strings.TrimSpace(val)
	}
	if val, ok := m[KeyTelegramBotApiKey]; ok {
		cfg.TelegramBotApiKey = val
	}
	if val, ok := m[KeyTelegramChatID]; ok {
		cfg.TelegramChatID = val
	}
	if val, ok := m[KeyTelegramDailySummaryEnabled]; ok {
		cfg.TelegramDailySummaryEnabled = parseBool(val, true)
	}
	if val, ok := m[KeyTelegramDailySummaryTime]; ok {
		cfg.TelegramDailySummaryTime = val
	}
	if val, ok := m[KeyTelegramNotifyEmptySummary]; ok {
		cfg.TelegramNotifyEmptySummary = parseBool(val, true)
	}
	if val, ok := m[KeyGeneralTimezone]; ok {
		cfg.Timezone = val
	}

	return &cfg, nil
}

func (r *AppConfigRepository) SaveConfig(config *schemas.ConfigFile) error {
	linkMode := config.LinkMode
	if linkMode != "hardlink" {
		linkMode = "symlink"
	}

	orphanCleanupAgeHours := config.OrphanCleanupAgeHours
	if orphanCleanupAgeHours < 1 {
		if config.AutoCleanOrphanedTorrents {
			orphanCleanupAgeHours = 1
		} else {
			orphanCleanupAgeHours = 24
		}
	}

	namingTemplate := strings.TrimSpace(config.EpisodeNamingTemplate)
	if namingTemplate == "" {
		namingTemplate = utils.DefaultEpisodeNamingTemplate
	}

	seedRatioLimit := config.SeedRatioLimit
	if seedRatioLimit < 0 {
		seedRatioLimit = 0
	}
	seedTimeMinutes := config.SeedTimeMinutes
	if seedTimeMinutes < 0 {
		seedTimeMinutes = 0
	}

	items := map[string]string{
		KeyProwlarrApiKey:               config.ProwlarrApiKey,
		KeyProwlarrHost:                 config.ProwlarrHost,
		KeyProwlarrPort:                 config.ProwlarrPort,
		KeyQBittorrentHost:              config.QBittorrentHost,
		KeyQBittorrentPort:              config.QBittorrentPort,
		KeyQBittorrentUsername:          config.QBittorrentUsername,
		KeyQBittorrentPassword:          config.QBittorrentPassword,
		KeyQBittorrentDownloadFolder:    config.QBittorrentDownloadFolder,
		KeyQBittorrentAutoCleanOrphans:  strconv.FormatBool(config.AutoCleanOrphanedTorrents),
		KeyQBittorrentOrphanCleanupAge:  strconv.Itoa(orphanCleanupAgeHours),
		KeyQBittorrentAutoRemoveSeeded:  strconv.FormatBool(config.AutoRemoveSeededTorrents),
		KeyQBittorrentSeedRatioLimit:    strconv.FormatFloat(seedRatioLimit, 'f', -1, 64),
		KeyQBittorrentSeedTimeMinutes:   strconv.Itoa(seedTimeMinutes),
		KeyStorageShowsFolder:           config.ShowsFolder,
		KeyStorageDefaultShowInfo:       config.DefaultShowInfoFolder,
		KeyStorageLinkMode:              linkMode,
		KeyStorageEpisodeNamingTemplate: namingTemplate,
		KeyTelegramBotApiKey:           config.TelegramBotApiKey,
		KeyTelegramChatID:              config.TelegramChatID,
		KeyTelegramDailySummaryEnabled: strconv.FormatBool(config.TelegramDailySummaryEnabled),
		KeyTelegramDailySummaryTime:    config.TelegramDailySummaryTime,
		KeyTelegramNotifyEmptySummary:  strconv.FormatBool(config.TelegramNotifyEmptySummary),
		KeyGeneralTimezone:             config.Timezone,
	}

	tx, err := r.db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	query := `
		INSERT INTO app_settings (key, value, category, updated_at)
		VALUES (?, ?, ?, unixepoch())
		ON CONFLICT(key) DO UPDATE SET
			value = excluded.value,
			category = excluded.category,
			updated_at = unixepoch()
	`

	for key, value := range items {
		cat := KeyCategoryMap[key]
		if _, err := tx.Exec(query, key, value, cat); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (r *AppConfigRepository) SaveKey(key, value, category string) error {
	query := `
		INSERT INTO app_settings (key, value, category, updated_at)
		VALUES (?, ?, ?, unixepoch())
		ON CONFLICT(key) DO UPDATE SET
			value = excluded.value,
			category = excluded.category,
			updated_at = unixepoch()
	`
	_, err := r.db.Exec(query, key, value, category)
	return err
}

func parseBool(val string, defaultVal bool) bool {
	if b, err := strconv.ParseBool(val); err == nil {
		return b
	}
	switch val {
	case "1", "yes", "on":
		return true
	case "0", "no", "off":
		return false
	default:
		return defaultVal
	}
}

func DefaultConfigFile(inDocker bool) schemas.ConfigFile {
	cfg := schemas.ConfigFile{
		ProwlarrApiKey:              "",
		ProwlarrHost:                "",
		ProwlarrPort:                "",
		QBittorrentHost:             "",
		QBittorrentPort:             "",
		QBittorrentUsername:         "",
		QBittorrentPassword:         "",
		QBittorrentDownloadFolder:   "downloads",
		AutoCleanOrphanedTorrents:   false,
		OrphanCleanupAgeHours:       24,
		AutoRemoveSeededTorrents:    false,
		SeedRatioLimit:              0,
		SeedTimeMinutes:             0,
		DefaultShowInfoFolder:       "shows",
		ShowsFolder:                 "/home/user/Videos/shows",
		LinkMode:                    "symlink",
		EpisodeNamingTemplate:       utils.DefaultEpisodeNamingTemplate,
		TelegramBotApiKey:           "",
		TelegramChatID:              "",
		TelegramDailySummaryEnabled: true,
		TelegramDailySummaryTime:    "08:00",
		TelegramNotifyEmptySummary:  true,
		Timezone:                    "",
	}

	if inDocker {
		cfg.QBittorrentDownloadFolder = "/downloads"
		cfg.ShowsFolder = "/shows"
		cfg.DefaultShowInfoFolder = "/app/assets/shows"
		cfg.ProwlarrHost = "http://gorgon-prowlarr"
		cfg.ProwlarrPort = "9696"
		cfg.QBittorrentHost = "http://gorgon-qbittorrent"
		cfg.QBittorrentPort = "9191"
		cfg.QBittorrentUsername = "admin"
	}

	return cfg
}

var _ AppConfigRepositoryInterface = (*AppConfigRepository)(nil)
