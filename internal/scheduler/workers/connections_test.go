package workers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/config/repository"
	"github.com/jusoaresg/gorgon/internal/config/service"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/require"
)

func TestChangedCredentialsDoNotWaitForOldLogin(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	settings, err := service.NewConfigService(repository.NewAppConfigRepository(db, false), nil)
	require.NoError(t, err)
	defer config.SetConfigService(config.GetConfigService())
	config.SetConfigService(settings)

	started := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" {
			if r.FormValue("password") == "old" {
				close(started)
				<-release
				w.WriteHeader(http.StatusForbidden)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test"})
		}
	}))
	defer server.Close()
	cfg := settings.Get()
	cfg.QBittorrentHost, cfg.QBittorrentPort, _ = strings.Cut(server.Listener.Addr().String(), ":")
	cfg.QBittorrentUsername, cfg.QBittorrentPassword = "user", "old"
	require.NoError(t, settings.Save(&cfg))

	var torrents TorrentClient
	oldDone := make(chan error, 1)
	go func() {
		_, err := torrents.connect(t.Context())
		oldDone <- err
	}()
	defer func() {
		close(release)
		select {
		case err := <-oldDone:
			require.Error(t, err)
		case <-time.After(2 * time.Second):
			t.Fatal("old login never finished")
		}
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("old login never started")
	}

	cfg.QBittorrentPassword = "new"
	require.NoError(t, settings.Save(&cfg))
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := torrents.connect(ctx)
		done <- err
	}()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("new credentials blocked behind the old login")
	}
}
