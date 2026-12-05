package routes

import (
	"log/slog"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/health"
	healthApi "github.com/jusoaresg/gorgon/internal/health/api"
	"github.com/labstack/echo/v4"
)

func SetupHealthRouter(v1 *echo.Group, deps *health.Dependencies) {
	if deps == nil {
		return
	}
	logger := config.GetLogger()
	handler := healthApi.NewHandler(deps)

	v1.GET("health", handler.GetSystemHealth)
	logger.Info("Health API routes added successfully", slog.String("endpoint", "/api/v1/health"))
}
