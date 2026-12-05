package web

import (
	"github.com/jusoaresg/gorgon/internal/history"
	"github.com/labstack/echo/v4"
)

func RegisterHistoryRoutes(e *echo.Echo, deps *history.Dependencies) {
	handler := NewHandler(deps)

	e.GET("/history", handler.HistoryRoute)

	front := e.Group("/front/")
	front.GET("history/items", handler.HistoryItemsHTMX)
}
