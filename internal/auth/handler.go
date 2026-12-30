package auth

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/labstack/echo/v4"
)

type ConfigProvider interface {
	Get() schemas.ConfigFile
	Update(input *schemas.UpdateConfigInput) (*schemas.ConfigFile, error)
}

type Handler struct {
	Config ConfigProvider
	Logger *slog.Logger
}

func NewHandler(cfg ConfigProvider, logger *slog.Logger) *Handler {
	return &Handler{
		Config: cfg,
		Logger: logger,
	}
}

type LoginPageData struct {
	Error string
	Next  string
}

// isValidRedirect reports whether next is a path inside the app, so a login can never send the
// user to another site. CodeQL recognizes this function by name as an open redirect check.
func isValidRedirect(next string) bool {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		return false
	}
	if strings.ContainsAny(next, "\\\r\n") || strings.HasPrefix(next, "/login") {
		return false
	}
	u, err := url.Parse(next)
	return err == nil && u.Scheme == "" && u.Host == "" && u.User == nil
}

func sanitizeNext(next string) string {
	next = strings.TrimSpace(next)
	if isValidRedirect(next) {
		return next
	}
	return "/shows"
}

func (h *Handler) LoginPage(c echo.Context) error {
	cfg := h.Config.Get()
	if !cfg.AuthEnabled {
		return c.Redirect(http.StatusFound, "/shows")
	}
	if _, ok := IsAuthenticatedSession(c, cfg.AuthSessionSecret); ok {
		return c.Redirect(http.StatusFound, sanitizeNext(c.QueryParam("next")))
	}
	return c.Render(http.StatusOK, "login", LoginPageData{
		Next: sanitizeNext(c.QueryParam("next")),
	})
}

func (h *Handler) LoginSubmit(c echo.Context) error {
	cfg := h.Config.Get()
	if !cfg.AuthEnabled {
		return c.Redirect(http.StatusFound, "/shows")
	}

	username := strings.TrimSpace(c.FormValue("username"))
	password := c.FormValue("password")
	next := sanitizeNext(c.FormValue("next"))

	if username != cfg.AuthUsername || !VerifyPassword(cfg.AuthPasswordHash, password) {
		if h.Logger != nil {
			h.Logger.Warn("Failed login attempt", slog.String("username", username), slog.String("remote", c.RealIP()))
		}
		return c.Render(http.StatusUnauthorized, "login", LoginPageData{
			Error: "Invalid username or password",
			Next:  next,
		})
	}

	token := CreateSessionToken(username, cfg.AuthSessionSecret, DefaultSessionTTL)
	SetSessionCookie(c, token, DefaultSessionTTL)
	if h.Logger != nil {
		h.Logger.Info("User logged in", slog.String("username", username))
	}
	return c.Redirect(http.StatusFound, next)
}

func (h *Handler) Logout(c echo.Context) error {
	ClearSessionCookie(c)
	return c.Redirect(http.StatusFound, "/login")
}

func (h *Handler) RotateAPIKey(c echo.Context) error {
	newKey, err := GenerateRandomHex(32)
	if err != nil {
		schemas.SendError(c, http.StatusInternalServerError, "Failed to generate API key")
		return nil
	}

	updated, err := h.Config.Update(&schemas.UpdateConfigInput{
		AuthApiKey: &newKey,
	})
	if err != nil {
		schemas.SendError(c, http.StatusInternalServerError, "Failed to save new API key")
		return nil
	}

	schemas.SendSuccess(c, "RotateAPIKey", map[string]any{
		"authApiKey":   updated.AuthApiKey,
		"toastMessage": "API key rotated successfully",
	})
	return nil
}

func (h *Handler) HealthPing(c echo.Context) error {
	return c.JSON(http.StatusOK, map[string]string{
		"status": "ok",
	})
}
