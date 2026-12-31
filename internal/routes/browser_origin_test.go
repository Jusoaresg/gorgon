package routes

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/app"
	"github.com/jusoaresg/gorgon/internal/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	otherOrigin       = "https://other.example"
	fixtureKey        = "fixture-api-key"
	wantOriginMessage = "Gorgon blocked this request. Open Gorgon directly, or ask whoever set it up to check the proxy settings."
)

func TestBrowserOriginProtection(t *testing.T) {
	t.Setenv("GORGON_DATA_DIR", t.TempDir())
	t.Setenv("IN_DOCKER", "false")
	t.Setenv("GORGON_LOG_LEVEL", "INFO")
	previousService := config.GetConfigService()
	previousFolder, previousBaseDir, previousLogsPath := config.ConfigFolder, config.BaseDir, config.LogsPath
	previousDocker, previousPort := config.InDocker, config.Port
	require.NoError(t, config.Init())
	t.Cleanup(func() {
		assert.NoError(t, config.CloseLogger())
		assert.NoError(t, config.GetSQLite().Close())
		config.SetSQLite(nil)
		config.SetConfigService(previousService)
		config.ConfigFolder, config.BaseDir, config.LogsPath = previousFolder, previousBaseDir, previousLogsPath
		config.InDocker, config.Port = previousDocker, previousPort
	})

	deps := app.NewDependencies()
	server := httptest.NewServer(NewServer(deps))
	t.Cleanup(server.Close)
	client := server.Client()
	client.Timeout = 5 * time.Second
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	service := config.GetConfigService()
	const user, password = "admin", "fixture-password"
	loginForm := url.Values{"username": {user}, "password": {password}}
	passwordHash, err := auth.HashPassword(password)
	require.NoError(t, err)

	for _, login := range []struct {
		name    string
		enabled bool
	}{
		{"login off", false},
		{"login on", true},
	} {
		t.Run(login.name, func(t *testing.T) {
			cfg := service.Get()
			cfg.AuthEnabled = login.enabled
			cfg.AuthUsername = user
			cfg.AuthPasswordHash = passwordHash
			cfg.AuthSessionSecret = "fixture-session-secret"
			cfg.AuthApiKey = fixtureKey
			cfg.QBittorrentPassword = "fixture-torrent-password"
			cfg.ProwlarrApiKey = "fixture-indexer-key"
			cfg.TelegramBotApiKey = "fixture-bot-token"
			require.NoError(t, service.Save(&cfg))

			var session *http.Cookie
			if login.enabled {
				res, err := client.PostForm(server.URL+"/login", loginForm)
				require.NoError(t, err)
				defer res.Body.Close()
				require.Equal(t, http.StatusFound, res.StatusCode)
				cookies := res.Cookies()
				require.Len(t, cookies, 1)
				require.Equal(t, auth.SessionCookieName, cookies[0].Name)
				session = cookies[0]
			}

			t.Run("read settings", func(t *testing.T) {
				req := browserRequest(t, server.URL, http.MethodGet, "/api/v1/app/config", "", session)
				req.Header.Set("Origin", otherOrigin)
				res, err := client.Do(req)
				require.NoError(t, err)
				defer res.Body.Close()
				assertOriginRefusal(t, res)

				req = browserRequest(t, server.URL, http.MethodGet, "/api/v1/app/config", "", session)
				req.Header.Set("Origin", server.URL)
				res, err = client.Do(req)
				require.NoError(t, err)
				defer res.Body.Close()
				require.Equal(t, http.StatusOK, res.StatusCode)
				assert.Empty(t, res.Header.Get("Access-Control-Allow-Origin"))
				body, err := io.ReadAll(res.Body)
				require.NoError(t, err)
				for _, value := range []string{cfg.QBittorrentPassword, cfg.ProwlarrApiKey, cfg.TelegramBotApiKey} {
					assert.True(t, strings.Contains(string(body), value), "settings API should retain its response format")
				}
			})

			t.Run("no CORS on ordinary reads", func(t *testing.T) {
				req := browserRequest(t, server.URL, http.MethodGet, "/api/v1/health/ping", "", session)
				req.Header.Set("Origin", otherOrigin)
				res, err := client.Do(req)
				require.NoError(t, err)
				defer res.Body.Close()
				require.Equal(t, http.StatusOK, res.StatusCode)
				assert.Empty(t, res.Header.Get("Access-Control-Allow-Origin"))
				assert.Empty(t, res.Header.Get("Access-Control-Allow-Credentials"))
			})

			t.Run("delete preflight", func(t *testing.T) {
				req := browserRequest(t, server.URL, http.MethodOptions, "/api/v1/database/show/1", "", nil)
				req.Header.Set("Origin", otherOrigin)
				req.Header.Set("Access-Control-Request-Method", http.MethodDelete)
				req.Header.Set("Access-Control-Request-Headers", "X-Api-Key")
				res, err := client.Do(req)
				require.NoError(t, err)
				defer res.Body.Close()
				assertOriginRefusal(t, res)
				assert.Empty(t, res.Header.Get("Access-Control-Allow-Methods"))
			})

			for _, tc := range []struct {
				name, host, origin, fetchSite, forwardedHost string
				allowed                                      bool
			}{
				{name: "simple cross-origin form", origin: otherOrigin},
				{name: "untrusted forwarded host", origin: otherOrigin, forwardedHost: "other.example"},
				{name: "browser metadata only", fetchSite: "cross-site"},
				{name: "same-site but different origin", origin: "https://other.home.example", host: "gorgon.home.example", fetchSite: "same-site"},
				{name: "opaque origin", origin: "null"},
				{name: "different port", origin: "http://192.168.1.40:8182", host: "192.168.1.40:8181"},
				{name: "cross-site metadata with matching host", origin: "http://localhost:8181", host: "localhost:8181", fetchSite: "cross-site"},
				{name: "user initiated metadata", origin: "null", fetchSite: "none", allowed: true},
				{name: "localhost", origin: "http://localhost:8181", host: "localhost:8181", fetchSite: "same-origin", allowed: true},
				{name: "LAN address", origin: "http://192.168.1.40:8181", host: "192.168.1.40:8181", allowed: true},
				{name: "custom hostname", origin: "http://gorgon.home:8181", host: "gorgon.home:8181", allowed: true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					level := config.GetLogManager().Level
					level.Set(slog.LevelInfo, 0)
					t.Cleanup(func() { level.Set(slog.LevelInfo, 0) })
					req := browserRequest(t, server.URL, http.MethodPost, "/logs/level", "level=DEBUG", session)
					if tc.host != "" {
						req.Host = tc.host
					}
					req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
					if tc.forwardedHost != "" {
						req.Header.Set("X-Forwarded-Host", tc.forwardedHost)
					}
					if tc.origin != "" {
						req.Header.Set("Origin", tc.origin)
					}
					if tc.fetchSite != "" {
						req.Header.Set("Sec-Fetch-Site", tc.fetchSite)
					}
					res, err := client.Do(req)
					require.NoError(t, err)
					defer res.Body.Close()
					if tc.allowed {
						assert.Equal(t, http.StatusOK, res.StatusCode)
						assert.Equal(t, slog.LevelDebug, level.Level())
					} else {
						assertOriginRefusal(t, res)
						assert.Equal(t, slog.LevelInfo, level.Level())
					}
				})
			}

			t.Run("HTMX refusal on a web route", func(t *testing.T) {
				req := browserRequest(t, server.URL, http.MethodPost, "/logs/level", "level=DEBUG", session)
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.Header.Set("Origin", otherOrigin)
				req.Header.Set("HX-Request", "true")
				res, err := client.Do(req)
				require.NoError(t, err)
				defer res.Body.Close()
				assertOriginRefusal(t, res)
			})

			t.Run("HTTP login with no referrer", func(t *testing.T) {
				req := browserRequest(t, server.URL, http.MethodPost, "/login", loginForm.Encode(), nil)
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.Header.Set("Origin", "null")
				res, err := client.Do(req)
				require.NoError(t, err)
				defer res.Body.Close()
				assertOriginRefusal(t, res)
				assert.Empty(t, res.Cookies())
			})

			t.Run("API client without browser headers", func(t *testing.T) {
				req := browserRequest(t, server.URL, http.MethodPost, "/api/v1/backup", "", nil)
				if login.enabled {
					req.Header.Set("X-Api-Key", fixtureKey)
				}
				res, err := client.Do(req)
				require.NoError(t, err)
				defer res.Body.Close()
				require.Equal(t, http.StatusOK, res.StatusCode)
				body, err := io.ReadAll(res.Body)
				require.NoError(t, err)
				assert.Contains(t, string(body), "Backup created:")
			})

			t.Run("logout uses POST", func(t *testing.T) {
				req := browserRequest(t, server.URL, http.MethodGet, "/logout", "", session)
				res, err := client.Do(req)
				require.NoError(t, err)
				defer res.Body.Close()
				assert.Equal(t, http.StatusMethodNotAllowed, res.StatusCode)
				assert.Empty(t, res.Header.Get("Set-Cookie"))

				req = browserRequest(t, server.URL, http.MethodPost, "/logout", "", session)
				req.Header.Set("Origin", server.URL)
				res, err = client.Do(req)
				require.NoError(t, err)
				defer res.Body.Close()
				require.Equal(t, http.StatusFound, res.StatusCode)
				cookies := res.Cookies()
				require.Len(t, cookies, 1)
				assert.Equal(t, -1, cookies[0].MaxAge)
			})

			for _, path := range []string{"/logs/stream", "/api/v1/backup/download"} {
				t.Run(path, func(t *testing.T) {
					req := browserRequest(t, server.URL, http.MethodGet, path, "", session)
					req.Header.Set("Origin", otherOrigin)
					res, err := client.Do(req)
					require.NoError(t, err)
					defer res.Body.Close()
					assertOriginRefusal(t, res)

					// Same-origin log streams and backup links can omit Origin.
					req = browserRequest(t, server.URL, http.MethodGet, path, "", session)
					req.Header.Set("Sec-Fetch-Site", "same-origin")
					res, err = client.Do(req)
					require.NoError(t, err)
					defer res.Body.Close()
					require.Equal(t, http.StatusOK, res.StatusCode)
					if path == "/logs/stream" {
						assert.Equal(t, "text/event-stream", res.Header.Get("Content-Type"))
						connected := make([]byte, len(": connected\n\n"))
						_, err := io.ReadFull(res.Body, connected)
						require.NoError(t, err)
						assert.Equal(t, ": connected\n\n", string(connected))
					} else {
						assert.Contains(t, res.Header.Get("Content-Disposition"), "attachment")
					}
				})
			}

			t.Run("saved backup", func(t *testing.T) {
				info, _, err := deps.Backup.Service.CreateBackup("origin-test")
				require.NoError(t, err)
				path := "/api/v1/backup/" + info.Filename

				req := browserRequest(t, server.URL, http.MethodGet, path, "", session)
				req.Header.Set("Origin", otherOrigin)
				res, err := client.Do(req)
				require.NoError(t, err)
				defer res.Body.Close()
				assertOriginRefusal(t, res)
				assert.Empty(t, res.Header.Get("Content-Disposition"))

				req = browserRequest(t, server.URL, http.MethodGet, path, "", session)
				req.Header.Set("Sec-Fetch-Site", "same-origin")
				res, err = client.Do(req)
				require.NoError(t, err)
				defer res.Body.Close()
				assert.Equal(t, http.StatusOK, res.StatusCode)
				assert.Contains(t, res.Header.Get("Content-Disposition"), info.Filename)
			})

			t.Run("WebSocket", func(t *testing.T) {
				dialer := &websocket.Dialer{HandshakeTimeout: client.Timeout}
				for _, origin := range []string{server.URL, "", otherOrigin} {
					checkBrowserWebSocket(t, dialer, "ws"+strings.TrimPrefix(server.URL, "http"), "", origin, "", session, origin != otherOrigin)
				}
			})

			t.Run("HTTPS reverse proxy", func(t *testing.T) {
				checkBrowserProxy(t, server.URL, session, loginForm)
			})
		})
	}
}

func browserRequest(t *testing.T, serverURL, method, path, body string, session *http.Cookie) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, serverURL+path, strings.NewReader(body))
	require.NoError(t, err)
	if session != nil {
		req.AddCookie(session)
	}
	return req
}

func assertOriginRefusal(t *testing.T, res *http.Response) {
	t.Helper()
	assert.Empty(t, res.Header.Get("Access-Control-Allow-Origin"))
	if assert.Equal(t, http.StatusForbidden, res.StatusCode) {
		isAPI := strings.HasPrefix(res.Request.URL.Path, "/api/")
		isHTMX := res.Request.Header.Get("HX-Request") == "true"
		if isAPI || isHTMX {
			require.Contains(t, res.Header.Get("Content-Type"), "application/json")
			var body struct {
				Message string `json:"message"`
			}
			require.NoError(t, json.NewDecoder(res.Body).Decode(&body))
			assert.Equal(t, wantOriginMessage, body.Message)
		} else {
			require.Contains(t, res.Header.Get("Content-Type"), "text/plain")
			body, err := io.ReadAll(res.Body)
			require.NoError(t, err)
			assert.Equal(t, wantOriginMessage, strings.TrimSpace(string(body)))
		}
	}
}

func checkBrowserWebSocket(t *testing.T, dialer *websocket.Dialer, serverURL, host, origin, fetchSite string, session *http.Cookie, allowed bool) {
	t.Helper()
	req := browserRequest(t, serverURL, http.MethodGet, "/api/v1/ws", "", session)
	if host != "" {
		req.Header.Set("Host", host)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if fetchSite != "" {
		req.Header.Set("Sec-Fetch-Site", fetchSite)
	}
	conn, res, err := dialer.Dial(req.URL.String(), req.Header)
	if conn != nil {
		defer conn.Close()
	}
	if allowed {
		require.NoError(t, err)
	} else if assert.ErrorIs(t, err, websocket.ErrBadHandshake) {
		require.NotNil(t, res)
		defer res.Body.Close()
		assertOriginRefusal(t, res)
	}
}

func checkBrowserProxy(t *testing.T, backendURL string, session *http.Cookie, loginForm url.Values) {
	t.Helper()
	backend, err := url.Parse(backendURL)
	require.NoError(t, err)
	const publicName = "gorgon.home.example"
	const publicHost = publicName + ":8443"
	const publicOrigin = "https://" + publicHost

	for _, tc := range []struct {
		name, forwardedHost, formOrigin string
	}{
		{"original Host", publicHost, publicOrigin},
		{"no-referrer policy", publicHost, "null"},
		{"nginx host without port", publicName, publicOrigin},
		{"nginx host with internal server port", publicName + ":443", publicOrigin},
		{"nginx default upstream host", backend.Host, publicOrigin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proxy := httptest.NewTLSServer(&httputil.ReverseProxy{
				Rewrite: func(r *httputil.ProxyRequest) {
					r.SetURL(backend)
					r.SetXForwarded()
					r.Out.Host = tc.forwardedHost
				},
			})
			t.Cleanup(proxy.Close)
			client := proxy.Client()
			client.Timeout = 5 * time.Second
			client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

			req := browserRequest(t, proxy.URL, http.MethodPost, "/login", loginForm.Encode(), nil)
			req.Host = publicHost
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Origin", tc.formOrigin)
			req.Header.Set("Sec-Fetch-Site", "same-origin")
			res, err := client.Do(req)
			require.NoError(t, err)
			defer res.Body.Close()
			require.Equal(t, http.StatusFound, res.StatusCode)
			if session != nil {
				cookies := res.Cookies()
				require.Len(t, cookies, 1)
				assert.Equal(t, auth.SessionCookieName, cookies[0].Name)
				assert.True(t, cookies[0].Secure)
			} else {
				assert.Empty(t, res.Cookies())
			}

			dialer := &websocket.Dialer{
				HandshakeTimeout: client.Timeout,
				TLSClientConfig:  client.Transport.(*http.Transport).TLSClientConfig,
			}
			checkBrowserWebSocket(t, dialer, "wss"+strings.TrimPrefix(proxy.URL, "https"), publicHost, publicOrigin, "same-origin", session, tc.forwardedHost == publicHost)
		})
	}
}
