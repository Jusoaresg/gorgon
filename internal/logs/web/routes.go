package web

import (
	"time"

	"github.com/jusoaresg/gorgon/internal/logging"
	"github.com/labstack/echo/v4"
)

func RegisterLogsRoutes(e *echo.Echo, mgr *logging.Manager, logsDir string, locationFn func() *time.Location) {
	h := NewHandler(mgr, logsDir, locationFn)

	e.GET("/logs", h.LogsPage)
	e.GET("/logs/stream", h.StreamLogs)
	e.POST("/logs/level", h.SetLogLevel)
	e.GET("/logs/export", h.ExportLogs)
	e.POST("/logs/clear", h.ClearLogs)
	e.POST("/logs/legacy-cleanup", h.CleanupLegacyFiles)
}
