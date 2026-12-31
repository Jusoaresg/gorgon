package routes

import (
	"log/slog"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/backup"
	backupApi "github.com/jusoaresg/gorgon/internal/backup/api"
	"github.com/labstack/echo/v4"
)

func SetupBackupRouter(v1 *echo.Group, deps *backup.Dependencies) {
	if deps == nil {
		return
	}
	logger := config.GetLogger()
	handler := backupApi.NewHandler(deps)

	group := v1.Group("backup")
	{
		group.GET("", handler.ListBackups)
		group.POST("", handler.CreateBackup)
		group.GET("/download", handler.DownloadFreshBackup, requireBrowserOrigin)
		group.POST("/restore", handler.RestoreBackup)
		group.GET("/:filename", handler.DownloadSavedBackup, requireBrowserOrigin)
		group.DELETE("/:filename", handler.DeleteBackup)
	}
	logger.Info("Backup routes added successfully", slog.String("endpoint", "/api/v1/backup"))
}
