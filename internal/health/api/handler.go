package api

import (
	"log/slog"

	"github.com/jusoaresg/gorgon/internal/health"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/labstack/echo/v4"
)

type Handler struct {
	Service *health.Service
	Logger  *slog.Logger
}

func NewHandler(deps *health.Dependencies) *Handler {
	return &Handler{
		Service: deps.Service,
		Logger:  deps.Logger,
	}
}

func (h *Handler) GetSystemHealth(c echo.Context) error {
	status := h.Service.Check(c.Request().Context())
	schemas.SendSuccess(c, "GetSystemHealth", status)
	return nil
}
