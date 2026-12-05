package service

import (
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/external/telegram/schema"
	historyModel "github.com/jusoaresg/gorgon/internal/history/model"
	historyService "github.com/jusoaresg/gorgon/internal/history/service"
)

const (
	defaultTelegramHistoryLimit = 10
	maxTelegramHistoryLimit     = 25
)

// ParseHistoryCommandArgs parses optional filter and limit arguments from `/history`.
// Examples: "", "failed", "upgrades", "10", "failed 5", "15 blacklisted".
func ParseHistoryCommandArgs(rawArg string) (eventType string, filterLabel string, limit int) {
	limit = defaultTelegramHistoryLimit
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(rawArg)))

	for _, tok := range tokens {
		if n, err := strconv.Atoi(tok); err == nil && n > 0 {
			if n > maxTelegramHistoryLimit {
				n = maxTelegramHistoryLimit
			}
			limit = n
			continue
		}

		switch tok {
		case "failed", "fail", "error", "errors", "import_failed":
			eventType = historyModel.EventImportFailed
			filterLabel = "Failed"
		case "upgrade", "upgrades", "upgraded":
			eventType = historyModel.EventUpgraded
			filterLabel = "Upgrades"
		case "snatch", "snatched":
			eventType = historyModel.EventSnatched
			filterLabel = "Snatched"
		case "import", "imported", "downloaded":
			eventType = historyModel.EventImported
			filterLabel = "Imported"
		case "blacklist", "blacklisted":
			eventType = historyModel.EventBlacklisted
			filterLabel = "Blacklisted"
		case "delete", "deleted":
			eventType = historyModel.EventDeleted
			filterLabel = "Deleted"
		case "all":
			eventType = ""
			filterLabel = ""
		}
	}

	return eventType, filterLabel, limit
}

func formatTelegramRelativeAge(unixTime int64, now time.Time) string {
	if unixTime <= 0 {
		return ""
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

func summarizeHistoryEvent(ev historyModel.ActivityEvent) string {
	details := ev.ParsedDetails()
	switch ev.EventType {
	case historyModel.EventImportFailed:
		if details.Error != "" {
			return details.Error
		}
		return ev.ReleaseTitle
	case historyModel.EventBlacklisted:
		if details.Reason != "" {
			return details.Reason
		}
		return ev.ReleaseTitle
	case historyModel.EventUpgraded:
		if details.OldScore > 0 || details.NewScore > 0 {
			if ev.ReleaseTitle != "" {
				return fmt.Sprintf("Score %d → %d • %s", details.OldScore, details.NewScore, ev.ReleaseTitle)
			}
			return fmt.Sprintf("Score %d → %d", details.OldScore, details.NewScore)
		}
		return ev.ReleaseTitle
	case historyModel.EventImported:
		if details.LinkMode != "" && ev.ReleaseTitle != "" {
			return fmt.Sprintf("%s • %s", details.LinkMode, ev.ReleaseTitle)
		}
		return ev.ReleaseTitle
	case historyModel.EventDeleted:
		if details.Reason != "" {
			return details.Reason
		}
		return ev.ReleaseTitle
	default:
		if ev.Indexer != "" && ev.ReleaseTitle != "" {
			return fmt.Sprintf("[%s] %s", ev.Indexer, ev.ReleaseTitle)
		}
		return ev.ReleaseTitle
	}
}

func GenerateHistoryText(db *sqlx.DB, rawArg string, now time.Time) string {
	eventType, filterLabel, limit := ParseHistoryCommandArgs(rawArg)
	svc := historyService.NewHistoryService(db, nil)

	events, total, err := svc.List(historyModel.ListFilter{
		EventType: eventType,
		Limit:     limit,
	})
	if err != nil {
		return "⚠️ <b>Failed to load activity history.</b>"
	}

	items := make([]schema.HistoryEventItem, 0, len(events))
	for _, ev := range events {
		items = append(items, schema.HistoryEventItem{
			EventType:   ev.EventType,
			ShowName:    ev.ShowName,
			Season:      ev.Season,
			Episode:     ev.EpisodeNumber,
			RelativeAge: formatTelegramRelativeAge(ev.EffectiveTimestamp(), now),
			Summary:     summarizeHistoryEvent(ev),
			Occurrences: ev.Occurrences,
		})
	}

	return schema.FormatHistory(schema.HistoryTemplateInput{
		FilterLabel: filterLabel,
		Total:       total,
		Events:      items,
	})
}

func buildHistoryInlineKeyboard(rawArg string) *schema.InlineKeyboardMarkup {
	eventType, _, limit := ParseHistoryCommandArgs(rawArg)
	refreshArg := fmt.Sprintf("%d", limit)
	if eventType != "" {
		refreshArg = fmt.Sprintf("%s %d", eventType, limit)
	}

	return &schema.InlineKeyboardMarkup{
		InlineKeyboard: [][]schema.InlineKeyboardButton{
			{
				{Text: "📋 All", CallbackData: fmt.Sprintf("cmd:history:all %d", limit)},
				{Text: "❌ Failed", CallbackData: fmt.Sprintf("cmd:history:failed %d", limit)},
				{Text: "⬆️ Upgrades", CallbackData: fmt.Sprintf("cmd:history:upgrades %d", limit)},
			},
			{
				{Text: "🔄 Refresh", CallbackData: "cmd:history:" + refreshArg},
			},
		},
	}
}

func sendHistoryEvents(client *TelegramService, token, chatID string, db *sqlx.DB, logger *slog.Logger, rawArg string, editMsgID ...int64) {
	if db == nil {
		_ = client.SendMessage(token, chatID, "⚠️ <b>Database unavailable.</b>")
		return
	}
	text := GenerateHistoryText(db, rawArg, time.Now())
	markup := buildHistoryInlineKeyboard(rawArg)
	sendOrEditBotMessage(client, token, chatID, text, markup, editMsgID...)
}
