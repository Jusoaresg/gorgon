package routes

import (
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
)

// immutableStaticPrefixes hold files whose names carry their version
// (vendored libraries, font subsets), so browsers can cache them forever.
var immutableStaticPrefixes = []string{"/static/fonts/", "/static/vendor/"}

// staticCacheHeaders lets browsers keep versioned assets instead of
// re-downloading them on every page load (embedded files have no
// modification time, so no Last-Modified validator is ever sent).
func staticCacheHeaders() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			path := c.Request().URL.Path
			for _, prefix := range immutableStaticPrefixes {
				if strings.HasPrefix(path, prefix) {
					c.Response().Header().Set("Cache-Control", "public, max-age=31536000, immutable")
					break
				}
			}
			return next(c)
		}
	}
}

// staticGzip compresses text assets (CSS, JS, SVG, JSON); already-compressed
// formats like woff2 and PNG are skipped.
func staticGzip() echo.MiddlewareFunc {
	return middleware.GzipWithConfig(middleware.GzipConfig{
		Skipper: func(c echo.Context) bool {
			path := c.Request().URL.Path
			for _, ext := range []string{".css", ".js", ".svg", ".json"} {
				if strings.HasSuffix(path, ext) {
					return false
				}
			}
			return true
		},
	})
}
