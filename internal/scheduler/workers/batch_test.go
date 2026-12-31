package workers

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/internal/episode/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runTestBatch(ctx context.Context, t *testing.T, count int, process func(model.Episode) error) (error, string) {
	t.Helper()
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	episodes := []model.Episode{{ID: 1, ShowID: 11}, {ID: 2, ShowID: 12}, {ID: 3, ShowID: 13}, {ID: 4, ShowID: 14}}
	done := make(chan error, 1)
	go func() {
		done <- runBatch(ctx, count, episodes, func(queue <-chan model.Episode) error {
			return processQueue(ctx, queue, logger, sameEpisode, process)
		})
	}()
	select {
	case err := <-done:
		return err, logs.String()
	case <-time.After(2 * time.Second):
		t.Fatal("batch did not finish")
		return nil, ""
	}
}

func TestRunBatchKeepsEveryFailure(t *testing.T) {
	first, last := errors.New("first failure"), errors.New("last failure")
	for _, count := range []int{1, 4} {
		err, logs := runTestBatch(t.Context(), t, count, func(ep model.Episode) error {
			switch ep.ID {
			case 1:
				return first
			case 2:
				panic("second failure")
			case 4:
				return last
			}
			return nil
		})
		require.ErrorIs(t, err, first)
		require.ErrorIs(t, err, last)
		assert.ErrorContains(t, err, "episode 2: panic: second failure")
		assert.Contains(t, logs, `episode_id=2 show_id=12 error="panic: second failure"`)
		assert.NotContains(t, logs, "episode_id=3")
	}
}

func TestRunBatchKeepsPanicDuringShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	err, logs := runTestBatch(ctx, t, 1, func(model.Episode) error {
		cancel()
		panic("while stopping")
	})
	require.ErrorIs(t, err, context.Canceled)
	assert.ErrorContains(t, err, "while stopping")
	assert.Contains(t, logs, "while stopping")
}
