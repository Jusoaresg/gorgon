package api

import (
	"log/slog"
	"time"

	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	"github.com/jusoaresg/gorgon/internal/episode/schema"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/utils"

	"github.com/labstack/echo/v4"
)

// @BasePath /api/v1

// @Summary Change Episodes Status
// @Description Change Episodes Tracking Status
// @Tags Database/Show/Episode
// @Produce json
// @Param request body schema.ChangeEpisodeTrackingRequest true "Request Body"
// @Success 200 {object} schemas.DefaultResponse
// @Failure 400 {object} schemas.ErrorResponse
// @Failure 500 {object} schemas.ErrorResponse
// @Router /database/show/episode/status [post]
func (h *Handler) ChangeEpisodeStatus(c echo.Context) error {
	h.Logger.Info("Received request to Change Episode Status", slog.String("endpoint", "/database/show/episode/status"), slog.String("method", "post"))

	var request schema.ChangeEpisodeTrackingRequest

	if err := c.Bind(&request); err != nil {
		schemas.SendError(c, 500, "Failed to bind body")
		return err
	}

	// Any other value would fall into the path that discards downloads.
	if !episodeModel.IsValidTracking(request.Tracking) {
		h.Logger.Warn("Rejected episode status change without a valid status", slog.String("tracking", request.Tracking))
		schemas.SendError(c, 400, "Pick a status before saving.")
		return nil
	}

	cfg, _ := h.loadConfig()

	episodeIDs := utils.ToInt64Slice(request.EpisodeIds)
	episodes, err := h.EpisodeRepo.GetAllByID(episodeIDs...)
	if err != nil {
		h.Logger.Error("Error while fetching episode from database", slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Error while fetching episode")
		return err
	}

	change := &statusChange{
		h:            h,
		cfg:          cfg,
		tracking:     request.Tracking,
		keepExisting: request.KeepExisting && request.Tracking == episodeModel.TrackingWanted,
		deadline:     time.Now().Add(lockWaitLimit),
	}
	if err := change.run(episodes); err != nil {
		h.Logger.Error("Error while fetching episode torrents from database", slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Error while fetching episode torrents")
		return err
	}

	if change.failed+change.busy > 0 {
		h.Logger.Warn("Episode status update completed with failures",
			slog.Int("updated", change.updated),
			slog.Int("failed", change.failed),
			slog.Int("busy", change.busy),
		)
		schemas.SendError(c, 500, change.failureMessage())
		return nil
	}

	h.Logger.Info("Successfully updated episodes", slog.Int("updated", change.updated), slog.Int("kept", change.kept))
	schemas.SendSuccess(c, "Change episodes tracking", map[string]any{
		"toastMessage": change.successMessage(),
	})
	return nil
}
