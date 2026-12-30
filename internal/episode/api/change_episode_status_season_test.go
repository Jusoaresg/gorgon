package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/config"
	qbittorrentService "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	"github.com/jusoaresg/gorgon/internal/scheduler/jobs"
	"github.com/jusoaresg/gorgon/pkg/concurrency"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// statusFixture is one show with real files on disk and a fake torrent client.
type statusFixture struct {
	t           *testing.T
	h           *Handler
	qbit        *fakeTorrentDeleter
	downloadDir string
	showID      int64
	seasonIDs   map[int]int64
	newSeason   func(number int) int64
}

func newStatusFixture(t *testing.T) *statusFixture {
	t.Helper()
	config.SetConfigService(nil)
	h, _, showRepo, seasonRepo := newEpisodeTestHandler()

	showID, err := showRepo.Create(testutils.MakeFakeShow())
	require.NoError(t, err)

	tmpDir := t.TempDir()
	f := &statusFixture{
		t:           t,
		h:           h,
		qbit:        &fakeTorrentDeleter{failHashes: map[string]error{}},
		downloadDir: filepath.Join(tmpDir, "downloads"),
		showID:      showID,
		seasonIDs:   map[int]int64{},
	}
	f.newSeason = func(number int) int64 {
		season := testutils.MakeFakeSeason()
		season.ShowID = showID
		season.Number = number
		id, err := seasonRepo.Create(season)
		require.NoError(t, err)
		return id
	}
	showsDir := filepath.Join(tmpDir, "shows")
	require.NoError(t, os.MkdirAll(f.downloadDir, 0755))
	require.NoError(t, os.MkdirAll(showsDir, 0755))

	h.NewTorrentClient = func(*slog.Logger) (qbittorrentService.TorrentDeleter, error) { return f.qbit, nil }
	h.LoadConfig = func() (*schemas.ConfigFile, error) {
		return &schemas.ConfigFile{QBittorrentDownloadFolder: f.downloadDir, ShowsFolder: showsDir}, nil
	}
	return f
}

// episode creates an episode. A hash adds its torrent record, and a downloaded
// episode also gets a file on disk.
func (f *statusFixture) episode(season, number int, tracking, hash string) int64 {
	f.t.Helper()
	if _, ok := f.seasonIDs[season]; !ok {
		f.seasonIDs[season] = f.newSeason(season)
	}
	ep := testutils.MakeFakeEpisode()
	ep.ShowID = f.showID
	ep.SeasonID = f.seasonIDs[season]
	ep.Season = season
	ep.Number = number
	ep.Tracking = tracking
	id, err := f.h.EpisodeRepo.Create(ep)
	require.NoError(f.t, err)

	if hash != "" {
		_, err = f.h.EpisodeTorrentRepo.Upsert(episodeTorrentModel.EpisodeTorrent{EpisodeId: id, Hash: hash, IsBatch: strings.HasPrefix(hash, "batch")})
		require.NoError(f.t, err)
	}
	if tracking == episodeModel.TrackingDownloaded {
		name := f.fileName(id)
		require.NoError(f.t, os.WriteFile(filepath.Join(f.downloadDir, name), []byte("video"), 0644))
		_, err = f.h.EpisodeContentRepo.Create(epContentModel.EpisodeContent{EpisodeId: id, Name: name})
		require.NoError(f.t, err)
	}
	return id
}

func (f *statusFixture) fileName(id int64) string {
	return "episode-" + string(rune('a'+id)) + ".mkv"
}

func (f *statusFixture) post(body map[string]any) *httptest.ResponseRecorder {
	f.t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(f.t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/database/show/episode/status", bytes.NewReader(raw))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	require.NoError(f.t, f.h.ChangeEpisodeStatus(echo.New().NewContext(req, rec)))
	return rec
}

// seasonWanted sends what the season modal sends for Wanted.
func (f *statusFixture) seasonWanted(ids ...int64) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.post(map[string]any{"episode_ids": ids, "tracking": "wanted", "keep_existing": true})
}

func (f *statusFixture) change(tracking string, ids ...int64) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.post(map[string]any{"episode_ids": ids, "tracking": tracking})
}

func (f *statusFixture) requireTracking(id int64, want string) {
	f.t.Helper()
	ep, err := f.h.EpisodeRepo.GetByID(id)
	require.NoError(f.t, err)
	require.Equal(f.t, want, ep.Tracking)
}

func (f *statusFixture) requireIntact(id int64, tracking, hash string) {
	f.t.Helper()
	f.requireTracking(id, tracking)
	torrent, err := f.h.EpisodeTorrentRepo.GetByEpisodeID(id)
	require.NoError(f.t, err)
	require.Equal(f.t, hash, torrent.Hash)
	if tracking == episodeModel.TrackingDownloaded {
		require.FileExists(f.t, filepath.Join(f.downloadDir, f.fileName(id)))
		contents, err := f.h.EpisodeContentRepo.ListByEpisodeId(id)
		require.NoError(f.t, err)
		require.Len(f.t, contents, 1)
	}
}

func (f *statusFixture) requireDiscarded(id int64, tracking string) {
	f.t.Helper()
	f.requireTracking(id, tracking)
	_, err := f.h.EpisodeTorrentRepo.GetByEpisodeID(id)
	require.Error(f.t, err)
	contents, err := f.h.EpisodeContentRepo.ListByEpisodeId(id)
	require.NoError(f.t, err)
	require.Empty(f.t, contents)
}

func toastOf(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Data struct {
			ToastMessage string `json:"toastMessage"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	return body.Data.ToastMessage
}

// Defect A.
func TestChangeEpisodeStatus_SeasonWantedKeepsExistingDownloads(t *testing.T) {
	f := newStatusFixture(t)
	e1 := f.episode(1, 1, "snatched", "batch")
	e2 := f.episode(1, 2, "snatched", "batch")
	e3 := f.episode(1, 3, "downloaded", "single")
	e4 := f.episode(1, 4, "skipped", "")
	e5 := f.episode(1, 5, "missing", "")

	rec := f.seasonWanted(e1, e2, e3, e4, e5)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Empty(t, f.qbit.deletedBatches)
	f.requireIntact(e1, "snatched", "batch")
	f.requireIntact(e2, "snatched", "batch")
	f.requireIntact(e3, "downloaded", "single")
	f.requireTracking(e4, "wanted")
	f.requireTracking(e5, "wanted")
	assert.Equal(t, "2 episodes are now wanted. 3 were kept because they are already downloaded or downloading.", toastOf(t, rec))
}

// An older version of the app could leave episodes stuck as skipped.
func TestChangeEpisodeStatus_SeasonWantedRepairsStuckSeason(t *testing.T) {
	f := newStatusFixture(t)
	done := f.episode(1, 1, "downloaded", "single")
	stuck1 := f.episode(1, 2, "skipped", "")
	stuck2 := f.episode(1, 3, "skipped", "")

	f.seasonWanted(done, stuck1, stuck2)
	rec := f.seasonWanted(done, stuck1, stuck2)

	assert.Empty(t, f.qbit.deletedBatches)
	f.requireIntact(done, "downloaded", "single")
	candidates, err := f.h.EpisodeRepo.ListBackfillCandidates(time.Now().Unix()+1, 3600, 0, 0, 10)
	require.NoError(t, err)
	var ids []int64
	for _, ep := range candidates {
		ids = append(ids, ep.ID)
	}
	assert.ElementsMatch(t, []int64{stuck1, stuck2}, ids)
	assert.Equal(t, "Nothing to change. 2 episodes were already wanted. 1 was kept because it is already downloaded or downloading.", toastOf(t, rec))
}

func TestChangeEpisodeStatus_SingleWantedDiscardsAndSearchesAgain(t *testing.T) {
	for _, tracking := range []string{"downloaded", "snatched"} {
		t.Run(tracking, func(t *testing.T) {
			f := newStatusFixture(t)
			id := f.episode(1, 1, tracking, "single")

			rec := f.change("wanted", id)

			assert.Equal(t, [][]string{{"single"}}, f.qbit.deletedBatches)
			f.requireDiscarded(id, "wanted")
			assert.NoFileExists(t, filepath.Join(f.downloadDir, f.fileName(id)))
			assert.Equal(t, "1 episode is now wanted.", toastOf(t, rec))
		})
	}
}

// Defect B, with the torrent shared inside one season and across two.
func TestChangeEpisodeStatus_KeepsTorrentUsedOutsideRequest(t *testing.T) {
	for name, outsideSeason := range map[string]int{"same season": 1, "another season": 2} {
		t.Run(name, func(t *testing.T) {
			f := newStatusFixture(t)
			e1 := f.episode(1, 1, "downloaded", "batch")
			e2 := f.episode(1, 2, "snatched", "BATCH")
			outsideDone := f.episode(outsideSeason, 3, "downloaded", "batch")
			outsideBusy := f.episode(outsideSeason, 4, "snatched", "batch")

			rec := f.change("skipped", e1, e2)

			assert.Empty(t, f.qbit.deletedBatches)
			f.requireDiscarded(e1, "skipped")
			f.requireDiscarded(e2, "skipped")
			assert.FileExists(t, filepath.Join(f.downloadDir, f.fileName(e1)), "the torrent still needs this file")
			f.requireIntact(outsideDone, "downloaded", "batch")
			f.requireIntact(outsideBusy, "snatched", "batch")
			assert.Equal(t, "2 episodes are now skipped. Some files were kept because other episodes still use them.", toastOf(t, rec))
		})
	}
}

// The outside episode may only remember the torrent as the one it is upgrading from.
func TestChangeEpisodeStatus_KeepsTorrentUsedOutsideAsPrevious(t *testing.T) {
	f := newStatusFixture(t)
	e1 := f.episode(1, 1, "snatched", "batch")
	outside := f.episode(2, 1, "snatched", "")
	_, err := f.h.EpisodeTorrentRepo.Upsert(episodeTorrentModel.EpisodeTorrent{EpisodeId: outside, Hash: "upgrade", PreviousHash: "batch"})
	require.NoError(t, err)

	f.change("skipped", e1)

	assert.Empty(t, f.qbit.deletedBatches)
	f.requireDiscarded(e1, "skipped")
	f.requireIntact(outside, "snatched", "upgrade")
}

func TestChangeEpisodeStatus_DeletesSharedTorrentOnce(t *testing.T) {
	f := newStatusFixture(t)
	e1 := f.episode(1, 1, "downloaded", "batch")
	e2 := f.episode(1, 2, "snatched", "batch")
	e3 := f.episode(2, 1, "snatched", "batch")

	rec := f.change("skipped", e1, e2, e3)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, [][]string{{"batch"}}, f.qbit.deletedBatches)
	for _, id := range []int64{e1, e2, e3} {
		f.requireDiscarded(id, "skipped")
	}
	assert.NoFileExists(t, filepath.Join(f.downloadDir, f.fileName(e1)))
}

func TestChangeEpisodeStatus_ClientFailureKeepsWholeSharedTorrent(t *testing.T) {
	f := newStatusFixture(t)
	f.qbit.failHashes["batch"] = errors.New("offline")
	e1 := f.episode(1, 1, "downloaded", "batch")
	e2 := f.episode(1, 2, "snatched", "batch")
	e3 := f.episode(1, 3, "downloaded", "single")
	e4 := f.episode(1, 4, "wanted", "")

	rec := f.change("skipped", e1, e2, e3, e4)

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Contains(t, rec.Body.String(), "Updated 2 episode(s), but 2 failed")
	f.requireIntact(e1, "downloaded", "batch")
	f.requireIntact(e2, "snatched", "batch")
	f.requireDiscarded(e3, "skipped")
	f.requireTracking(e4, "skipped")
}

// fakeQBittorrentServer answers the calls the snatched worker makes and forgets
// a torrent once it is deleted.
func fakeQBittorrentServer(t *testing.T, hashes ...string) *qbittorrentService.QBittorrentService {
	t.Helper()
	var mu sync.Mutex
	present := map[string]bool{}
	for _, hash := range hashes {
		present[hash] = true
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test"})
		case "/api/v2/torrents/delete":
			for _, hash := range strings.Split(r.FormValue("hashes"), "|") {
				delete(present, hash)
			}
		case "/api/v2/torrents/info":
			torrents := []map[string]any{}
			hash := r.URL.Query().Get("hashes")
			if present[hash] && r.URL.Query().Get("filter") == "all" {
				torrents = append(torrents, map[string]any{"hash": hash, "state": "metaDL"})
			}
			_ = json.NewEncoder(w).Encode(torrents)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	svc, err := qbittorrentService.NewQBittorrentServiceFromConfig(schemas.ConfigFile{QBittorrentHost: srv.URL}, slog.Default())
	require.NoError(t, err)
	return svc
}

// Defect C: the sibling left behind used to lose its torrent and then be skipped for good.
func TestChangeEpisodeStatus_SiblingIsNotSkippedByWorkerLater(t *testing.T) {
	f := newStatusFixture(t)
	client := fakeQBittorrentServer(t, "batch")
	f.h.NewTorrentClient = func(*slog.Logger) (qbittorrentService.TorrentDeleter, error) { return client, nil }
	e1 := f.episode(1, 1, "snatched", "batch")
	sibling := f.episode(1, 5, "snatched", "batch")

	f.change("wanted", e1)
	ep, err := f.h.EpisodeRepo.GetByID(sibling)
	require.NoError(t, err)
	require.NoError(t, jobs.ProcessSingleSnatchedDownload(&ep, client))

	f.requireTracking(e1, "wanted")
	f.requireIntact(sibling, "snatched", "batch")
}

// Defect D: the worker holds the episode lock while it finishes an import.
func TestChangeEpisodeStatus_WaitsForWorkerAndReadsFreshStatus(t *testing.T) {
	f := newStatusFixture(t)
	id := f.episode(1, 1, "skipped", "")
	unlock := concurrency.LockEpisode(id)

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.seasonWanted(id) }()

	select {
	case <-done:
		unlock()
		t.Fatal("status changed while the worker held the episode")
	case <-time.After(150 * time.Millisecond):
	}
	ep, err := f.h.EpisodeRepo.GetByID(id)
	require.NoError(t, err)
	ep.Tracking = "downloaded"
	require.NoError(t, f.h.EpisodeRepo.Update(ep))
	unlock()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("status change never finished")
	}
	f.requireTracking(id, "downloaded")
}

// importBatchTorrent holds one episode and the torrent, then waits for siblings.
func TestChangeEpisodeStatus_DoesNotDeadlockWithBatchImport(t *testing.T) {
	f := newStatusFixture(t)
	e1 := f.episode(1, 1, "snatched", "batch")
	e2 := f.episode(1, 2, "snatched", "batch")
	unlockTrigger := concurrency.LockEpisode(e2)
	unlockHash, ok := concurrency.TryLockTorrentHash("batch")
	require.True(t, ok)

	done := make(chan struct{})
	go func() {
		defer close(done)
		f.change("skipped", e1, e2)
	}()
	time.Sleep(100 * time.Millisecond)

	sibling := make(chan func(), 1)
	go func() { sibling <- concurrency.LockEpisode(e1) }()
	select {
	case unlockSibling := <-sibling:
		ep, err := f.h.EpisodeRepo.GetByID(e1)
		assert.NoError(t, err)
		assert.Equal(t, "snatched", ep.Tracking)
		unlockSibling()
	case <-time.After(5 * time.Second):
		t.Error("batch import could not lock the sibling episode")
	}
	unlockHash()
	unlockTrigger()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("status change never finished")
	}
	f.requireDiscarded(e1, "skipped")
	f.requireDiscarded(e2, "skipped")
	assert.Equal(t, [][]string{{"batch"}}, f.qbit.deletedBatches)
}

func TestChangeEpisodeStatus_BusyEpisodeStaysIntact(t *testing.T) {
	original := lockWaitLimit
	lockWaitLimit = 100 * time.Millisecond
	t.Cleanup(func() { lockWaitLimit = original })

	f := newStatusFixture(t)
	busy := f.episode(1, 1, "snatched", "busy-hash")
	free := f.episode(1, 2, "snatched", "free-hash")
	unlock := concurrency.LockEpisode(busy)
	defer unlock()

	rec := f.change("skipped", busy, free)

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Contains(t, rec.Body.String(), "still being processed")
	f.requireIntact(busy, "snatched", "busy-hash")
	f.requireDiscarded(free, "skipped")
}

// Saving the form without picking a status used to discard the downloads.
func TestChangeEpisodeStatus_InvalidStatusTouchesNothing(t *testing.T) {
	bodies := map[string]map[string]any{
		"missing":              {},
		"missing, season form": {"keep_existing": true},
		"empty":                {"tracking": ""},
		"unknown":              {"tracking": "Wanted "},
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			f := newStatusFixture(t)
			downloaded := f.episode(1, 1, episodeModel.TrackingDownloaded, "single")
			skipped := f.episode(1, 2, episodeModel.TrackingSkipped, "")

			body["episode_ids"] = []int64{downloaded, skipped}
			rec := f.post(body)

			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Empty(t, f.qbit.deletedBatches)
			f.requireIntact(downloaded, episodeModel.TrackingDownloaded, "single")
			f.requireTracking(skipped, episodeModel.TrackingSkipped)
		})
	}
}

type pickingDeleter struct {
	*fakeTorrentDeleter
	onDelete func()
}

func (d *pickingDeleter) DeleteTorrents(hashes []string, deleteFile bool) error {
	d.onDelete()
	return d.fakeTorrentDeleter.DeleteTorrents(hashes, deleteFile)
}

// A pick of the same torrent must wait, or it would be saved and then deleted.
func TestChangeEpisodeStatus_DiscardBlocksPickOfSameTorrent(t *testing.T) {
	f := newStatusFixture(t)
	id := f.episode(1, 1, "snatched", "single")
	picked := make(chan struct{})
	deleter := &pickingDeleter{fakeTorrentDeleter: f.qbit, onDelete: func() {
		go func() {
			concurrency.LockTorrentsInClient("SINGLE")()
			close(picked)
		}()
		select {
		case <-picked:
			t.Error("the torrent could be picked while it was being deleted")
		case <-time.After(100 * time.Millisecond):
		}
	}}
	f.h.NewTorrentClient = func(*slog.Logger) (qbittorrentService.TorrentDeleter, error) { return deleter, nil }

	require.Equal(t, http.StatusOK, f.change("wanted", id).Code)
	f.requireDiscarded(id, "wanted")
	<-picked
}
