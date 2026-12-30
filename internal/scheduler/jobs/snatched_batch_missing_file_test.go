package jobs

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/external/qbittorrent/service"
	configRepository "github.com/jusoaresg/gorgon/internal/config/repository"
	configService "github.com/jusoaresg/gorgon/internal/config/service"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/require"
)

type batchFixture struct {
	t           *testing.T
	client      *service.QBittorrentService
	episodeRepo *episodeRepository.EpisodeRepository
	torrentRepo *episodeTorrentRepository.EpisodeTorrentRepository
	first       int64
	second      int64
	files       []map[string]any // what the torrent contains
}

// sharedTestConfig is installed once. Imports send notifications in the background
// and those read the config, so swapping the service between tests would race.
var sharedTestConfig = sync.OnceValue(func() configService.ConfigServiceInterface {
	svc, err := configService.NewConfigService(configRepository.NewAppConfigRepository(testutils.GetTestDB(), false), slog.Default())
	if err != nil {
		panic(err)
	}
	config.SetConfigService(svc)
	return svc
})

// newBatchFixture has two snatched episodes from one batch. The finished batch
// only contains a file for the first one. With inClient false the torrent is gone.
func newBatchFixture(t *testing.T, inClient bool) *batchFixture {
	t.Helper()
	cfgSvc := sharedTestConfig()
	db := testutils.GetTestDB()
	tmpDir := t.TempDir()
	downloads := filepath.Join(tmpDir, "downloads")
	shows := filepath.Join(tmpDir, "shows")
	require.NoError(t, os.MkdirAll(downloads, 0755))
	require.NoError(t, os.MkdirAll(shows, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(downloads, "Show.S01E01.1080p.mkv"), []byte("video"), 0644))

	require.NoError(t, cfgSvc.Save(&schemas.ConfigFile{QBittorrentDownloadFolder: downloads, ShowsFolder: shows, LinkMode: "symlink"}))

	f := &batchFixture{t: t, files: []map[string]any{{"name": "Show.S01E01.1080p.mkv", "size": 5, "progress": 1.0}}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test"})
		case "/api/v2/torrents/info":
			torrents := []map[string]any{}
			if inClient {
				torrents = append(torrents, map[string]any{"hash": "batch", "name": "Show S01", "progress": 1.0, "state": "stalledUP"})
			}
			_ = json.NewEncoder(w).Encode(torrents)
		case "/api/v2/torrents/files":
			_ = json.NewEncoder(w).Encode(f.files)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	client, err := service.NewQBittorrentServiceFromConfig(schemas.ConfigFile{QBittorrentHost: srv.URL}, slog.Default())
	require.NoError(t, err)

	showID, err := showRepository.NewShowRepository(db).Create(testutils.MakeFakeShow())
	require.NoError(t, err)
	season := testutils.MakeFakeSeason()
	season.ShowID = showID
	season.Number = 1
	seasonID, err := seasonRepository.NewSeasonRepository(db).Create(season)
	require.NoError(t, err)

	f.client = client
	f.episodeRepo = episodeRepository.NewEpisodeRepository(db)
	f.torrentRepo = episodeTorrentRepository.NewEpisodeTorrentRepository(db)
	add := func(number int) int64 {
		ep := testutils.MakeFakeEpisode()
		ep.ShowID, ep.SeasonID, ep.Season, ep.Number = showID, seasonID, 1, number
		ep.Tracking = model.TrackingSnatched
		id, err := f.episodeRepo.Create(ep)
		require.NoError(t, err)
		_, err = f.torrentRepo.Upsert(episodeTorrentModel.EpisodeTorrent{EpisodeId: id, Hash: "batch", IsBatch: true})
		require.NoError(t, err)
		return id
	}
	f.first, f.second = add(1), add(2)
	return f
}

func (f *batchFixture) process(id int64) {
	f.t.Helper()
	ep, err := f.episodeRepo.GetByID(id)
	require.NoError(f.t, err)
	require.NoError(f.t, ProcessSingleSnatchedDownload(&ep, f.client))
}

func (f *batchFixture) requireTracking(id int64, want string) {
	f.t.Helper()
	ep, err := f.episodeRepo.GetByID(id)
	require.NoError(f.t, err)
	require.Equal(f.t, want, ep.Tracking)
}

// Defect E.
func TestFinishedBatch_EpisodeWithoutFileIsWantedAgain(t *testing.T) {
	for name, startWithMissing := range map[string]bool{"as sibling": false, "as trigger": true} {
		t.Run(name, func(t *testing.T) {
			f := newBatchFixture(t, true)
			trigger := f.first
			if startWithMissing {
				trigger = f.second
			}

			f.process(trigger)

			f.requireTracking(f.first, model.TrackingDownloaded)
			f.requireTracking(f.second, model.TrackingWanted)
			_, err := f.torrentRepo.GetByEpisodeID(f.second)
			require.Error(t, err)
		})
	}
}

func TestFinishedBatch_EpisodeWithoutFileKeepsPreviousDownload(t *testing.T) {
	f := newBatchFixture(t, true)
	_, err := f.torrentRepo.Upsert(episodeTorrentModel.EpisodeTorrent{EpisodeId: f.second, Hash: "batch", IsBatch: true, PreviousHash: "older"})
	require.NoError(t, err)

	f.process(f.first)

	f.requireTracking(f.second, model.TrackingDownloaded)
	torrent, err := f.torrentRepo.GetByEpisodeID(f.second)
	require.NoError(t, err)
	require.Equal(t, "older", torrent.Hash)
}

func TestSnatchedEpisode_TorrentRemovedByUserIsSkipped(t *testing.T) {
	f := newBatchFixture(t, false)

	f.process(f.first)

	f.requireTracking(f.first, model.TrackingSkipped)
}

// Without any matching file the episodes used to stay snatched for good.
func TestFinishedBatch_NoMatchingFileReleasesEveryEpisode(t *testing.T) {
	f := newBatchFixture(t, true)
	f.files = []map[string]any{{"name": "Show.S07E09.1080p.mkv", "size": 5, "progress": 1.0}}
	_, err := f.torrentRepo.Upsert(episodeTorrentModel.EpisodeTorrent{EpisodeId: f.second, Hash: "batch", IsBatch: true, PreviousHash: "older"})
	require.NoError(t, err)

	f.process(f.first)

	f.requireTracking(f.first, model.TrackingWanted)
	_, err = f.torrentRepo.GetByEpisodeID(f.first)
	require.Error(t, err)
	f.requireTracking(f.second, model.TrackingDownloaded)
}

// An empty file list means the client is not ready, not that the batch lacks the episodes.
func TestFinishedBatch_EmptyFileListIsRetried(t *testing.T) {
	f := newBatchFixture(t, true)
	f.files = []map[string]any{}

	ep, err := f.episodeRepo.GetByID(f.first)
	require.NoError(t, err)
	require.Error(t, ProcessSingleSnatchedDownload(&ep, f.client))

	f.requireTracking(f.first, model.TrackingSnatched)
	f.requireTracking(f.second, model.TrackingSnatched)
}
