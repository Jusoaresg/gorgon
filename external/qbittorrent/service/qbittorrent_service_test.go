package service

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jusoaresg/gorgon/external/qbittorrent/schema"
	"github.com/jusoaresg/gorgon/pkg/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestLogger() *slog.Logger {
	return slog.Default()
}

func newTestService(serverURL string, logger *slog.Logger) *QBittorrentService {
	return &QBittorrentService{
		APIService: services.NewAPIService(serverURL, logger),
		Logger:     logger,
		username:   "admin",
		password:   "adminadmin",
	}
}

func TestLogin_Success(t *testing.T) {
	logger := newTestLogger()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v2/auth/login", r.URL.Path)
		assert.Equal(t, "POST", r.Method)

		r.ParseForm()
		assert.Equal(t, "admin", r.FormValue("username"))
		assert.Equal(t, "adminadmin", r.FormValue("password"))

		http.SetCookie(w, &http.Cookie{
			Name:  "QBT_SID_9191",
			Value: "test-sid-value",
			Path:  "/",
		})
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	err := svc.Login(&schema.QBittorrentLoginRequest{
		Username: "admin",
		Password: "adminadmin",
	})

	require.NoError(t, err)
	assert.Equal(t, "test-sid-value", svc.getSession().sid)
	assert.Equal(t, "QBT_SID_9191", svc.getSession().cookieName)
	assert.True(t, svc.IsAuthenticated())
}

func TestLogin_Forbidden(t *testing.T) {
	logger := newTestLogger()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte("Forbidden."))
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	err := svc.Login(&schema.QBittorrentLoginRequest{
		Username: "admin",
		Password: "wrong",
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid credentials")
}

func TestLogin_ClassicSID(t *testing.T) {
	logger := newTestLogger()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{
			Name:  "SID",
			Value: "classic-sid",
			Path:  "/",
		})
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	err := svc.Login(&schema.QBittorrentLoginRequest{
		Username: "admin",
		Password: "adminadmin",
	})

	require.NoError(t, err)
	assert.Equal(t, "classic-sid", svc.getSession().sid)
	assert.Equal(t, "SID", svc.getSession().cookieName)
}

func TestSidVerification_AlreadyLoggedIn(t *testing.T) {
	logger := newTestLogger()

	svc := newTestService("", logger)
	svc.getSession().sid = "test-sid"
	svc.getSession().cookieName = "QBT_SID_9191"

	err := svc.EnsureAuthenticated()

	require.NoError(t, err)
}

func TestSidVerification_NeedsLogin(t *testing.T) {
	logger := newTestLogger()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" {
			http.SetCookie(w, &http.Cookie{
				Name:  "QBT_SID_9191",
				Value: "fresh-sid",
				Path:  "/",
			})
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)

	err := svc.EnsureAuthenticated()
	require.NoError(t, err)
	assert.True(t, svc.IsAuthenticated())
}

func TestCookieHeader(t *testing.T) {
	svc := &QBittorrentService{
		session: &qbittorrentSession{
			cookieName: "QBT_SID_9191",
			sid:        "my-sid",
		},
	}
	assert.Equal(t, "QBT_SID_9191=my-sid", svc.cookieHeader())

	svc2 := &QBittorrentService{
		session: &qbittorrentSession{
			cookieName: "SID",
			sid:        "classic",
		},
	}
	assert.Equal(t, "SID=classic", svc2.cookieHeader())

	svc3 := &QBittorrentService{
		session: &qbittorrentSession{
			sid: "no-name",
		},
	}
	assert.Equal(t, "SID=no-name", svc3.cookieHeader())
}

func TestAddTorrent_Success(t *testing.T) {
	logger := newTestLogger()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "QBT_SID_9191", Value: "test-sid", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/torrents/add":
			assert.Equal(t, "POST", r.Method)
			assert.Contains(t, r.Header.Get("Cookie"), "QBT_SID_9191=test-sid")

			r.ParseMultipartForm(10 << 20)
			assert.Equal(t, "magnet:?xt=urn:btih:test123", r.FormValue("urls"))
			assert.Equal(t, "gorgon", r.FormValue("category"))
			assert.Equal(t, "false", r.FormValue("paused"))

			resp := addTorrentResponse{
				AddedTorrentIds: []string{"test123"},
				FailureCount:    0,
				SuccessCount:    1,
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	err := svc.AddTorrent("magnet:?xt=urn:btih:test123")
	require.NoError(t, err)
}

func TestAddTorrent_Failure(t *testing.T) {
	logger := newTestLogger()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "QBT_SID_9191", Value: "test-sid", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/torrents/add":
			resp := addTorrentResponse{
				AddedTorrentIds: []string{},
				FailureCount:    1,
				SuccessCount:    0,
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	err := svc.AddTorrent("magnet:?xt=urn:btih:bad")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failures=1")
}

func TestAddTorrent_AlreadyExists(t *testing.T) {
	logger := newTestLogger()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "QBT_SID_9191", Value: "test-sid", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/torrents/add":
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte("Conflict"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	err := svc.AddTorrent("magnet:?xt=urn:btih:already")
	require.NoError(t, err)
}

func TestDeleteTorrent_Success(t *testing.T) {
	logger := newTestLogger()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "QBT_SID_9191", Value: "test-sid", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/torrents/delete":
			assert.Equal(t, "POST", r.Method)
			r.ParseForm()
			assert.Equal(t, "abc123", r.FormValue("hashes"))
			assert.Equal(t, "true", r.FormValue("deleteFiles"))
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	err := svc.DeleteTorrent("abc123", true)
	require.NoError(t, err)
}

func TestDeleteTorrent_WrongMethod(t *testing.T) {
	logger := newTestLogger()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "QBT_SID_9191", Value: "test-sid", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/torrents/delete":
			if r.Method == "GET" {
				w.WriteHeader(http.StatusMethodNotAllowed)
				w.Write([]byte("Method Not Allowed"))
				return
			}
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	err := svc.DeleteTorrent("abc123", false)
	require.NoError(t, err)
}

func TestDeleteTorrents_BatchNormalizesAndDeduplicates(t *testing.T) {
	logger := newTestLogger()

	var receivedHashes string
	var receivedDeleteFiles string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "QBT_SID_9191", Value: "test-sid", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/torrents/delete":
			r.ParseForm()
			receivedHashes = r.FormValue("hashes")
			receivedDeleteFiles = r.FormValue("deleteFiles")
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	err := svc.DeleteTorrents([]string{"  ABC123 ", "", "abc123", "DEF456"}, true)
	require.NoError(t, err)
	assert.Equal(t, "abc123|def456", receivedHashes)
	assert.Equal(t, "true", receivedDeleteFiles)
}

func TestDeleteTorrents_EmptyHashesNoOp(t *testing.T) {
	logger := newTestLogger()

	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	err := svc.DeleteTorrents([]string{"", "   "}, true)
	require.NoError(t, err)
	assert.False(t, called)
}

func TestDeleteTorrents_ServerErrorIncludesBody(t *testing.T) {
	logger := newTestLogger()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "QBT_SID_9191", Value: "test-sid", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/torrents/delete":
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte("disk error"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	err := svc.DeleteTorrent("abc123", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "status=500")
	assert.Contains(t, err.Error(), "disk error")
}

func TestCheckTorrents_Success(t *testing.T) {
	logger := newTestLogger()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "QBT_SID_9191", Value: "test-sid", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/torrents/info":
			assert.Equal(t, "GET", r.Method)
			assert.Equal(t, "downloading", r.URL.Query().Get("filter"))
			assert.Contains(t, r.Header.Get("Cookie"), "QBT_SID_9191=test-sid")

			torrents := []schema.CheckTorrentResponse{
				{
					Name:     "test-torrent",
					Progress: 0.5,
					State:    "downloading",
					Hash:     "abc123",
					DlSpeed:  1024000,
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(torrents)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	var result []schema.CheckTorrentResponse
	err := svc.CheckTorrents("downloading", &result)
	require.NoError(t, err)
	require.Len(t, result, 1)
	assert.Equal(t, "test-torrent", result[0].Name)
	assert.Equal(t, float32(0.5), result[0].Progress)
}

func TestCheckTorrentsWithHash_Success(t *testing.T) {
	logger := newTestLogger()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "QBT_SID_9191", Value: "test-sid", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/torrents/info":
			assert.Equal(t, "all", r.URL.Query().Get("filter"))
			assert.Equal(t, "abc123hash", r.URL.Query().Get("hashes"))

			torrents := []schema.CheckTorrentResponse{
				{Name: "specific-torrent", Hash: "abc123hash", Progress: 1.0},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(torrents)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	var result []schema.CheckTorrentResponse
	err := svc.CheckTorrentsWithHash("all", "abc123hash", &result)
	require.NoError(t, err)
	require.Len(t, result, 1)
	assert.Equal(t, "specific-torrent", result[0].Name)
}

func TestCheckConnection_Success(t *testing.T) {
	logger := newTestLogger()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/app/version" {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("v4.4.0"))
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "QBT_SID_9191", Value: "test-sid", Path: "/"})
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	err := svc.CheckConnection()
	require.NoError(t, err)
}

func TestCheckConnection_Failure(t *testing.T) {
	logger := newTestLogger()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte("Forbidden."))
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	err := svc.CheckConnection()
	require.Error(t, err)
}

func TestLogin_NoContentWithoutSIDCookie(t *testing.T) {
	logger := newTestLogger()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	err := svc.Login(&schema.QBittorrentLoginRequest{
		Username: "admin",
		Password: "adminadmin",
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "SID not found")
	assert.False(t, svc.IsAuthenticated())
}

func TestLogin_SuccessBodyWithoutCookie(t *testing.T) {
	logger := newTestLogger()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("Ok."))
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	err := svc.Login(&schema.QBittorrentLoginRequest{
		Username: "admin",
		Password: "adminadmin",
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "SID not found")
}

func TestLogin_ForbiddenBanned(t *testing.T) {
	logger := newTestLogger()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte("Your IP address has been banned after too many failed authentication attempts."))
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	err := svc.Login(&schema.QBittorrentLoginRequest{
		Username: "admin",
		Password: "adminadmin",
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "banned")
	assert.NotContains(t, err.Error(), "invalid credentials")
}

func TestCheckConnection_PersistentForbiddenIncludesBody(t *testing.T) {
	logger := newTestLogger()
	var logins atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			logins.Add(1)
			http.SetCookie(w, &http.Cookie{Name: fmt.Sprintf("QBT_SID_8080_%d", logins.Load()), Value: "sid", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/app/version":
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte("Your IP address has been banned after too many failed authentication attempts."))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	err := svc.CheckConnection()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "status=403")
	assert.Contains(t, err.Error(), "banned")
	assert.Equal(t, int32(2), logins.Load(), "should have re-authenticated once before failing")
}

func TestSessionExpiry_ReauthRecovers(t *testing.T) {
	logger := newTestLogger()
	var versionCalls atomic.Int32
	var sidCounter atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "QBT_SID_8080", Value: fmt.Sprintf("sid-%d", sidCounter.Add(1)), Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/torrents/info":
			if versionCalls.Add(1) == 1 {
				w.WriteHeader(http.StatusForbidden)
				w.Write([]byte("Forbidden"))
				return
			}
			assert.Contains(t, r.Header.Get("Cookie"), "sid-2", "retry must use the fresh SID")
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode([]schema.CheckTorrentResponse{{Name: "ok", Hash: "h1"}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	var result []schema.CheckTorrentResponse
	err := svc.CheckTorrents("all", &result)

	require.NoError(t, err)
	require.Len(t, result, 1)
	assert.Equal(t, int32(2), sidCounter.Load(), "a new session should have been issued")
}

func TestGetContent_Success(t *testing.T) {
	logger := newTestLogger()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "QBT_SID_8080", Value: "test-sid", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/torrents/files":
			assert.Contains(t, r.Header.Get("Cookie"), "QBT_SID_8080=test-sid")
			assert.Equal(t, "abc123", r.URL.Query().Get("hash"))
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode([]map[string]any{
				{"name": "S01E01.mkv", "size": 1000},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, logger)
	content, err := svc.GetContent("abc123")

	require.NoError(t, err)
	require.Len(t, content, 1)
	assert.Equal(t, "S01E01.mkv", content[0].Name)
	assert.Equal(t, float64(1000), content[0].Size)
}

func TestAddTorrent_PlainTextOkAndEmpty(t *testing.T) {
	for _, body := range []string{"Ok.", "Ok.\n", ""} {
		t.Run(fmt.Sprintf("body=%q", body), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v2/auth/login":
					http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test-sid", Path: "/"})
					w.WriteHeader(http.StatusOK)
				case "/api/v2/torrents/add":
					w.Header().Set("Content-Type", "text/plain")
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(body))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()

			svc := newTestService(server.URL, newTestLogger())
			err := svc.AddTorrent("magnet:?xt=urn:btih:test123")
			require.NoError(t, err)
		})
	}
}

func TestAddTorrent_PlainTextFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test-sid", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/api/v2/torrents/add":
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("Fails."))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, newTestLogger())
	err := svc.AddTorrent("magnet:?xt=urn:btih:bad")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Fails.")
}

func TestAddTorrent_AcceptedPending(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test-sid", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/torrents/add":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"added_torrent_ids":[],"failure_count":0,"pending_count":1,"success_count":0}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, newTestLogger())
	err := svc.AddTorrent("http://prowlarr:9696/3/download?link=abc")
	require.NoError(t, err)
}

func TestAddTorrent_AcceptedWithFailureCount(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test-sid", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/torrents/add":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"added_torrent_ids":[],"failure_count":1,"pending_count":0,"success_count":0}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, newTestLogger())
	err := svc.AddTorrent("http://prowlarr:9696/3/download?link=bad")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failures=1")
}

func TestCheckTorrentsWithHash_NormalizesHashAndEmptyGuard(t *testing.T) {
	var receivedHash string
	var infoCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test-sid", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/api/v2/torrents/info":
			infoCalls.Add(1)
			receivedHash = r.URL.Query().Get("hashes")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]schema.CheckTorrentResponse{{Name: "ep1", Hash: receivedHash}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, newTestLogger())

	// Empty / whitespace hash must not query the server.
	var emptyResult []schema.CheckTorrentResponse
	require.NoError(t, svc.CheckTorrentsWithHash("all", "   ", &emptyResult))
	assert.Empty(t, emptyResult)
	assert.Zero(t, infoCalls.Load())

	// Mixed-case / padded hash must be lowercased and trimmed.
	var result []schema.CheckTorrentResponse
	require.NoError(t, svc.CheckTorrentsWithHash("all", "  ABC123DEF  ", &result))
	assert.Equal(t, "abc123def", receivedHash)
	require.Len(t, result, 1)
}

func TestPauseResumeAndGetContent_NormalizesHash(t *testing.T) {
	var pauseHash, resumeHash, contentHash string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test-sid", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/api/v2/torrents/pause":
			_ = r.ParseForm()
			pauseHash = r.FormValue("hashes")
			w.WriteHeader(http.StatusOK)
		case "/api/v2/torrents/resume":
			_ = r.ParseForm()
			resumeHash = r.FormValue("hashes")
			w.WriteHeader(http.StatusOK)
		case "/api/v2/torrents/files":
			contentHash = r.URL.Query().Get("hash")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{{"name": "ep.mkv", "size": 100}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, newTestLogger())

	require.Error(t, svc.PauseTorrent("   "))
	require.Error(t, svc.ResumeTorrent(""))
	_, err := svc.GetContent(" ")
	require.Error(t, err)

	require.NoError(t, svc.PauseTorrent("  ABC123 "))
	assert.Equal(t, "abc123", pauseHash)

	require.NoError(t, svc.ResumeTorrent(" DEF456\t"))
	assert.Equal(t, "def456", resumeHash)

	files, err := svc.GetContent("  AaBbCc ")
	require.NoError(t, err)
	assert.Equal(t, "aabbcc", contentHash)
	require.Len(t, files, 1)
}

func TestConcurrentSessionExpiry_ReauthenticatesOnce(t *testing.T) {
	var logins atomic.Int32
	var expiredHits atomic.Int32
	bothHitExpired := make(chan struct{})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			n := logins.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: fmt.Sprintf("sid-%d", n), Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/api/v2/app/version":
			if strings.Contains(r.Header.Get("Cookie"), "SID=sid-1") {
				if expiredHits.Add(1) == 2 {
					close(bothHitExpired)
				}
				<-bothHitExpired
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte("Forbidden"))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("v4.6.0"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, newTestLogger())
	require.NoError(t, svc.EnsureAuthenticated())
	require.Equal(t, int32(1), logins.Load())

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			errs[idx] = svc.CheckConnection()
		}(i)
	}
	wg.Wait()

	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	assert.Equal(t, int32(2), logins.Load(), "concurrent 403s on the same SID must trigger only one re-login")
}

func TestConcurrentLogin_ThreadSafe(t *testing.T) {
	var counter atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := counter.Add(1)
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: fmt.Sprintf("sid-%d", n), Path: "/"})
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	svc := newTestService(server.URL, newTestLogger())
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = svc.Login(&schema.QBittorrentLoginRequest{Username: "admin", Password: "adminadmin"})
			_ = svc.cookieHeader()
		}()
	}
	wg.Wait()
	assert.True(t, svc.IsAuthenticated())
}

func newCachedTestService(serverURL, username, password string, logger *slog.Logger) *QBittorrentService {
	trimmed := strings.TrimPrefix(serverURL, "http://")
	parts := strings.SplitN(trimmed, ":", 2)
	host := "http://" + parts[0]
	port := ""
	if len(parts) == 2 {
		port = parts[1]
	}
	return &QBittorrentService{
		APIService: services.NewAPIService(serverURL, logger),
		Logger:     logger,
		username:   username,
		password:   password,
		session:    getOrCreateSession(host, port, username, password),
	}
}

func TestSessionReuse_AcrossServiceInstances(t *testing.T) {
	ResetSessionCache()
	t.Cleanup(ResetSessionCache)

	var logins atomic.Int32
	var infoCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			logins.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "QBT_SID_9191", Value: "shared-sid-1", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/torrents/info":
			infoCalls.Add(1)
			assert.Equal(t, "QBT_SID_9191=shared-sid-1", r.Header.Get("Cookie"))
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]schema.CheckTorrentResponse{
				{Name: "ep1", Hash: "h1", Ratio: 1.5, SeedingTime: 7200},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	logger := newTestLogger()
	svc1 := newCachedTestService(server.URL, "admin", "secret", logger)
	svc2 := newCachedTestService(server.URL, "admin", "secret", logger)

	var res1, res2 []schema.CheckTorrentResponse
	require.NoError(t, svc1.CheckTorrents("all", &res1))
	require.NoError(t, svc2.CheckTorrents("all", &res2))

	assert.Equal(t, int32(1), logins.Load(), "second service instance should reuse cached session without logging in again")
	assert.Equal(t, int32(2), infoCalls.Load())
	require.Len(t, res2, 1)
	assert.Equal(t, 1.5, res2[0].Ratio)
	assert.Equal(t, int64(7200), res2[0].SeedingTime)
}

func TestSessionReuse_ConfigChangeStartsFreshSession(t *testing.T) {
	ResetSessionCache()
	t.Cleanup(ResetSessionCache)

	var logins atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			n := logins.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: fmt.Sprintf("sid-%d", n), Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/api/v2/app/version":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("v5.0.0"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	logger := newTestLogger()
	svcOld := newCachedTestService(server.URL, "admin", "pass1", logger)
	svcNewPass := newCachedTestService(server.URL, "admin", "pass2", logger)
	svcNewUser := newCachedTestService(server.URL, "other", "pass2", logger)

	require.NoError(t, svcOld.CheckConnection())
	require.NoError(t, svcNewPass.CheckConnection())
	require.NoError(t, svcNewUser.CheckConnection())

	assert.Equal(t, int32(3), logins.Load(), "changing credentials must not reuse previous session")
}

func TestSessionReuse_ReauthAcrossInstancesOn403(t *testing.T) {
	ResetSessionCache()
	t.Cleanup(ResetSessionCache)

	var logins atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			n := logins.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: fmt.Sprintf("sid-%d", n), Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/api/v2/app/version":
			if r.Header.Get("Cookie") == "SID=sid-1" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte("Forbidden"))
				return
			}
			assert.Equal(t, "SID=sid-2", r.Header.Get("Cookie"))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("v5.0.0"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	logger := newTestLogger()
	svc1 := newCachedTestService(server.URL, "admin", "secret", logger)
	require.NoError(t, svc1.EnsureAuthenticated())
	require.Equal(t, int32(1), logins.Load())

	// svc2 encounters 403 on expired sid-1, re-authenticates to sid-2.
	svc2 := newCachedTestService(server.URL, "admin", "secret", logger)
	require.NoError(t, svc2.CheckConnection())
	require.Equal(t, int32(2), logins.Load())

	// svc3 immediately uses refreshed sid-2 without logging in again.
	svc3 := newCachedTestService(server.URL, "admin", "secret", logger)
	require.NoError(t, svc3.CheckConnection())
	assert.Equal(t, int32(2), logins.Load())
}

func TestSessionReuse_ConcurrentInstancesSingleLogin(t *testing.T) {
	ResetSessionCache()
	t.Cleanup(ResetSessionCache)

	var logins atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			n := logins.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: fmt.Sprintf("sid-%d", n), Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/api/v2/app/version":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("v5.0.0"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	logger := newTestLogger()
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			svc := newCachedTestService(server.URL, "admin", "secret", logger)
			errs[idx] = svc.CheckConnection()
		}(i)
	}
	wg.Wait()

	for _, err := range errs {
		require.NoError(t, err)
	}
	assert.Equal(t, int32(1), logins.Load(), "concurrent instances sharing a session must log in only once")
}

func TestAddBatchTorrent_SetsSequentialDownloadAndGetContentProgress(t *testing.T) {
	var gotSequential, gotFirstLast string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test-sid", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/api/v2/torrents/add":
			require.NoError(t, r.ParseMultipartForm(1<<20))
			gotSequential = r.FormValue("sequentialDownload")
			gotFirstLast = r.FormValue("firstLastPiecePrio")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/torrents/files":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"name": "batch/ep01.mkv", "size": 500, "progress": 1.0},
				{"name": "batch/ep02.mkv", "size": 500, "progress": 0.42},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc := newTestService(server.URL, newTestLogger())
	require.NoError(t, svc.AddBatchTorrent("magnet:?xt=urn:btih:batch123"))
	assert.Equal(t, "true", gotSequential)
	assert.Equal(t, "true", gotFirstLast)

	contents, err := svc.GetContent("batch123")
	require.NoError(t, err)
	require.Len(t, contents, 2)
	assert.InDelta(t, 1.0, contents[0].Progress, 1e-6)
	assert.InDelta(t, 0.42, contents[1].Progress, 1e-6)
}

func TestEnsureTorrent_ConflictIsOnlyADuplicateWhenTheHashExists(t *testing.T) {
	for name, tc := range map[string]struct {
		infoStatus int
		info       string
		wantErr    bool
	}{
		"already in the client": {http.StatusOK, `[{"hash":"already"}]`, false},
		"rejected":              {http.StatusOK, `[]`, true},
		"other torrent":         {http.StatusOK, `[{"hash":"other"}]`, true},
		"lookup failed":         {http.StatusBadRequest, `[]`, true},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v2/auth/login":
					http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test-sid", Path: "/"})
				case "/api/v2/torrents/add":
					w.WriteHeader(http.StatusConflict)
				case "/api/v2/torrents/info":
					w.WriteHeader(tc.infoStatus)
					_, _ = w.Write([]byte(tc.info))
				}
			}))
			defer server.Close()

			created, err := newTestService(server.URL, newTestLogger()).EnsureTorrent("magnet:?xt=urn:btih:already", "ALREADY", false)
			assert.False(t, created, "callers must not delete a torrent they did not add")
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
