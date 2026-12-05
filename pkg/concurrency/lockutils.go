package concurrency

import (
	"strings"
	"sync"
)

func WithWriteLock(mutex *sync.Mutex, fn func() error) error {
	mutex.Lock()
	defer mutex.Unlock()
	return fn()
}

// EpisodeLocker provides per-episode mutual exclusion to prevent concurrent
// processing of the same episode across workers.
type EpisodeLocker struct {
	locks sync.Map // map[int64]*sync.Mutex
}

func (l *EpisodeLocker) mutexFor(episodeID int64) *sync.Mutex {
	if existing, ok := l.locks.Load(episodeID); ok {
		return existing.(*sync.Mutex)
	}
	actual, _ := l.locks.LoadOrStore(episodeID, &sync.Mutex{})
	return actual.(*sync.Mutex)
}

// Lock acquires the per-episode lock and returns its unlock function.
func (l *EpisodeLocker) Lock(episodeID int64) func() {
	mu := l.mutexFor(episodeID)
	mu.Lock()
	return mu.Unlock
}

// TryLock attempts to acquire the per-episode lock without blocking.
// It returns an unlock function and true if acquired, or (nil, false) if already locked.
func (l *EpisodeLocker) TryLock(episodeID int64) (func(), bool) {
	mu := l.mutexFor(episodeID)
	if !mu.TryLock() {
		return nil, false
	}
	return mu.Unlock, true
}

var defaultEpisodeLocker EpisodeLocker

// LockEpisode acquires the global per-episode lock for episodeID.
func LockEpisode(episodeID int64) func() {
	return defaultEpisodeLocker.Lock(episodeID)
}

// TryLockEpisode attempts to acquire the global per-episode lock for episodeID without blocking.
func TryLockEpisode(episodeID int64) (func(), bool) {
	return defaultEpisodeLocker.TryLock(episodeID)
}

// TorrentHashLocker provides per-torrent-hash mutual exclusion so multiple workers
// processing episodes from the same batch torrent do not race on the same import.
type TorrentHashLocker struct {
	locks sync.Map // map[string]*sync.Mutex
}

func (l *TorrentHashLocker) mutexFor(hash string) *sync.Mutex {
	key := strings.ToLower(strings.TrimSpace(hash))
	if existing, ok := l.locks.Load(key); ok {
		return existing.(*sync.Mutex)
	}
	actual, _ := l.locks.LoadOrStore(key, &sync.Mutex{})
	return actual.(*sync.Mutex)
}

// TryLock attempts to acquire the per-hash lock without blocking.
// Returns (unlock, true) if acquired, or (nil, false) if already held.
func (l *TorrentHashLocker) TryLock(hash string) (func(), bool) {
	key := strings.ToLower(strings.TrimSpace(hash))
	if key == "" {
		return func() {}, true
	}
	mu := l.mutexFor(key)
	if !mu.TryLock() {
		return nil, false
	}
	return mu.Unlock, true
}

var defaultTorrentHashLocker TorrentHashLocker

// TryLockTorrentHash attempts to acquire the global per-torrent-hash lock without blocking.
func TryLockTorrentHash(hash string) (func(), bool) {
	return defaultTorrentHashLocker.TryLock(hash)
}
