package web

import (
	"github.com/jusoaresg/gorgon/internal/blacklist"
	"github.com/labstack/echo/v4"
)

func RegisterBlacklistRoutes(e *echo.Echo, deps *blacklist.Dependencies) {
	handler := NewHandler(deps)

	front := e.Group("/front/")
	front.GET("blacklist/table", handler.BlacklistTableHTMX)
	front.DELETE("blacklist/expired", handler.ClearExpiredBlacklistHTMX)
	front.DELETE("blacklist/show/:showId", handler.ClearShowBlacklistHTMX)
	front.DELETE("blacklist/:id", handler.DeleteBlacklistEntryHTMX)
	front.GET("show/:showId/blacklist", handler.ShowBlacklistHTMX)
}
