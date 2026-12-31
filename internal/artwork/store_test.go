package artwork

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	showModel "github.com/jusoaresg/gorgon/internal/show/model"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const pngHeader = "\x89PNG\r\n\x1a\n"

type fakeRemote struct {
	*httptest.Server
	hits atomic.Int32
	down atomic.Bool
}

func newFakeRemote(t *testing.T) *fakeRemote {
	remote := &fakeRemote{}
	remote.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		remote.hits.Add(1)
		switch {
		case remote.down.Load():
			w.WriteHeader(http.StatusBadGateway)
		case r.URL.Path == "/away":
			http.Redirect(w, r, "http://localhost:1/internal", http.StatusFound)
		case r.URL.Path == "/huge":
			_, _ = io.WriteString(w, pngHeader)
			_, _ = w.Write(make([]byte, maxImageBytes))
		case r.URL.Path == "/page":
			_, _ = io.WriteString(w, "<html><script>alert(1)</script></html>")
		default:
			_, _ = io.WriteString(w, pngHeader+r.URL.Path)
		}
	}))
	t.Cleanup(remote.Close)
	return remote
}

func setup(t *testing.T) (*Store, *sqlx.DB, func(path string) *httptest.ResponseRecorder) {
	db := testutils.GetTestDB()
	t.Cleanup(func() { db.Close() })
	store := NewStore(db, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	store.imageDomain = "127.0.0.1"
	e := echo.New()
	RegisterRoutes(e, store)
	return store, db, func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
}

func addShow(t *testing.T, db *sqlx.DB, tvMazeID int64, image string) int64 {
	id, err := showRepository.NewShowRepository(db).Create(showModel.Show{TvMazeID: tvMazeID, Name: "Show " + strconv.FormatInt(tvMazeID, 10), ImageMedium: image, ImageOriginal: image})
	require.NoError(t, err)
	return id
}

func TestServeShowImage_KeepsWorkingWhenRemoteIsDown(t *testing.T) {
	remote := newFakeRemote(t)
	store, db, get := setup(t)
	id := addShow(t, db, 7, remote.URL+"/old")
	url := ShowImageURL(id, SizeMedium, remote.URL+"/old")

	rec := get(url)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, pngHeader+"/old", rec.Body.String())
	assert.Contains(t, rec.Header().Get("Cache-Control"), "immutable")

	remote.down.Store(true)
	assert.Equal(t, http.StatusOK, get(url).Code)
	assert.Equal(t, int32(1), remote.hits.Load(), "the second view must come from disk")

	// The poster changed but cannot be downloaded yet: the old one is still shown.
	_, err := db.Exec("UPDATE shows SET image_medium = ? WHERE id = ?", remote.URL+"/new", id)
	require.NoError(t, err)
	url = ShowImageURL(id, SizeMedium, remote.URL+"/new")
	rec = get(url)
	assert.Equal(t, pngHeader+"/old", rec.Body.String())
	assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))

	remote.down.Store(false)
	store.offUntil = time.Time{}
	assert.Equal(t, pngHeader+"/new", get(url).Body.String())
	files, _ := filepath.Glob(filepath.Join(store.showDir(7), "*"))
	assert.Len(t, files, 1, "the replaced poster is removed")
}

func TestServeShowImage_WithoutLocalCopy(t *testing.T) {
	remote := newFakeRemote(t)
	_, db, get := setup(t)
	page := addShow(t, db, 1, remote.URL+"/page")
	none := addShow(t, db, 2, "")

	rec := get(ShowImageURL(page, SizeMedium, "x"))
	assert.Equal(t, http.StatusFound, rec.Code, "something that is not an image is never stored")
	assert.Equal(t, remote.URL+"/page", rec.Header().Get("Location"))

	assert.Equal(t, http.StatusNotFound, get(ShowImageURL(none, SizeMedium, "x")).Code)
	assert.Equal(t, http.StatusNotFound, get("/images/shows/999/medium").Code)
	assert.Equal(t, http.StatusNotFound, get("/images/shows/1/huge").Code)
	assert.Empty(t, ShowImageURL(1, SizeMedium, ""))
}

func TestSync_DownloadsMissingAndRemovesDeletedShows(t *testing.T) {
	remote := newFakeRemote(t)
	store, db, _ := setup(t)
	addShow(t, db, 5, remote.URL+"/a")
	require.NoError(t, os.MkdirAll(store.showDir(99), 0755))

	require.NoError(t, store.Sync(context.Background()))
	require.NoError(t, store.Sync(context.Background()))

	files, _ := filepath.Glob(filepath.Join(store.showDir(5), "*"))
	assert.Len(t, files, 2)
	assert.Equal(t, int32(2), remote.hits.Load())
	assert.NoDirExists(t, store.showDir(99))
}

func TestSync_StopsAtFirstOutage(t *testing.T) {
	remote := newFakeRemote(t)
	remote.down.Store(true)
	store, db, _ := setup(t)
	addShow(t, db, 1, remote.URL+"/a")
	addShow(t, db, 2, remote.URL+"/b")

	assert.ErrorIs(t, store.Sync(context.Background()), errRemoteOff)
	assert.Equal(t, int32(1), remote.hits.Load())
}

func TestServeShowImage_OnlyTrustedAddresses(t *testing.T) {
	remote := newFakeRemote(t)
	store, db, get := setup(t)
	for i, address := range []string{"http://localhost:1/x.png", "javascript:alert(1)", "http://127.0.0.1.evil.test/x.png"} {
		id := addShow(t, db, int64(i+1), address)
		assert.Equal(t, http.StatusNotFound, get(ShowImageURL(id, SizeMedium, address)).Code, address)
	}
	assert.False(t, store.remoteOff())

	away := addShow(t, db, 50, remote.URL+"/away")
	get(ShowImageURL(away, SizeMedium, "x"))
	huge := addShow(t, db, 51, remote.URL+"/huge")
	get(ShowImageURL(huge, SizeMedium, "x"))
	assert.Empty(t, store.localFiles(50, SizeMedium))
	assert.Empty(t, store.localFiles(51, SizeMedium))
	assert.False(t, store.remoteOff(), "a refused redirect is not an outage")

	real := NewStore(db, t.TempDir(), store.logger)
	assert.True(t, real.trustedURL("https://static.tvmaze.com/uploads/a.jpg"))
	assert.False(t, real.trustedURL("https://nottvmaze.com/a.jpg"))
}

func TestStore_FolderWithBrackets(t *testing.T) {
	remote := newFakeRemote(t)
	store, db, get := setup(t)
	store.dir = filepath.Join(t.TempDir(), "data[1]")
	id := addShow(t, db, 7, remote.URL+"/a")
	for range 2 {
		assert.Equal(t, http.StatusOK, get(ShowImageURL(id, SizeMedium, "x")).Code)
	}
	assert.Equal(t, int32(1), remote.hits.Load())
}

func TestStore_PageAndSyncAtTheSameTime(t *testing.T) {
	remote := newFakeRemote(t)
	store, db, get := setup(t)
	id := addShow(t, db, 7, remote.URL+"/0")

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 20 {
				assert.Equal(t, http.StatusOK, get(ShowImageURL(id, SizeMedium, "x")).Code)
			}
		})
	}
	wg.Go(func() {
		for range 20 {
			_, err := store.syncImage(context.Background(), 7, SizeMedium)
			assert.NoError(t, err)
		}
	})
	for i := range 20 {
		_, err := db.Exec("UPDATE shows SET image_medium = ?", remote.URL+"/"+strconv.Itoa(i))
		assert.NoError(t, err)
	}
	wg.Wait()

	assert.Equal(t, pngHeader+"/19", get(ShowImageURL(id, SizeMedium, "x")).Body.String())
	assert.Len(t, store.localFiles(7, SizeMedium), 1)
}
