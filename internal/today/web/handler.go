package web

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	"github.com/jusoaresg/gorgon/internal/health"
	historyModel "github.com/jusoaresg/gorgon/internal/history/model"
	historyService "github.com/jusoaresg/gorgon/internal/history/service"
	showService "github.com/jusoaresg/gorgon/internal/show/service"
	"github.com/jusoaresg/gorgon/views"
	"github.com/labstack/echo/v4"
)

type SetupStep struct {
	Key        string
	Title      string
	Subtitle   string
	Done       bool
	ActionURL  string
	ActionText string
}

type ArrivedItem struct {
	ShowID        int64
	ShowName      string
	EpisodeID     int64
	EpisodeCode   string
	EpisodeName   string
	BackdropURL   string
	PosterURL     string
	ArrivedAtText string
	ReleaseTitle  string
	EventType     string
}

type AttentionItem struct {
	Kind        string // "service", "failed_import", "missing_episode"
	Severity    string // "danger", "warning"
	Title       string
	Detail      string
	ActionText  string
	ActionURL   string
	EpisodeID   int64 // non-zero for inline HTMX "Search Again"
	ShowID      int64
}

type UpcomingEpisode struct {
	ShowID      int64
	ShowName    string
	PosterURL   string
	EpisodeCode string
	EpisodeName string
	AirTime     string
	Tracking    string
}

type UpcomingDay struct {
	DateLabel string
	IsToday   bool
	Episodes  []UpcomingEpisode
}

type TodayPageData struct {
	GreetingDate string
	SetupSteps   []SetupStep
	SetupDone    int
	SetupTotal   int
	ShowSetup    bool
	Arrived      []ArrivedItem
	NeedsYou     []AttentionItem
	UpcomingDays []UpcomingDay
	TotalShows   int
}

type Handler struct {
	DB         *sqlx.DB
	Aggregator *showService.ShowAggregatorService
	History    *historyService.HistoryService
	Health     *health.Service
}

func NewHandler(
	db *sqlx.DB,
	aggregator *showService.ShowAggregatorService,
	history *historyService.HistoryService,
	healthSvc *health.Service,
) *Handler {
	return &Handler{
		DB:         db,
		Aggregator: aggregator,
		History:    history,
		Health:     healthSvc,
	}
}

func (h *Handler) TodayRoute(c echo.Context) error {
	loc := config.GetAppLocation()
	now := time.Now().In(loc)
	cfg := config.GetAppConfig()

	shows, err := h.Aggregator.ListFullShowsFiltered("", "")
	if err != nil {
		return err
	}

	showByID := make(map[int64]showService.AggregatedShow, len(shows))
	for _, s := range shows {
		showByID[s.Show.ID] = s
	}

	// 1. Guided First-Run Checklist
	steps := []SetupStep{
		{
			Key:        "folder",
			Title:      "Media folder",
			Subtitle:   "Where Gorgon organizes your TV series",
			Done:       strings.TrimSpace(cfg.ShowsFolder) != "",
			ActionURL:  "/settings/gorgon",
			ActionText: "Set folder",
		},
		{
			Key:        "torrent",
			Title:      "Torrent client",
			Subtitle:   "Connect qBittorrent to manage downloads",
			Done:       strings.TrimSpace(cfg.QBittorrentHost) != "",
			ActionURL:  "/settings/torrent",
			ActionText: "Configure qBittorrent",
		},
		{
			Key:        "indexer",
			Title:      "Indexer",
			Subtitle:   "Connect Prowlarr so Gorgon can search releases",
			Done:       strings.TrimSpace(cfg.ProwlarrHost) != "" && strings.TrimSpace(cfg.ProwlarrApiKey) != "",
			ActionURL:  "/settings/prowlarr",
			ActionText: "Configure Prowlarr",
		},
		{
			Key:        "show",
			Title:      "First series",
			Subtitle:   "Add a show to place under Gorgon's gaze",
			Done:       len(shows) > 0,
			ActionURL:  "/add-show",
			ActionText: "Add series",
		},
	}

	setupDone := 0
	for _, st := range steps {
		if st.Done {
			setupDone++
		}
	}
	showSetup := setupDone < len(steps)

	// 2. Band 1: Arrived (recently imported / upgraded in last 7 days)
	arrived := make([]ArrivedItem, 0, 8)
	if h.History != nil {
		events, _, listErr := h.History.List(historyModel.ListFilter{
			Limit: 30,
		})
		if listErr == nil {
			cutoff := now.Add(-7 * 24 * time.Hour).Unix()
			seenEp := make(map[int64]bool)
			for _, ev := range events {
				if ev.EventType != historyModel.EventImported && ev.EventType != historyModel.EventUpgraded {
					continue
				}
				ts := ev.EffectiveTimestamp()
				if ts < cutoff {
					continue
				}
				if ev.EpisodeID > 0 && seenEp[ev.EpisodeID] {
					continue
				}
				seenEp[ev.EpisodeID] = true

				item := ArrivedItem{
					ShowID:        ev.ShowID,
					ShowName:      ev.ShowName,
					EpisodeID:     ev.EpisodeID,
					EpisodeCode:   ev.EpisodeCode(),
					ArrivedAtText: formatHumanTime(ts, now),
					ReleaseTitle:  ev.ReleaseTitle,
					EventType:     ev.EventType,
				}
				if agg, ok := showByID[ev.ShowID]; ok {
					item.BackdropURL = agg.Show.ImageOriginal
					item.PosterURL = agg.Show.ImageMedium
					if item.BackdropURL == "" {
						item.BackdropURL = agg.Show.ImageMedium
					}
					for _, ep := range agg.Episodes {
						if ep.ID == ev.EpisodeID {
							item.EpisodeName = ep.Name
							break
						}
					}
				}
				arrived = append(arrived, item)
				if len(arrived) >= 6 {
					break
				}
			}
		}
	}

	// 3. Band 2: Needs You (only actionable items; omitted if empty)
	needsYou := make([]AttentionItem, 0, 10)

	// 3a. Service connectivity issues (only when configured — unconfigured is handled calmly by the checklist!)
	if h.Health != nil && !showSetup {
		ctx, cancel := context.WithTimeout(c.Request().Context(), 2500*time.Millisecond)
		defer cancel()
		sysHealth := h.Health.Check(ctx)
		for _, svc := range sysHealth.Services {
			if svc.Status == health.StatusUnhealthy || svc.Status == health.StatusDegraded {
				actionURL, actionText := serviceFixLink(svc.Name)
				needsYou = append(needsYou, AttentionItem{
					Kind:       "service",
					Severity:   "danger",
					Title:      fmt.Sprintf("%s is unreachable", svc.Name),
					Detail:     svc.Message,
					ActionURL:  actionURL,
					ActionText: actionText,
				})
			}
		}
	}

	// 3b. Recent failed imports (last 72h)
	if h.History != nil {
		failedEvents, _, err := h.History.List(historyModel.ListFilter{
			EventType: historyModel.EventImportFailed,
			Limit:     3,
		})
		if err == nil {
			cutoff := now.Add(-72 * time.Hour).Unix()
			for _, ev := range failedEvents {
				if ev.EffectiveTimestamp() < cutoff {
					continue
				}
				det := ev.ParsedDetails()
				detail := det.Error
				if detail == "" {
					detail = ev.ReleaseTitle
				}
				needsYou = append(needsYou, AttentionItem{
					Kind:       "failed_import",
					Severity:   "danger",
					Title:      fmt.Sprintf("Import failed · %s %s", ev.ShowName, ev.EpisodeCode()),
					Detail:     detail,
					ActionURL:  fmt.Sprintf("/show/%d", ev.ShowID),
					ActionText: "Inspect show",
					ShowID:     ev.ShowID,
				})
			}
		}
	}

	// 3c. Missing aired episodes (most recent 6)
	type missingCandidate struct {
		showName string
		showID   int64
		ep       episodeModel.Episode
	}
	var missing []missingCandidate
	nowUnix := now.Unix()
	for _, agg := range shows {
		for _, ep := range agg.Episodes {
			if ep.Tracking == episodeModel.TrackingMissing ||
				(ep.Tracking == episodeModel.TrackingWanted && ep.AirStamp > 0 && ep.AirStamp <= nowUnix) {
				missing = append(missing, missingCandidate{
					showName: agg.Show.Name,
					showID:   agg.Show.ID,
					ep:       ep,
				})
			}
		}
	}
	sort.Slice(missing, func(i, j int) bool {
		return missing[i].ep.AirStamp > missing[j].ep.AirStamp
	})
	for i, m := range missing {
		if i >= 6 {
			break
		}
		epCode := fmt.Sprintf("S%02dE%02d", m.ep.Season, m.ep.Number)
		detail := m.ep.Name
		if m.ep.AirStamp > 0 {
			detail = fmt.Sprintf("%s · aired %s", m.ep.Name, formatHumanTime(m.ep.AirStamp, now))
		}
		needsYou = append(needsYou, AttentionItem{
			Kind:       "missing_episode",
			Severity:   "warning",
			Title:      fmt.Sprintf("%s %s is missing", m.showName, epCode),
			Detail:     detail,
			ActionText: "Search again",
			ActionURL:  fmt.Sprintf("/show/%d", m.showID),
			EpisodeID:  m.ep.ID,
			ShowID:     m.showID,
		})
	}

	// 4. Band 3: Coming Up (next 7 days)
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	windowEnd := todayStart.AddDate(0, 0, 7)

	dayBuckets := make(map[string][]UpcomingEpisode)
	for _, agg := range shows {
		for _, ep := range agg.Episodes {
			if ep.Tracking == episodeModel.TrackingSkipped || ep.AirStamp <= 0 {
				continue
			}
			airTime := time.Unix(ep.AirStamp, 0).In(loc)
			if airTime.Before(todayStart) || !airTime.Before(windowEnd) {
				continue
			}
			dayKey := airTime.Format("2006-01-02")
			dayBuckets[dayKey] = append(dayBuckets[dayKey], UpcomingEpisode{
				ShowID:      agg.Show.ID,
				ShowName:    agg.Show.Name,
				PosterURL:   agg.Show.ImageMedium,
				EpisodeCode: fmt.Sprintf("S%02dE%02d", ep.Season, ep.Number),
				EpisodeName: ep.Name,
				AirTime:     airTime.Format("15:04"),
				Tracking:    ep.Tracking,
			})
		}
	}

	upcomingDays := make([]UpcomingDay, 0, 7)
	for d := 0; d < 7; d++ {
		day := todayStart.AddDate(0, 0, d)
		key := day.Format("2006-01-02")
		eps := dayBuckets[key]
		if len(eps) == 0 {
			continue
		}
		sort.Slice(eps, func(i, j int) bool {
			return eps[i].AirTime < eps[j].AirTime
		})
		label := day.Format("Monday, Jan 2")
		if d == 0 {
			label = "Today · " + day.Format("Jan 2")
		} else if d == 1 {
			label = "Tomorrow · " + day.Format("Jan 2")
		}
		upcomingDays = append(upcomingDays, UpcomingDay{
			DateLabel: label,
			IsToday:   d == 0,
			Episodes:  eps,
		})
	}

	data := TodayPageData{
		GreetingDate: now.Format("Monday, 2 January"),
		SetupSteps:   steps,
		SetupDone:    setupDone,
		SetupTotal:   len(steps),
		ShowSetup:    showSetup,
		Arrived:      arrived,
		NeedsYou:     needsYou,
		UpcomingDays: upcomingDays,
		TotalShows:   len(shows),
	}

	return views.Render(c, views.View{
		Layout:  "layout",
		Default: "today",
		Data:    data,
		Styles:  []string{"today.css"},
	})
}

func serviceFixLink(name string) (string, string) {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "qbit") || strings.Contains(lower, "torrent"):
		return "/settings/torrent", "Configure qBittorrent"
	case strings.Contains(lower, "prowlarr"):
		return "/settings/prowlarr", "Configure Prowlarr"
	case strings.Contains(lower, "telegram"):
		return "/settings/telegram", "Configure Telegram"
	default:
		return "/system", "Inspect Health"
	}
}

func formatHumanTime(unixTs int64, now time.Time) string {
	if unixTs <= 0 {
		return ""
	}
	t := time.Unix(unixTs, 0).In(now.Location())
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	yesterdayStart := todayStart.AddDate(0, 0, -1)

	switch {
	case !t.Before(todayStart):
		return "Today at " + t.Format("15:04")
	case !t.Before(yesterdayStart):
		return "Yesterday at " + t.Format("15:04")
	default:
		return t.Format("Jan 2") + " at " + t.Format("15:04")
	}
}
