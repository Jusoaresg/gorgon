package schema

import (
	"fmt"
	"html"
	"strings"
)

type HistoryEventItem struct {
	EventType   string
	ShowName    string
	Season      int
	Episode     int
	RelativeAge string
	Summary     string
	Occurrences int
}

type HistoryTemplateInput struct {
	FilterLabel string
	Total       int
	Events      []HistoryEventItem
}

func historyEventEmoji(eventType string) string {
	switch eventType {
	case "snatched":
		return "📥"
	case "imported":
		return "✅"
	case "upgraded":
		return "⬆️"
	case "blacklisted":
		return "🚫"
	case "import_failed":
		return "❌"
	case "deleted":
		return "🗑️"
	default:
		return "•"
	}
}

func historyEventVerb(eventType string) string {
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

func truncateHistoryText(text string, maxLen int) string {
	clean := strings.TrimSpace(text)
	if maxLen <= 0 || len(clean) <= maxLen {
		return clean
	}
	runes := []rune(clean)
	if len(runes) <= maxLen {
		return clean
	}
	return strings.TrimSpace(string(runes[:maxLen-1])) + "…"
}

func FormatHistory(input HistoryTemplateInput) string {
	var sb strings.Builder

	title := "Activity History"
	if strings.TrimSpace(input.FilterLabel) != "" {
		title = fmt.Sprintf("Activity History — %s", html.EscapeString(input.FilterLabel))
	}
	sb.WriteString(fmt.Sprintf("📜 <b>%s</b>\n\n", title))

	if len(input.Events) == 0 {
		sb.WriteString("<i>No matching activity events found.</i>")
		return sb.String()
	}

	for i, ev := range input.Events {
		emoji := historyEventEmoji(ev.EventType)
		verb := historyEventVerb(ev.EventType)

		showPart := html.EscapeString(strings.TrimSpace(ev.ShowName))
		if showPart == "" {
			showPart = "Unknown Show"
		}
		epPart := ""
		if ev.Season > 0 || ev.Episode > 0 {
			epPart = fmt.Sprintf(" <code>S%02dE%02d</code>", ev.Season, ev.Episode)
		}

		occPart := ""
		if ev.Occurrences > 1 {
			occPart = fmt.Sprintf(" <b>(×%d)</b>", ev.Occurrences)
		}

		agePart := ""
		if strings.TrimSpace(ev.RelativeAge) != "" {
			agePart = fmt.Sprintf(" • <i>%s</i>", html.EscapeString(ev.RelativeAge))
		}

		sb.WriteString(fmt.Sprintf("%s <b>%s</b> — %s%s%s%s\n", emoji, verb, showPart, epPart, occPart, agePart))
		if summary := truncateHistoryText(ev.Summary, 140); summary != "" {
			sb.WriteString(fmt.Sprintf("  └ <code>%s</code>\n", html.EscapeString(summary)))
		}
		if i < len(input.Events)-1 {
			sb.WriteString("\n")
		}
	}

	if input.Total > len(input.Events) {
		sb.WriteString(fmt.Sprintf("\n<i>Showing %d of %d events.</i>", len(input.Events), input.Total))
	} else if len(input.Events) == 1 {
		sb.WriteString("\n<i>1 event shown.</i>")
	} else {
		sb.WriteString(fmt.Sprintf("\n<i>%d events shown.</i>", len(input.Events)))
	}

	return sb.String()
}
