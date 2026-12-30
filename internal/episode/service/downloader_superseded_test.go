package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/external/prowlarr/schema"
	configRepo "github.com/jusoaresg/gorgon/internal/config/repository"
	configService "github.com/jusoaresg/gorgon/internal/config/service"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDownloader_RemovesSupersededTorrents(t *testing.T) {
	configDB := testutils.GetTestDB()
	var mu sync.Mutex
	var deleted []string
	var rejectAdd atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid"})
		case "/api/v2/torrents/add":
			if rejectAdd.Load() {
				w.WriteHeader(http.StatusConflict)
			}
		case "/api/v2/torrents/info":
			_, _ = w.Write([]byte("[]"))
		case "/api/v2/torrents/delete":
			mu.Lock()
			deleted = append(deleted, r.FormValue("hashes"))
			mu.Unlock()
		}
	}))
	t.Cleanup(server.Close)

	cfgSvc, err := configService.NewConfigService(configRepo.NewAppConfigRepository(configDB, false), nil)
	require.NoError(t, err)
	host, port := server.URL, server.URL[len("http://127.0.0.1:"):]
	_, err = cfgSvc.Update(&schemas.UpdateConfigInput{QBittorrentHost: &host, QBittorrentPort: &port})
	require.NoError(t, err)
	// Set once and left in place: Telegram notifications read it in the background.
	config.SetConfigService(cfgSvc)

	setup := func(t *testing.T) (*EpisodeDownloader, []model.Episode, func() []string) {
		db := testutils.GetTestDB()
		t.Cleanup(func() { db.Close() })

		mu.Lock()
		deleted = nil
		mu.Unlock()

		showID, err := showRepository.NewShowRepository(db).Create(testutils.MakeFakeShow())
		require.NoError(t, err)
		season := testutils.MakeFakeSeason()
		season.ShowID = showID
		seasonID, err := seasonRepository.NewSeasonRepository(db).Create(season)
		require.NoError(t, err)

		epRepo := episodeRepository.NewEpisodeRepository(db)
		var ids []int64
		for i := 1; i <= 2; i++ {
			ep := testutils.MakeFakeEpisode()
			ep.ShowID, ep.SeasonID, ep.Season, ep.Number = showID, seasonID, 1, i
			ep.Tracking = model.TrackingWanted
			id, err := epRepo.Create(ep)
			require.NoError(t, err)
			ids = append(ids, id)
		}
		eps, err := epRepo.GetAllByID(ids...)
		require.NoError(t, err)
		require.NoError(t, SnatchBatchEpisodes(eps, schema.SearchResponse{Title: "Old", InfoHash: "old"}, 10, false))

		return NewEpisodeDownloader(db), eps, func() []string {
			mu.Lock()
			defer mu.Unlock()
			return append([]string{}, deleted...)
		}
	}
	pick := schema.SearchResponse{Title: "Pick", InfoHash: "new", DownloadUrl: "http://indexer/new"}

	t.Run("rejected replacement keeps the running download", func(t *testing.T) {
		d, eps, deleted := setup(t)
		rejectAdd.Store(true)
		defer rejectAdd.Store(false)
		require.Error(t, d.UpgradeEpisode(eps[0], pick, 20, UpgradeInfo{IsManual: true}))
		require.Error(t, d.DownloadBatchTorrent(eps, pick, 20, true))
		assert.Empty(t, deleted())
		for _, ep := range eps {
			torrent, err := episodeTorrentRepository.NewEpisodeTorrentRepository(d.db).GetByEpisodeID(ep.ID)
			require.NoError(t, err)
			assert.Equal(t, "old", torrent.Hash)
		}
	})
	t.Run("batch replaces every use", func(t *testing.T) {
		d, eps, deleted := setup(t)
		require.NoError(t, d.DownloadBatchTorrent(eps, pick, 20, true))
		assert.Equal(t, []string{"old"}, deleted())
	})
	t.Run("upgrade keeps a torrent another episode uses", func(t *testing.T) {
		d, eps, deleted := setup(t)
		require.NoError(t, d.UpgradeEpisode(eps[0], pick, 20, UpgradeInfo{IsManual: true}))
		assert.Empty(t, deleted())
		require.NoError(t, d.UpgradeEpisode(eps[1], pick, 20, UpgradeInfo{IsManual: true}))
		assert.Equal(t, []string{"old"}, deleted())
	})
}

func TestAddAndSaveTorrent(t *testing.T) {
	newDB := func(t *testing.T) (*sqlx.DB, model.Episode) {
		db := testutils.GetTestDB()
		t.Cleanup(func() { db.Close() })
		showID, err := showRepository.NewShowRepository(db).Create(testutils.MakeFakeShow())
		require.NoError(t, err)
		season := testutils.MakeFakeSeason()
		season.ShowID = showID
		seasonID, err := seasonRepository.NewSeasonRepository(db).Create(season)
		require.NoError(t, err)
		ep := testutils.MakeFakeEpisode()
		ep.ShowID, ep.SeasonID, ep.Tracking = showID, seasonID, model.TrackingSnatched
		ep.ID, err = episodeRepository.NewEpisodeRepository(db).Create(ep)
		require.NoError(t, err)
		return db, ep
	}
	use := func(t *testing.T, db *sqlx.DB, ep model.Episode, hash string) {
		_, err := episodeTorrentRepository.NewEpisodeTorrentRepository(db).Upsert(episodeTorrentModel.EpisodeTorrent{EpisodeId: ep.ID, Hash: hash})
		require.NoError(t, err)
	}
	ok := func() (bool, error) { return true, nil }
	saveFails := func() error { return errors.New("disk full") }

	t.Run("failed save removes a torrent nobody uses", func(t *testing.T) {
		db, _ := newDB(t)
		var deleted []string
		err := AddAndSaveTorrent(db, "fresh", ok, saveFails, func(hash string, files bool) error {
			assert.True(t, files)
			deleted = append(deleted, hash)
			return nil
		})
		require.ErrorIs(t, err, ErrSaveSnatch)
		assert.Equal(t, []string{"fresh"}, deleted)
	})

	t.Run("failed save keeps a torrent another episode uses", func(t *testing.T) {
		db, ep := newDB(t)
		use(t, db, ep, "SHARED")
		err := AddAndSaveTorrent(db, "shared", ok, saveFails, func(string, bool) error {
			t.Error("deleted a torrent that is in use")
			return nil
		})
		require.ErrorIs(t, err, ErrSaveSnatch)
	})

	t.Run("failed save keeps a torrent that was already in the client", func(t *testing.T) {
		db, _ := newDB(t)
		alreadyThere := func() (bool, error) { return false, nil }
		err := AddAndSaveTorrent(db, "external", alreadyThere, saveFails, func(string, bool) error {
			t.Error("deleted a torrent this request did not add")
			return nil
		})
		require.ErrorIs(t, err, ErrSaveSnatch)
	})

	t.Run("cleanup waits for a pick of the same torrent", func(t *testing.T) {
		db, ep := newDB(t)
		added, finish, cleaned := make(chan struct{}), make(chan struct{}), make(chan struct{})
		saved := make(chan error, 1)
		go func() {
			saved <- AddAndSaveTorrent(db, "same",
				func() (bool, error) { close(added); <-finish; return true, nil },
				func() error {
					_, err := episodeTorrentRepository.NewEpisodeTorrentRepository(db).Upsert(episodeTorrentModel.EpisodeTorrent{EpisodeId: ep.ID, Hash: "same"})
					return err
				}, nil)
		}()
		<-added
		go func() {
			RemoveSupersededTorrents(db, []string{"same"}, func(string, bool) error {
				t.Error("deleted a torrent that was just picked")
				return nil
			})
			close(cleaned)
		}()
		select {
		case <-cleaned:
			t.Error("cleanup did not wait")
		case <-time.After(50 * time.Millisecond):
		}
		close(finish)
		require.NoError(t, <-saved)
		<-cleaned
	})
}
