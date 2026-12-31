package health

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/stretchr/testify/assert"
)

func TestCheck_WarnsWhenShowSyncFails(t *testing.T) {
	svc := NewService(nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	tracker := NewWorkerTracker()
	svc.SetTracker(tracker)
	svc.SetConfigProvider(func() schemas.ConfigFile { return schemas.ConfigFile{} })

	hasAlert := func() bool {
		for _, alert := range svc.Check(context.Background()).Alerts {
			if alert.Code == "tvmaze_sync_failed" {
				return alert.Detail == "TVMaze is down"
			}
		}
		return false
	}
	tracker.Record(WorkerTVMazeSync, "error", "TVMaze is down", time.Now())
	assert.True(t, hasAlert())
	tracker.Record(WorkerTVMazeSync, "ok", "", time.Now())
	assert.False(t, hasAlert())
}
