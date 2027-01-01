package health

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/external/qbittorrent/schema"
	qbittorrentService "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	downloadsService "github.com/jusoaresg/gorgon/internal/downloads/service"
	"github.com/jusoaresg/gorgon/pkg/schemas"
)

const (
	StatusHealthy      = "healthy"
	StatusDegraded     = "degraded"
	StatusUnhealthy    = "unhealthy"
	StatusUnconfigured = "unconfigured"

	OrphanAlertThreshold = 10
)

type ServiceCheck struct {
	Name      string `json:"name"`
	Status    string `json:"status"`
	Message   string `json:"message"`
	LatencyMs int64  `json:"latency_ms"`
}

type HealthAlert struct {
	Severity string `json:"severity"` // "warning", "error"
	Code     string `json:"code"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
}

type SystemHealth struct {
	OverallStatus   string         `json:"overall_status"`
	CheckedAt       int64          `json:"checked_at"`
	Services        []ServiceCheck `json:"services"`
	Disks           []DiskUsage    `json:"disks"`
	Workers         []WorkerStatus `json:"workers"`
	Alerts          []HealthAlert  `json:"alerts"`
	SnatchedStuck   int            `json:"snatched_stuck"`
	OrphanCount     int            `json:"orphan_count"`
	ActiveBlacklist int            `json:"active_blacklist"`
}

type Service struct {
	db            *sqlx.DB
	logger        *slog.Logger
	tracker       *WorkerTracker
	httpClient    *http.Client
	cfgProvider   func() schemas.ConfigFile
	baseDir       string
	prowlarrFn    func(ctx context.Context, cfg schemas.ConfigFile) ServiceCheck
	qbitFn        func(ctx context.Context, cfg schemas.ConfigFile) ServiceCheck
	telegramFn    func(ctx context.Context, cfg schemas.ConfigFile) ServiceCheck
	orphanCountFn func(ctx context.Context, cfg schemas.ConfigFile) (int, error)
	diskCheckFn   func(label, targetPath, baseDir string) DiskUsage
}

func NewService(db *sqlx.DB, logger *slog.Logger) *Service {
	s := &Service{
		db:          db,
		logger:      logger,
		tracker:     DefaultTracker(),
		httpClient:  &http.Client{Timeout: 3 * time.Second},
		cfgProvider: config.GetAppConfig,
		baseDir:     config.BaseDir,
	}
	s.prowlarrFn = s.checkProwlarr
	s.qbitFn = s.checkQBittorrent
	s.telegramFn = s.checkTelegram
	s.orphanCountFn = s.countOrphanTorrents
	s.diskCheckFn = CheckDiskUsage
	return s
}

func (s *Service) SetDiskChecker(fn func(label, targetPath, baseDir string) DiskUsage) {
	if fn != nil {
		s.diskCheckFn = fn
	}
}

func (s *Service) SetConfigProvider(fn func() schemas.ConfigFile) {
	s.cfgProvider = fn
}

func (s *Service) SetBaseDir(dir string) {
	s.baseDir = dir
}

func (s *Service) SetTracker(t *WorkerTracker) {
	s.tracker = t
}

func (s *Service) SetServiceCheckers(
	prowlarrFn func(ctx context.Context, cfg schemas.ConfigFile) ServiceCheck,
	qbitFn func(ctx context.Context, cfg schemas.ConfigFile) ServiceCheck,
	telegramFn func(ctx context.Context, cfg schemas.ConfigFile) ServiceCheck,
	orphanCountFn func(ctx context.Context, cfg schemas.ConfigFile) (int, error),
) {
	if prowlarrFn != nil {
		s.prowlarrFn = prowlarrFn
	}
	if qbitFn != nil {
		s.qbitFn = qbitFn
	}
	if telegramFn != nil {
		s.telegramFn = telegramFn
	}
	if orphanCountFn != nil {
		s.orphanCountFn = orphanCountFn
	}
}

func (s *Service) Check(ctx context.Context) SystemHealth {
	cfg := s.cfgProvider()
	now := time.Now()

	prowlarrCheck := s.prowlarrFn(ctx, cfg)
	qbitCheck := s.qbitFn(ctx, cfg)
	telegramCheck := s.telegramFn(ctx, cfg)

	services := []ServiceCheck{prowlarrCheck, qbitCheck, telegramCheck}

	disks := []DiskUsage{
		s.diskCheckFn("Downloads", cfg.QBittorrentDownloadFolder, s.baseDir),
		s.diskCheckFn("Shows", cfg.ShowsFolder, s.baseDir),
	}

	workers := s.tracker.Snapshot()
	s.hydratePersistedWorkerRuns(workers)

	snatchedStuck, activeBlacklist := s.queryDBHealthMetrics(now.Unix())

	orphanCount := 0
	if qbitCheck.Status == StatusHealthy && s.orphanCountFn != nil {
		if count, err := s.orphanCountFn(ctx, cfg); err == nil {
			orphanCount = count
		}
	}

	alerts := make([]HealthAlert, 0)

	if prowlarrCheck.Status == StatusUnhealthy {
		alerts = append(alerts, HealthAlert{
			Severity: "error",
			Code:     "prowlarr_unreachable",
			Title:    "Prowlarr Unreachable",
			Detail:   prowlarrCheck.Message,
		})
	}
	if qbitCheck.Status == StatusUnhealthy {
		alerts = append(alerts, HealthAlert{
			Severity: "error",
			Code:     "qbittorrent_unreachable",
			Title:    "qBittorrent Unreachable",
			Detail:   qbitCheck.Message,
		})
	}
	if telegramCheck.Status == StatusUnhealthy {
		alerts = append(alerts, HealthAlert{
			Severity: "warning",
			Code:     "telegram_unreachable",
			Title:    "Telegram Bot Unreachable",
			Detail:   telegramCheck.Message,
		})
	}

	for _, w := range workers {
		if w.Key == WorkerVerifyDeleted && w.Status == StatusDegraded {
			alerts = append(alerts, HealthAlert{
				Severity: "warning",
				Code:     "verify_deleted_incomplete",
				Title:    "Some Episodes Could Not Be Checked",
				Detail:   w.Detail,
			})
		}
		if w.Key == WorkerTVMazeSync && w.Status == "error" {
			alerts = append(alerts, HealthAlert{
				Severity: "warning",
				Code:     "tvmaze_sync_failed",
				Title:    "Show Information Is Not Up To Date",
				Detail:   w.Detail,
			})
		}
	}

	for _, d := range disks {
		if d.Status == StatusUnhealthy {
			detail := d.Error
			if detail == "" {
				detail = fmt.Sprintf("%s is at %.1f%% capacity", d.Path, d.UsedPercent)
			}
			alerts = append(alerts, HealthAlert{
				Severity: "error",
				Code:     "disk_critical",
				Title:    fmt.Sprintf("%s Volume Critical", d.Label),
				Detail:   detail,
			})
		} else if d.Status == StatusDegraded {
			alerts = append(alerts, HealthAlert{
				Severity: "warning",
				Code:     "disk_low",
				Title:    fmt.Sprintf("%s Volume Low Space", d.Label),
				Detail:   fmt.Sprintf("%s is at %.1f%% capacity", d.Path, d.UsedPercent),
			})
		}
	}

	if snatchedStuck > 0 {
		alerts = append(alerts, HealthAlert{
			Severity: "warning",
			Code:     "snatched_failing",
			Title:    "Stalled / Failing Snatched Episodes",
			Detail:   fmt.Sprintf("%d snatched episode(s) are stalled or failing repeated imports", snatchedStuck),
		})
	}

	if orphanCount >= OrphanAlertThreshold {
		alerts = append(alerts, HealthAlert{
			Severity: "warning",
			Code:     "orphans_accumulated",
			Title:    "Accumulated Orphaned Torrents",
			Detail:   fmt.Sprintf("%d orphaned torrents detected in qBittorrent (threshold: %d)", orphanCount, OrphanAlertThreshold),
		})
	}

	overall := computeOverallStatus(services, disks, alerts)

	return SystemHealth{
		OverallStatus:   overall,
		CheckedAt:       now.Unix(),
		Services:        services,
		Disks:           disks,
		Workers:         workers,
		Alerts:          alerts,
		SnatchedStuck:   snatchedStuck,
		OrphanCount:     orphanCount,
		ActiveBlacklist: activeBlacklist,
	}
}

func computeOverallStatus(services []ServiceCheck, disks []DiskUsage, alerts []HealthAlert) string {
	for _, a := range alerts {
		if a.Severity == "error" {
			return StatusUnhealthy
		}
	}
	for _, d := range disks {
		if d.Status == StatusUnhealthy {
			return StatusUnhealthy
		}
	}
	for _, svc := range services {
		if svc.Status == StatusUnhealthy && svc.Name != "Telegram" {
			return StatusUnhealthy
		}
	}

	if len(alerts) > 0 {
		return StatusDegraded
	}
	for _, d := range disks {
		if d.Status == StatusDegraded {
			return StatusDegraded
		}
	}
	for _, svc := range services {
		if svc.Status == StatusDegraded || svc.Status == StatusUnhealthy {
			return StatusDegraded
		}
	}
	return StatusHealthy
}

func (s *Service) hydratePersistedWorkerRuns(workers []WorkerStatus) {
	if s.db == nil {
		return
	}
	for i := range workers {
		if workers[i].Key == WorkerTVMazeSync && workers[i].LastRunAt == 0 {
			var raw string
			if err := s.db.Get(&raw, "SELECT value FROM app_settings WHERE key = 'tvmaze_last_update'"); err == nil && raw != "" {
				if ts, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); err == nil && ts > 0 {
					workers[i].LastRunAt = ts
					workers[i].Status = "ok"
				}
			}
		}
	}
}

func (s *Service) queryDBHealthMetrics(now int64) (snatchedStuck int, activeBlacklist int) {
	if s.db == nil {
		return 0, 0
	}

	// Count SNATCHED episodes that either have a stalled torrent or >= 2 active blacklist entries
	_ = s.db.Get(&snatchedStuck, `
		SELECT COUNT(DISTINCT e.id)
		FROM episodes e
		LEFT JOIN episode_torrents et ON et.episode_id = e.id
		WHERE LOWER(e.tracking) = 'snatched'
		  AND (
		    (et.stalled_since IS NOT NULL AND et.stalled_since > 0)
		    OR (
		      SELECT COUNT(*) FROM release_blacklist rb
		      WHERE rb.episode_id = e.id
		        AND (rb.expires_at IS NULL OR rb.expires_at = 0 OR rb.expires_at > ?)
		    ) >= 2
		  )
	`, now)

	_ = s.db.Get(&activeBlacklist, `
		SELECT COUNT(*) FROM release_blacklist
		WHERE expires_at IS NULL OR expires_at = 0 OR expires_at > ?
	`, now)

	return snatchedStuck, activeBlacklist
}

func buildBaseURL(host, port string) string {
	h := strings.TrimRight(strings.TrimSpace(host), "/")
	p := strings.TrimSpace(port)
	if h == "" {
		return ""
	}
	if !strings.HasPrefix(h, "http://") && !strings.HasPrefix(h, "https://") {
		h = "http://" + h
	}
	if p != "" && !strings.HasSuffix(h, ":"+p) {
		u, err := url.Parse(h)
		if err == nil && u.Port() == "" {
			h = h + ":" + p
		}
	}
	return h
}

func (s *Service) checkProwlarr(ctx context.Context, cfg schemas.ConfigFile) ServiceCheck {
	base := buildBaseURL(cfg.ProwlarrHost, cfg.ProwlarrPort)
	if base == "" {
		return ServiceCheck{Name: "Prowlarr", Status: StatusUnconfigured, Message: "Host not configured"}
	}

	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/system/status", nil)
	if err != nil {
		return ServiceCheck{Name: "Prowlarr", Status: StatusUnhealthy, Message: err.Error()}
	}
	if cfg.ProwlarrApiKey != "" {
		req.Header.Set("X-Api-Key", cfg.ProwlarrApiKey)
	}

	resp, err := s.httpClient.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return ServiceCheck{Name: "Prowlarr", Status: StatusUnhealthy, Message: err.Error(), LatencyMs: latency}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return ServiceCheck{Name: "Prowlarr", Status: StatusHealthy, Message: "Connected", LatencyMs: latency}
	}
	return ServiceCheck{
		Name:      "Prowlarr",
		Status:    StatusUnhealthy,
		Message:   fmt.Sprintf("HTTP %d", resp.StatusCode),
		LatencyMs: latency,
	}
}

func (s *Service) checkQBittorrent(ctx context.Context, cfg schemas.ConfigFile) ServiceCheck {
	qbitSvc, err := qbittorrentService.NewQBittorrentServiceFromConfig(cfg, s.logger)
	var missingHost *qbittorrentService.QBittorrentHostPortNotSet
	if errors.As(err, &missingHost) {
		return ServiceCheck{Name: "qBittorrent", Status: StatusUnconfigured, Message: "Host not configured"}
	}
	if err != nil {
		return ServiceCheck{Name: "qBittorrent", Status: StatusUnhealthy, Message: err.Error()}
	}

	ctx, cancel := context.WithTimeout(ctx, s.httpClient.Timeout)
	defer cancel()
	start := time.Now()
	err = qbitSvc.CheckConnectionContext(ctx)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return ServiceCheck{Name: "qBittorrent", Status: StatusUnhealthy, Message: err.Error(), LatencyMs: latency}
	}
	return ServiceCheck{Name: "qBittorrent", Status: StatusHealthy, Message: "Connected", LatencyMs: latency}
}

// telegramErrorMessage describes a failed request without its URL, because the URL contains the
// bot token and this message is shown on the health page.
func telegramErrorMessage(err error) string {
	var urlErr *url.Error
	if !errors.As(err, &urlErr) {
		return "Could not reach Telegram"
	}
	if urlErr.Timeout() {
		return "Telegram took too long to answer"
	}
	return fmt.Sprintf("Could not reach Telegram: %v", urlErr.Err)
}

func (s *Service) checkTelegram(ctx context.Context, cfg schemas.ConfigFile) ServiceCheck {
	token := strings.TrimSpace(cfg.TelegramBotApiKey)
	if token == "" {
		return ServiceCheck{Name: "Telegram", Status: StatusUnconfigured, Message: "Bot token not configured"}
	}

	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.telegram.org/bot"+token+"/getMe", nil)
	if err != nil {
		return ServiceCheck{Name: "Telegram", Status: StatusUnhealthy, Message: "Bot token is not valid"}
	}

	resp, err := s.httpClient.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return ServiceCheck{Name: "Telegram", Status: StatusUnhealthy, Message: telegramErrorMessage(err), LatencyMs: latency}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	if resp.StatusCode == http.StatusOK {
		return ServiceCheck{Name: "Telegram", Status: StatusHealthy, Message: "Connected", LatencyMs: latency}
	}
	return ServiceCheck{
		Name:      "Telegram",
		Status:    StatusUnhealthy,
		Message:   fmt.Sprintf("HTTP %d", resp.StatusCode),
		LatencyMs: latency,
	}
}

func (s *Service) countOrphanTorrents(_ context.Context, cfg schemas.ConfigFile) (int, error) {
	if s.db == nil {
		return 0, nil
	}
	qbitSvc, err := qbittorrentService.NewQBittorrentServiceFromConfig(cfg, s.logger)
	if err != nil {
		return 0, err
	}
	var torrents []schema.CheckTorrentResponse
	if err := qbitSvc.CheckTorrentsWithCategory("all", "gorgon", &torrents); err != nil {
		return 0, err
	}
	dlSvc := downloadsService.NewDownloadsService(s.db, s.logger)
	orphans, err := dlSvc.FindOrphanedTorrents(torrents, 0, time.Now())
	if err != nil {
		return 0, err
	}
	return len(orphans), nil
}
