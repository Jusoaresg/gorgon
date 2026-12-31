package workers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/jusoaresg/gorgon/internal/episode/model"
)

// runBatch waits for the whole cycle before reporting health or accepting a
// new trigger. It returns every failure of the batch.
func runBatch[T any](ctx context.Context, count int, items []T, work func(<-chan T) error) error {
	queue := make(chan T)

	var wg sync.WaitGroup
	var mu sync.Mutex
	var failures error
	for range min(max(count, 1), len(items)) {
		wg.Go(func() {
			err := work(queue)
			mu.Lock()
			defer mu.Unlock()
			failures = errors.Join(failures, err)
		})
	}

send:
	for _, item := range items {
		select {
		case <-ctx.Done():
			break send
		case queue <- item:
		}
	}
	close(queue)
	wg.Wait()
	return errors.Join(ctx.Err(), failures)
}

// processQueue logs each failure as it happens, with the episode it belongs to,
// and keeps going. A panic counts as a failure of that episode only.
func processQueue[T any](ctx context.Context, queue <-chan T, logger *slog.Logger, episode func(T) model.Episode, process func(T) error) error {
	var failures error
	for {
		select {
		case <-ctx.Done():
			return failures
		case item, ok := <-queue:
			if !ok {
				return failures
			}
			err := func() (err error) {
				defer func() {
					if r := recover(); r != nil {
						err = fmt.Errorf("panic: %v", r)
					}
				}()
				return process(item)
			}()
			if err != nil {
				ep := episode(item)
				logger.Error("Failed to process episode",
					slog.Int64("episode_id", ep.ID), slog.Int64("show_id", ep.ShowID), slog.Any("error", err))
				failures = errors.Join(failures, fmt.Errorf("episode %d: %w", ep.ID, err))
			}
		}
	}
}

func sameEpisode(ep model.Episode) model.Episode { return ep }
