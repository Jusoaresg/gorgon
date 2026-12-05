package web

import (
	"github.com/jusoaresg/gorgon/internal/backup"
	"github.com/labstack/echo/v4"
)

func RegisterBackupRoutes(e *echo.Echo, deps *backup.Dependencies) {
	handler := NewHandler(deps)

	front := e.Group("/front/backup")
	front.GET("/list", handler.ListBackupsHTMX)
	front.POST("/create", handler.CreateBackupHTMX)
	front.DELETE("/:filename", handler.DeleteBackupHTMX)
	front.POST("/restore/:filename", handler.RestoreSavedBackupHTMX)
	front.POST("/restore-upload", handler.RestoreUploadHTMX)
}
