package api

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jusoaresg/gorgon/internal/backup"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/labstack/echo/v4"
)

type Handler struct {
	Service *backup.Service
	Logger  *slog.Logger
}

func NewHandler(deps *backup.Dependencies) *Handler {
	return &Handler{
		Service: deps.Service,
		Logger:  deps.Logger,
	}
}

func (h *Handler) ListBackups(c echo.Context) error {
	backups, err := h.Service.ListBackups()
	if err != nil {
		schemas.SendError(c, http.StatusInternalServerError, "Failed to list backups")
		return nil
	}
	schemas.SendSuccess(c, "ListBackups", backups)
	return nil
}

func (h *Handler) CreateBackup(c echo.Context) error {
	if strings.EqualFold(c.QueryParam("download"), "true") {
		return h.DownloadFreshBackup(c)
	}

	info, _, err := h.Service.CreateBackup("manual")
	if err != nil {
		if h.Logger != nil {
			h.Logger.Error("Failed to create backup", slog.String("error", err.Error()))
		}
		schemas.SendError(c, http.StatusInternalServerError, "Failed to create backup: "+err.Error())
		return nil
	}

	schemas.SendSuccess(c, "CreateBackup", map[string]any{
		"backup":       info,
		"toastMessage": "Backup created: " + info.Filename,
	})
	return nil
}

func (h *Handler) DownloadFreshBackup(c echo.Context) error {
	tmpPath, err := h.Service.CreateTempBackup()
	if err != nil {
		if h.Logger != nil {
			h.Logger.Error("Failed to create temporary backup for download", slog.String("error", err.Error()))
		}
		schemas.SendError(c, http.StatusInternalServerError, "Failed to generate backup")
		return nil
	}
	defer os.Remove(tmpPath)

	downloadName := fmt.Sprintf("gorgon-backup-%s.db", time.Now().Format("20060102-150405"))
	return c.Attachment(tmpPath, downloadName)
}

func (h *Handler) DownloadSavedBackup(c echo.Context) error {
	filename := c.Param("filename")
	fullPath, err := h.Service.GetBackupPath(filename)
	if err != nil {
		schemas.SendError(c, http.StatusNotFound, "Backup not found")
		return nil
	}
	return c.Attachment(fullPath, filepath.Base(fullPath))
}

func (h *Handler) DeleteBackup(c echo.Context) error {
	filename := c.Param("filename")
	if err := h.Service.DeleteBackup(filename); err != nil {
		schemas.SendError(c, http.StatusNotFound, "Failed to delete backup: "+err.Error())
		return nil
	}
	schemas.SendSuccess(c, "DeleteBackup", map[string]any{
		"filename":     filename,
		"toastMessage": "Backup deleted",
	})
	return nil
}

func sendRestoreError(c echo.Context, err error) {
	if errors.Is(err, backup.ErrSettingsNotLoaded) {
		schemas.SendError(c, http.StatusInternalServerError, "The backup was restored, but Gorgon could not load its settings. Restart Gorgon to use them.")
		return
	}
	schemas.SendError(c, http.StatusBadRequest, "Restore failed: "+err.Error())
}

func (h *Handler) RestoreBackup(c echo.Context) error {
	contentType := c.Request().Header.Get("Content-Type")

	if strings.HasPrefix(contentType, "multipart/form-data") {
		fileHeader, err := c.FormFile("file")
		if err != nil {
			schemas.SendError(c, http.StatusBadRequest, "Missing backup file upload")
			return nil
		}
		src, err := fileHeader.Open()
		if err != nil {
			schemas.SendError(c, http.StatusBadRequest, "Failed to open uploaded file")
			return nil
		}
		defer src.Close()

		tmpFile, err := os.CreateTemp("", "gorgon-restore-upload-*.db")
		if err != nil {
			schemas.SendError(c, http.StatusInternalServerError, "Failed to buffer uploaded backup")
			return nil
		}
		tmpPath := tmpFile.Name()
		defer os.Remove(tmpPath)

		if _, err := io.Copy(tmpFile, src); err != nil {
			tmpFile.Close()
			schemas.SendError(c, http.StatusInternalServerError, "Failed to read uploaded backup")
			return nil
		}
		tmpFile.Close()

		safetyName, err := h.Service.RestoreFromFile(tmpPath)
		if err != nil {
			sendRestoreError(c, err)
			return nil
		}

		schemas.SendSuccess(c, "RestoreBackup", map[string]any{
			"safetyBackup": safetyName,
			"toastMessage": "Database restored successfully (safety backup: " + safetyName + ")",
		})
		return nil
	}

	var req struct {
		Filename string `json:"filename"`
	}
	if err := c.Bind(&req); err != nil || strings.TrimSpace(req.Filename) == "" {
		schemas.SendError(c, http.StatusBadRequest, "Filename or uploaded file is required")
		return nil
	}

	fullPath, err := h.Service.GetBackupPath(req.Filename)
	if err != nil {
		schemas.SendError(c, http.StatusNotFound, "Backup file not found")
		return nil
	}

	safetyName, err := h.Service.RestoreFromFile(fullPath)
	if err != nil {
		sendRestoreError(c, err)
		return nil
	}

	schemas.SendSuccess(c, "RestoreBackup", map[string]any{
		"safetyBackup": safetyName,
		"toastMessage": "Database restored successfully (safety backup: " + safetyName + ")",
	})
	return nil
}
