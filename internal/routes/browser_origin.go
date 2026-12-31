package routes

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/labstack/echo/v4"
)

func protectBrowserRequests(next echo.HandlerFunc) echo.HandlerFunc {
	checkOrigin := requireBrowserOrigin(next)
	return func(c echo.Context) error {
		switch c.Request().Method {
		case http.MethodGet, http.MethodHead:
			// The live log stream is registered by the logs package.
			if c.Path() != "/logs/stream" {
				return next(c)
			}
		case http.MethodOptions:
			if c.Request().Header.Get("Access-Control-Request-Method") == "" {
				return next(c)
			}
		}
		return checkOrigin(c)
	}
}

func requireBrowserOrigin(next echo.HandlerFunc) echo.HandlerFunc {
	return requireOrigin(next, browserOriginAllowed)
}

func requireWebSocketOrigin(next echo.HandlerFunc) echo.HandlerFunc {
	return requireOrigin(next, func(r *http.Request) bool {
		// WebSocket upgrades also require the Origin to match the original Host.
		return browserOriginAllowed(r) && originAllowedForHost(r)
	})
}

func requireOrigin(next echo.HandlerFunc, allowed func(*http.Request) bool) echo.HandlerFunc {
	return func(c echo.Context) error {
		c.Response().Header().Add(echo.HeaderVary, "Origin, Sec-Fetch-Site, HX-Request")
		r := c.Request()
		if !allowed(r) {
			const message = "Gorgon blocked this request. Open Gorgon directly, or ask whoever set it up to check the proxy settings."
			if strings.HasPrefix(r.URL.Path, "/api/") || strings.EqualFold(r.Header.Get("HX-Request"), "true") {
				return c.JSON(http.StatusForbidden, map[string]string{"message": message})
			}
			return c.String(http.StatusForbidden, message)
		}
		return next(c)
	}
}

func browserOriginAllowed(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return true
	case "":
		// Fall back to Origin when the browser did not send fetch metadata.
	default:
		return false
	}
	return originAllowedForHost(r)
}

func originAllowedForHost(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return true
	}
	if len(origins) != 1 {
		return false
	}
	origin, err := url.Parse(origins[0])
	if err != nil || (origin.Scheme != "http" && origin.Scheme != "https") {
		return false
	}
	// A proxy can terminate HTTPS. Compare the host and port without using forwarded headers.
	return origin.Host != "" && origins[0] == origin.Scheme+"://"+origin.Host &&
		strings.EqualFold(origin.Host, r.Host)
}
