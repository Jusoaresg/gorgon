package cron

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/internal/health"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStartDailyUpdate_Cancellation(t *testing.T) {
	config.GetLogger()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		var calls atomic.Int32
		done := make(chan struct{})
		go func() {
			StartDailyUpdate(ctx, func() error {
				// Simulate a startup update that takes longer than 20 ms.
				time.Sleep(50 * time.Millisecond)
				calls.Add(1)
				return nil
			})
			close(done)
		}()

		assert.Eventually(t, func() bool { return calls.Load() >= 1 }, time.Second, 5*time.Millisecond)

		cancel()
		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
			t.Fatal("StartDailyUpdate did not terminate within timeout after context cancellation")
		}
	})
}

func TestStartShowsUpdate_PeriodicExecutionAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var calls atomic.Int32
	done := make(chan struct{})

	go func() {
		// Use a short interval for testing with nil db (defaults to first run)
		StartShowsUpdate(ctx, nil, 30*time.Millisecond, func() error {
			calls.Add(1)
			return nil
		})
		close(done)
	}()

	assert.Eventually(t, func() bool { return calls.Load() >= 2 }, time.Second, 5*time.Millisecond,
		"expected initial call plus at least one periodic tick")

	cancel()

	select {
	case <-done:
		// Exited cleanly
	case <-time.After(500 * time.Millisecond):
		t.Fatal("StartShowsUpdate did not terminate within timeout after context cancellation")
	}
}

func TestStartShowsUpdate_SmartCheck_RunsImmediatelyWhenNoRecord(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var calls atomic.Int32
	done := make(chan struct{})

	go func() {
		StartShowsUpdate(ctx, db, 1*time.Hour, func() error {
			calls.Add(1)
			return nil
		})
		close(done)
	}()

	// Should execute immediately on startup because no previous update exists
	assert.Eventually(t, func() bool { return calls.Load() != 0 }, time.Second, 5*time.Millisecond)
	assert.Equal(t, int32(1), calls.Load(), "expected immediate execution on clean startup")

	cancel()
	<-done
}

func TestStartShowsUpdate_SmartCheck_SkipsWhenRecentlyUpdated(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	// Simulate a recent update 10 minutes ago
	recent := time.Now().Add(-10 * time.Minute)
	err := SetLastShowsUpdateTime(context.Background(), db, recent)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var calls atomic.Int32
	done := make(chan struct{})

	go func() {
		// Interval is 6 hours, recent update was 10 mins ago -> should skip immediate execution
		StartShowsUpdate(ctx, db, 6*time.Hour, func() error {
			calls.Add(1)
			return nil
		})
		close(done)
	}()

	// The worker accepts manual runs after it has made its startup decision.
	assert.Eventually(t, func() bool {
		for _, worker := range health.DefaultTracker().Snapshot() {
			if worker.Key == health.WorkerTVMazeSync {
				return worker.CanRunNow
			}
		}
		return false
	}, time.Second, 5*time.Millisecond)
	assert.Equal(t, int32(0), calls.Load(), "expected startup execution to be skipped when recently updated")

	cancel()
	<-done
}

func TestStartShowsUpdate_SmartCheck_RunsImmediatelyWhenOlderThanInterval(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	// Simulate an update from 8 hours ago (interval is 6 hours)
	old := time.Now().Add(-8 * time.Hour)
	err := SetLastShowsUpdateTime(context.Background(), db, old)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var calls atomic.Int32
	done := make(chan struct{})

	go func() {
		StartShowsUpdate(ctx, db, 6*time.Hour, func() error {
			calls.Add(1)
			return nil
		})
		close(done)
	}()

	// Should execute immediately because last update was older than interval
	assert.Eventually(t, func() bool { return calls.Load() != 0 }, time.Second, 5*time.Millisecond)
	assert.Equal(t, int32(1), calls.Load(), "expected immediate execution when last update is older than interval")

	cancel()
	<-done
}

func TestStartVerifyEpisodeWasDeleted_Cancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var started atomic.Bool
	done := make(chan struct{})
	go func() {
		StartVerifyEpisodeWasDeleted(ctx, func() { started.Store(true) })
		close(done)
	}()

	assert.Eventually(t, started.Load, time.Second, 5*time.Millisecond)
	cancel()

	select {
	case <-done:
		// Exited cleanly
	case <-time.After(500 * time.Millisecond):
		t.Fatal("StartVerifyEpisodeWasDeleted did not terminate within timeout after context cancellation")
	}
}

func TestStartDailySummaryCron_Cancellation(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	config.GetLogger()

	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		done := make(chan struct{})
		go func() {
			StartDailySummaryCron(ctx, db)
			close(done)
		}()

		synctest.Wait()
		cancel()

		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
			t.Fatal("StartDailySummaryCron did not terminate within timeout after context cancellation")
		}
	})
}

func TestStartShowsUpdate_ReportsFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		StartShowsUpdate(ctx, nil, time.Hour, func() error { return errors.New("TVMaze is down") })
		close(done)
	}()

	assert.Eventually(t, func() bool {
		for _, w := range health.DefaultTracker().Snapshot() {
			if w.Key == health.WorkerTVMazeSync {
				return w.Status == "error" && w.Detail == "TVMaze is down"
			}
		}
		return false
	}, time.Second, 5*time.Millisecond)
	cancel()
	<-done
	health.RecordWorkerRun(health.WorkerTVMazeSync, "ok", "")
}

func TestSetLastShowsUpdateTime_CancelledDoesNotSave(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	require.ErrorIs(t, SetLastShowsUpdateTime(ctx, db, time.Now()), context.Canceled)
	last, err := GetLastShowsUpdateTime(db)
	require.NoError(t, err)
	assert.True(t, last.IsZero())
}
