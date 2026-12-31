package views

import (
	"bytes"
	"fmt"
	"html"
	"html/template"
	"io"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/artwork"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	"github.com/labstack/echo/v4"
)

type Template struct {
	templates *template.Template
}

type PageData struct {
	TemplateName string
	Data         any
	Styles       []string
}

func (t *Template) Render(w io.Writer, name string, data any, c echo.Context) error {
	return t.templates.ExecuteTemplate(w, name, data)
}

func NewTemplate() *Template {
	tmpl := template.New("")
	versionLabel := buildVersion()

	tmpl.Funcs(template.FuncMap{
		"appVersion": func() string { return versionLabel },
		"toLower": func(text string) string {
			return strings.ToLower(text)
		},
		"statusLabel": statusLabel,
		"extractYear": func(dateStr string) string {
			if len(dateStr) >= 4 {
				return dateStr[:4]
			}
			return dateStr
		},
		"render": func(name string, data any) (template.HTML, error) {
			var buf bytes.Buffer
			err := tmpl.ExecuteTemplate(&buf, name, data)
			return template.HTML(buf.String()), err
		},
		"stripHtml": stripHTML,
		"showImage": artwork.ShowImageURL,
		"safeHtml": func(s string) template.HTML {
			return template.HTML(s)
		},
		"derefFloat": func(f *float64) float64 {
			if f == nil {
				return 0
			}
			return *f
		},
		"derefInt64": func(i *int64) int64 {
			if i == nil {
				return 0
			}
			return *i
		},
		"derefInt": func(i *int) int {
			if i == nil {
				return 0
			}
			return *i
		},
		"derefString": func(s *string) string {
			if s == nil {
				return ""
			}
			return *s
		},
		"formatDateTime": func(unixTime int64) string {
			if unixTime <= 0 {
				return "—"
			}
			return time.Unix(unixTime, 0).In(config.GetAppLocation()).Format("2006-01-02 15:04")
		},
		"formatTTL": func(expiresAt *int64) string {
			return formatTTLAt(expiresAt, time.Now())
		},
		"isExpired": func(expiresAt *int64) bool {
			if expiresAt == nil || *expiresAt <= 0 {
				return false
			}
			return *expiresAt <= time.Now().Unix()
		},
		"countDownloaded": func(episodes []episodeModel.Episode) int {
			count := 0
			for _, ep := range episodes {
				if ep.Tracking == episodeModel.TrackingDownloaded {
					count++
				}
			}
			return count
		},
		"countMonitored": func(episodes []episodeModel.Episode) int {
			count := 0
			for _, ep := range episodes {
				if ep.Tracking != episodeModel.TrackingSkipped {
					count++
				}
			}
			return count
		},
		"countSnatched": func(episodes []episodeModel.Episode) int {
			count := 0
			for _, ep := range episodes {
				if ep.Tracking == episodeModel.TrackingSnatched {
					count++
				}
			}
			return count
		},
		"countMissing": func(episodes []episodeModel.Episode) int {
			now := time.Now().Unix()
			count := 0
			for _, ep := range episodes {
				if ep.Tracking == episodeModel.TrackingMissing {
					count++
				} else if ep.Tracking == episodeModel.TrackingWanted && ep.AirStamp > 0 && ep.AirStamp <= now {
					count++
				}
			}
			return count
		},
		"calcPercentage": func(part, total int) int {
			if total == 0 {
				return 0
			}
			return int((float64(part) / float64(total)) * 100)
		},
		"seasonDownloadedCount": func(seasonNumber int, episodes []episodeModel.Episode) int {
			count := 0
			for _, ep := range episodes {
				if ep.Season == seasonNumber && ep.Tracking == episodeModel.TrackingDownloaded {
					count++
				}
			}
			return count
		},
		"seasonTotalCount": func(seasonNumber int, episodes []episodeModel.Episode) int {
			count := 0
			for _, ep := range episodes {
				if ep.Season == seasonNumber {
					count++
				}
			}
			return count
		},
		"seasonMonitorState": func(seasonNumber int, episodes []episodeModel.Episode) string {
			total := 0
			monitored := 0
			for _, ep := range episodes {
				if ep.Season == seasonNumber {
					total++
					if ep.Tracking != episodeModel.TrackingSkipped {
						monitored++
					}
				}
			}
			if total == 0 || monitored == 0 {
				return "none"
			}
			if monitored == total {
				return "all"
			}
			return "partial"
		},
		"dict": func(values ...any) (map[string]any, error) {
			if len(values)%2 != 0 {
				return nil, fmt.Errorf("invalid dict call")
			}
			dict := make(map[string]any, len(values)/2)
			for i := 0; i < len(values); i += 2 {
				key, ok := values[i].(string)
				if !ok {
					return nil, fmt.Errorf("dict keys must be strings")
				}
				dict[key] = values[i+1]
			}
			return dict, nil
		},
		"airDate": func(e model.Episode) string {
			return e.AirDateIn(config.GetAppLocation())
		},
		"nextEpisodeLabel": formatNextEpisodeLabel,
		"nextEpisodeInfo":  formatNextEpisodeInfo,
		"primaryGenre": func(genresStr string, fallbackType string) string {
			if genresStr != "" {
				parts := strings.Split(genresStr, ",")
				if len(parts) > 0 && strings.TrimSpace(parts[0]) != "" {
					return strings.TrimSpace(parts[0])
				}
			}
			if fallbackType != "" {
				return fallbackType
			}
			return "Series"
		},
		"airTimeUnix": formatAirTimeUnix,
		"nowDate": func() string {
			return time.Now().In(config.GetAppLocation()).Format("2006-01-02")
		},
		"appTimezoneName": func() string {
			return config.GetAppTimezoneName()
		},
		"isAuthEnabled": func() bool {
			return config.GetAppConfig().AuthEnabled
		},
		"formatBytes": func(value any) string {
			var size float64
			switch v := value.(type) {
			case int:
				size = float64(v)
			case int64:
				size = float64(v)
			case uint64:
				size = float64(v)
			case float64:
				size = v
			default:
				return "0 B"
			}
			return formatSizeBytes(size)
		},
		"formatSpeed": func(bytesPerSec any) string {
			var bps float64
			switch v := bytesPerSec.(type) {
			case int:
				bps = float64(v)
			case int64:
				bps = float64(v)
			case float64:
				bps = v
			default:
				return "0 B/s"
			}
			return formatSizeBytes(bps) + "/s"
		},
		"formatEta": func(seconds int) string {
			if seconds <= 0 || seconds >= 8640000 {
				return "∞"
			}
			h := seconds / 3600
			m := (seconds % 3600) / 60
			s := seconds % 60
			if h > 0 {
				return fmt.Sprintf("%dh %dm", h, m)
			}
			if m > 0 {
				return fmt.Sprintf("%dm %ds", m, s)
			}
			return fmt.Sprintf("%ds", s)
		},
		"formatAge": func(unixTime int64) string {
			return formatAgeAt(unixTime, time.Now())
		},
		"toPercent": func(progress float32) int {
			pct := int(progress * 100)
			if pct < 0 {
				return 0
			}
			if pct > 100 {
				return 100
			}
			return pct
		},
		"torrentStateLabel":       torrentStateLabel,
		"orphanTorrentStateLabel": orphanTorrentStateLabel,
		"shortHash":               shortHash,
		"historyEventLabel":       historyEventLabel,
		"historyEventClass":       historyEventClass,
		"historyHumanSummary":     historyHumanSummary,
		"formatTimestamp":         formatTimestamp,
		"torrentStateClass": func(state string) string {
			switch state {
			case "downloading", "forcedDL", "forcedDownloading":
				return "downloading"
			case "metaDL", "forcedMetaDL":
				return "metadata"
			case "queuedDL", "queuedForChecking":
				return "queued"
			case "pausedDL", "stoppedDL":
				return "paused"
			case "stalledDL":
				return "stalled"
			case "checkingDL", "checkingResumeData", "checkingForResume", "allocating":
				return "checking"
			case "moving":
				return "moving"
			case "uploading", "stalledUP", "queuedUP", "pausedUP", "stoppedUP", "forcedUP", "forcedUploading", "checkingUP":
				return "waiting"
			case "error", "missingFiles":
				return "stalled"
			default:
				s := strings.ToLower(state)
				if strings.Contains(s, "pause") || strings.Contains(s, "stop") {
					return "paused"
				}
				if strings.Contains(s, "meta") {
					return "metadata"
				}
				if strings.Contains(s, "check") || strings.Contains(s, "allocat") {
					return "checking"
				}
				if strings.Contains(s, "up") || strings.Contains(s, "seed") {
					return "waiting"
				}
				if strings.Contains(s, "dl") || strings.Contains(s, "down") {
					return "downloading"
				}
				return "queued"
			}
		},
	})

	tmpl, err := tmpl.ParseFS(
		FrontFS,
		"ui/*.html",
		"ui/components/*.html",
		"ui/components/settings/*.html",
		"ui/components/show/*.html",
	)
	if err != nil {
		panic(fmt.Errorf("error while loading embedded front %w", err))
	}

	return &Template{
		templates: tmpl,
	}
}

func formatSizeBytes(size float64) string {
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%.0f B", size)
	}
	div, exp := float64(unit), 0
	for n := size / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", size/div, "KMGTPE"[exp])
}

func formatAgeAt(unixTime int64, now time.Time) string {
	if unixTime <= 0 {
		return "Unknown"
	}
	d := now.Sub(time.Unix(unixTime, 0))
	if d < time.Minute {
		return "just now"
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

func formatAirTimeUnix(airstamp int64) string {
	if airstamp == 0 {
		return ""
	}
	return time.Unix(airstamp, 0).In(config.GetAppLocation()).Format("15:04")
}

func findNextEpisodeAndDaysDiff(episodes []episodeModel.Episode, now time.Time, loc *time.Location) (*episodeModel.Episode, int, bool) {
	if loc == nil {
		loc = time.Local
	}
	nowInLoc := now.In(loc)
	nowUnix := nowInLoc.Unix()

	var nextEp *episodeModel.Episode
	var nextTime int64 = 1<<63 - 1

	for i := range episodes {
		if episodes[i].AirStamp > nowUnix && episodes[i].AirStamp < nextTime {
			nextTime = episodes[i].AirStamp
			nextEp = &episodes[i]
		}
	}

	if nextEp == nil {
		return nil, 0, false
	}

	todayMidnight := time.Date(nowInLoc.Year(), nowInLoc.Month(), nowInLoc.Day(), 0, 0, 0, 0, loc)
	epTime := time.Unix(nextEp.AirStamp, 0).In(loc)
	epMidnight := time.Date(epTime.Year(), epTime.Month(), epTime.Day(), 0, 0, 0, 0, loc)
	daysDiff := int(math.Round(epMidnight.Sub(todayMidnight).Hours() / 24.0))

	return nextEp, daysDiff, true
}

func formatNextEpisodeLabelAt(episodes []episodeModel.Episode, status string, now time.Time, loc *time.Location) string {
	if strings.EqualFold(status, "Ended") {
		return "Ended"
	}
	if loc == nil {
		loc = time.Local
	}
	nextEp, daysDiff, found := findNextEpisodeAndDaysDiff(episodes, now, loc)
	if !found {
		return "TBD"
	}

	epTime := time.Unix(nextEp.AirStamp, 0).In(loc)
	if daysDiff <= 0 {
		return "Today"
	} else if daysDiff == 1 {
		return "Tomorrow"
	} else if daysDiff < 7 {
		return epTime.Format("Mon")
	}
	return epTime.Format("Jan 02")
}

func formatNextEpisodeInfoAt(episodes []episodeModel.Episode, status string, now time.Time, loc *time.Location) string {
	if strings.EqualFold(status, "Ended") {
		return "Ended"
	}
	if loc == nil {
		loc = time.Local
	}
	nextEp, daysDiff, found := findNextEpisodeAndDaysDiff(episodes, now, loc)
	if !found {
		return "TBD"
	}

	epTime := time.Unix(nextEp.AirStamp, 0).In(loc)
	epCode := fmt.Sprintf("S%02dE%02d", nextEp.Season, nextEp.Number)
	if daysDiff <= 0 {
		return fmt.Sprintf("%s • Today", epCode)
	} else if daysDiff == 1 {
		return fmt.Sprintf("%s • Tomorrow", epCode)
	} else if daysDiff < 7 {
		return fmt.Sprintf("%s • %s", epCode, epTime.Format("Mon"))
	}
	return fmt.Sprintf("%s • %s", epCode, epTime.Format("Jan 02"))
}

func formatNextEpisodeLabel(episodes []episodeModel.Episode, status string) string {
	loc := config.GetAppLocation()
	return formatNextEpisodeLabelAt(episodes, status, time.Now(), loc)
}

func formatNextEpisodeInfo(episodes []episodeModel.Episode, status string) string {
	loc := config.GetAppLocation()
	return formatNextEpisodeInfoAt(episodes, status, time.Now(), loc)
}

func torrentStateLabel(state string) string {
	switch state {
	case "downloading", "forcedDL", "forcedDownloading":
		return "Downloading"
	case "metaDL", "forcedMetaDL":
		return "Fetching Metadata"
	case "queuedDL", "queuedForChecking":
		return "Queued"
	case "stalledDL":
		return "Stalled"
	case "pausedDL", "stoppedDL":
		return "Paused"
	case "checkingDL", "checkingResumeData", "checkingForResume":
		return "Checking"
	case "allocating":
		return "Allocating"
	case "moving":
		return "Moving"
	case "uploading", "stalledUP", "queuedUP", "pausedUP", "stoppedUP", "forcedUP", "forcedUploading", "checkingUP":
		return "Waiting to Import"
	case "error":
		return "Error"
	case "missingFiles":
		return "Missing Files"
	case "unknown":
		return "Unknown"
	default:
		s := strings.ToLower(state)
		if strings.Contains(s, "pause") || strings.Contains(s, "stop") {
			return "Paused"
		}
		if strings.Contains(s, "meta") {
			return "Fetching Metadata"
		}
		if strings.Contains(s, "check") || strings.Contains(s, "allocat") {
			return "Checking"
		}
		if strings.Contains(s, "up") || strings.Contains(s, "seed") {
			return "Waiting to Import"
		}
		if strings.Contains(s, "dl") || strings.Contains(s, "down") {
			return "Downloading"
		}
		return "Starting"
	}
}

func orphanTorrentStateLabel(state string) string {
	switch state {
	case "uploading", "forcedUP", "forcedUploading":
		return "Seeding"
	case "stalledUP", "queuedUP", "pausedUP", "stoppedUP":
		return "Completed"
	case "checkingUP":
		return "Checking"
	default:
		label := torrentStateLabel(state)
		if label == "Waiting to Import" {
			return "Completed"
		}
		return label
	}
}

func shortHash(hash string) string {
	h := strings.TrimSpace(hash)
	if len(h) <= 8 {
		return h
	}
	return h[:8]
}

func formatTTLAt(expiresAt *int64, now time.Time) string {
	if expiresAt == nil || *expiresAt <= 0 {
		return "Permanent"
	}
	diff := time.Unix(*expiresAt, 0).Sub(now)
	if diff <= 0 {
		return "Expired"
	}
	if diff < time.Hour {
		mins := int(diff.Minutes())
		if mins < 1 {
			return "< 1m"
		}
		return fmt.Sprintf("in %dm", mins)
	}
	if diff < 24*time.Hour {
		hours := int(diff.Hours())
		mins := int(diff.Minutes()) % 60
		if mins > 0 {
			return fmt.Sprintf("in %dh %dm", hours, mins)
		}
		return fmt.Sprintf("in %dh", hours)
	}
	days := int(diff.Hours() / 24)
	hours := int(diff.Hours()) % 24
	if hours > 0 {
		return fmt.Sprintf("in %dd %dh", days, hours)
	}
	return fmt.Sprintf("in %dd", days)
}

func historyEventLabel(eventType string) string {
	switch eventType {
	case "snatched":
		return "Snatched"
	case "imported":
		return "Imported"
	case "upgraded":
		return "Upgraded"
	case "blacklisted":
		return "Blacklisted"
	case "import_failed":
		return "Import Failed"
	case "deleted":
		return "Deleted"
	default:
		return eventType
	}
}

func historyEventClass(eventType string) string {
	switch eventType {
	case "snatched":
		return "snatched"
	case "imported":
		return "imported"
	case "upgraded":
		return "upgraded"
	case "blacklisted":
		return "blacklisted"
	case "import_failed":
		return "import-failed"
	case "deleted":
		return "deleted"
	default:
		return "default"
	}
}

func formatTimestamp(unixTime int64) string {
	if unixTime <= 0 {
		return ""
	}
	return time.Unix(unixTime, 0).In(config.GetAppLocation()).Format("2006-01-02 15:04:05")
}

func historyHumanSummary(eventType, showName, epCode, indexer string, score, oldScore, newScore int) string {
	target := strings.TrimSpace(showName)
	if epCode != "" {
		if target != "" {
			target += " " + epCode
		} else {
			target = epCode
		}
	}
	if target == "" {
		target = "an episode"
	}
	switch eventType {
	case "imported":
		return "Imported " + target
	case "snatched":
		if indexer != "" {
			return "Snatched " + target + " from " + indexer
		}
		return "Snatched " + target
	case "upgraded":
		if oldScore > 0 || newScore > 0 {
			return fmt.Sprintf("Upgraded %s (score %d → %d)", target, oldScore, newScore)
		}
		return "Upgraded " + target
	case "blacklisted":
		return "Blacklisted a release for " + target
	case "import_failed":
		return "Failed to import " + target
	case "deleted":
		return "Removed " + target
	default:
		return target
	}
}

var htmlTagPattern = regexp.MustCompile(`<[^>]*>`)

// stripHTML turns TVMaze-style HTML summaries ("<p>...</p>") into plain text.
func stripHTML(s string) string {
	text := htmlTagPattern.ReplaceAllString(s, " ")
	text = html.UnescapeString(text)
	return strings.Join(strings.Fields(text), " ")
}

// statusLabel renders a lowercase health status ("ok", "pending", ...) in Title Case.
func statusLabel(status string) string {
	if strings.EqualFold(status, "ok") {
		return "OK"
	}
	if status == "" {
		return status
	}
	return strings.ToUpper(status[:1]) + strings.ToLower(status[1:])
}
