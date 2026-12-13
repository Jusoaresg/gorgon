package web

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jusoaresg/gorgon/internal/logging"
	"github.com/jusoaresg/gorgon/views"
	"github.com/labstack/echo/v4"
)

type Handler struct {
	mgr        *logging.Manager
	logsDir    string
	locationFn func() *time.Location
}

func NewHandler(mgr *logging.Manager, logsDir string, locationFn func() *time.Location) *Handler {
	if locationFn == nil {
		locationFn = func() *time.Location { return time.Local }
	}
	return &Handler{
		mgr:        mgr,
		logsDir:    logsDir,
		locationFn: locationFn,
	}
}

type LogsPageData struct {
	Entries             []logging.Entry
	Level               string
	Component           string
	Search              string
	Range               string
	ShowID              int64
	EpisodeID           int64
	TraceID             string
	PageSize            int
	TotalEntries        int
	HasMore             bool
	NextBeforeID        int64
	Components          []string
	TotalStored         int64
	DBSize              string
	WarnLast24h         int64
	ErrorLast24h        int64
	RetentionDays       int
	RetentionRows       int
	LegacyCount         int
	LegacySize          string
	ActiveLevel         string
	LevelExpiresSeconds int
}

func (d LogsPageData) BaseQuery(view string) string {
	v := url.Values{}
	if view != "" {
		v.Set("view", view)
	}
	if d.Level != "" {
		v.Set("level", d.Level)
	}
	if d.Component != "" {
		v.Set("component", d.Component)
	}
	if d.Search != "" {
		v.Set("search", d.Search)
	}
	if d.Range != "" {
		v.Set("range", d.Range)
	}
	if d.ShowID > 0 {
		v.Set("show_id", strconv.FormatInt(d.ShowID, 10))
	}
	if d.EpisodeID > 0 {
		v.Set("episode_id", strconv.FormatInt(d.EpisodeID, 10))
	}
	if d.TraceID != "" {
		v.Set("trace_id", d.TraceID)
	}
	return v.Encode()
}

func (d LogsPageData) LoadMoreURL() string {
	q := d.BaseQuery("log-more")
	if q != "" {
		q += "&"
	}
	return "/logs?" + q + "before_id=" + strconv.FormatInt(d.NextBeforeID, 10) + "&pageSize=" + strconv.Itoa(d.PageSize)
}

func (d LogsPageData) StreamURL() string {
	q := d.BaseQuery("")
	if q == "" {
		return "/logs/stream"
	}
	return "/logs/stream?" + q
}

func (d LogsPageData) ExportURL(format string) string {
	q := d.BaseQuery("")
	if q != "" {
		q += "&"
	}
	return "/logs/export?" + q + "format=" + url.QueryEscape(format)
}

func (h *Handler) buildFilter(c echo.Context) (logging.QueryFilter, string) {
	rangeParam := strings.TrimSpace(c.QueryParam("range"))
	pageSize := 100
	if ps, err := strconv.Atoi(c.QueryParam("pageSize")); err == nil && ps > 0 {
		pageSize = ps
	}
	if pageSize > 500 {
		pageSize = 500
	}

	var showID int64
	if raw := strings.TrimSpace(c.QueryParam("show_id")); raw != "" {
		if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 {
			showID = id
		}
	}

	var episodeID int64
	if raw := strings.TrimSpace(c.QueryParam("episode_id")); raw != "" {
		if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 {
			episodeID = id
		}
	}

	var beforeID int64
	if raw := strings.TrimSpace(c.QueryParam("before_id")); raw != "" {
		if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 {
			beforeID = id
		}
	}

	f := logging.QueryFilter{
		Level:     strings.ToUpper(strings.TrimSpace(c.QueryParam("level"))),
		Component: strings.TrimSpace(c.QueryParam("component")),
		Search:    strings.TrimSpace(c.QueryParam("search")),
		ShowID:    showID,
		EpisodeID: episodeID,
		TraceID:   strings.TrimSpace(c.QueryParam("trace_id")),
		BeforeID:  beforeID,
		Page:      1,
		PageSize:  pageSize,
	}

	if since := parseRangeSince(rangeParam); since != nil {
		f.Since = since
	}
	return f, rangeParam
}

func parseRangeSince(r string) *time.Time {
	now := time.Now()
	var d time.Duration
	switch strings.ToLower(strings.TrimSpace(r)) {
	case "15m":
		d = 15 * time.Minute
	case "1h":
		d = time.Hour
	case "6h":
		d = 6 * time.Hour
	case "24h":
		d = 24 * time.Hour
	case "7d":
		d = 7 * 24 * time.Hour
	default:
		return nil
	}
	t := now.Add(-d)
	return &t
}

// LogsPage renders the main /logs page or the infinite-scroll log-more partial.
func (h *Handler) LogsPage(c echo.Context) error {
	filter, rangeParam := h.buildFilter(c)
	loc := h.locationFn()
	isPartialMore := c.QueryParam("view") == "log-more"

	var result logging.QueryResult
	var stats logging.StoreStats
	var levelStatus logging.LevelStatus

	if h.mgr != nil && h.mgr.Store != nil {
		res, err := h.mgr.Store.Query(filter, loc)
		if err != nil {
			return c.String(http.StatusInternalServerError, "failed to load logs")
		}
		result = res
		if !isPartialMore {
			stats = h.mgr.Store.Stats()
		}
	}
	if !isPartialMore && h.mgr != nil && h.mgr.Level != nil {
		levelStatus = h.mgr.Level.Status()
	}
	if result.PageSize < 1 {
		result.PageSize = filter.PageSize
	}

	components := stats.Components
	if !isPartialMore && filter.Component != "" && !slices.Contains(components, filter.Component) {
		components = append([]string{filter.Component}, components...)
	}

	data := LogsPageData{
		Entries:             result.Entries,
		Level:               filter.Level,
		Component:           filter.Component,
		Search:              filter.Search,
		Range:               rangeParam,
		ShowID:              filter.ShowID,
		EpisodeID:           filter.EpisodeID,
		TraceID:             filter.TraceID,
		PageSize:            result.PageSize,
		TotalEntries:        result.TotalEntries,
		HasMore:             result.HasMore,
		NextBeforeID:        result.NextBeforeID,
		Components:          components,
		TotalStored:         stats.TotalEntries,
		DBSize:              formatSize(stats.DBSizeBytes),
		WarnLast24h:         stats.WarnLast24h,
		ErrorLast24h:        stats.ErrorLast24h,
		RetentionDays:       stats.RetentionDays,
		RetentionRows:       stats.RetentionRows,
		LegacyCount:         stats.LegacyFiles.Count,
		LegacySize:          formatSize(stats.LegacyFiles.TotalBytes),
		ActiveLevel:         levelStatus.Level,
		LevelExpiresSeconds: levelStatus.RemainingSeconds,
	}

	return views.Render(c, views.View{
		Layout:    "layout",
		Default:   "logs",
		Templates: map[string]string{"log-entries": "log-entries", "log-more": "log-more"},
		Data:      data,
		Styles:    []string{"logs.css"},
	})
}

// StreamLogs provides a real-time Server-Sent Events (SSE) live tail of new logs.
func (h *Handler) StreamLogs(c echo.Context) error {
	if h.mgr == nil || h.mgr.Broadcaster == nil {
		return c.NoContent(http.StatusServiceUnavailable)
	}

	res := c.Response()
	flusher, ok := res.Writer.(http.Flusher)
	if !ok {
		return c.NoContent(http.StatusInternalServerError)
	}

	filter, _ := h.buildFilter(c)
	searchTokens := tokenizeSearch(filter.Search)

	res.Header().Set(echo.HeaderContentType, "text/event-stream")
	res.Header().Set(echo.HeaderCacheControl, "no-cache")
	res.Header().Set("Connection", "keep-alive")
	res.Header().Set("X-Accel-Buffering", "no")
	res.WriteHeader(http.StatusOK)

	ch, unsub := h.mgr.Broadcaster.Subscribe(128)
	defer unsub()

	if _, err := fmt.Fprint(res, ": connected\n\n"); err != nil {
		return nil
	}
	flusher.Flush()

	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()

	ctx := c.Request().Context()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-heartbeat.C:
			if _, err := fmt.Fprint(res, ": ping\n\n"); err != nil {
				return nil
			}
			flusher.Flush()
		case entry, open := <-ch:
			if !open {
				return nil
			}
			if !matchesStreamFilter(entry, filter, searchTokens) {
				continue
			}
			payload, err := json.Marshal(entry)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(res, "event: log\ndata: %s\n\n", payload); err != nil {
				return nil
			}
			flusher.Flush()
		}
	}
}

func tokenizeSearch(raw string) []string {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(raw)))
	return fields
}

func matchesStreamFilter(e logging.Entry, f logging.QueryFilter, searchTokens []string) bool {
	if f.Level != "" && !strings.EqualFold(e.Level, f.Level) {
		return false
	}
	if f.Component != "" && !strings.EqualFold(e.Component, f.Component) {
		return false
	}
	if f.ShowID > 0 && e.ShowID != f.ShowID {
		return false
	}
	if f.EpisodeID > 0 && e.EpisodeID != f.EpisodeID {
		return false
	}
	if f.TraceID != "" && e.TraceID != f.TraceID {
		return false
	}
	if len(searchTokens) > 0 {
		haystack := strings.ToLower(e.Message + " " + e.Component + " " + e.Context)
		for _, tok := range searchTokens {
			if !strings.Contains(haystack, tok) {
				return false
			}
		}
	}
	return true
}

// SetLogLevel dynamically updates the runtime slog level with optional auto-revert TTL.
func (h *Handler) SetLogLevel(c echo.Context) error {
	if h.mgr == nil || h.mgr.Level == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "logging manager unavailable"})
	}

	levelParam := strings.TrimSpace(c.FormValue("level"))
	ttlParam := strings.TrimSpace(c.FormValue("ttl_minutes"))
	if levelParam == "" {
		var body struct {
			Level      string `json:"level"`
			TTLMinutes int    `json:"ttl_minutes"`
		}
		if err := c.Bind(&body); err == nil && body.Level != "" {
			levelParam = body.Level
			if body.TTLMinutes > 0 {
				ttlParam = strconv.Itoa(body.TTLMinutes)
			}
		}
	}

	target, valid := logging.ParseLevelStrict(levelParam)
	if !valid {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid log level; expected TRACE, DEBUG, INFO, WARN, or ERROR"})
	}

	var ttl time.Duration
	if mins, err := strconv.Atoi(ttlParam); err == nil && mins > 0 {
		if mins > 1440 {
			mins = 1440
		}
		ttl = time.Duration(mins) * time.Minute
	}

	// TTL only applies to verbose levels (DEBUG/TRACE).
	effectiveTTL := time.Duration(0)
	if target < slog.LevelInfo {
		effectiveTTL = ttl
	}

	h.mgr.Level.Set(target, effectiveTTL)
	h.mgr.EmitSystemEvent("Runtime log level updated",
		slog.String("component", "logging"),
		slog.String("level", logging.LevelName(target)),
		slog.Int("ttl_minutes", int(effectiveTTL.Minutes())),
	)

	return c.JSON(http.StatusOK, h.mgr.Level.Status())
}

// ExportLogs downloads a sanitized diagnostic log file matching current filters.
func (h *Handler) ExportLogs(c echo.Context) error {
	if h.mgr == nil || h.mgr.Store == nil {
		return c.String(http.StatusServiceUnavailable, "log store unavailable")
	}

	filter, _ := h.buildFilter(c)
	format := strings.ToLower(strings.TrimSpace(c.QueryParam("format")))
	if format != "text" {
		format = "jsonl"
	}

	stamp := time.Now().In(h.locationFn()).Format("20060102-150405")
	ext := "jsonl"
	contentType := "application/x-ndjson; charset=utf-8"
	if format == "text" {
		ext = "log"
		contentType = "text/plain; charset=utf-8"
	}

	filename := fmt.Sprintf("gorgon-diagnostics-%s.%s", stamp, ext)
	headersSent := false
	err := h.mgr.Store.Export(c.Response().Writer, filter, format, h.locationFn(), 25_000, func() {
		headersSent = true
		c.Response().Header().Set(echo.HeaderContentType, contentType)
		c.Response().Header().Set(echo.HeaderContentDisposition, fmt.Sprintf("attachment; filename=%q", filename))
		c.Response().WriteHeader(http.StatusOK)
	})
	if err != nil {
		if !headersSent {
			return c.String(http.StatusInternalServerError, "failed to export logs")
		}
		return nil
	}
	return nil
}

// ClearLogs empties logs.db and reclaims disk space.
func (h *Handler) ClearLogs(c echo.Context) error {
	if h.mgr == nil || h.mgr.Store == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "log store unavailable"})
	}
	if err := h.mgr.Store.Clear(); err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
	h.mgr.EmitSystemEvent("Log history cleared by user", slog.String("component", "logging"))
	return c.JSON(http.StatusOK, map[string]string{"status": "cleared"})
}

// CleanupLegacyFiles removes old flat gorgon-*.log / .log.gz files left on disk.
func (h *Handler) CleanupLegacyFiles(c echo.Context) error {
	removed, err := logging.CleanupLegacyLogFiles(h.logsDir)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
	h.mgr.EmitSystemEvent("Legacy flat log files cleaned up",
		slog.String("component", "logging"),
		slog.Int("files_removed", removed.Count),
		slog.String("space_reclaimed", formatSize(removed.TotalBytes)),
	)
	return c.JSON(http.StatusOK, map[string]any{
		"removed_count": removed.Count,
		"reclaimed":     formatSize(removed.TotalBytes),
	})
}

func formatSize(bytes int64) string {
	switch {
	case bytes < 1024:
		return fmt.Sprintf("%d B", bytes)
	case bytes < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(bytes)/1024)
	case bytes < 1024*1024*1024:
		return fmt.Sprintf("%.1f MB", float64(bytes)/(1024*1024))
	default:
		return fmt.Sprintf("%.2f GB", float64(bytes)/(1024*1024*1024))
	}
}
