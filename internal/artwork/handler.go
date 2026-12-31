package artwork

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"
)

func RegisterRoutes(e *echo.Echo, store *Store) {
	e.GET("/images/shows/:id/:size", store.ServeShowImage)
}

// ServeShowImage sends the local poster. Without one, the browser is sent to the original
// address, which may still work from there.
func (s *Store) ServeShowImage(c echo.Context) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	size := c.Param("size")
	if err != nil || (size != SizeMedium && size != SizeOriginal) {
		return c.NoContent(http.StatusNotFound)
	}

	// The download goes on when the user leaves the page, so the next visit already has it.
	ctx := context.WithoutCancel(c.Request().Context())
	var tvMazeID int64
	if err := s.db.GetContext(ctx, &tvMazeID, "SELECT tv_maze_id FROM shows WHERE id = ?", id); err != nil {
		return notFoundOr(c, err)
	}

	file, show, err := s.open(ctx, tvMazeID, size)
	header := c.Response().Header()
	if file == nil {
		remote := show.url(size)
		if remote == "" || !s.trustedURL(remote) {
			return c.NoContent(http.StatusNotFound)
		}
		s.logger.Debug("show image is not stored yet", slog.Int64("show_id", id), slog.String("error", err.Error()))
		header.Set("Cache-Control", "no-store")
		return c.Redirect(http.StatusFound, remote)
	}
	defer file.Close()

	info, statErr := file.Stat()
	if statErr != nil {
		return statErr
	}
	header.Set("X-Content-Type-Options", "nosniff")
	if err == nil && c.QueryParam("v") == Version(show.url(size)) {
		header.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		header.Set("Cache-Control", "no-cache")
	}
	http.ServeContent(c.Response(), c.Request(), info.Name(), info.ModTime(), file)
	return nil
}

func notFoundOr(c echo.Context, err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return c.NoContent(http.StatusNotFound)
	}
	return err
}
