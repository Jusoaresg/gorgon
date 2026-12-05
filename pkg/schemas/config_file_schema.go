package schemas

import (
	"encoding/json"
	"strconv"
	"strings"
)

type ConfigFile struct {
	ProwlarrApiKey string `json:"prowlarrApiKey"`
	ProwlarrHost   string `json:"prowlarrHost"`
	ProwlarrPort   string `json:"prowlarrPort"`

	QBittorrentHost           string `json:"qBittorrentHost"`
	QBittorrentPort           string `json:"qBittorrentPort"`
	QBittorrentUsername       string `json:"qBittorrentUsername"`
	QBittorrentPassword       string `json:"qBittorrentPassword"`
	QBittorrentDownloadFolder string `json:"qBittorrentDownloadFolder"`

	AutoCleanOrphanedTorrents bool `json:"auto_clean_orphaned_torrents"`
	OrphanCleanupAgeHours     int  `json:"orphan_cleanup_age_hours"`

	AutoRemoveSeededTorrents bool    `json:"auto_remove_seeded_torrents"`
	SeedRatioLimit           float64 `json:"seed_ratio_limit"`
	SeedTimeMinutes          int     `json:"seed_time_minutes"`

	DefaultShowInfoFolder string `json:"defaultShowInfoFolder"`
	ShowsFolder           string `json:"showsFolder"`
	LinkMode              string `json:"linkMode"`
	EpisodeNamingTemplate string `json:"episodeNamingTemplate"`
	TelegramBotApiKey     string `json:"telegramBotApiKey"`
	TelegramChatID        string `json:"telegramChatID"`

	TelegramDailySummaryEnabled bool   `json:"telegramDailySummaryEnabled"`
	TelegramDailySummaryTime    string `json:"telegramDailySummaryTime"`
	TelegramNotifyEmptySummary  bool   `json:"telegramNotifyEmptySummary"`

	Timezone string `json:"timezone"`

	AuthEnabled       bool   `json:"authEnabled"`
	AuthUsername      string `json:"authUsername"`
	AuthPasswordHash  string `json:"-"`
	AuthApiKey        string `json:"authApiKey"`
	AuthSessionSecret string `json:"-"`
	AuthPublicHealth  bool   `json:"authPublicHealth"`

	AutoBackupEnabled       bool `json:"autoBackupEnabled"`
	AutoBackupIntervalHours int  `json:"autoBackupIntervalHours"`
	AutoBackupRetention     int  `json:"autoBackupRetention"`
}

type FlexBool bool

func (b *FlexBool) UnmarshalJSON(data []byte) error {
	s := strings.Trim(string(data), "\"")
	switch strings.ToLower(s) {
	case "true", "1", "on", "yes":
		*b = true
	case "false", "0", "off", "no", "null", "":
		*b = false
	default:
		var v bool
		if err := json.Unmarshal(data, &v); err != nil {
			return err
		}
		*b = FlexBool(v)
	}
	return nil
}

type FlexInt int

func (n *FlexInt) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(strings.Trim(string(data), "\""))
	if s == "" || strings.EqualFold(s, "null") {
		*n = 0
		return nil
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return err
	}
	*n = FlexInt(v)
	return nil
}

type FlexFloat64 float64

func (f *FlexFloat64) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(strings.Trim(string(data), "\""))
	if s == "" || strings.EqualFold(s, "null") {
		*f = 0
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	*f = FlexFloat64(v)
	return nil
}

// NOTE: For patch route
type UpdateConfigInput struct {
	ProwlarrApiKey *string `json:"prowlarrApiKey"`
	ProwlarrHost   *string `json:"prowlarrHost"`
	ProwlarrPort   *string `json:"prowlarrPort"`

	QBittorrentHost           *string `json:"qBittorrentHost"`
	QBittorrentPort           *string `json:"qBittorrentPort"`
	QBittorrentUsername       *string `json:"qBittorrentUsername"`
	QBittorrentPassword       *string `json:"qBittorrentPassword"`
	QBittorrentDownloadFolder *string `json:"qBittorrentDownloadFolder"`

	AutoCleanOrphanedTorrents *FlexBool `json:"auto_clean_orphaned_torrents"`
	OrphanCleanupAgeHours     *FlexInt  `json:"orphan_cleanup_age_hours"`

	AutoRemoveSeededTorrents *FlexBool    `json:"auto_remove_seeded_torrents"`
	SeedRatioLimit           *FlexFloat64 `json:"seed_ratio_limit"`
	SeedTimeMinutes          *FlexInt     `json:"seed_time_minutes"`

	DefaultShowInfoFolder *string `json:"defaultShowInfoFolder"`
	ShowsFolder           *string `json:"showsFolder"`
	LinkMode              *string `json:"linkMode"`
	EpisodeNamingTemplate *string `json:"episodeNamingTemplate"`
	TelegramBotApiKey     *string `json:"telegramBotApiKey"`
	TelegramChatID        *string `json:"telegramChatID"`

	TelegramDailySummaryEnabled *FlexBool `json:"telegramDailySummaryEnabled"`
	TelegramDailySummaryTime    *string   `json:"telegramDailySummaryTime"`
	TelegramNotifyEmptySummary  *FlexBool `json:"telegramNotifyEmptySummary"`

	Timezone *string `json:"timezone"`

	AuthEnabled      *FlexBool `json:"authEnabled"`
	AuthUsername     *string   `json:"authUsername"`
	AuthPassword     *string   `json:"authPassword"`
	AuthApiKey       *string   `json:"authApiKey"`
	AuthPublicHealth *FlexBool `json:"authPublicHealth"`

	AutoBackupEnabled       *FlexBool `json:"autoBackupEnabled"`
	AutoBackupIntervalHours *FlexInt  `json:"autoBackupIntervalHours"`
	AutoBackupRetention     *FlexInt  `json:"autoBackupRetention"`
}

func setString(dst *string, src *string) {
	if src != nil {
		*dst = *src
	}
}

func setBool(dst *bool, src *bool) {
	if src != nil {
		*dst = *src
	}
}

func setFlexBool(dst *bool, src *FlexBool) {
	if src != nil {
		*dst = bool(*src)
	}
}

func setFlexInt(dst *int, src *FlexInt) {
	if src != nil {
		*dst = int(*src)
	}
}

func setFlexFloat64(dst *float64, src *FlexFloat64) {
	if src != nil {
		*dst = float64(*src)
	}
}

func (c *ConfigFile) Apply(input *UpdateConfigInput) {
	setString(&c.ProwlarrApiKey, input.ProwlarrApiKey)
	setString(&c.ProwlarrHost, input.ProwlarrHost)
	setString(&c.ProwlarrPort, input.ProwlarrPort)

	setString(&c.QBittorrentHost, input.QBittorrentHost)
	setString(&c.QBittorrentPort, input.QBittorrentPort)
	setString(&c.QBittorrentUsername, input.QBittorrentUsername)
	setString(&c.QBittorrentPassword, input.QBittorrentPassword)
	setString(&c.QBittorrentDownloadFolder, input.QBittorrentDownloadFolder)

	setFlexBool(&c.AutoCleanOrphanedTorrents, input.AutoCleanOrphanedTorrents)
	setFlexInt(&c.OrphanCleanupAgeHours, input.OrphanCleanupAgeHours)
	if c.AutoCleanOrphanedTorrents && c.OrphanCleanupAgeHours < 1 {
		c.OrphanCleanupAgeHours = 1
	}

	setFlexBool(&c.AutoRemoveSeededTorrents, input.AutoRemoveSeededTorrents)
	setFlexFloat64(&c.SeedRatioLimit, input.SeedRatioLimit)
	if c.SeedRatioLimit < 0 {
		c.SeedRatioLimit = 0
	}
	setFlexInt(&c.SeedTimeMinutes, input.SeedTimeMinutes)
	if c.SeedTimeMinutes < 0 {
		c.SeedTimeMinutes = 0
	}

	setString(&c.DefaultShowInfoFolder, input.DefaultShowInfoFolder)
	setString(&c.ShowsFolder, input.ShowsFolder)
	setString(&c.LinkMode, input.LinkMode)
	setString(&c.EpisodeNamingTemplate, input.EpisodeNamingTemplate)

	setString(&c.TelegramBotApiKey, input.TelegramBotApiKey)
	setString(&c.TelegramChatID, input.TelegramChatID)

	setFlexBool(&c.TelegramDailySummaryEnabled, input.TelegramDailySummaryEnabled)
	setString(&c.TelegramDailySummaryTime, input.TelegramDailySummaryTime)
	setFlexBool(&c.TelegramNotifyEmptySummary, input.TelegramNotifyEmptySummary)

	setString(&c.Timezone, input.Timezone)

	setFlexBool(&c.AuthEnabled, input.AuthEnabled)
	setString(&c.AuthUsername, input.AuthUsername)
	setString(&c.AuthApiKey, input.AuthApiKey)
	setFlexBool(&c.AuthPublicHealth, input.AuthPublicHealth)

	setFlexBool(&c.AutoBackupEnabled, input.AutoBackupEnabled)
	setFlexInt(&c.AutoBackupIntervalHours, input.AutoBackupIntervalHours)
	if c.AutoBackupIntervalHours < 1 {
		c.AutoBackupIntervalHours = 24
	}
	setFlexInt(&c.AutoBackupRetention, input.AutoBackupRetention)
	if c.AutoBackupRetention < 1 {
		c.AutoBackupRetention = 7
	}
}
