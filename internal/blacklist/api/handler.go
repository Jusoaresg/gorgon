package api

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jusoaresg/gorgon/internal/blacklist"
	"github.com/jusoaresg/gorgon/internal/blacklist/model"
	"github.com/jusoaresg/gorgon/internal/blacklist/repository"
	"github.com/jusoaresg/gorgon/pkg/schemas"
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

func parseIncludeExpired(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func (h *Handler) ListBlacklist(c echo.Context) error {
	var showID int64
	if rawShowID := strings.TrimSpace(c.QueryParam("show_id")); rawShowID != "" {
		parsed, err := strconv.ParseInt(rawShowID, 10, 64)
		if err != nil || parsed < 0 {
			schemas.SendError(c, http.StatusBadRequest, "Invalid show_id parameter")
			return nil
		}
		showID = parsed
	}

	filter := model.BlacklistFilter{
		ShowID:         showID,
		Search:         strings.TrimSpace(c.QueryParam("search")),
		IncludeExpired: parseIncludeExpired(c.QueryParam("include_expired")),
	}

	entries, err := h.Repo.ListAll(filter, time.Now().Unix())
	if err != nil {
		if h.Logger != nil {
			h.Logger.Error("Failed to list blacklist entries", slog.String("error", err.Error()))
		}
		schemas.SendError(c, http.StatusInternalServerError, "Failed to list blacklist entries")
		return nil
	}

	schemas.SendSuccess(c, "ListBlacklist", entries)
	return nil
}

func (h *Handler) ListShowBlacklist(c echo.Context) error {
	showID, err := strconv.ParseInt(c.Param("showId"), 10, 64)
	if err != nil || showID <= 0 {
		schemas.SendError(c, http.StatusBadRequest, "Invalid show ID")
		return nil
	}

	filter := model.BlacklistFilter{
		ShowID:         showID,
		Search:         strings.TrimSpace(c.QueryParam("search")),
		IncludeExpired: parseIncludeExpired(c.QueryParam("include_expired")),
	}

	entries, err := h.Repo.ListAll(filter, time.Now().Unix())
	if err != nil {
		if h.Logger != nil {
			h.Logger.Error("Failed to list show blacklist entries", slog.Int64("show_id", showID), slog.String("error", err.Error()))
		}
		schemas.SendError(c, http.StatusInternalServerError, "Failed to list show blacklist entries")
		return nil
	}

	schemas.SendSuccess(c, "ListShowBlacklist", entries)
	return nil
}

func (h *Handler) DeleteBlacklistEntry(c echo.Context) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		schemas.SendError(c, http.StatusBadRequest, "Invalid blacklist entry ID")
		return nil
	}

	if err := h.Repo.DeleteByID(id); err != nil {
		if h.Logger != nil {
			h.Logger.Error("Failed to delete blacklist entry", slog.Int64("id", id), slog.String("error", err.Error()))
		}
		schemas.SendError(c, http.StatusInternalServerError, "Failed to remove blacklist entry")
		return nil
	}

	schemas.SendSuccess(c, "DeleteBlacklistEntry", map[string]any{
		"deletedId":    id,
		"toastMessage": "Release removed from blacklist",
	})
	return nil
}

func (h *Handler) ClearExpiredBlacklist(c echo.Context) error {
	deleted, err := h.Repo.DeleteExpired(time.Now().Unix())
	if err != nil {
		if h.Logger != nil {
			h.Logger.Error("Failed to clear expired blacklist entries", slog.String("error", err.Error()))
		}
		schemas.SendError(c, http.StatusInternalServerError, "Failed to clear expired blacklist entries")
		return nil
	}

	schemas.SendSuccess(c, "ClearExpiredBlacklist", map[string]any{
		"deletedCount": deleted,
		"toastMessage": "Expired blacklist entries cleared",
	})
	return nil
}

func (h *Handler) ClearShowBlacklist(c echo.Context) error {
	showID, err := strconv.ParseInt(c.Param("showId"), 10, 64)
	if err != nil || showID <= 0 {
		schemas.SendError(c, http.StatusBadRequest, "Invalid show ID")
		return nil
	}

	deleted, err := h.Repo.DeleteByShowID(showID)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Error("Failed to clear show blacklist entries", slog.Int64("show_id", showID), slog.String("error", err.Error()))
		}
		schemas.SendError(c, http.StatusInternalServerError, "Failed to clear show blacklist entries")
		return nil
	}

	schemas.SendSuccess(c, "ClearShowBlacklist", map[string]any{
		"showId":       showID,
		"deletedCount": deleted,
		"toastMessage": "Show blacklist cleared",
	})
	return nil
}
