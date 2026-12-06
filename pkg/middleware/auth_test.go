package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/internal/auth"
	gorgonMiddleware "github.com/jusoaresg/gorgon/pkg/middleware"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
)

func setupEchoWithAuth(cfg *schemas.ConfigFile) *echo.Echo {
	e := echo.New()
	e.Use(gorgonMiddleware.AuthMiddleware(func() schemas.ConfigFile { return *cfg }))

	okHandler := func(c echo.Context) error { return c.String(http.StatusOK, "ok") }
	e.GET("/shows", okHandler)
	e.GET("/login", okHandler)
	e.GET("/health", okHandler)
	e.GET("/static/css/style.css", okHandler)
	e.GET("/favicon.ico", okHandler)
	e.GET("/api/v1/health/ping", okHandler)
	e.GET("/api/v1/database/show", okHandler)
	return e
}

func TestAuthMiddleware_DisabledByDefaultAllowsAll(t *testing.T) {
	cfg := schemas.ConfigFile{AuthEnabled: false}
	e := setupEchoWithAuth(&cfg)

	for _, path := range []string{"/shows", "/api/v1/database/show", "/health"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code, "path=%s", path)
	}
}

func TestAuthMiddleware_EnabledEnforcesSessionAndAPIKey(t *testing.T) {
	cfg := schemas.ConfigFile{
		AuthEnabled:       true,
		AuthUsername:      "admin",
		AuthSessionSecret: "super-secret-session-key",
		AuthApiKey:        "api-key-123456",
		AuthPublicHealth:  true,
	}
	e := setupEchoWithAuth(&cfg)

	// 1. Public routes allowed without credentials
	for _, path := range []string{"/login", "/favicon.ico", "/static/css/style.css", "/health", "/api/v1/health/ping"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code, "public path=%s", path)
	}

	// 2. Unauthenticated Web UI redirects to /login
	req := httptest.NewRequest(http.MethodGet, "/shows", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusFound, rec.Code)
	assert.Contains(t, rec.Header().Get("Location"), "/login")

	// 3. Unauthenticated HTMX gets 401 + HX-Redirect
	req = httptest.NewRequest(http.MethodGet, "/shows", nil)
	req.Header.Set("HX-Request", "true")
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Equal(t, "/login", rec.Header().Get("HX-Redirect"))

	// 4. Unauthenticated API returns 401 JSON
	req = httptest.NewRequest(http.MethodGet, "/api/v1/database/show", nil)
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// 5. API with X-Api-Key succeeds
	req = httptest.NewRequest(http.MethodGet, "/api/v1/database/show", nil)
	req.Header.Set("X-Api-Key", "api-key-123456")
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)

	// 6. API with Authorization: Bearer succeeds
	req = httptest.NewRequest(http.MethodGet, "/api/v1/database/show", nil)
	req.Header.Set("Authorization", "Bearer api-key-123456")
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)

	// 7. API with wrong key fails
	req = httptest.NewRequest(http.MethodGet, "/api/v1/database/show", nil)
	req.Header.Set("X-Api-Key", "wrong-key")
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// 8. Valid session cookie accesses both Web UI and API
	token := auth.CreateSessionToken("admin", cfg.AuthSessionSecret, time.Hour)
	for _, path := range []string{"/shows", "/api/v1/database/show"} {
		req = httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
		rec = httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code, "session path=%s", path)
	}

	// 9. When AuthPublicHealth is false, /health requires auth
	cfg.AuthPublicHealth = false
	req = httptest.NewRequest(http.MethodGet, "/health", nil)
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusFound, rec.Code)
}
