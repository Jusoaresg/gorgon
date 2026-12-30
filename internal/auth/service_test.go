package auth_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/internal/auth"
	"github.com/jusoaresg/gorgon/internal/config/repository"
	"github.com/jusoaresg/gorgon/internal/config/service"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/jusoaresg/gorgon/views"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPasswordHashingAndSessionTokens(t *testing.T) {
	hash, err := auth.HashPassword("s3cr3t-pass!")
	require.NoError(t, err)
	assert.NotEqual(t, "s3cr3t-pass!", hash)
	assert.True(t, auth.VerifyPassword(hash, "s3cr3t-pass!"))
	assert.False(t, auth.VerifyPassword(hash, "wrong-pass"))

	secret, err := auth.GenerateRandomHex(32)
	require.NoError(t, err)
	assert.Len(t, secret, 64)

	token := auth.CreateSessionToken("admin", secret, time.Hour)
	user, ok := auth.ValidateSessionToken(token, secret, time.Now())
	assert.True(t, ok)
	assert.Equal(t, "admin", user)

	// Tampered token rejected
	_, ok = auth.ValidateSessionToken(token+"x", secret, time.Now())
	assert.False(t, ok)

	// Wrong secret rejected
	_, ok = auth.ValidateSessionToken(token, "other-secret", time.Now())
	assert.False(t, ok)

	// Expired token rejected
	_, ok = auth.ValidateSessionToken(token, secret, time.Now().Add(2*time.Hour))
	assert.False(t, ok)
}

func TestConfigService_AuthValidationAndJSONRedaction(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	repo := repository.NewAppConfigRepository(db, false)
	cfgSvc, err := service.NewConfigService(repo, nil)
	require.NoError(t, err)

	// Disabled by default
	assert.False(t, cfgSvc.Get().AuthEnabled)

	// Enabling without password must fail
	enable := schemas.FlexBool(true)
	_, err = cfgSvc.Update(&schemas.UpdateConfigInput{
		AuthEnabled: &enable,
	})
	assert.ErrorIs(t, err, service.ErrValidation)

	// Setting password + enabling succeeds, auto-generates secret & API key
	pw := "my-strong-password"
	updated, err := cfgSvc.Update(&schemas.UpdateConfigInput{
		AuthEnabled:  &enable,
		AuthPassword: &pw,
	})
	require.NoError(t, err)
	assert.True(t, updated.AuthEnabled)
	assert.True(t, auth.VerifyPassword(updated.AuthPasswordHash, pw))
	assert.NotEmpty(t, updated.AuthSessionSecret)
	assert.NotEmpty(t, updated.AuthApiKey)

	// Sensitive fields must never serialize to JSON
	raw, err := json.Marshal(updated)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), updated.AuthPasswordHash)
	assert.NotContains(t, string(raw), updated.AuthSessionSecret)
}

func TestAuthHandler_LoginLogoutAndRotateKey(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	repo := repository.NewAppConfigRepository(db, false)
	cfgSvc, err := service.NewConfigService(repo, nil)
	require.NoError(t, err)

	enable := schemas.FlexBool(true)
	pw := "hunter2"
	_, err = cfgSvc.Update(&schemas.UpdateConfigInput{
		AuthEnabled:  &enable,
		AuthPassword: &pw,
	})
	require.NoError(t, err)
	oldKey := cfgSvc.Get().AuthApiKey

	e := echo.New()
	e.Renderer = views.NewTemplate()
	h := auth.NewHandler(cfgSvc, nil)

	// Invalid login -> 401
	form := url.Values{"username": {"admin"}, "password": {"wrong"}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	require.NoError(t, h.LoginSubmit(e.NewContext(req, rec)))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// Valid login -> 302 + HttpOnly SameSite=Lax cookie
	form = url.Values{"username": {"admin"}, "password": {"hunter2"}, "next": {"/settings/security"}}
	req = httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	require.NoError(t, h.LoginSubmit(e.NewContext(req, rec)))
	assert.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "/settings/security", rec.Header().Get("Location"))

	cookies := rec.Result().Cookies()
	require.Len(t, cookies, 1)
	assert.Equal(t, auth.SessionCookieName, cookies[0].Name)
	assert.True(t, cookies[0].HttpOnly)
	assert.Equal(t, http.SameSiteLaxMode, cookies[0].SameSite)

	// Rotate API key
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/rotate-api-key", nil)
	rec = httptest.NewRecorder()
	require.NoError(t, h.RotateAPIKey(e.NewContext(req, rec)))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.NotEqual(t, oldKey, cfgSvc.Get().AuthApiKey)

	// Open redirect attempts must fall back to /shows on authenticated LoginPage and LoginSubmit
	sessionCookie := cookies[0]
	badNextValues := []string{
		"//evil.com",
		`/\evil.com`,
		`/shows\evil`,
		"https://evil.com/path",
		"/\t/evil.com",
		"evil.com",
		"/login",
		"/login?next=/shows",
	}
	for _, badNext := range badNextValues {
		req = httptest.NewRequest(http.MethodGet, "/login?next="+url.QueryEscape(badNext), nil)
		req.AddCookie(sessionCookie)
		rec = httptest.NewRecorder()
		require.NoError(t, h.LoginPage(e.NewContext(req, rec)))
		assert.Equal(t, http.StatusFound, rec.Code)
		assert.Equal(t, "/shows", rec.Header().Get("Location"), "LoginPage should reject next=%q", badNext)

		form = url.Values{"username": {"admin"}, "password": {"hunter2"}, "next": {badNext}}
		req = httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec = httptest.NewRecorder()
		require.NoError(t, h.LoginSubmit(e.NewContext(req, rec)))
		assert.Equal(t, http.StatusFound, rec.Code)
		assert.Equal(t, "/shows", rec.Header().Get("Location"), "LoginSubmit should reject next=%q", badNext)
	}

	// Valid relative path with query string is preserved
	req = httptest.NewRequest(http.MethodGet, "/login?next="+url.QueryEscape("/shows?tab=active"), nil)
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	require.NoError(t, h.LoginPage(e.NewContext(req, rec)))
	assert.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "/shows?tab=active", rec.Header().Get("Location"))
}
