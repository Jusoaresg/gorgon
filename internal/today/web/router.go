package web

import (
	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/internal/health"
	historyService "github.com/jusoaresg/gorgon/internal/history/service"
	showService "github.com/jusoaresg/gorgon/internal/show/service"
	"github.com/labstack/echo/v4"
)

func RegisterTodayRoutes(
	e *echo.Echo,
	db *sqlx.DB,
	aggregator *showService.ShowAggregatorService,
	history *historyService.HistoryService,
	healthSvc *health.Service,
) {
	h := NewHandler(db, aggregator, history, healthSvc)
	e.GET("/today", h.TodayRoute)
}
