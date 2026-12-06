package routes

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jusoaresg/gorgon/views"
	"github.com/labstack/echo/v4"
)

func newStaticServer(t *testing.T) *echo.Echo {
	t.Helper()
	staticFS, err := fs.Sub(views.FrontStaticFS, "static")
	if err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	e.Group("/static", staticCacheHeaders(), staticGzip()).StaticFS("/", staticFS)
	return e
}

func TestStaticAssetsAreEmbeddedAndCached(t *testing.T) {
	e := newStaticServer(t)

	cases := []struct {
		path      string
		immutable bool
		gzip      bool
	}{
		{"/static/fonts/commissioner-latin.woff2", true, false},
		{"/static/fonts/ibm-plex-mono-400-latin.woff2", true, false},
		{"/static/vendor/htmx-2.0.8.min.js", true, true},
		{"/static/vendor/idiomorph-ext-0.3.0.min.js", true, true},
		{"/static/vendor/json-enc-custom-0.1.8.min.js", true, true},
		{"/static/css/fonts.css", false, true},
		{"/static/css/style.css", false, true},
	}

	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Header.Set("Accept-Encoding", "gzip")
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			gotImmutable := rec.Header().Get("Cache-Control") == "public, max-age=31536000, immutable"
			if gotImmutable != tc.immutable {
				t.Errorf("Cache-Control = %q, immutable want %v", rec.Header().Get("Cache-Control"), tc.immutable)
			}
			gotGzip := rec.Header().Get("Content-Encoding") == "gzip"
			if gotGzip != tc.gzip {
				t.Errorf("Content-Encoding = %q, gzip want %v", rec.Header().Get("Content-Encoding"), tc.gzip)
			}
		})
	}
}
