package web

import (
	"log/slog"
	"net/http"

	"github.com/jusoaresg/gorgon/internal/health"
	"github.com/jusoaresg/gorgon/views"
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

func (h *Handler) SystemPage(c echo.Context) error {
	status := h.Service.Check(c.Request().Context())
	return views.Render(c, views.View{
		Layout:    "layout",
		Default:   "system",
		Templates: map[string]string{"dashboard": "system-health-content"},
		Data:      status,
		Styles:    []string{"system.css"},
	})
}

func (h *Handler) HealthDashboardHTMX(c echo.Context) error {
	status := h.Service.Check(c.Request().Context())
	return c.Render(http.StatusOK, "system-health-content", views.PageData{Data: status})
}

func (h *Handler) HealthIndicatorHTMX(c echo.Context) error {
	status := h.Service.Check(c.Request().Context())
	return c.Render(http.StatusOK, "sidebar-health-indicator", views.PageData{Data: status})
}
