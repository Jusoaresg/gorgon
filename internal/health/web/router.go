package web

import (
	"github.com/jusoaresg/gorgon/internal/health"
	"github.com/labstack/echo/v4"
)

func RegisterHealthRoutes(e *echo.Echo, deps *health.Dependencies) {
	handler := NewHandler(deps)

	e.GET("/system", handler.SystemPage)

	front := e.Group("/front/health")
	front.GET("/dashboard", handler.HealthDashboardHTMX)
	front.GET("/indicator", handler.HealthIndicatorHTMX)
	front.POST("/workers/:key/run", handler.RunWorkerNowHTMX)
}
