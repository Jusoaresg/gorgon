package api

import (
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"

	"github.com/jusoaresg/gorgon/internal/episode/events"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	historyService "github.com/jusoaresg/gorgon/internal/history/service"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/utils"

	"github.com/labstack/echo/v4"
)

// @BasePath /api/v1

// @Summary Delete Downloaded Episode
// @Description Delete Downloaded Episode
// @Tags Database/Episodes
// @Produce json
// @Param id path int true "Episode ID"
// @Success 200 {object} schemas.DefaultResponse
// @Failure 400 {object} schemas.ErrorResponse
// @Failure 500 {object} schemas.ErrorResponse
// @Router /database/show/episode/{id} [delete]
func (h *Handler) DeleteDownloadedEpisode(c echo.Context) error {
	h.Logger.Info("Received request to Delete Downloaded Episode", slog.String("endpoint", "/database/show/episode/:id"), slog.String("method", "delete"))

	cfg, err := h.loadConfig()
	if err != nil {
		schemas.SendError(c, 400, "Error while loading config file")
		return nil
	}

	id := c.Param("id")
	idInt64, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		schemas.SendError(c, 400, "Error while converting id to int")
		return nil
	}

	ep, err := h.EpisodeRepo.GetByID(idInt64)
	if err != nil {
		h.Logger.Error("Error while fetching episode from database to delete", slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Error while fetching episode to delete")
		return nil
	}

	episodeContents, err := h.EpisodeContentRepo.ListByEpisodeId(idInt64)
	if err != nil {
		h.Logger.Error("Error while fetching episode content from database", slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Error while fetching episode content")
		return nil
	}

	show, err := h.ShowRepo.GetById(ep.ShowID)
	if err != nil {
		h.Logger.Error("Error while fetching show from database", slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Error while fetching show")
		return nil
	}

	episodeTorrent, err := h.EpisodeTorrentRepo.GetByEpisodeID(ep.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		h.Logger.Error("Error while fetching episode torrent from database", slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Error while fetching episode torrent")
		return nil
	}

	hashes := episodeTorrent.AllHashes()
	var hashesToDelete []string
	isTorrentShared := false
	for _, hash := range hashes {
		otherCount, countErr := h.EpisodeTorrentRepo.CountOtherEpisodesByHash(hash, ep.ID)
		if countErr != nil {
			h.Logger.Error("Error checking shared torrent references", slog.String("hash", hash), slog.String("error", countErr.Error()))
			schemas.SendError(c, 500, "Error while checking torrent references")
			return nil
		}
		if otherCount > 0 {
			isTorrentShared = true
			h.Logger.Info("Skipping qBittorrent torrent deletion because other episodes still share this hash",
				slog.Int64("episode_id", ep.ID),
				slog.String("hash", hash),
				slog.Int("other_episodes", otherCount),
			)
			continue
		}
		hashesToDelete = append(hashesToDelete, hash)
	}

	if len(hashesToDelete) > 0 {
		torrentService, err := h.newTorrentClient()
		if err != nil {
			h.Logger.Error("Failed to initialize torrent client for episode deletion",
				slog.Int64("episode_id", ep.ID),
				slog.Any("hashes", hashesToDelete),
				slog.String("error", err.Error()),
			)
			schemas.SendError(c, 500, "Failed to connect to qBittorrent; episode was not deleted")
			return nil
		}

		if err := torrentService.DeleteTorrents(hashesToDelete, true); err != nil {
			h.Logger.Error("Failed to delete torrent from client",
				slog.Int64("episode_id", ep.ID),
				slog.Any("hashes", hashesToDelete),
				slog.String("error", err.Error()),
			)
			schemas.SendError(c, 500, "Failed to delete torrent from qBittorrent; episode was not deleted")
			return nil
		}
	}

	downloadFolder := filepath.Join(cfg.QBittorrentDownloadFolder)

	for _, episodeContent := range episodeContents {
		if !isTorrentShared && downloadFolder != "" && episodeContent.Name != "" {
			if _, err := utils.DeleteFile(downloadFolder, episodeContent.Name); err != nil && !os.IsNotExist(err) {
				h.Logger.Error("Failed to delete downloaded episode", slog.String("error", err.Error()))
			}
		}

		if err := utils.DeleteSymlink(cfg.ShowsFolder, show.Name, ep, episodeContent); err != nil {
			h.Logger.Error("Failed to delete episode symlink from shows folder", slog.String("error", err.Error()))
		}
	}

	_ = utils.DeleteSymlink(cfg.ShowsFolder, show.Name, ep, epContentModel.EpisodeContent{})
	_ = utils.CleanBrokenSymlinksInSeason(cfg.ShowsFolder, show.Name, ep.Season)

	ep.SetNotInstalled()

	tx, err := h.DB.Beginx()
	if err != nil {
		h.Logger.Error("Failed to start transaction for episode deletion", slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Failed to update episode status")
		return nil
	}
	defer tx.Rollback()

	if err := h.EpisodeContentRepo.DeleteByEpisodeIDTx(tx, ep.ID); err != nil {
		h.Logger.Error("Failed to delete episode contents from database", slog.Int64("episode_id", ep.ID), slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Failed to update episode status")
		return nil
	}
	if err := h.EpisodeTorrentRepo.DeleteByEpisodeIDTx(tx, ep.ID); err != nil {
		h.Logger.Error("Failed to delete episode torrent association", slog.Int64("episode_id", ep.ID), slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Failed to update episode status")
		return nil
	}
	if err := h.EpisodeRepo.UpdateTx(tx, ep); err != nil {
		h.Logger.Error("Failed to set episode to not installed", slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Failed to update episode status")
		return nil
	}
	if err := tx.Commit(); err != nil {
		h.Logger.Error("Failed to commit episode deletion transaction", slog.Int64("episode_id", ep.ID), slog.String("error", err.Error()))
		schemas.SendError(c, 500, "Failed to update episode status")
		return nil
	}

	episode.EmitEpisodeTrackingUpdatedEvent(ep.ID, episodeModel.TrackingSkipped, "")

	histSvc := historyService.NewHistoryService(h.DB, h.Logger)
	if _, err := histSvc.RecordDeleted(
		ep.ShowID,
		ep.ID,
		show.Name,
		ep.Season,
		ep.Number,
		episodeTorrent.Title,
		episodeTorrent.Hash,
		episodeTorrent.Indexer,
		"user",
		"deleted by user",
	); err != nil {
		h.Logger.Warn("Failed to record deleted history event", slog.Int64("episode_id", ep.ID), slog.String("error", err.Error()))
	}

	h.Logger.Info("Successfully deleted downloaded episode", slog.Int64("episode_id", ep.ID))
	schemas.SendSuccess(c, "Delete Downloaded Episode", map[string]any{
		"toastMessage": "Episode deleted",
	})
	return nil
}
