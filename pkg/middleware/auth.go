package middleware

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/jusoaresg/gorgon/internal/auth"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/labstack/echo/v4"
)

func AuthMiddleware(cfgProvider func() schemas.ConfigFile) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			cfg := cfgProvider()
			if !cfg.AuthEnabled {
				return next(c)
			}

			path := c.Request().URL.Path

			// Always allow login/logout, favicon and static assets
			if path == "/login" || path == "/logout" || path == "/favicon.ico" || strings.HasPrefix(path, "/static/") {
				return next(c)
			}

			// Allow public healthcheck endpoints for Docker HEALTHCHECK when enabled
			if cfg.AuthPublicHealth && (path == "/health" || path == "/api/v1/health/ping") {
				return next(c)
			}

			// API routes accept either X-Api-Key / Authorization: Bearer or valid session cookie
			if strings.HasPrefix(path, "/api/") {
				if apiKey := auth.ExtractAPIKey(c.Request()); auth.ValidateAPIKey(apiKey, cfg.AuthApiKey) {
					c.Set(auth.ContextUserKey, "api_key")
					return next(c)
				}
				if user, ok := auth.IsAuthenticatedSession(c, cfg.AuthSessionSecret); ok {
					c.Set(auth.ContextUserKey, user)
					return next(c)
				}
				return c.JSON(http.StatusUnauthorized, map[string]string{
					"message": "Unauthorized",
				})
			}

			// Web UI routes require a valid session cookie
			if user, ok := auth.IsAuthenticatedSession(c, cfg.AuthSessionSecret); ok {
				c.Set(auth.ContextUserKey, user)
				return next(c)
			}

			// HTMX partial requests get HX-Redirect header so the browser navigates cleanly
			if strings.EqualFold(c.Request().Header.Get("HX-Request"), "true") {
				c.Response().Header().Set("HX-Redirect", "/login")
				return c.NoContent(http.StatusUnauthorized)
			}

			nextURL := c.Request().URL.RequestURI()
			loginTarget := "/login"
			if nextURL != "" && nextURL != "/" && strings.HasPrefix(nextURL, "/") && !strings.HasPrefix(nextURL, "//") {
				loginTarget = "/login?next=" + url.QueryEscape(nextURL)
			}
			return c.Redirect(http.StatusFound, loginTarget)
		}
	}
}
