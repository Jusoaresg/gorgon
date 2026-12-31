package service

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	tvmaze "github.com/jusoaresg/gorgon/external/tvmaze/service"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	filterModel "github.com/jusoaresg/gorgon/internal/filter_settings/model"
	filterRepository "github.com/jusoaresg/gorgon/internal/filter_settings/repository"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	settingsModel "github.com/jusoaresg/gorgon/internal/show_settings/model"
	settingsRepository "github.com/jusoaresg/gorgon/internal/show_settings/repository"
	"github.com/jusoaresg/gorgon/pkg/services"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/require"
)

func TestBotAddWithSingleConnection(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	filters := filterRepository.NewFilterSettingsRepository(db)
	require.NoError(t, filters.Save(filterModel.FilterSettings{UseAliases: false, OnlyLatin: true}))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/shows/42":
			io.WriteString(w, `{"id":42,"name":"Severance","type":"Scripted","genres":["Drama"]}`)
		case "/shows/42/seasons":
			io.WriteString(w, `[{"number":1}]`)
		case "/shows/42/episodes":
			io.WriteString(w, `[{"season":1,"number":1,"name":"Pilot","type":"regular","airstamp":"2022-02-18T00:00:00Z"}]`)
		case "/bot123:test/sendMessage":
			io.WriteString(w, `{"ok":true}`)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	logger := slog.New(slog.DiscardHandler)
	client := &TelegramService{ApiService: services.NewAPIService(server.URL+"/", logger), Logger: logger}
	tv := tvmaze.NewTvMazeSearchServiceWithURL(server.URL, logger)
	done := make(chan struct{})
	go func() {
		addShowFromBot(client, "123:test", "1", db, 42, "all", nil, tv)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Telegram /add blocked with one database connection")
	}

	shows := showRepository.NewShowRepository(db)
	show, err := shows.GetByTvMazeID(42)
	require.NoError(t, err)
	settings := settingsRepository.NewShowSettingsRepository(db)
	saved, err := settings.GetByShowID(show.ID)
	require.NoError(t, err)
	require.Equal(t, settingsModel.ShowTypeStandard, saved.ShowType)
	require.False(t, saved.UseAliases)
	require.True(t, saved.OnlyLatin)
	episodes := episodeRepository.NewEpisodeRepository(db)
	list, err := episodes.ListByShowID(show.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
}
