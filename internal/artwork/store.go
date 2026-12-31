// Package artwork keeps a local copy of the show posters, so pages do not depend on
// TVMaze being online. The copies can always be downloaded again, so they are not backed up.
package artwork

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
)

const (
	SizeMedium   = "medium"
	SizeOriginal = "original"

	maxImageBytes = 20 << 20
	// outageCooldown stops every image on a page from waiting for the same dead server.
	outageCooldown = 30 * time.Second
)

var (
	errUntrusted = errors.New("the image address is not from TVMaze")
	errNoImage   = errors.New("show has no image")
	errRemoteOff = errors.New("image server is not responding")
)

// imageExtensions lists the accepted formats. SVG is left out because it can carry scripts.
var imageExtensions = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/webp": ".webp",
	"image/gif":  ".gif",
}

type showImages struct {
	TvMazeID int64  `db:"tv_maze_id"`
	Medium   string `db:"image_medium"`
	Original string `db:"image_original"`
}

// url returns the address for a size, falling back to the other size when it is missing.
func (s showImages) url(size string) string {
	if size == SizeMedium && s.Medium != "" || s.Original == "" {
		return s.Medium
	}
	return s.Original
}

// Store downloads posters and serves them from disk.
type Store struct {
	db     *sqlx.DB
	dir    string
	client *http.Client
	logger *slog.Logger
	locks  sync.Map

	// imageDomain is the only domain images come from.
	imageDomain string

	mu       sync.Mutex
	offUntil time.Time
}

// NewStore keeps the images under metadataDir/shows/<tvmaze id>. Use one Store for the whole
// application, because its locks protect the files.
func NewStore(db *sqlx.DB, metadataDir string, logger *slog.Logger) *Store {
	s := &Store{
		db:          db,
		dir:         filepath.Join(metadataDir, "shows"),
		logger:      logger.WithGroup("artwork"),
		imageDomain: "tvmaze.com",
	}
	s.client = &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if !s.trusted(req.URL) {
				return errUntrusted
			}
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
	return s
}

// Version identifies the remote image, so a new poster gets a new local URL.
func Version(remoteURL string) string {
	sum := sha256.Sum256([]byte(remoteURL))
	return hex.EncodeToString(sum[:8])
}

// ShowImageURL returns the local address of a poster, or "" when the show has none.
func ShowImageURL(showID int64, size, remoteURL string) string {
	if remoteURL == "" {
		return ""
	}
	return fmt.Sprintf("/images/shows/%d/%s?v=%s", showID, size, Version(remoteURL))
}

func (s *Store) showDir(tvMazeID int64) string {
	return filepath.Join(s.dir, strconv.FormatInt(tvMazeID, 10))
}

// localFiles lists the stored files of one size. The folder is read directly because a glob
// would treat brackets in the path as a pattern.
func (s *Store) localFiles(tvMazeID int64, size string) []string {
	dir := s.showDir(tvMazeID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var files []string
	for _, entry := range entries {
		if entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), size+"-") {
			files = append(files, filepath.Join(dir, entry.Name()))
		}
	}
	return files
}

func (s *Store) current(show showImages, size string) string {
	prefix := size + "-" + Version(show.url(size)) + "."
	for _, file := range s.localFiles(show.TvMazeID, size) {
		if strings.HasPrefix(filepath.Base(file), prefix) {
			return file
		}
	}
	return ""
}

func (s *Store) lockShow(tvMazeID int64) (unlock func()) {
	lock, _ := s.locks.LoadOrStore(tvMazeID, &sync.Mutex{})
	mu := lock.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// ensure returns the local file for the poster, downloading it when needed. When the
// download fails it returns the previous poster, if there is one, together with the error.
// The caller holds the lock of the show and read show under it, so the newest poster wins.
func (s *Store) ensure(ctx context.Context, show showImages, size string) (string, error) {
	if show.url(size) == "" {
		return "", errNoImage
	}
	if path := s.current(show, size); path != "" {
		return path, nil
	}
	path, err := s.download(ctx, show, size)
	if err != nil {
		if old := s.localFiles(show.TvMazeID, size); len(old) > 0 {
			return old[0], err
		}
		return "", err
	}
	return path, nil
}

// open returns the poster ready to be read. The file is opened under the lock, so replacing
// the poster at the same time does not break the answer.
func (s *Store) open(ctx context.Context, tvMazeID int64, size string) (*os.File, showImages, error) {
	defer s.lockShow(tvMazeID)()

	show, err := s.find(ctx, tvMazeID)
	if err != nil {
		return nil, show, err
	}
	path, err := s.ensure(ctx, show, size)
	if path == "" {
		return nil, show, err
	}
	file, openErr := os.Open(path)
	if openErr != nil {
		return nil, show, openErr
	}
	return file, show, err
}

func (s *Store) find(ctx context.Context, tvMazeID int64) (showImages, error) {
	var show showImages
	err := s.db.GetContext(ctx, &show, selectShowImages+" WHERE tv_maze_id = ? LIMIT 1", tvMazeID)
	return show, err
}

// trusted accepts only TVMaze addresses. The address comes from the database, which may have
// been restored from a backup made somewhere else.
func (s *Store) trusted(u *url.URL) bool {
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == s.imageDomain || strings.HasSuffix(host, "."+s.imageDomain)
}

func (s *Store) trustedURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && s.trusted(u)
}

func (s *Store) remoteOff() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.offUntil)
}

func (s *Store) markRemoteOff() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.offUntil = time.Now().Add(outageCooldown)
}

func (s *Store) download(ctx context.Context, show showImages, size string) (string, error) {
	if s.remoteOff() {
		return "", errRemoteOff
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, show.url(size), nil)
	if err != nil {
		return "", err
	}
	if !s.trusted(req.URL) {
		return "", errUntrusted
	}

	resp, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if errors.Is(err, errUntrusted) {
			return "", errUntrusted
		}
		s.markRemoteOff()
		return "", fmt.Errorf("%w: %v", errRemoteOff, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= http.StatusInternalServerError || resp.StatusCode == http.StatusTooManyRequests {
		s.markRemoteOff()
		return "", fmt.Errorf("%w: status %d", errRemoteOff, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("image request failed with status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil {
		return "", fmt.Errorf("failed to read image: %w", err)
	}
	if len(body) > maxImageBytes {
		return "", errors.New("image is too large")
	}
	ext, ok := imageExtensions[http.DetectContentType(body)]
	if !ok {
		return "", errors.New("the server did not return an image")
	}
	return s.save(show, size, ext, body)
}

// save writes the image and removes the poster it replaces.
func (s *Store) save(show showImages, size, ext string, body []byte) (string, error) {
	dir := s.showDir(show.TvMazeID)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}

	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(body)
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		return "", err
	}

	path := filepath.Join(dir, size+"-"+Version(show.url(size))+ext)
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}

	for _, other := range s.localFiles(show.TvMazeID, size) {
		if other != path {
			_ = os.Remove(other)
		}
	}
	return path, nil
}

const selectShowImages = `
	SELECT tv_maze_id, COALESCE(image_medium, '') AS image_medium, COALESCE(image_original, '') AS image_original
	FROM shows`

// Sync downloads the posters that are missing and removes those of deleted shows.
func (s *Store) Sync(ctx context.Context) error {
	var ids []int64
	if err := s.db.SelectContext(ctx, &ids, "SELECT tv_maze_id FROM shows"); err != nil {
		return err
	}

	s.removeDeletedShows(ctx, ids)

	for _, id := range ids {
		for _, size := range []string{SizeMedium, SizeOriginal} {
			downloaded, err := s.syncImage(ctx, id, size)
			if errors.Is(err, errRemoteOff) || ctx.Err() != nil {
				return err
			}
			if err != nil {
				s.logger.Warn("failed to download show image",
					slog.Int64("tv_maze_id", id),
					slog.String("size", size),
					slog.String("error", err.Error()),
				)
			}
			if !downloaded {
				continue
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(300 * time.Millisecond):
			}
		}
	}
	return nil
}

// syncImage reports whether it had to ask the image server.
func (s *Store) syncImage(ctx context.Context, tvMazeID int64, size string) (bool, error) {
	defer s.lockShow(tvMazeID)()

	show, err := s.find(ctx, tvMazeID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if show.url(size) == "" || s.current(show, size) != "" {
		return false, nil
	}
	_, err = s.ensure(ctx, show, size)
	return true, err
}

func (s *Store) removeDeletedShows(ctx context.Context, ids []int64) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		id, err := strconv.ParseInt(entry.Name(), 10, 64)
		if err != nil || !entry.IsDir() || slices.Contains(ids, id) {
			continue
		}
		s.removeIfDeleted(ctx, id)
	}
}

// removeIfDeleted looks at the database again, because the show may have just been added.
func (s *Store) removeIfDeleted(ctx context.Context, tvMazeID int64) {
	defer s.lockShow(tvMazeID)()
	if _, err := s.find(ctx, tvMazeID); !errors.Is(err, sql.ErrNoRows) {
		return
	}
	if err := os.RemoveAll(s.showDir(tvMazeID)); err != nil {
		s.logger.Warn("failed to remove images of a deleted show", slog.String("error", err.Error()))
	}
}

// StartSync keeps the local posters up to date until ctx is done.
func (s *Store) StartSync(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := s.Sync(ctx); err != nil && ctx.Err() == nil {
			s.logger.Warn("show images are not up to date, will try again later", slog.String("error", err.Error()))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
