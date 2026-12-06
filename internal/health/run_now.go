package health

import (
	"errors"
	"sync"
)

var (
	ErrUnknownWorker    = errors.New("unknown worker")
	ErrWorkerNotRunning = errors.New("worker is not running (check its service connection)")
)

// runNowRegistry lets the UI ask a background worker to run its next cycle immediately.
// Each worker loop listens on its own channel next to its ticker, so a manual run executes
// on the worker's goroutine and never overlaps with a scheduled one.
type runNowRegistry struct {
	mu    sync.Mutex
	chans map[string]chan struct{}
}

var runNow = &runNowRegistry{chans: make(map[string]chan struct{})}

// ListenRunNow registers the calling worker loop for manual triggers. Call StopRunNow on exit.
func ListenRunNow(key string) <-chan struct{} {
	runNow.mu.Lock()
	defer runNow.mu.Unlock()
	ch := make(chan struct{}, 1)
	runNow.chans[key] = ch
	return ch
}

// StopRunNow unregisters the worker loop, so the UI stops offering a manual run for it.
func StopRunNow(key string) {
	runNow.mu.Lock()
	defer runNow.mu.Unlock()
	delete(runNow.chans, key)
}

// TriggerRunNow queues one immediate cycle. Repeated clicks while one is pending collapse into one.
func TriggerRunNow(key string) error {
	if !isKnownWorker(key) {
		return ErrUnknownWorker
	}
	runNow.mu.Lock()
	ch, ok := runNow.chans[key]
	runNow.mu.Unlock()
	if !ok {
		return ErrWorkerNotRunning
	}
	select {
	case ch <- struct{}{}:
	default:
	}
	return nil
}

func isRunNowAvailable(key string) bool {
	runNow.mu.Lock()
	defer runNow.mu.Unlock()
	_, ok := runNow.chans[key]
	return ok
}

func isKnownWorker(key string) bool {
	for _, def := range knownWorkers {
		if def.key == key {
			return true
		}
	}
	return false
}
