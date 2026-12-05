package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/jusoaresg/gorgon/internal/history/model"
	"github.com/jusoaresg/gorgon/views"
	"github.com/labstack/echo/v4"
)

const defaultPageSize = 30

type HistoryPageData struct {
	Events     []model.ActivityEvent
	Shows      []model.ShowOption
	Total      int
	EventType  string
	ShowID     int64
	Search     string
	Offset     int
	NextOffset int
	HasMore    bool
	PageSize   int
}

func (d HistoryPageData) LoadMoreURL() string {
	params := url.Values{}
	if d.EventType != "" && d.EventType != "all" {
		params.Set("event_type", d.EventType)
	}
	if d.ShowID > 0 {
		params.Set("show_id", strconv.FormatInt(d.ShowID, 10))
	}
	if d.Search != "" {
		params.Set("search", d.Search)
	}
	params.Set("offset", strconv.Itoa(d.NextOffset))
	params.Set("append", "1")
	return "/front/history/items?" + params.Encode()
}

func (d HistoryPageData) FilterURL(eventType string) string {
	params := url.Values{}
	if eventType != "" && eventType != "all" {
		params.Set("event_type", eventType)
	}
	if d.ShowID > 0 {
		params.Set("show_id", strconv.FormatInt(d.ShowID, 10))
	}
	if d.Search != "" {
		params.Set("search", d.Search)
	}
	if len(params) == 0 {
		return "/history"
	}
	return "/history?" + params.Encode()
}

func (h *Handler) buildPageData(c echo.Context) HistoryPageData {
	eventType := strings.TrimSpace(strings.ToLower(c.QueryParam("event_type")))
	if eventType == "all" {
		eventType = ""
	}
	if eventType != "" && !model.IsValidEventType(eventType) {
		eventType = ""
	}

	var showID int64
	if rawShowID := strings.TrimSpace(c.QueryParam("show_id")); rawShowID != "" {
		if parsed, err := strconv.ParseInt(rawShowID, 10, 64); err == nil && parsed > 0 {
			showID = parsed
		}
	}

	search := strings.TrimSpace(c.QueryParam("search"))

	offset := 0
	if rawOffset := strings.TrimSpace(c.QueryParam("offset")); rawOffset != "" {
		if parsed, err := strconv.Atoi(rawOffset); err == nil && parsed >= 0 {
			offset = parsed
		}
	}

	limit := defaultPageSize
	if rawLimit := strings.TrimSpace(c.QueryParam("limit")); rawLimit != "" {
		if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed > 0 && parsed <= 100 {
			limit = parsed
		}
	}

	events, total, err := h.Service.List(model.ListFilter{
		EventType: eventType,
		ShowID:    showID,
		Search:    search,
		Limit:     limit,
		Offset:    offset,
	})
	if err != nil {
		events = []model.ActivityEvent{}
		total = 0
	}

	shows, err := h.Service.ListDistinctShows()
	if err != nil {
		shows = []model.ShowOption{}
	}

	nextOffset := offset + len(events)
	hasMore := nextOffset < total

	return HistoryPageData{
		Events:     events,
		Shows:      shows,
		Total:      total,
		EventType:  eventType,
		ShowID:     showID,
		Search:     search,
		Offset:     offset,
		NextOffset: nextOffset,
		HasMore:    hasMore,
		PageSize:   limit,
	}
}

func (h *Handler) HistoryRoute(c echo.Context) error {
	data := h.buildPageData(c)

	return views.Render(c, views.View{
		Layout:  "layout",
		Default: "history",
		Data:    data,
		Styles:  []string{"history.css"},
	})
}

func (h *Handler) HistoryItemsHTMX(c echo.Context) error {
	data := h.buildPageData(c)

	if c.QueryParam("append") == "1" {
		return c.Render(http.StatusOK, "history-items-chunk", views.PageData{Data: data})
	}

	// Keep browser URL in sync with active filters for shareable links
	params := url.Values{}
	if data.EventType != "" {
		params.Set("event_type", data.EventType)
	}
	if data.ShowID > 0 {
		params.Set("show_id", fmt.Sprintf("%d", data.ShowID))
	}
	if data.Search != "" {
		params.Set("search", data.Search)
	}
	pushURL := "/history"
	if len(params) > 0 {
		pushURL += "?" + params.Encode()
	}
	c.Response().Header().Set("HX-Replace-Url", pushURL)

	return c.Render(http.StatusOK, "history-list-htmx", views.PageData{Data: data})
}
