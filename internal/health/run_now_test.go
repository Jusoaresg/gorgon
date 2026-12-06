package health

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTriggerRunNow(t *testing.T) {
	assert.ErrorIs(t, TriggerRunNow("nope"), ErrUnknownWorker)
	assert.ErrorIs(t, TriggerRunNow(WorkerRSSFeed), ErrWorkerNotRunning)

	ch := ListenRunNow(WorkerRSSFeed)
	defer StopRunNow(WorkerRSSFeed)

	require.NoError(t, TriggerRunNow(WorkerRSSFeed))
	// A second click while one is pending collapses into the same run.
	require.NoError(t, TriggerRunNow(WorkerRSSFeed))
	<-ch
	select {
	case <-ch:
		t.Fatal("expected a single queued run")
	default:
	}

	var rss WorkerStatus
	for _, w := range NewWorkerTracker().Snapshot() {
		if w.Key == WorkerRSSFeed {
			rss = w
		}
	}
	assert.True(t, rss.CanRunNow)
}
