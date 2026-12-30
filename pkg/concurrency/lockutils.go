package concurrency

import (
	"slices"
	"strings"
	"sync"
	"time"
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

const lockRetryInterval = 25 * time.Millisecond

// LockEpisodesWithin locks all given episodes, waiting up to wait for busy ones.
// It returns (nil, false) when the time runs out. It never waits while holding a
// lock, because a batch import holds one episode while it waits for the others.
func LockEpisodesWithin(wait time.Duration, episodeIDs ...int64) (func(), bool) {
	ids := slices.Clone(episodeIDs)
	slices.Sort(ids)
	ids = slices.Compact(ids)

	deadline := time.Now().Add(wait)
	for {
		if unlock, ok := tryLockEpisodes(ids); ok {
			return unlock, true
		}
		if !time.Now().Before(deadline) {
			return nil, false
		}
		time.Sleep(lockRetryInterval)
	}
}

func tryLockEpisodes(ids []int64) (func(), bool) {
	held := make([]func(), 0, len(ids))
	release := func() {
		for _, unlock := range held {
			unlock()
		}
	}
	for _, id := range ids {
		unlock, ok := TryLockEpisode(id)
		if !ok {
			release()
			return nil, false
		}
		held = append(held, unlock)
	}
	return release, true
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

var clientHashLocker TorrentHashLocker

// LockTorrentsInClient serializes adding or deleting torrents in the client together
// with the database change or check that goes with it. Take it after the episode locks
// and never take an episode lock, or this one again, while holding it. It is separate
// from TryLockTorrentHash, which a batch import holds while it waits for episodes.
func LockTorrentsInClient(hashes ...string) func() {
	keys := make([]string, 0, len(hashes))
	for _, hash := range hashes {
		keys = append(keys, strings.ToLower(strings.TrimSpace(hash)))
	}
	// Always in the same order, so two callers with several torrents cannot block each other.
	slices.Sort(keys)
	keys = slices.Compact(keys)

	held := make([]*sync.Mutex, 0, len(keys))
	for _, key := range keys {
		mu := clientHashLocker.mutexFor(key)
		mu.Lock()
		held = append(held, mu)
	}
	return func() {
		for _, mu := range held {
			mu.Unlock()
		}
	}
}
