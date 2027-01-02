package health

import (
	"sync"
	"time"
)

const (
	WorkerRSSFeed        = "rss_feed"
	WorkerTVMazeSync     = "tvmaze_sync"
	WorkerOrphanCleanup  = "orphan_cleanup"
	WorkerVerifyDeleted  = "verify_deleted"
	WorkerVerifySnatched = "verify_snatched"
	WorkerAutoBackup     = "auto_backup"
)

type WorkerStatus struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	LastRunAt int64  `json:"last_run_at"`
	Status    string `json:"status"` // "ok", "degraded", "error", "pending"
	Detail    string `json:"detail,omitempty"`
	// CanRunNow is true while the worker loop is running and accepts manual triggers.
	CanRunNow bool `json:"can_run_now"`
}

type workerDef struct {
	key   string
	label string
}

var knownWorkers = []workerDef{
	{key: WorkerRSSFeed, label: "RSS Feed Fetcher"},
	{key: WorkerTVMazeSync, label: "TVMaze Show Sync"},
	{key: WorkerVerifySnatched, label: "Snatched Download Verifier"},
	{key: WorkerVerifyDeleted, label: "Deleted Episode Verifier"},
	{key: WorkerOrphanCleanup, label: "Orphan Torrent Cleanup"},
	{key: WorkerAutoBackup, label: "Scheduled SQLite Backup"},
}

type WorkerTracker struct {
	mu   sync.RWMutex
	runs map[string]WorkerStatus
}

func NewWorkerTracker() *WorkerTracker {
	return &WorkerTracker{
		runs: make(map[string]WorkerStatus),
	}
}

var defaultTracker = NewWorkerTracker()

func DefaultTracker() *WorkerTracker {
	return defaultTracker
}

func RecordWorkerRun(key, status, detail string) {
	defaultTracker.Record(key, status, detail, time.Now())
}

func (t *WorkerTracker) Record(key, status, detail string, at time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if status == "" {
		status = "ok"
	}
	t.runs[key] = WorkerStatus{
		Key:       key,
		LastRunAt: at.Unix(),
		Status:    status,
		Detail:    detail,
	}
}

func (t *WorkerTracker) Snapshot() []WorkerStatus {
	t.mu.RLock()
	defer t.mu.RUnlock()

	result := make([]WorkerStatus, 0, len(knownWorkers))
	for _, def := range knownWorkers {
		if run, ok := t.runs[def.key]; ok {
			run.Label = def.label
			run.CanRunNow = isRunNowAvailable(def.key)
			result = append(result, run)
		} else {
			result = append(result, WorkerStatus{
				Key:       def.key,
				Label:     def.label,
				Status:    "pending",
				CanRunNow: isRunNowAvailable(def.key),
			})
		}
	}
	return result
}
