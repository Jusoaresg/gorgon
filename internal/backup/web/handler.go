package web

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"

	"github.com/jusoaresg/gorgon/internal/backup"
	"github.com/jusoaresg/gorgon/views"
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

type BackupListData struct {
	Backups []backup.BackupInfo
	Message string
	Error   string
}

func (h *Handler) renderList(c echo.Context, msg, errMsg string) error {
	backups, err := h.Service.ListBackups()
	if err != nil {
		errMsg = "Failed to load saved backups"
	}
	return c.Render(http.StatusOK, "backup-list", views.PageData{
		Data: BackupListData{
			Backups: backups,
			Message: msg,
			Error:   errMsg,
		},
	})
}

func (h *Handler) ListBackupsHTMX(c echo.Context) error {
	return h.renderList(c, "", "")
}

func (h *Handler) CreateBackupHTMX(c echo.Context) error {
	info, _, err := h.Service.CreateBackup("manual")
	if err != nil {
		return h.renderList(c, "", "Failed to create backup: "+err.Error())
	}
	return h.renderList(c, "Backup created: "+info.Filename, "")
}

func (h *Handler) DeleteBackupHTMX(c echo.Context) error {
	filename := c.Param("filename")
	if err := h.Service.DeleteBackup(filename); err != nil {
		return h.renderList(c, "", "Failed to delete backup: "+err.Error())
	}
	return h.renderList(c, "Deleted backup: "+filename, "")
}

func restoreError(err error, safetyName string) string {
	if errors.Is(err, backup.ErrSettingsNotLoaded) {
		return "The backup was restored, but Gorgon could not load its settings. Restart Gorgon to use them (safety backup saved as " + safetyName + ")"
	}
	return "Restore failed: " + err.Error()
}

func (h *Handler) RestoreSavedBackupHTMX(c echo.Context) error {
	filename := c.Param("filename")
	fullPath, err := h.Service.GetBackupPath(filename)
	if err != nil {
		return h.renderList(c, "", "Backup file not found")
	}
	safetyName, err := h.Service.RestoreFromFile(fullPath)
	if err != nil {
		return h.renderList(c, "", restoreError(err, safetyName))
	}
	return h.renderList(c, "Restored from "+filename+" (safety backup saved as "+safetyName+")", "")
}

func (h *Handler) RestoreUploadHTMX(c echo.Context) error {
	fileHeader, err := c.FormFile("file")
	if err != nil {
		return h.renderList(c, "", "Please select a .db backup file to restore")
	}
	src, err := fileHeader.Open()
	if err != nil {
		return h.renderList(c, "", "Failed to read uploaded file")
	}
	defer src.Close()

	tmpFile, err := os.CreateTemp("", "gorgon-upload-*.db")
	if err != nil {
		return h.renderList(c, "", "Failed to create temporary file")
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if _, err := io.Copy(tmpFile, src); err != nil {
		tmpFile.Close()
		return h.renderList(c, "", "Failed to save uploaded file")
	}
	tmpFile.Close()

	safetyName, err := h.Service.RestoreFromFile(tmpPath)
	if err != nil {
		return h.renderList(c, "", restoreError(err, safetyName))
	}
	return h.renderList(c, "Database restored from uploaded file (safety backup saved as "+safetyName+")", "")
}
