package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jusoaresg/gorgon/config"
	historyModel "github.com/jusoaresg/gorgon/internal/history/model"
	"github.com/labstack/echo/v4"
)

type TimelineEntry struct {
	Kind      string // "search", "snatched", "imported", "upgraded", "failed", "blacklisted", "deleted"
	Timestamp string
	Sentence  string
	Detail    string
}

type EpisodeTimelineData struct {
	EpisodeID int64
	Entries   []TimelineEntry
}

func (h *Handler) EpisodeTimelineHTMX(c echo.Context) error {
	epID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || epID <= 0 {
		return echo.NewHTTPError(http.StatusBadRequest, "Invalid episode ID")
	}

	var events []historyModel.ActivityEvent
	if h.DB != nil {
		const query = `
			SELECT * FROM activity_events
			WHERE episode_id = ?
			ORDER BY last_occurred_at DESC, id DESC
			LIMIT 12
		`
		_ = h.DB.Select(&events, query, epID)
	}

	now := time.Now().In(config.GetAppLocation())
	entries := make([]TimelineEntry, 0, len(events))
	for _, ev := range events {
		entries = append(entries, buildTimelineEntry(ev, now))
	}

	return c.Render(http.StatusOK, "episode-timeline", EpisodeTimelineData{
		EpisodeID: epID,
		Entries:   entries,
	})
}

func buildTimelineEntry(ev historyModel.ActivityEvent, now time.Time) TimelineEntry {
	det := ev.ParsedDetails()
	when := formatTimelineWhen(ev.EffectiveTimestamp(), now)

	switch ev.EventType {
	case historyModel.EventSearchAttempt:
		parts := []string{fmt.Sprintf("Searched %s", when)}
		if det.TotalReleases == 0 {
			parts = append(parts, "no releases returned by indexers")
		} else {
			parts = append(parts, fmt.Sprintf("%d %s found", det.TotalReleases, pluralize(det.TotalReleases, "release", "releases")))
			if det.RejectedFilter > 0 {
				parts = append(parts, fmt.Sprintf("%d rejected by quality/filter", det.RejectedFilter))
			}
			if det.RejectedBlacklist > 0 {
				parts = append(parts, fmt.Sprintf("%d blacklisted", det.RejectedBlacklist))
			}
			if det.RejectedMismatch > 0 {
				parts = append(parts, fmt.Sprintf("%d wrong title/episode", det.RejectedMismatch))
			}
			if det.RejectedSeeders > 0 {
				parts = append(parts, fmt.Sprintf("%d with no seeders", det.RejectedSeeders))
			}
		}
		return TimelineEntry{
			Kind:      "search",
			Timestamp: when,
			Sentence:  strings.Join(parts, " · "),
		}

	case historyModel.EventSnatched:
		msg := fmt.Sprintf("Snatched %s", when)
		if ev.Indexer != "" {
			msg += " from " + ev.Indexer
		}
		return TimelineEntry{Kind: "snatched", Timestamp: when, Sentence: msg, Detail: ev.ReleaseTitle}

	case historyModel.EventImported:
		msg := fmt.Sprintf("Imported %s", when)
		if det.LinkMode != "" {
			msg += " (" + det.LinkMode + ")"
		}
		return TimelineEntry{Kind: "imported", Timestamp: when, Sentence: msg, Detail: ev.ReleaseTitle}

	case historyModel.EventUpgraded:
		msg := fmt.Sprintf("Upgraded %s", when)
		if det.OldScore > 0 || det.NewScore > 0 {
			msg += fmt.Sprintf(" · score %d → %d", det.OldScore, det.NewScore)
		}
		return TimelineEntry{Kind: "upgraded", Timestamp: when, Sentence: msg, Detail: ev.ReleaseTitle}

	case historyModel.EventImportFailed:
		msg := fmt.Sprintf("Import failed %s", when)
		if ev.Occurrences > 1 {
			msg += fmt.Sprintf(" (×%d)", ev.Occurrences)
		}
		return TimelineEntry{Kind: "failed", Timestamp: when, Sentence: msg, Detail: det.Error}

	case historyModel.EventBlacklisted:
		msg := fmt.Sprintf("Blacklisted %s", when)
		if det.Reason != "" {
			msg += " · " + det.Reason
		}
		return TimelineEntry{Kind: "blacklisted", Timestamp: when, Sentence: msg, Detail: ev.ReleaseTitle}

	case historyModel.EventDeleted:
		msg := fmt.Sprintf("Removed %s", when)
		if det.Reason != "" {
			msg += " · " + det.Reason
		}
		return TimelineEntry{Kind: "deleted", Timestamp: when, Sentence: msg}

	default:
		return TimelineEntry{Kind: "search", Timestamp: when, Sentence: fmt.Sprintf("%s · %s", ev.EventType, when)}
	}
}

func formatTimelineWhen(unixTs int64, now time.Time) string {
	if unixTs <= 0 {
		return "recently"
	}
	t := time.Unix(unixTs, 0).In(now.Location())
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	yesterdayStart := todayStart.AddDate(0, 0, -1)

	switch {
	case !t.Before(todayStart):
		return "today at " + t.Format("15:04")
	case !t.Before(yesterdayStart):
		return "yesterday at " + t.Format("15:04")
	default:
		return t.Format("Jan 2") + " at " + t.Format("15:04")
	}
}

func pluralize(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}
