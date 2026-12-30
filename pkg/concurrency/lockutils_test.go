package concurrency

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestEpisodeLocker_TryLockAndLock(t *testing.T) {
	var locker EpisodeLocker

	// First TryLock succeeds.
	unlock1, ok := locker.TryLock(101)
	if !ok || unlock1 == nil {
		t.Fatalf("expected TryLock(101) to succeed")
	}

	// Second TryLock on the same episodeID fails while held.
	if unlockDup, ok := locker.TryLock(101); ok || unlockDup != nil {
		t.Fatalf("expected concurrent TryLock(101) to fail while lock is held")
	}

	// Different episodeID can be locked concurrently.
	unlock2, ok := locker.TryLock(202)
	if !ok || unlock2 == nil {
		t.Fatalf("expected TryLock(202) to succeed independently")
	}
	unlock2()

	// Releasing 101 allows re-acquiring it.
	unlock1()
	unlock3, ok := locker.TryLock(101)
	if !ok || unlock3 == nil {
		t.Fatalf("expected TryLock(101) to succeed after unlock")
	}
	unlock3()

	// Lock serializes concurrent workers on the same episodeID.
	var active atomic.Int32
	var maxActive atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock := locker.Lock(303)
			defer unlock()
			cur := active.Add(1)
			for {
				prev := maxActive.Load()
				if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(2 * time.Millisecond)
			active.Add(-1)
		}()
	}
	wg.Wait()

	if maxActive.Load() != 1 {
		t.Fatalf("expected max concurrent holders for same episode to be 1, got %d", maxActive.Load())
	}
}

func TestTorrentHashLocker_TryLockCaseInsensitive(t *testing.T) {
	var locker TorrentHashLocker

	unlock1, ok := locker.TryLock("ABCDEF0123456789")
	if !ok || unlock1 == nil {
		t.Fatalf("expected first TryLock to succeed")
	}

	// Same hash in lowercase must fail while held
	if unlockDup, ok := locker.TryLock("abcdef0123456789"); ok || unlockDup != nil {
		t.Fatalf("expected concurrent TryLock on same hash (different case) to fail")
	}

	// Different hash can be locked independently
	unlock2, ok := locker.TryLock("9999999999999999")
	if !ok || unlock2 == nil {
		t.Fatalf("expected TryLock on different hash to succeed")
	}
	unlock2()

	unlock1()

	// After unlock, hash can be re-acquired
	unlock3, ok := locker.TryLock("abcdef0123456789")
	if !ok || unlock3 == nil {
		t.Fatalf("expected TryLock to succeed after unlock")
	}
	unlock3()
}

func TestLockEpisodesWithin_TimesOutAndReleases(t *testing.T) {
	unlockBusy := LockEpisode(9102)
	if _, ok := LockEpisodesWithin(50*time.Millisecond, 9101, 9102); ok {
		t.Fatalf("expected a busy episode to time out")
	}
	unlockFree, ok := TryLockEpisode(9101)
	if !ok {
		t.Fatalf("expected the free episode to be released after the timeout")
	}
	unlockFree()
	unlockBusy()

	unlock, ok := LockEpisodesWithin(time.Second, 9102, 9101, 9102)
	if !ok {
		t.Fatalf("expected repeated IDs to lock once")
	}
	unlock()
}

// A batch import holds one episode while it waits for the next one.
func TestLockEpisodesWithin_DoesNotDeadlockWithBatchImport(t *testing.T) {
	unlockTrigger := LockEpisode(9202)
	locked := make(chan bool, 1)
	go func() {
		unlock, ok := LockEpisodesWithin(5*time.Second, 9201, 9202)
		if ok {
			unlock()
		}
		locked <- ok
	}()
	time.Sleep(50 * time.Millisecond)

	sibling := make(chan func(), 1)
	go func() { sibling <- LockEpisode(9201) }()
	select {
	case unlock := <-sibling:
		unlock()
	case <-time.After(2 * time.Second):
		t.Fatalf("batch import could not lock the sibling episode")
	}
	unlockTrigger()
	if !<-locked {
		t.Fatalf("expected the group lock after the import finished")
	}
}
