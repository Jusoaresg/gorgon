package routes

import (
	"log/slog"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/auth"
	appConfig "github.com/jusoaresg/gorgon/internal/config"
	"github.com/labstack/echo/v4"
)

func SetupAuthRoutes(e *echo.Echo, v1 *echo.Group, cfgDeps *appConfig.Dependencies) {
	if cfgDeps == nil || cfgDeps.Service == nil {
		return
	}
	logger := config.GetLogger()
	handler := auth.NewHandler(cfgDeps.Service, logger)

	e.GET("/login", handler.LoginPage)
	e.POST("/login", handler.LoginSubmit)
	e.POST("/logout", handler.Logout)
	e.GET("/logout", handler.Logout)
	e.GET("/health", handler.HealthPing)

	v1.GET("health/ping", handler.HealthPing)
	v1.POST("auth/rotate-api-key", handler.RotateAPIKey)

	logger.Info("Auth routes added successfully", slog.String("login", "/login"))
}
