package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
	qbittorrentService "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	configService "github.com/jusoaresg/gorgon/internal/config/service"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	epContentRepository "github.com/jusoaresg/gorgon/internal/episode_content/repository"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	"github.com/jusoaresg/gorgon/internal/health"
	"github.com/jusoaresg/gorgon/internal/scheduler/cron"
	seasonModel "github.com/jusoaresg/gorgon/internal/season/model"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showModel "github.com/jusoaresg/gorgon/internal/show/model"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/pkg/concurrency"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/jusoaresg/gorgon/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeTorrentDeleter struct {
	deletedHashes [][]string
	deleteFiles   []bool
	err           error
}

func (f *fakeTorrentDeleter) DeleteTorrent(hash string, deleteFiles bool) error {
	return f.DeleteTorrents([]string{hash}, deleteFiles)
}

func (f *fakeTorrentDeleter) DeleteTorrents(hashes []string, deleteFiles bool) error {
	f.deleteFiles = append(f.deleteFiles, deleteFiles)
	if f.err != nil {
		return f.err
	}
	f.deletedHashes = append(f.deletedHashes, hashes)
	return nil
}

func seedDownloadedEpisode(t *testing.T, contentNames []string, torrentHash string) (*sqlx.DB, int64, *episodeRepository.EpisodeRepository, *episodeTorrentRepository.EpisodeTorrentRepository, func()) {
	t.Helper()
	t.Setenv("GORGON_LOG_LEVEL", "info")
	oldPath := config.LogsPath
	config.LogsPath = t.TempDir()
	config.NewLogger()
	t.Cleanup(func() {
		_ = config.CloseLogger()
		config.LogsPath = oldPath
	})
	db := testutils.GetTestDB()

	showRepo := showRepository.NewShowRepository(db)
	seasonRepo := seasonRepository.NewSeasonRepository(db)
	epRepo := episodeRepository.NewEpisodeRepository(db)
	contentRepo := epContentRepository.NewEpisodeContentRepository(db)
	torrentRepo := episodeTorrentRepository.NewEpisodeTorrentRepository(db)

	showID, err := showRepo.Create(showModel.Show{Name: "Test Show", TvMazeID: 1})
	require.NoError(t, err)

	seasonID, err := seasonRepo.Create(seasonModel.Season{ShowID: showID, Number: 1})
	require.NoError(t, err)

	epID, err := epRepo.Create(episodeModel.Episode{
		ShowID:   showID,
		SeasonID: seasonID,
		Season:   1,
		Number:   1,
		Name:     "Pilot",
		Tracking: episodeModel.TrackingDownloaded,
	})
	require.NoError(t, err)

	for _, name := range contentNames {
		_, err := contentRepo.Create(epContentModel.EpisodeContent{
			EpisodeId: epID,
			Name:      name,
			FilePath:  "",
			Size:      1024,
		})
		require.NoError(t, err)
	}

	if torrentHash != "" {
		_, err := torrentRepo.Upsert(episodeTorrentModel.EpisodeTorrent{
			EpisodeId: epID,
			Hash:      torrentHash,
			Title:     "Test.Show.S01E01.1080p",
		})
		require.NoError(t, err)
	}

	return db, epID, epRepo, torrentRepo, func() { _ = db.Close() }
}

func TestVerifyEpisodeWasDeleted_AbortsOnMissingFolder(t *testing.T) {
	db, epID, epRepo, _, cleanup := seedDownloadedEpisode(t, []string{"Test.Show.S01E01.mkv"}, "hash123")
	defer cleanup()

	showsDir := t.TempDir()
	missingDownloadDir := filepath.Join(t.TempDir(), "unmounted-downloads")

	cfg := &schemas.ConfigFile{
		ShowsFolder:               showsDir,
		QBittorrentDownloadFolder: missingDownloadDir,
		LinkMode:                  "symlink",
	}
	fakeQbit := &fakeTorrentDeleter{}

	verifyEpisodeWasDeletedWithDeps(db, cfg, func(_ *slog.Logger) (qbittorrentService.TorrentDeleter, error) {
		return fakeQbit, nil
	})

	ep, err := epRepo.GetByID(epID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingDownloaded, ep.Tracking, "episode must remain downloaded when storage folder is inaccessible")
	assert.Empty(t, fakeQbit.deletedHashes, "torrents must not be deleted when storage folder is inaccessible")
}

func TestVerifyEpisodeWasDeleted_MultiFilePartialMissing(t *testing.T) {
	db, epID, epRepo, _, cleanup := seedDownloadedEpisode(t, []string{"Test.Show.S01E01.nfo", "Test.Show.S01E01.mkv"}, "hash123")
	defer cleanup()

	showsDir := t.TempDir()
	downloadDir := t.TempDir()

	// Create only the video file; the .nfo auxiliary file is missing.
	require.NoError(t, os.WriteFile(filepath.Join(downloadDir, "Test.Show.S01E01.mkv"), []byte("video"), 0644))

	cfg := &schemas.ConfigFile{
		ShowsFolder:               showsDir,
		QBittorrentDownloadFolder: downloadDir,
		LinkMode:                  "symlink",
	}
	fakeQbit := &fakeTorrentDeleter{}

	verifyEpisodeWasDeletedWithDeps(db, cfg, func(_ *slog.Logger) (qbittorrentService.TorrentDeleter, error) {
		return fakeQbit, nil
	})

	ep, err := epRepo.GetByID(epID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingDownloaded, ep.Tracking, "episode must remain downloaded if any tracked file still exists")
	assert.Empty(t, fakeQbit.deletedHashes, "torrent must not be deleted when only an auxiliary file is missing")
}

func TestVerifyEpisodeWasDeleted_UnreachableQbitDefersDeletion(t *testing.T) {
	db, epID, epRepo, torrentRepo, cleanup := seedDownloadedEpisode(t, []string{"Test.Show.S01E01.mkv"}, "hash123")
	defer cleanup()

	showsDir := t.TempDir()
	downloadDir := t.TempDir()

	cfg := &schemas.ConfigFile{
		ShowsFolder:               showsDir,
		QBittorrentDownloadFolder: downloadDir,
		LinkMode:                  "symlink",
	}

	addSecondDownload(t, db, epID, cfg, true, true)
	called := false
	verifyEpisodeWasDeletedWithDeps(db, cfg, func(_ *slog.Logger) (qbittorrentService.TorrentDeleter, error) {
		called = true
		return nil, errors.New("qbittorrent unreachable")
	})
	assert.True(t, called)

	ep, err := epRepo.GetByID(epID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingDownloaded, ep.Tracking, "episode must remain downloaded when qBittorrent is unreachable")

	torr, err := torrentRepo.GetByEpisodeID(epID)
	require.NoError(t, err)
	assert.Equal(t, "hash123", torr.Hash, "torrent record must not be deleted when qBittorrent is unreachable")
}

func TestVerifyEpisodeWasDeleted_EmptyContentNameDoesNotStatRoot(t *testing.T) {
	db, epID, epRepo, _, cleanup := seedDownloadedEpisode(t, []string{""}, "hash456")
	defer cleanup()

	showsDir := t.TempDir()
	downloadDir := t.TempDir()

	cfg := &schemas.ConfigFile{
		ShowsFolder:               showsDir,
		QBittorrentDownloadFolder: downloadDir,
		LinkMode:                  "symlink",
	}
	addSecondDownload(t, db, epID, cfg, true, true)
	fakeQbit := &fakeTorrentDeleter{}

	verifyEpisodeWasDeletedWithDeps(db, cfg, func(_ *slog.Logger) (qbittorrentService.TorrentDeleter, error) {
		return fakeQbit, nil
	})

	ep, err := epRepo.GetByID(epID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingSkipped, ep.Tracking, "empty content name should be treated as missing rather than statting download root")
	require.Len(t, fakeQbit.deletedHashes, 1)
	assert.Equal(t, []string{"hash456"}, fakeQbit.deletedHashes[0])
	assert.Equal(t, []bool{false}, fakeQbit.deleteFiles)
}

func addSecondDownload(t *testing.T, db *sqlx.DB, firstID int64, cfg *schemas.ConfigFile, source, library bool) {
	t.Helper()
	episodes := episodeRepository.NewEpisodeRepository(db)
	ep, err := episodes.GetByID(firstID)
	require.NoError(t, err)
	ep.Number, ep.Name = 2, "Second"
	id, err := episodes.Create(ep)
	require.NoError(t, err)
	content := epContentModel.EpisodeContent{EpisodeId: id, Name: "Test.Show.S01E02.mkv"}
	contents := epContentRepository.NewEpisodeContentRepository(db)
	_, err = contents.Create(content)
	require.NoError(t, err)
	download := filepath.Join(cfg.QBittorrentDownloadFolder, content.Name)
	if source {
		require.NoError(t, os.WriteFile(download, []byte("video"), 0644))
	}
	if library {
		dir := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1")
		require.NoError(t, os.MkdirAll(dir, 0755))
		dest := filepath.Join(dir, "Test Show - S1E2 - Second.mkv")
		if source {
			require.NoError(t, os.Link(download, dest))
		} else {
			require.NoError(t, os.WriteFile(dest, []byte("video"), 0644))
		}
	}
}

func TestVerifyEpisodeWasDeleted_MissingStorageChangesNothing(t *testing.T) {
	for _, tc := range []struct {
		name                               string
		single, source, library, unrelated bool
	}{
		{name: "both empty"},
		{name: "only download folder empty", library: true},
		{name: "only shows folder empty", source: true},
		{name: "only unrelated files in shows", source: true, unrelated: true},
		{name: "only unrelated files in downloads", library: true, unrelated: true},
		{name: "no tracked files despite other entries", unrelated: true},
		{name: "one episode without evidence of storage", single: true, unrelated: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, id, _, _, cleanup := seedDownloadedEpisode(t, []string{"Test.Show.S01E01.mkv"}, "hash123")
			defer cleanup()
			cfg := &schemas.ConfigFile{ShowsFolder: t.TempDir(), QBittorrentDownloadFolder: t.TempDir()}
			if !tc.single {
				addSecondDownload(t, db, id, cfg, tc.source, tc.library)
			}
			if tc.unrelated {
				for _, root := range []string{cfg.ShowsFolder, cfg.QBittorrentDownloadFolder} {
					require.NoError(t, os.WriteFile(filepath.Join(root, "unrelated"), nil, 0644))
				}
			}
			logs, unsubscribe := config.GetLogManager().Broadcaster.Subscribe(8)
			defer unsubscribe()
			var before, after int
			require.NoError(t, db.Get(&before, "SELECT total_changes()"))
			for range 2 {
				verifyEpisodeWasDeletedWithDeps(db, cfg, func(*slog.Logger) (qbittorrentService.TorrentDeleter, error) {
					t.Error("contacted qBittorrent while storage was uncertain")
					return &fakeTorrentDeleter{}, nil
				})
			}
			require.NoError(t, db.Get(&after, "SELECT total_changes()"))
			assert.Equal(t, before, after, "the entire scan must be read-only")
			select {
			case entry := <-logs:
				assert.Equal(t, int(slog.LevelWarn), entry.LevelNum)
			default:
				t.Error("missing storage warning")
			}
			if !tc.library {
				assert.NoDirExists(t, filepath.Join(cfg.ShowsFolder, "Test Show"))
			}
		})
	}
}

type verificationConfig struct {
	configService.ConfigServiceInterface
	cfg schemas.ConfigFile
}

func (c verificationConfig) Get() schemas.ConfigFile { return c.cfg }

func TestVerifyEpisodeWasDeleted_DoesNotCleanOrMigrateWithoutStorage(t *testing.T) {
	db, _, _, _, cleanup := seedDownloadedEpisode(t, []string{"Test.Show.S01E01.mkv"}, "")
	defer cleanup()
	cfg := schemas.ConfigFile{ShowsFolder: t.TempDir(), QBittorrentDownloadFolder: t.TempDir()}
	old := config.GetConfigService()
	t.Cleanup(func() { config.SetConfigService(old) })
	config.SetConfigService(verificationConfig{cfg: cfg})
	_, err := db.Exec("UPDATE shows SET name = 'Test: Show'")
	require.NoError(t, err)
	empty := filepath.Join(cfg.ShowsFolder, "Test_ Show", "Season 2")
	legacy := filepath.Join(cfg.ShowsFolder, "Test: Show", "Season 1")
	require.NoError(t, os.MkdirAll(empty, 0755))
	require.NoError(t, os.MkdirAll(legacy, 0755))
	poster := filepath.Join(legacy, "poster.jpg")
	require.NoError(t, os.WriteFile(poster, nil, 0644))

	VerifyEpisodeWasDeletedWithDB(db)

	assert.DirExists(t, empty)
	assert.FileExists(t, poster)
}

func TestVerifyEpisodeWasDeleted_StatErrorIsUnknown(t *testing.T) {
	for _, location := range []string{"download", "stored", "template"} {
		t.Run(location, func(t *testing.T) {
			db, id, episodes, _, cleanup := seedDownloadedEpisode(t, []string{"Test.Show.S01E01.mkv"}, "hash123")
			defer cleanup()
			cfg := &schemas.ConfigFile{ShowsFolder: t.TempDir(), QBittorrentDownloadFolder: t.TempDir()}
			addSecondDownload(t, db, id, cfg, true, true)
			loop := filepath.Join(cfg.QBittorrentDownloadFolder, "Test.Show.S01E01.mkv")
			switch location {
			case "stored":
				loop = filepath.Join(cfg.ShowsFolder, "registered.mkv")
				_, err := db.Exec("UPDATE episode_contents SET file_path = ? WHERE episode_id = ?", loop, id)
				require.NoError(t, err)
			case "template":
				loop = filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1", "Test Show - S1E1 - Pilot.mkv")
			}
			require.NoError(t, os.Symlink(loop, loop))
			verifyEpisodeWasDeletedWithDeps(db, cfg, func(*slog.Logger) (qbittorrentService.TorrentDeleter, error) {
				t.Error("contacted qBittorrent after a stat error")
				return &fakeTorrentDeleter{}, nil
			})
			ep, err := episodes.GetByID(id)
			require.NoError(t, err)
			assert.Equal(t, episodeModel.TrackingDownloaded, ep.Tracking)
			target, err := os.Readlink(loop)
			require.NoError(t, err)
			assert.Equal(t, loop, target)
		})
	}
}

func TestVerifyEpisodeWasDeleted_ConfirmedMissingKeepsFiles(t *testing.T) {
	db, id, episodes, _, cleanup := seedDownloadedEpisode(t, []string{"Test.Show.S01E01.mkv"}, "hash123")
	defer cleanup()
	cfg := &schemas.ConfigFile{ShowsFolder: t.TempDir(), QBittorrentDownloadFolder: t.TempDir()}
	addSecondDownload(t, db, id, cfg, true, true)
	season := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1")
	extra := filepath.Join(season, "Test Show - S01E01 - Pilot.srt")
	require.NoError(t, os.WriteFile(extra, []byte("subtitles"), 0644))
	broken := filepath.Join(season, "bonus.mkv")
	require.NoError(t, os.Symlink("missing.mkv", broken))

	var requested []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/torrents/delete":
			assert.Equal(t, "false", r.FormValue("deleteFiles"))
			requested = append(requested, r.FormValue("hashes"))
		default:
			http.NotFound(w, r)
		}
	}))
	cfg.QBittorrentHost = server.URL
	verifyEpisodeWasDeletedWithDeps(db, cfg, func(logger *slog.Logger) (qbittorrentService.TorrentDeleter, error) {
		return qbittorrentService.NewQBittorrentServiceFromConfig(*cfg, logger)
	})
	server.Close()

	ep, err := episodes.GetByID(id)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingSkipped, ep.Tracking)
	assert.Equal(t, []string{"hash123"}, requested)
	assert.FileExists(t, extra)
	_, err = os.Lstat(broken)
	assert.NoError(t, err)
}

func TestVerifyEpisodeWasDeleted_PreservesRegisteredPaths(t *testing.T) {
	db, id, _, _, cleanup := seedDownloadedEpisode(t, []string{"Pilot.en.srt", "Pilot.pt-BR.srt", "Pilot 720p.mkv", "Pilot 1080p.mkv"}, "hash123")
	defer cleanup()
	cfg := &schemas.ConfigFile{ShowsFolder: t.TempDir(), QBittorrentDownloadFolder: t.TempDir()}
	season := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1")
	require.NoError(t, os.MkdirAll(season, 0755))
	repo := epContentRepository.NewEpisodeContentRepository(db)
	contents, err := repo.ListByEpisodeId(id)
	require.NoError(t, err)
	for i, c := range contents {
		source := filepath.Join(cfg.QBittorrentDownloadFolder, c.Name)
		require.NoError(t, os.WriteFile(source, []byte(c.Name), 0644))
		c.FilePath = filepath.Join(season, "Test Show - S1E1 - "+c.Name)
		require.NoError(t, os.Symlink(source, c.FilePath))
		require.NoError(t, repo.Update(c))
		contents[i] = c
	}

	// Another row owns a link to the same download, even if it looks stale.
	other := filepath.Join(season, "Test Show - S1E1 - TBA.mkv")
	require.NoError(t, os.Symlink(filepath.Join(cfg.QBittorrentDownloadFolder, "Pilot 720p.mkv"), other))
	_, err = repo.Create(epContentModel.EpisodeContent{EpisodeId: id, Name: "Pilot 720p.mkv", FilePath: other})
	require.NoError(t, err)

	for range 2 {
		verifyEpisodeWasDeletedWithDeps(db, cfg, func(*slog.Logger) (qbittorrentService.TorrentDeleter, error) {
			t.Fatal("a registered file was mistaken for a deletion")
			return nil, nil
		})
		for _, c := range contents {
			got, err := repo.GetById(c.ID)
			require.NoError(t, err)
			assert.Equal(t, c.FilePath, got.FilePath)
			data, err := os.ReadFile(c.FilePath)
			require.NoError(t, err)
			assert.Equal(t, c.Name, string(data))
		}
		assert.FileExists(t, other)
	}
}

func TestVerifyEpisodeWasDeleted_ReservesAbsentAndNewPaths(t *testing.T) {
	db, id, _, _, cleanup := seedDownloadedEpisode(t, []string{"Pilot.en.srt", "Pilot.en.srt"}, "")
	defer cleanup()
	cfg := &schemas.ConfigFile{ShowsFolder: t.TempDir(), QBittorrentDownloadFolder: t.TempDir()}
	addSecondDownload(t, db, id, cfg, true, true)
	source := filepath.Join(cfg.QBittorrentDownloadFolder, "Pilot.en.srt")
	require.NoError(t, os.WriteFile(source, []byte("English"), 0644))
	absent := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1", "Test Show - S1E1 - Pilot.srt")
	repo := epContentRepository.NewEpisodeContentRepository(db)
	_, err := repo.Create(epContentModel.EpisodeContent{EpisodeId: id, Name: "Pilot.pt-BR.srt", FilePath: absent})
	require.NoError(t, err)

	var paths []string
	for range 2 {
		verifyEpisodeWasDeletedWithDeps(db, cfg, func(*slog.Logger) (qbittorrentService.TorrentDeleter, error) {
			t.Fatal("the episode is still present")
			return nil, nil
		})
		contents, err := repo.ListByEpisodeId(id)
		require.NoError(t, err)
		var current []string
		for _, c := range contents {
			if c.Name == "Pilot.en.srt" {
				assert.NotEqual(t, absent, c.FilePath)
				assert.FileExists(t, c.FilePath)
				current = append(current, c.FilePath)
			}
		}
		require.Len(t, current, 2)
		assert.NotEqual(t, current[0], current[1])
		assert.NoFileExists(t, absent)
		if paths != nil {
			assert.ElementsMatch(t, paths, current)
		}
		paths = current
	}
}

func runFileCheck(t *testing.T, db *sqlx.DB, cfg *schemas.ConfigFile) *fakeTorrentDeleter {
	t.Helper()
	qbit := &fakeTorrentDeleter{}
	verifyEpisodeWasDeletedWithDeps(db, cfg, func(*slog.Logger) (qbittorrentService.TorrentDeleter, error) {
		return qbit, nil
	})
	return qbit
}

func TestVerifyEpisodeWasDeleted_RepairsProvenLinks(t *testing.T) {
	for _, change := range []string{"hardlink", "symlink", "template", "downloads", "legacy folder", "own file"} {
		t.Run(change, func(t *testing.T) {
			db, id, _, _, cleanup := seedDownloadedEpisode(t, []string{"Pilot.mkv"}, "hash")
			defer cleanup()
			cfg := &schemas.ConfigFile{ShowsFolder: t.TempDir(), QBittorrentDownloadFolder: t.TempDir(), LinkMode: "symlink"}
			addSecondDownload(t, db, id, cfg, true, true)
			repo := epContentRepository.NewEpisodeContentRepository(db)
			c, err := repo.GetByEpisodeId(id)
			require.NoError(t, err)
			source := filepath.Join(cfg.QBittorrentDownloadFolder, c.Name)
			require.NoError(t, os.WriteFile(source, []byte("source"), 0644))
			dest := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1", "Test Show - S1E1 - Pilot.mkv")
			c.FilePath = dest
			switch change {
			case "symlink":
				require.NoError(t, utils.CreateHardlink(source, dest))
			case "legacy folder":
				_, err = db.Exec("UPDATE shows SET name = 'Test: Show'")
				require.NoError(t, err)
				dest = filepath.Join(cfg.ShowsFolder, "Test_ Show", "Season 1", "Test_ Show - S1E1 - Pilot.mkv")
				old := filepath.Join(cfg.ShowsFolder, "Test: Show", "Season 1", filepath.Base(dest))
				require.NoError(t, utils.CreateSymlink(source, old))
				c.FilePath = cfg.QBittorrentDownloadFolder
				require.NoError(t, os.Rename(filepath.Join(cfg.ShowsFolder, "Test Show"), filepath.Join(cfg.ShowsFolder, "Test_ Show")))
				require.NoError(t, os.Rename(filepath.Join(filepath.Dir(dest), "Test Show - S1E2 - Second.mkv"), filepath.Join(filepath.Dir(dest), "Test_ Show - S1E2 - Second.mkv")))
			case "own file":
				require.NoError(t, os.WriteFile(dest, []byte("mine"), 0644))
				cfg.EpisodeNamingTemplate = "S{season:02}E{episode:02}"
			default:
				require.NoError(t, utils.CreateSymlink(source, dest))
				switch change {
				case "hardlink":
					cfg.LinkMode = "hardlink"
				case "template":
					cfg.EpisodeNamingTemplate = "S{season:02}E{episode:02}"
					dest = filepath.Join(filepath.Dir(dest), "S01E01.mkv")
				case "downloads":
					newDir := cfg.QBittorrentDownloadFolder + "-moved"
					require.NoError(t, os.Rename(cfg.QBittorrentDownloadFolder, newDir))
					cfg.QBittorrentDownloadFolder = newDir
				}
			}
			require.NoError(t, repo.Update(c))
			for range 2 {
				assert.Empty(t, runFileCheck(t, db, cfg).deleteFiles)
				got, err := repo.GetById(c.ID)
				require.NoError(t, err)
				assert.Equal(t, dest, got.FilePath)
				data, err := os.ReadFile(dest)
				require.NoError(t, err)
				if change == "own file" {
					assert.Equal(t, "mine", string(data))
					continue
				}
				assert.Equal(t, "source", string(data))
				info, err := os.Lstat(dest)
				require.NoError(t, err)
				assert.Equal(t, cfg.LinkMode == "hardlink", info.Mode().IsRegular())
				entries, err := os.ReadDir(filepath.Dir(dest))
				require.NoError(t, err)
				assert.Len(t, entries, 2)
				assert.NoDirExists(t, filepath.Join(cfg.ShowsFolder, "Test: Show"))
			}
		})
	}
}

func fileCheckFixture(t *testing.T) (*sqlx.DB, int64, *schemas.ConfigFile) {
	t.Helper()
	db, id, _, _, cleanup := seedDownloadedEpisode(t, []string{"Pilot.mkv"}, "hash")
	t.Cleanup(cleanup)
	cfg := &schemas.ConfigFile{ShowsFolder: t.TempDir(), QBittorrentDownloadFolder: t.TempDir(), LinkMode: "symlink"}
	addSecondDownload(t, db, id, cfg, true, true)
	return db, id, cfg
}

func checkHealth(t *testing.T) health.WorkerStatus {
	t.Helper()
	for _, worker := range health.DefaultTracker().Snapshot() {
		if worker.Key == health.WorkerVerifyDeleted {
			return worker
		}
	}
	t.Fatal("deleted episode worker missing")
	return health.WorkerStatus{}
}

func TestFileCheck_MassDisappearanceAfterImport(t *testing.T) {
	db, id, cfg := fileCheckFixture(t)
	episodes := episodeRepository.NewEpisodeRepository(db)
	repo := epContentRepository.NewEpisodeContentRepository(db)
	ep, err := episodes.GetByID(id)
	require.NoError(t, err)
	for n := 3; n <= 21; n++ {
		ep.Number = n
		other, err := episodes.Create(ep)
		require.NoError(t, err)
		name := fmt.Sprintf("Missing.S01E%02d.mkv", n)
		_, err = repo.Create(epContentModel.EpisodeContent{EpisodeId: other, Name: name, FilePath: filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1", name)})
		require.NoError(t, err)
	}
	var before, after int
	require.NoError(t, db.Get(&before, "SELECT total_changes()"))
	for range 5 {
		qbit := runFileCheck(t, db, cfg)
		assert.Empty(t, qbit.deleteFiles)
	}
	require.NoError(t, db.Get(&after, "SELECT total_changes()"))
	assert.Equal(t, before, after)
	assert.NotEqual(t, "ok", checkHealth(t).Status)
}

func TestFileCheck_RechecksBeforeRemoval(t *testing.T) {
	for _, change := range []string{"episode", "contents", "torrent", "new file", "disk swap", "episode lock", "torrent lock"} {
		t.Run(change, func(t *testing.T) {
			db, id, cfg := fileCheckFixture(t)
			client := &fakeTorrentDeleter{}
			switch change {
			case "episode lock":
				defer concurrency.LockEpisode(id)()
			case "torrent lock":
				unlock, ok := concurrency.TryLockTorrentHash("hash")
				require.True(t, ok)
				defer unlock()
			}
			changed := false
			verifyEpisodeWasDeletedWithDeps(db, cfg, func(*slog.Logger) (qbittorrentService.TorrentDeleter, error) {
				changed = true
				switch change {
				case "episode":
					_, err := db.Exec("UPDATE episodes SET tracking = 'snatched' WHERE id = ?", id)
					require.NoError(t, err)
				case "contents":
					_, err := db.Exec("UPDATE episode_contents SET name = 'New.mkv' WHERE episode_id = ?", id)
					require.NoError(t, err)
				case "torrent":
					_, err := db.Exec("UPDATE episode_torrents SET hash = 'new' WHERE episode_id = ?", id)
					require.NoError(t, err)
				case "new file":
					require.NoError(t, os.WriteFile(filepath.Join(cfg.QBittorrentDownloadFolder, "Pilot.mkv"), nil, 0644))
				case "disk swap":
					require.NoError(t, os.Rename(cfg.ShowsFolder, cfg.ShowsFolder+"-old"))
					require.NoError(t, os.Mkdir(cfg.ShowsFolder, 0755))
				}
				return client, nil
			})
			if change != "episode lock" && change != "torrent lock" {
				require.True(t, changed)
			}
			assert.Empty(t, client.deletedHashes)
			ep, err := episodeRepository.NewEpisodeRepository(db).GetByID(id)
			require.NoError(t, err)
			assert.NotEqual(t, episodeModel.TrackingSkipped, ep.Tracking)
			repo := epContentRepository.NewEpisodeContentRepository(db)
			_, err = repo.GetByEpisodeId(id)
			assert.NoError(t, err)
			_, err = episodeTorrentRepository.NewEpisodeTorrentRepository(db).GetByEpisodeID(id)
			assert.NoError(t, err)
		})
	}
}

func TestFileCheck_MatchesOtherEpisodeNames(t *testing.T) {
	for _, name := range []string{"Old Show - S1E1 - Pilot.mkv", "Test Show - S01E01 - Pilot 1080p.mp4", "New name S01E01.mkv"} {
		t.Run(name, func(t *testing.T) {
			db, id, cfg := fileCheckFixture(t)
			path := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1", name)
			require.NoError(t, os.WriteFile(path, []byte("mine"), 0644))
			registered := filepath.Join(t.TempDir(), name)
			if name == "New name S01E01.mkv" {
				registered = filepath.Join(filepath.Dir(path), "Test Show - S1E1 - Pilot.mkv")
			}
			_, err := db.Exec("UPDATE episode_contents SET file_path = ? WHERE episode_id = ?", registered, id)
			require.NoError(t, err)
			assert.Empty(t, runFileCheck(t, db, cfg).deleteFiles)
			ep, err := episodeRepository.NewEpisodeRepository(db).GetByID(id)
			require.NoError(t, err)
			assert.Equal(t, episodeModel.TrackingDownloaded, ep.Tracking)
			assert.FileExists(t, path)
		})
	}
}

func TestFileCheck_OnlyCleansOwnBrokenLink(t *testing.T) {
	for _, own := range []bool{true, false} {
		t.Run(fmt.Sprintf("own=%t", own), func(t *testing.T) {
			db, id, cfg := fileCheckFixture(t)
			season := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 2")
			path := filepath.Join(season, "Test Show - S1E1 - Pilot.mkv")
			require.NoError(t, os.MkdirAll(season, 0755))
			source := "Pilot.mkv"
			if !own {
				source = "Other.mkv"
			}
			relative, err := filepath.Rel(season, filepath.Join(cfg.QBittorrentDownloadFolder, source))
			require.NoError(t, err)
			require.NoError(t, os.Symlink(relative, path))
			_, err = db.Exec("UPDATE episode_contents SET file_path=? WHERE episode_id=?", path, id)
			require.NoError(t, err)
			qbit := runFileCheck(t, db, cfg)
			_, err = os.Lstat(path)
			if own {
				assert.Equal(t, []bool{false}, qbit.deleteFiles)
				assert.True(t, os.IsNotExist(err))
				assert.NoDirExists(t, season)
			} else {
				assert.NoError(t, err)
				assert.Empty(t, qbit.deleteFiles)
			}
		})
	}
}

func TestFileCheck_OneUnreadableEpisodeDoesNotStopOthers(t *testing.T) {
	db, id, cfg := fileCheckFixture(t)
	repo := episodeRepository.NewEpisodeRepository(db)
	ep, err := repo.GetByID(id)
	require.NoError(t, err)
	ep.Number = 3
	badID, err := repo.Create(ep)
	require.NoError(t, err)
	contents := epContentRepository.NewEpisodeContentRepository(db)
	_, err = contents.Create(epContentModel.EpisodeContent{EpisodeId: badID, Name: "Loop.mkv"})
	require.NoError(t, err)
	require.NoError(t, os.Symlink("Loop.mkv", filepath.Join(cfg.QBittorrentDownloadFolder, "Loop.mkv")))
	assert.Equal(t, []bool{false}, runFileCheck(t, db, cfg).deleteFiles)
	bad, err := repo.GetByID(badID)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingDownloaded, bad.Tracking)
	assert.NotEqual(t, "ok", checkHealth(t).Status)
}

func TestFileCheck_ReportsSkippedCheckThroughCron(t *testing.T) {
	db, _, _, _, cleanup := seedDownloadedEpisode(t, []string{"Pilot.mkv"}, "")
	defer cleanup()
	cfg := schemas.ConfigFile{ShowsFolder: t.TempDir(), QBittorrentDownloadFolder: t.TempDir()}
	old := config.GetConfigService()
	defer config.SetConfigService(old)
	config.SetConfigService(verificationConfig{cfg: cfg})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cron.StartVerifyEpisodeWasDeleted(ctx, func() { VerifyEpisodeWasDeletedWithDB(db) })
	w := checkHealth(t)
	assert.Equal(t, health.StatusDegraded, w.Status)
	assert.Contains(t, w.Detail, "Check")
	assert.NotContains(t, w.Detail, "log")
}

func TestFileCheck_CleansEmptyFoldersWithoutDownloadedEpisodes(t *testing.T) {
	db, _, _, _, cleanup := seedDownloadedEpisode(t, []string{"Pilot.mkv"}, "")
	defer cleanup()
	_, err := db.Exec("UPDATE episodes SET tracking='wanted'")
	require.NoError(t, err)
	cfg := &schemas.ConfigFile{ShowsFolder: t.TempDir(), QBittorrentDownloadFolder: t.TempDir()}
	show := filepath.Join(cfg.ShowsFolder, "Test Show")
	require.NoError(t, os.MkdirAll(filepath.Join(show, "Season 1"), 0755))
	runFileCheck(t, db, cfg)
	assert.NoDirExists(t, show)
	assert.Equal(t, "ok", checkHealth(t).Status)
}

func TestFileCheck_AllDownloadsMoved(t *testing.T) {
	db, id, _, _, cleanup := seedDownloadedEpisode(t, []string{"Pilot.mkv"}, "hash")
	defer cleanup()
	cfg := &schemas.ConfigFile{ShowsFolder: t.TempDir(), QBittorrentDownloadFolder: t.TempDir(), LinkMode: utils.LinkModeSymlink}
	source := filepath.Join(cfg.QBittorrentDownloadFolder, "Pilot.mkv")
	require.NoError(t, os.WriteFile(source, []byte("video"), 0644))
	dest := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1", "Test Show - S1E1 - Pilot.mkv")
	require.NoError(t, utils.CreateSymlink(source, dest))
	_, err := db.Exec("UPDATE episode_contents SET file_path=? WHERE episode_id=?", dest, id)
	require.NoError(t, err)
	newDir := cfg.QBittorrentDownloadFolder + "-new"
	require.NoError(t, os.Rename(cfg.QBittorrentDownloadFolder, newDir))
	cfg.QBittorrentDownloadFolder = newDir
	assert.Empty(t, runFileCheck(t, db, cfg).deleteFiles)
	assert.FileExists(t, dest)
	assert.Equal(t, "ok", checkHealth(t).Status)
}

func TestFileCheck_ReloadsSharedTorrentReferences(t *testing.T) {
	db, id, cfg := fileCheckFixture(t)
	qbit := &fakeTorrentDeleter{}
	verifyEpisodeWasDeletedWithDeps(db, cfg, func(*slog.Logger) (qbittorrentService.TorrentDeleter, error) {
		var other int64
		require.NoError(t, db.Get(&other, "SELECT id FROM episodes WHERE id != ?", id))
		_, err := episodeTorrentRepository.NewEpisodeTorrentRepository(db).Upsert(episodeTorrentModel.EpisodeTorrent{EpisodeId: other, Hash: "hash"})
		require.NoError(t, err)
		return qbit, nil
	})
	assert.Empty(t, qbit.deleteFiles, "a different episode now uses this torrent")
}

func TestFileCheck_RechecksAfterClientResponse(t *testing.T) {
	db, id, cfg := fileCheckFixture(t)
	qbit := &reimportingClient{onDelete: func() {
		_, err := db.Exec("UPDATE episode_torrents SET hash='new' WHERE episode_id=?", id)
		require.NoError(t, err)
	}}
	verifyEpisodeWasDeletedWithDeps(db, cfg, func(*slog.Logger) (qbittorrentService.TorrentDeleter, error) { return qbit, nil })
	assert.Equal(t, []bool{false}, qbit.deleteFiles)
	torrent, err := episodeTorrentRepository.NewEpisodeTorrentRepository(db).GetByEpisodeID(id)
	require.NoError(t, err)
	assert.Equal(t, "new", torrent.Hash)
	ep, err := episodeRepository.NewEpisodeRepository(db).GetByID(id)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingDownloaded, ep.Tracking)
}

type reimportingClient struct {
	fakeTorrentDeleter
	onDelete func()
}

func (client *reimportingClient) DeleteTorrents(hashes []string, files bool) error {
	client.onDelete()
	return client.fakeTorrentDeleter.DeleteTorrents(hashes, files)
}

func TestFileCheck_PartialMountWithDownloadsStillPresent(t *testing.T) {
	db, id, cfg := fileCheckFixture(t)
	episodes := episodeRepository.NewEpisodeRepository(db)
	ep, err := episodes.GetByID(id)
	require.NoError(t, err)
	ep.Number = 3
	other, err := episodes.Create(ep)
	require.NoError(t, err)
	repo := epContentRepository.NewEpisodeContentRepository(db)
	_, err = repo.Create(epContentModel.EpisodeContent{EpisodeId: other, Name: "Third.mkv"})
	require.NoError(t, err)
	for _, epID := range []int64{id, other} {
		c, err := repo.GetByEpisodeId(epID)
		require.NoError(t, err)
		c.FilePath = filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1", c.Name)
		require.NoError(t, repo.Update(c))
		require.NoError(t, os.WriteFile(filepath.Join(cfg.QBittorrentDownloadFolder, c.Name), []byte("source"), 0644))
	}
	for range 2 {
		assert.Empty(t, runFileCheck(t, db, cfg).deleteFiles)
		entries, err := os.ReadDir(filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1"))
		require.NoError(t, err)
		assert.Len(t, entries, 1, "do not rebuild a missing library on an empty mount")
		assert.NotEqual(t, "ok", checkHealth(t).Status)
	}
}

func TestFileCheck_HealthyLibraryWithoutDownloads(t *testing.T) {
	for _, mode := range []string{utils.LinkModeHardlink, utils.LinkModeSymlink} {
		t.Run(mode, func(t *testing.T) {
			db, id, _, _, cleanup := seedDownloadedEpisode(t, []string{"Pilot.mkv"}, "")
			defer cleanup()
			cfg := &schemas.ConfigFile{ShowsFolder: t.TempDir(), QBittorrentDownloadFolder: t.TempDir(), LinkMode: mode}
			path := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1", "Pilot.S01E01.mkv")
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
			require.NoError(t, os.WriteFile(path, []byte("video"), 0644))
			db.MustExec("UPDATE episode_contents SET file_path=? WHERE episode_id=?", path, id)
			assert.Empty(t, runFileCheck(t, db, cfg).deleteFiles)
			assert.Equal(t, "ok", checkHealth(t).Status)
			assert.FileExists(t, path)
		})
	}
}

func TestFileCheck_CountsUnconfirmedAbsences(t *testing.T) {
	db, id, cfg := fileCheckFixture(t)
	episodes := episodeRepository.NewEpisodeRepository(db)
	ep, err := episodes.GetByID(id)
	require.NoError(t, err)
	contents := epContentRepository.NewEpisodeContentRepository(db)
	oldRoot := t.TempDir()
	for n := 3; n <= 9; n++ {
		ep.Number = n
		other, err := episodes.Create(ep)
		require.NoError(t, err)
		name := fmt.Sprintf("Show.S01E%02d.mkv", n)
		_, err = contents.Create(epContentModel.EpisodeContent{EpisodeId: other, Name: name, FilePath: filepath.Join(oldRoot, name)})
		require.NoError(t, err)
	}
	assert.Empty(t, runFileCheck(t, db, cfg).deleteFiles)
	got, err := episodes.GetByID(id)
	require.NoError(t, err)
	assert.Equal(t, episodeModel.TrackingDownloaded, got.Tracking)
	assert.Contains(t, checkHealth(t).Detail, "8 episodes")
}

func TestFileCheck_NewSymlinkDoesNotProveLibraryIsMounted(t *testing.T) {
	for _, broken := range []bool{false, true} {
		t.Run(fmt.Sprintf("own broken link=%t", broken), func(t *testing.T) {
			db, id, cfg := fileCheckFixture(t)
			season := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1")
			pilot := filepath.Join(season, "Test Show - S1E1 - Pilot.mkv")
			db.MustExec("UPDATE episode_contents SET file_path=? WHERE episode_id=?", pilot, id)
			if broken {
				require.NoError(t, os.Symlink(filepath.Join(cfg.QBittorrentDownloadFolder, "Pilot.mkv"), pilot))
			}
			other := filepath.Join(season, "Test Show - S1E2 - Second.mkv")
			require.NoError(t, os.Remove(other))
			require.NoError(t, os.Symlink(filepath.Join(cfg.QBittorrentDownloadFolder, "Test.Show.S01E02.mkv"), other))
			qbit := runFileCheck(t, db, cfg)
			if broken {
				assert.Equal(t, []bool{false}, qbit.deleteFiles)
				_, err := os.Lstat(pilot)
				assert.True(t, os.IsNotExist(err))
				assert.Equal(t, "ok", checkHealth(t).Status)
			} else {
				assert.Empty(t, qbit.deleteFiles)
				ep, err := episodeRepository.NewEpisodeRepository(db).GetByID(id)
				require.NoError(t, err)
				assert.Equal(t, episodeModel.TrackingDownloaded, ep.Tracking)
				assert.Equal(t, health.StatusDegraded, checkHealth(t).Status)
			}
		})
	}
}

func TestFileCheck_RecognizesLinksWithOldTitles(t *testing.T) {
	db, _, cfg := fileCheckFixture(t)
	season := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1")
	repo := epContentRepository.NewEpisodeContentRepository(db)
	contents, err := repo.List()
	require.NoError(t, err)
	require.Len(t, contents, 2)
	for _, content := range contents {
		ep, err := episodeRepository.NewEpisodeRepository(db).GetByID(content.EpisodeId)
		require.NoError(t, err)
		src := filepath.Join(cfg.QBittorrentDownloadFolder, content.Name)
		require.NoError(t, os.WriteFile(src, []byte(content.Name), 0644))
		content.FilePath, err = utils.SymlinkPathForEpisode(cfg.ShowsFolder, "Test Show", ep, content)
		require.NoError(t, err)
		if ep.Number == 1 {
			content.FilePath = cfg.QBittorrentDownloadFolder // Stored by v0.3.0.
		} else {
			require.NoError(t, os.Remove(content.FilePath)) // New title saved while the disk was away.
		}
		require.NoError(t, repo.Update(content))
		ep.Name = "TBA"
		old, err := utils.SymlinkPathForEpisode(cfg.ShowsFolder, "Test Show", ep, content)
		require.NoError(t, err)
		require.NoError(t, os.Symlink(src, old))
	}
	for range 2 {
		assert.Empty(t, runFileCheck(t, db, cfg).deleteFiles)
		assert.Equal(t, "ok", checkHealth(t).Status)
		entries, err := os.ReadDir(season)
		require.NoError(t, err)
		require.Len(t, entries, 2)
		for _, c := range contents {
			got, err := repo.GetById(c.ID)
			require.NoError(t, err)
			data, err := os.ReadFile(got.FilePath)
			require.NoError(t, err)
			assert.Equal(t, c.Name, string(data))
			assert.NotContains(t, got.FilePath, "TBA")
		}
	}
}

func TestFileCheck_DescribesMissingEpisodes(t *testing.T) {
	db, id, cfg := fileCheckFixture(t)
	episodes := episodeRepository.NewEpisodeRepository(db)
	for i, name := range []string{"Another Show", "Third Show", "Fourth Show"} {
		show, err := showRepository.NewShowRepository(db).Create(showModel.Show{Name: name, TvMazeID: int64(i + 10)})
		require.NoError(t, err)
		season, err := seasonRepository.NewSeasonRepository(db).Create(seasonModel.Season{ShowID: show, Number: i + 2})
		require.NoError(t, err)
		ep, err := episodes.GetByID(id)
		require.NoError(t, err)
		ep.ShowID, ep.SeasonID, ep.Season = show, season, i+2
		other, err := episodes.Create(ep)
		require.NoError(t, err)
		db.MustExec("INSERT INTO episode_contents (episode_id, name, file_path, size) VALUES (?, ?, '', 1)", other, name+".mkv")
	}
	assert.Empty(t, runFileCheck(t, db, cfg).deleteFiles)
	worker := checkHealth(t)
	assert.Equal(t, health.StatusDegraded, worker.Status)
	for _, phrase := range []string{"Check your drives first", "4 episodes", "Test Show, season 1", "Another Show, season 2", "more show", "Delete Downloaded Episode", "Skipped", "Save", "also delete"} {
		assert.Contains(t, worker.Detail, phrase)
	}
	assert.NotContains(t, worker.Detail, "Fourth Show")
}

func TestFileCheck_RechecksTitlesBeforeRepair(t *testing.T) {
	for _, change := range []string{"show", "episode"} {
		t.Run(change, func(t *testing.T) {
			db, _, cfg := fileCheckFixture(t)
			cfg.LinkMode = utils.LinkModeHardlink
			cfg.EpisodeNamingTemplate = "S{season:02}E{episode:02}"
			path := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1", "Test Show - S1E2 - Second.mkv")
			db.MustExec("UPDATE episode_contents SET file_path=? WHERE name='Test.Show.S01E02.mkv'", path)
			called := false
			verifyEpisodeWasDeletedWithDeps(db, cfg, func(*slog.Logger) (qbittorrentService.TorrentDeleter, error) {
				called = true
				if change == "show" {
					db.MustExec("UPDATE shows SET name='Renamed'")
				} else {
					db.MustExec("UPDATE episodes SET name='Renamed' WHERE number=2")
				}
				return &fakeTorrentDeleter{}, nil
			})
			assert.True(t, called)
			assert.FileExists(t, path)
			assert.NoFileExists(t, filepath.Join(filepath.Dir(path), "S01E02.mkv"))
		})
	}
}

func TestFileCheck_RecordsExpectedPathAfterRootChange(t *testing.T) {
	db, id, cfg := fileCheckFixture(t)
	cfg.LinkMode = utils.LinkModeHardlink
	old := filepath.Join(t.TempDir(), "Test Show", "Season 1", "Test Show - S1E1 - Pilot.mkv")
	path := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1", filepath.Base(old))
	require.NoError(t, os.WriteFile(path, []byte("library"), 0644))
	original, err := os.Lstat(path)
	require.NoError(t, err)
	db.MustExec("UPDATE episode_contents SET file_path=? WHERE episode_id=?", old, id)
	assert.Empty(t, runFileCheck(t, db, cfg).deleteFiles)
	repo := epContentRepository.NewEpisodeContentRepository(db)
	c, err := repo.GetByEpisodeId(id)
	require.NoError(t, err)
	assert.Equal(t, path, c.FilePath)
	now, err := os.Lstat(path)
	require.NoError(t, err)
	assert.True(t, os.SameFile(original, now))

	db.MustExec("UPDATE episode_contents SET file_path=? WHERE episode_id=?", old, id)
	db.MustExec("UPDATE episode_contents SET file_path=? WHERE episode_id!=?", path, id)
	assert.Empty(t, runFileCheck(t, db, cfg).deleteFiles)
	c, err = repo.GetByEpisodeId(id)
	require.NoError(t, err)
	assert.Equal(t, old, c.FilePath, "another content already owns this name")
}

func TestFileCheck_LinksOutsideLibraryAreNotStorageEvidence(t *testing.T) {
	db, id, cfg := fileCheckFixture(t)
	old := cfg.ShowsFolder
	cfg.ShowsFolder = t.TempDir()
	oldLink := filepath.Join(old, "Test Show", "Season 1", "Test Show - S1E1 - Pilot.mkv")
	source := filepath.Join(cfg.QBittorrentDownloadFolder, "Pilot.mkv")
	require.NoError(t, os.WriteFile(source, []byte("video"), 0644))
	require.NoError(t, os.Symlink(source, oldLink))
	db.MustExec("UPDATE episode_contents SET file_path=? WHERE episode_id=?", oldLink, id)
	assert.Empty(t, runFileCheck(t, db, cfg).deleteFiles)
	assert.Equal(t, health.StatusDegraded, checkHealth(t).Status)
	assert.NoDirExists(t, filepath.Join(cfg.ShowsFolder, "Test Show"))
}

func TestFileCheck_SingleStalePathNamesAffectedSeason(t *testing.T) {
	db, id, cfg := fileCheckFixture(t)
	db.MustExec("UPDATE episode_contents SET file_path=? WHERE episode_id=?", filepath.Join(t.TempDir(), "Pilot.mkv"), id)
	assert.Empty(t, runFileCheck(t, db, cfg).deleteFiles)
	worker := checkHealth(t)
	assert.Equal(t, health.StatusDegraded, worker.Status)
	assert.Contains(t, worker.Detail, "Test Show, season 1")
	assert.Contains(t, worker.Detail, "1 episode")
}

func TestFileCheck_DoesNotAdoptUnrelatedOrLegacyPath(t *testing.T) {
	cases := []struct {
		name      string
		setupPath func(t *testing.T, cfg *schemas.ConfigFile) string
	}{
		{
			name: "saved path with another name",
			setupPath: func(t *testing.T, _ *schemas.ConfigFile) string {
				return filepath.Join(t.TempDir(), "Test Show", "Season 1", "Show.S01E01.720p.mkv")
			},
		},
		{
			name: "saved path in another season folder",
			setupPath: func(t *testing.T, _ *schemas.ConfigFile) string {
				return filepath.Join(t.TempDir(), "Test Show", "Season 2", "Test Show - S1E1 - Pilot.mkv")
			},
		},
		{
			name: "saved path without season folder",
			setupPath: func(t *testing.T, _ *schemas.ConfigFile) string {
				return filepath.Join(t.TempDir(), "Test Show - S1E1 - Pilot.mkv")
			},
		},
		{
			name: "saved path equal to download folder v0.3.0",
			setupPath: func(_ *testing.T, cfg *schemas.ConfigFile) string {
				return cfg.QBittorrentDownloadFolder
			},
		},
		{
			name: "download folder matching expected season and filename",
			setupPath: func(t *testing.T, cfg *schemas.ConfigFile) string {
				dlDir := filepath.Join(t.TempDir(), "Season 1", "Test Show - S1E1 - Pilot.mkv")
				require.NoError(t, os.MkdirAll(dlDir, 0755))
				cfg.QBittorrentDownloadFolder = dlDir
				return dlDir
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db, id, _, _, cleanup := seedDownloadedEpisode(t, []string{"Pilot.mkv"}, "")
			defer cleanup()
			cfg := &schemas.ConfigFile{
				ShowsFolder:               t.TempDir(),
				QBittorrentDownloadFolder: t.TempDir(),
				LinkMode:                  utils.LinkModeHardlink,
			}
			saved := tc.setupPath(t, cfg)
			ownFile := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1", "Test Show - S1E1 - Pilot.mkv")
			require.NoError(t, os.MkdirAll(filepath.Dir(ownFile), 0755))
			require.NoError(t, os.WriteFile(ownFile, []byte("personal 4k copy"), 0644))
			db.MustExec("UPDATE episode_contents SET file_path=? WHERE episode_id=?", saved, id)

			assert.Empty(t, runFileCheck(t, db, cfg).deleteFiles)

			repo := epContentRepository.NewEpisodeContentRepository(db)
			c, err := repo.GetByEpisodeId(id)
			require.NoError(t, err)
			assert.Equal(t, saved, c.FilePath, "periodic check must not adopt an unrelated or download folder path")

			// A later title change must not rename the person's own file.
			oldEp := episodeModel.Episode{Season: 1, Number: 1, Name: "Pilot"}
			newEp := episodeModel.Episode{Season: 1, Number: 1, Name: "Pilot Final"}
			_, _ = utils.ReconcileEpisodeLink(cfg.ShowsFolder, cfg.QBittorrentDownloadFolder, "Test Show", "Test Show", oldEp, newEp, c, cfg.LinkMode)

			data, err := os.ReadFile(ownFile)
			require.NoError(t, err, "person's own file must remain at its original name")
			assert.Equal(t, "personal 4k copy", string(data))
			renamed := filepath.Join(filepath.Dir(ownFile), "Test Show - S1E1 - Pilot Final.mkv")
			assert.NoFileExists(t, renamed)
		})
	}
}

func TestFileCheck_MovedRootSubtitlesDoNotStealEachOther(t *testing.T) {
	for _, ptFirst := range []bool{true, false} {
		name := "srt then pt-BR"
		if ptFirst {
			name = "pt-BR then srt"
		}
		t.Run(name, func(t *testing.T) {
			db, id, _, _, cleanup := seedDownloadedEpisode(t, nil, "")
			defer cleanup()
			cfg := &schemas.ConfigFile{
				ShowsFolder:               t.TempDir(),
				QBittorrentDownloadFolder: t.TempDir(),
				LinkMode:                  utils.LinkModeHardlink,
			}
			oldSeason := filepath.Join(t.TempDir(), "Test Show", "Season 1")
			newSeason := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1")
			require.NoError(t, os.MkdirAll(newSeason, 0755))

			newBase := filepath.Join(newSeason, "Test Show - S1E1 - Pilot.srt")
			newPT := filepath.Join(newSeason, "Test Show - S1E1 - Pilot.pt-BR.srt")
			require.NoError(t, os.WriteFile(newBase, []byte("english subtitle"), 0644))
			require.NoError(t, os.WriteFile(newPT, []byte("portuguese subtitle"), 0644))

			oldBase := filepath.Join(oldSeason, "Test Show - S1E1 - Pilot.srt")
			oldPT := filepath.Join(oldSeason, "Test Show - S1E1 - Pilot.pt-BR.srt")

			repo := epContentRepository.NewEpisodeContentRepository(db)
			rows := []epContentModel.EpisodeContent{
				{EpisodeId: id, Name: "rel.en.srt", FilePath: oldBase, Size: 100},
				{EpisodeId: id, Name: "rel.pt-BR.srt", FilePath: oldPT, Size: 100},
			}
			if ptFirst {
				rows[0], rows[1] = rows[1], rows[0]
			}
			var enID, ptID int64
			for _, r := range rows {
				cid, err := repo.Create(r)
				require.NoError(t, err)
				if r.Name == "rel.en.srt" {
					enID = cid
				} else {
					ptID = cid
				}
			}

			for range 2 {
				assert.Empty(t, runFileCheck(t, db, cfg).deleteFiles)
				assert.Equal(t, "ok", checkHealth(t).Status)

				enRow, err := repo.GetById(enID)
				require.NoError(t, err)
				ptRow, err := repo.GetById(ptID)
				require.NoError(t, err)

				assert.Equal(t, newBase, enRow.FilePath, "base subtitle row should record the moved base subtitle")
				assert.Equal(t, oldPT, ptRow.FilePath, "pt-BR subtitle row must never steal the base subtitle")

				enData, err := os.ReadFile(newBase)
				require.NoError(t, err)
				assert.Equal(t, "english subtitle", string(enData))
				ptData, err := os.ReadFile(newPT)
				require.NoError(t, err)
				assert.Equal(t, "portuguese subtitle", string(ptData))
			}
		})
	}
}

func TestFileCheck_AmbiguousMovedPathClaimsLeaveRowsUnchanged(t *testing.T) {
	for _, sameOldPath := range []bool{true, false} {
		name := "different old roots"
		if sameOldPath {
			name = "same old path"
		}
		t.Run(name, func(t *testing.T) {
			db, id, _, _, cleanup := seedDownloadedEpisode(t, nil, "")
			defer cleanup()
			cfg := &schemas.ConfigFile{
				ShowsFolder:               t.TempDir(),
				QBittorrentDownloadFolder: t.TempDir(),
				LinkMode:                  utils.LinkModeHardlink,
			}
			newFile := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1", "Test Show - S1E1 - Pilot.srt")
			require.NoError(t, os.MkdirAll(filepath.Dir(newFile), 0755))
			require.NoError(t, os.WriteFile(newFile, []byte("subtitle"), 0644))

			old1 := filepath.Join(t.TempDir(), "Test Show", "Season 1", "Test Show - S1E1 - Pilot.srt")
			old2 := old1
			if !sameOldPath {
				old2 = filepath.Join(t.TempDir(), "Test Show", "Season 1", "Test Show - S1E1 - Pilot.srt")
			}

			repo := epContentRepository.NewEpisodeContentRepository(db)
			id1, err := repo.Create(epContentModel.EpisodeContent{EpisodeId: id, Name: "a.srt", FilePath: old1, Size: 100})
			require.NoError(t, err)
			id2, err := repo.Create(epContentModel.EpisodeContent{EpisodeId: id, Name: "b.srt", FilePath: old2, Size: 100})
			require.NoError(t, err)

			assert.Empty(t, runFileCheck(t, db, cfg).deleteFiles)

			c1, err := repo.GetById(id1)
			require.NoError(t, err)
			c2, err := repo.GetById(id2)
			require.NoError(t, err)
			assert.Equal(t, old1, c1.FilePath)
			assert.Equal(t, old2, c2.FilePath)
		})
	}
}

func TestFileCheck_UnconfirmedEpisodeWithoutDownloadsStillRepairsHealthy(t *testing.T) {
	for _, kind := range []string{"no contents", "stale path"} {
		t.Run(kind, func(t *testing.T) {
			db, ep1ID, episodes, _, cleanup := seedDownloadedEpisode(t, []string{"Pilot.mkv"}, "")
			defer cleanup()
			cfg := &schemas.ConfigFile{
				ShowsFolder:               t.TempDir(),
				QBittorrentDownloadFolder: t.TempDir(),
				LinkMode:                  utils.LinkModeHardlink,
			}
			oldEp1 := filepath.Join(t.TempDir(), "Test Show", "Season 1", "Test Show - S1E1 - Pilot.mkv")
			newEp1 := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1", "Test Show - S1E1 - Pilot.mkv")
			require.NoError(t, os.MkdirAll(filepath.Dir(newEp1), 0755))
			require.NoError(t, os.WriteFile(newEp1, []byte("library video"), 0644))
			db.MustExec("UPDATE episode_contents SET file_path=? WHERE episode_id=?", oldEp1, ep1ID)

			ep, err := episodes.GetByID(ep1ID)
			require.NoError(t, err)
			ep.Number, ep.Name = 2, "Second"
			ep2ID, err := episodes.Create(ep)
			require.NoError(t, err)
			if kind == "stale path" {
				contents := epContentRepository.NewEpisodeContentRepository(db)
				_, err = contents.Create(epContentModel.EpisodeContent{
					EpisodeId: ep2ID,
					Name:      "Second.mkv",
					FilePath:  filepath.Join(t.TempDir(), "Test Show", "Season 1", "Test Show - S1E2 - Second.mkv"),
				})
				require.NoError(t, err)
			}

			qbit := runFileCheck(t, db, cfg)
			assert.Empty(t, qbit.deleteFiles)

			repo := epContentRepository.NewEpisodeContentRepository(db)
			c1, err := repo.GetByEpisodeId(ep1ID)
			require.NoError(t, err)
			assert.Equal(t, newEp1, c1.FilePath, "healthy episode should still be repaired when another episode is unconfirmed")

			ep2, err := episodes.GetByID(ep2ID)
			require.NoError(t, err)
			assert.Equal(t, episodeModel.TrackingDownloaded, ep2.Tracking, "unconfirmed episode must stay downloaded")

			worker := checkHealth(t)
			assert.Equal(t, health.StatusDegraded, worker.Status)
			assert.Contains(t, worker.Detail, "1 episode")
			assert.Contains(t, worker.Detail, "Test Show, season 1")
		})
	}
}

func TestFileCheck_UnconfirmedGuardDoesNotAllowRemovalOrUnprovenRepair(t *testing.T) {
	t.Run("confirmed missing without downloads is not removed", func(t *testing.T) {
		db, ep1ID, episodes, _, cleanup := seedDownloadedEpisode(t, []string{"Pilot.mkv"}, "hash1")
		defer cleanup()
		cfg := &schemas.ConfigFile{
			ShowsFolder:               t.TempDir(),
			QBittorrentDownloadFolder: t.TempDir(),
			LinkMode:                  utils.LinkModeHardlink,
		}
		// ep1 is confirmed missing (empty file_path, absent everywhere).
		// ep2 is healthy in ShowsFolder without downloads.
		addSecondDownload(t, db, ep1ID, cfg, false, true)

		qbit := runFileCheck(t, db, cfg)
		assert.Empty(t, qbit.deleteFiles)
		ep1, err := episodes.GetByID(ep1ID)
		require.NoError(t, err)
		assert.Equal(t, episodeModel.TrackingDownloaded, ep1.Tracking)
		assert.Equal(t, health.StatusDegraded, checkHealth(t).Status)
	})

	t.Run("library folder not proven available blocks repair and cleanup", func(t *testing.T) {
		db, ep1ID, episodes, _, cleanup := seedDownloadedEpisode(t, nil, "")
		defer cleanup()
		cfg := &schemas.ConfigFile{
			ShowsFolder:               t.TempDir(),
			QBittorrentDownloadFolder: t.TempDir(),
			LinkMode:                  utils.LinkModeHardlink,
		}
		// ep1 has 0 contents (unconfirmed). No healthy library file proves ShowsFolder is available.
		emptySeason := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 2")
		require.NoError(t, os.MkdirAll(emptySeason, 0755))

		// Add ep2 with a stat error (symlink loop) so it cannot serve as library evidence.
		ep, err := episodes.GetByID(ep1ID)
		require.NoError(t, err)
		ep.Number, ep.Name = 2, "Second"
		ep2ID, err := episodes.Create(ep)
		require.NoError(t, err)
		loop := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1", "loop.mkv")
		require.NoError(t, os.MkdirAll(filepath.Dir(loop), 0755))
		require.NoError(t, os.Symlink(loop, loop))
		contents := epContentRepository.NewEpisodeContentRepository(db)
		_, err = contents.Create(epContentModel.EpisodeContent{EpisodeId: ep2ID, Name: "Second.mkv", FilePath: loop})
		require.NoError(t, err)

		qbit := runFileCheck(t, db, cfg)
		assert.Empty(t, qbit.deleteFiles)
		assert.DirExists(t, emptySeason, "empty folder must not be removed when library folder is not proven available")
		assert.Equal(t, health.StatusDegraded, checkHealth(t).Status)
	})
}

func TestFileCheck_SharedDoubleEpisodeKeepsSingleFile(t *testing.T) {
	for _, mode := range []string{utils.LinkModeSymlink, utils.LinkModeHardlink} {
		t.Run(mode, func(t *testing.T) {
			db, ep1ID, episodes, _, cleanup := seedDownloadedEpisode(t, []string{"Show.S01E01E02.mkv"}, "")
			defer cleanup()
			cfg := &schemas.ConfigFile{
				ShowsFolder:               t.TempDir(),
				QBittorrentDownloadFolder: t.TempDir(),
				LinkMode:                  mode,
			}
			ep, err := episodes.GetByID(ep1ID)
			require.NoError(t, err)
			ep.Number, ep.Name = 2, "Second"
			ep2ID, err := episodes.Create(ep)
			require.NoError(t, err)

			source := filepath.Join(cfg.QBittorrentDownloadFolder, "Show.S01E01E02.mkv")
			require.NoError(t, os.WriteFile(source, []byte("double episode"), 0644))
			seasonDir := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1")
			shared := filepath.Join(seasonDir, "Show.S01E01E02.mkv")
			require.NoError(t, utils.CreateMediaLink(source, shared, mode))

			db.MustExec("UPDATE episode_contents SET file_path=? WHERE episode_id=?", shared, ep1ID)
			contents := epContentRepository.NewEpisodeContentRepository(db)
			_, err = contents.Create(epContentModel.EpisodeContent{
				EpisodeId: ep2ID,
				Name:      "Show.S01E01E02.mkv",
				FilePath:  shared,
				Size:      1024,
			})
			require.NoError(t, err)

			for range 2 {
				assert.Empty(t, runFileCheck(t, db, cfg).deleteFiles)
				assert.Equal(t, "ok", checkHealth(t).Status)

				entries, err := os.ReadDir(seasonDir)
				require.NoError(t, err)
				require.Len(t, entries, 1, "shared double episode file must stay as a single file without extra links")
				assert.Equal(t, "Show.S01E01E02.mkv", entries[0].Name())

				for _, id := range []int64{ep1ID, ep2ID} {
					c, err := contents.GetByEpisodeId(id)
					require.NoError(t, err)
					assert.Equal(t, shared, c.FilePath)
				}
				data, err := os.ReadFile(shared)
				require.NoError(t, err)
				assert.Equal(t, "double episode", string(data))
			}
		})
	}
}

// Without the show name in the file name, only the folder tells two shows apart.
func TestFileCheck_MovedPathMustMatchShowFolder(t *testing.T) {
	for folder, adopted := range map[string]bool{"Test Show": true, "Other Show": false} {
		t.Run(folder, func(t *testing.T) {
			db, id, _, _, cleanup := seedDownloadedEpisode(t, []string{"Pilot.mkv"}, "")
			defer cleanup()
			cfg := &schemas.ConfigFile{
				ShowsFolder:               t.TempDir(),
				QBittorrentDownloadFolder: t.TempDir(),
				LinkMode:                  utils.LinkModeHardlink,
				EpisodeNamingTemplate:     "S{season:02}E{episode:02}",
			}
			path := filepath.Join(cfg.ShowsFolder, "Test Show", "Season 1", "S01E01.mkv")
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
			require.NoError(t, os.WriteFile(path, []byte("library"), 0644))
			saved := filepath.Join(t.TempDir(), folder, "Season 1", "S01E01.mkv")
			db.MustExec("UPDATE episode_contents SET file_path=? WHERE episode_id=?", saved, id)

			assert.Empty(t, runFileCheck(t, db, cfg).deleteFiles)
			repo := epContentRepository.NewEpisodeContentRepository(db)
			c, err := repo.GetByEpisodeId(id)
			require.NoError(t, err)
			want := saved
			if adopted {
				want = path
			}
			assert.Equal(t, want, c.FilePath)
			assert.FileExists(t, path)
		})
	}
}
