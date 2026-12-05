package web

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jusoaresg/gorgon/internal/blacklist"
	"github.com/jusoaresg/gorgon/internal/blacklist/model"
	"github.com/jusoaresg/gorgon/internal/blacklist/repository"
	"github.com/jusoaresg/gorgon/views"
	"github.com/labstack/echo/v4"
)

type Handler struct {
	Repo   repository.BlacklistRepositoryInterface
	Logger *slog.Logger
}

func NewHandler(deps *blacklist.Dependencies) *Handler {
	return &Handler{
		Repo:   deps.BlacklistRepo,
		Logger: deps.Logger,
	}
}

type BlacklistTableData struct {
	Entries        []model.BlacklistEntryView
	ShowID         int64
	Search         string
	IncludeExpired bool
}

type ShowBlacklistData struct {
	ShowID  int64
	Entries []model.BlacklistEntryView
}

func parseBoolQuery(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func (h *Handler) buildTableData(c echo.Context) (BlacklistTableData, error) {
	var showID int64
	if raw := strings.TrimSpace(c.QueryParam("show_id")); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
			showID = parsed
		}
	}
	search := strings.TrimSpace(c.QueryParam("search"))
	includeExpired := parseBoolQuery(c.QueryParam("include_expired"))

	entries, err := h.Repo.ListAll(model.BlacklistFilter{
		ShowID:         showID,
		Search:         search,
		IncludeExpired: includeExpired,
	}, time.Now().Unix())
	if err != nil {
		return BlacklistTableData{}, err
	}

	return BlacklistTableData{
		Entries:        entries,
		ShowID:         showID,
		Search:         search,
		IncludeExpired: includeExpired,
	}, nil
}

func (h *Handler) BlacklistTableHTMX(c echo.Context) error {
	data, err := h.buildTableData(c)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Error("Failed to render blacklist table", slog.String("error", err.Error()))
		}
		return c.String(http.StatusInternalServerError, "Failed to load blacklist entries")
	}

	return c.Render(http.StatusOK, "blacklist-table", views.PageData{Data: data})
}

func (h *Handler) ShowBlacklistHTMX(c echo.Context) error {
	showID, err := strconv.ParseInt(c.Param("showId"), 10, 64)
	if err != nil || showID <= 0 {
		return c.String(http.StatusBadRequest, "Invalid show ID")
	}

	entries, err := h.Repo.ListAll(model.BlacklistFilter{
		ShowID:         showID,
		IncludeExpired: false,
	}, time.Now().Unix())
	if err != nil {
		if h.Logger != nil {
			h.Logger.Error("Failed to render show blacklist", slog.Int64("show_id", showID), slog.String("error", err.Error()))
		}
		return c.String(http.StatusInternalServerError, "Failed to load show blacklist")
	}

	return c.Render(http.StatusOK, "show-blacklist-section", views.PageData{
		Data: ShowBlacklistData{
			ShowID:  showID,
			Entries: entries,
		},
	})
}

func (h *Handler) DeleteBlacklistEntryHTMX(c echo.Context) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		return c.String(http.StatusBadRequest, "Invalid blacklist entry ID")
	}

	if err := h.Repo.DeleteByID(id); err != nil {
		if h.Logger != nil {
			h.Logger.Error("Failed to delete blacklist entry via HTMX", slog.Int64("id", id), slog.String("error", err.Error()))
		}
		return c.String(http.StatusInternalServerError, "Failed to remove blacklist entry")
	}

	if c.QueryParam("scope") == "show" {
		showID, _ := strconv.ParseInt(c.QueryParam("show_id"), 10, 64)
		entries, err := h.Repo.ListAll(model.BlacklistFilter{ShowID: showID}, time.Now().Unix())
		if err != nil {
			return c.String(http.StatusInternalServerError, "Failed to reload show blacklist")
		}
		return c.Render(http.StatusOK, "show-blacklist-section", views.PageData{
			Data: ShowBlacklistData{
				ShowID:  showID,
				Entries: entries,
			},
		})
	}

	data, err := h.buildTableData(c)
	if err != nil {
		return c.String(http.StatusInternalServerError, "Failed to reload blacklist")
	}
	return c.Render(http.StatusOK, "blacklist-table", views.PageData{Data: data})
}

func (h *Handler) ClearExpiredBlacklistHTMX(c echo.Context) error {
	if _, err := h.Repo.DeleteExpired(time.Now().Unix()); err != nil {
		if h.Logger != nil {
			h.Logger.Error("Failed to clear expired blacklist entries via HTMX", slog.String("error", err.Error()))
		}
		return c.String(http.StatusInternalServerError, "Failed to clear expired entries")
	}

	data, err := h.buildTableData(c)
	if err != nil {
		return c.String(http.StatusInternalServerError, "Failed to reload blacklist")
	}
	return c.Render(http.StatusOK, "blacklist-table", views.PageData{Data: data})
}

func (h *Handler) ClearShowBlacklistHTMX(c echo.Context) error {
	showID, err := strconv.ParseInt(c.Param("showId"), 10, 64)
	if err != nil || showID <= 0 {
		return c.String(http.StatusBadRequest, "Invalid show ID")
	}

	if _, err := h.Repo.DeleteByShowID(showID); err != nil {
		if h.Logger != nil {
			h.Logger.Error("Failed to clear show blacklist via HTMX", slog.Int64("show_id", showID), slog.String("error", err.Error()))
		}
		return c.String(http.StatusInternalServerError, "Failed to clear show blacklist")
	}

	if c.QueryParam("scope") == "table" {
		data, err := h.buildTableData(c)
		if err != nil {
			return c.String(http.StatusInternalServerError, "Failed to reload blacklist")
		}
		return c.Render(http.StatusOK, "blacklist-table", views.PageData{Data: data})
	}

	return c.Render(http.StatusOK, "show-blacklist-section", views.PageData{
		Data: ShowBlacklistData{
			ShowID:  showID,
			Entries: []model.BlacklistEntryView{},
		},
	})
}
