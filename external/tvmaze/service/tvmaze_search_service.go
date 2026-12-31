package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/jusoaresg/gorgon/external/tvmaze/schema"
	"github.com/jusoaresg/gorgon/pkg/schemas/dtos"
	"github.com/jusoaresg/gorgon/pkg/services"
)

const (
	requestTimeout = 15 * time.Second
	maxAttempts    = 3
)

type TvMazeSearchService struct {
	Logger     *slog.Logger
	APIService services.APIService
	Url        string
	// RetryDelay is the wait before the second attempt. It doubles after each one.
	RetryDelay time.Duration

	reuseRecent bool
	ctx         context.Context
}

func NewTvMazeSearchService(logger *slog.Logger) *TvMazeSearchService {
	return NewTvMazeSearchServiceWithURL("https://api.tvmaze.com", logger)
}

func NewTvMazeSearchServiceWithURL(url string, logger *slog.Logger) *TvMazeSearchService {
	return &TvMazeSearchService{
		Logger:     logger,
		Url:        url,
		APIService: *services.NewAPIService(url, logger, services.WithTimeout(requestTimeout)),
		RetryDelay: time.Second,
		ctx:        context.Background(),
	}
}

// ReuseRecent returns a copy of the service that accepts answers from the last few minutes.
// It is meant for adding a show, where each step asks for the same data. Updates of a show
// must use the plain service.
func (t *TvMazeSearchService) ReuseRecent() *TvMazeSearchService {
	reusing := *t
	reusing.reuseRecent = true
	return &reusing
}

// WithContext returns a copy of the service that stops requests and waits when ctx is done.
func (t *TvMazeSearchService) WithContext(ctx context.Context) *TvMazeSearchService {
	bound := *t
	bound.ctx = ctx
	return &bound
}

func (t *TvMazeSearchService) wait(d time.Duration) {
	select {
	case <-t.ctx.Done():
	case <-time.After(d):
	}
}

// request reads an endpoint, trying again when TVMaze is temporarily unavailable.
func (t *TvMazeSearchService) request(endpoint string) ([]byte, error) {
	delay := t.RetryDelay
	for attempt := 1; ; attempt++ {
		if err := t.ctx.Err(); err != nil {
			return nil, err
		}
		var body []byte
		err := t.APIService.GetContext(t.ctx, endpoint, &body)
		if err == nil {
			return body, nil
		}
		if t.ctx.Err() != nil {
			return nil, t.ctx.Err()
		}
		if !isTemporary(err) {
			return nil, err
		}

		// A timeout already made the user wait, so it is only tried twice.
		var netErr net.Error
		timedOut := errors.As(err, &netErr) && netErr.Timeout()
		if attempt >= maxAttempts || (timedOut && attempt >= 2) {
			return nil, &UnavailableError{Err: err}
		}
		t.Logger.Warn("TVMaze request failed, trying again",
			slog.String("endpoint", endpoint),
			slog.Int("attempt", attempt),
			slog.Duration("delay", delay),
			slog.String("error", err.Error()),
		)
		t.wait(delay)
		delay *= 2
	}
}

func decode(body []byte, target any) error {
	if err := json.Unmarshal(body, target); err != nil {
		return fmt.Errorf("failed to read TVMaze answer: %w", err)
	}
	return nil
}

func (t *TvMazeSearchService) fetch(endpoint string, target any) error {
	body, err := t.request(endpoint)
	if err != nil {
		return err
	}
	return decode(body, target)
}

// fetchShowData reads the data of one show. It pauses after each request because these calls
// are made many times in a row and TVMaze limits how many it accepts.
func (t *TvMazeSearchService) fetchShowData(endpoint string, target any) error {
	key := t.Url + endpoint
	if t.reuseRecent {
		if body, ok := recentResponses.get(key); ok {
			return decode(body, target)
		}
	}

	defer t.wait(200 * time.Millisecond)
	body, err := t.request(endpoint)
	if err != nil {
		return err
	}
	if err := decode(body, target); err != nil {
		return err
	}
	if t.reuseRecent {
		recentResponses.put(key, body)
	}
	return nil
}

// SearchUpdates returns when each show last changed, by TVMaze ID. The period is "day",
// "week" or "month", and an empty period lists every show.
func (t *TvMazeSearchService) SearchUpdates(period string) (map[string]int64, error) {
	endpoint := "/updates/shows"
	if period != "" {
		endpoint += "?since=" + url.QueryEscape(period)
	}
	var updates map[string]int64
	if err := t.fetch(endpoint, &updates); err != nil {
		return nil, err
	}
	return updates, nil
}

func (t *TvMazeSearchService) SearchByName(name string) (*[]schema.TvMazeResponse, error) {
	var model []schema.TvMazeResponse
	if err := t.fetch(fmt.Sprintf("/search/shows?q=%s", url.QueryEscape(name)), &model); err != nil {
		t.Logger.Error("Error while searching for name", slog.String("error", err.Error()))
		return nil, err
	}
	return &model, nil
}

func (t *TvMazeSearchService) SearchByTvMazeId(tvMazeID int64) (*dtos.ShowDto, error) {
	var model dtos.ShowDto
	if err := t.fetchShowData(fmt.Sprintf("/shows/%d?embed=akas", tvMazeID), &model); err != nil {
		var apiErr *services.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("%w: %w", ErrShowNotFound, err)
		}
		return nil, err
	}
	return &model, nil
}

func (t *TvMazeSearchService) SearchByTheTvDbId(theTvDBID string) (*dtos.ShowDto, error) {
	var model dtos.ShowDto
	if err := t.fetch(fmt.Sprintf("/lookup/shows?thetvdb=%s", theTvDBID), &model); err != nil {
		return nil, err
	}
	return &model, nil
}

func (t *TvMazeSearchService) SearchByImdb(imbdID string) (*dtos.ShowDto, error) {
	var model dtos.ShowDto
	if err := t.fetch(fmt.Sprintf("/lookup/shows?imdb=%s", imbdID), &model); err != nil {
		return nil, err
	}
	return &model, nil
}

// Episodes
func (t *TvMazeSearchService) SearchEpisodes(id int64) (*[]dtos.EpisodeDto, error) {
	var model []dtos.EpisodeDto
	if err := t.fetchShowData(fmt.Sprintf("/shows/%d/episodes", id), &model); err != nil {
		return nil, err
	}
	return &model, nil
}

// Seasons
func (t *TvMazeSearchService) SearchSeasons(id int64) (*[]dtos.SeasonDto, error) {
	var model []dtos.SeasonDto
	if err := t.fetchShowData(fmt.Sprintf("/shows/%d/seasons", id), &model); err != nil {
		return nil, err
	}
	return &model, nil
}
