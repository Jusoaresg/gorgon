package web

import (
	"github.com/jusoaresg/gorgon/internal/downloads"
	"github.com/labstack/echo/v4"
)

func RegisterDownloadsRoutes(e *echo.Echo, deps *downloads.Dependencies) {
	handler := NewHandler(deps)

	e.GET("/downloads", handler.DownloadsRoute)

	front := e.Group("/front/")
	front.GET("downloads/items", handler.DownloadsItemsHTMX)
	front.POST("downloads/remove", handler.RemoveDownload)
	front.POST("downloads/blacklist", handler.BlacklistDownload)
	front.POST("downloads/pause", handler.PauseDownload)
	front.POST("downloads/resume", handler.ResumeDownload)
	front.POST("downloads/import", handler.ImportDownload)
	front.POST("downloads/orphans/clean", handler.CleanOrphanedDownloads)
	front.GET("downloads/orphans/:hash/modal/import", handler.OrphanImportModalHTMX)
	front.GET("downloads/orphans/episodes", handler.OrphanImportEpisodesHTMX)
	front.POST("downloads/orphans/import", handler.ManualImportOrphan)
}
