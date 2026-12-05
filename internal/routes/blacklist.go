package routes

import (
	"log/slog"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/blacklist"
	blacklistApi "github.com/jusoaresg/gorgon/internal/blacklist/api"
	"github.com/labstack/echo/v4"
)

func SetupBlacklistRouter(v1 *echo.Group, deps *blacklist.Dependencies) {
	if deps == nil {
		return
	}
	logger := config.GetLogger()
	handler := blacklistApi.NewHandler(deps)

	group := v1.Group("database/blacklist")
	{
		group.GET("", handler.ListBlacklist)
		group.GET("/show/:showId", handler.ListShowBlacklist)
		group.DELETE("/expired", handler.ClearExpiredBlacklist)
		group.DELETE("/show/:showId", handler.ClearShowBlacklist)
		group.DELETE("/:id", handler.DeleteBlacklistEntry)
	}
	logger.Info("Blacklist routes added successfully", slog.String("endpoint", "/api/v1/database/blacklist"))
}
