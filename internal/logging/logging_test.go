package logging

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLevelControllerAutoRevert(t *testing.T) {
	lc := NewLevelController(slog.LevelInfo)
	defer lc.Stop()

	reverted := make(chan slog.Level, 1)
	lc.SetOnRevert(func(from slog.Level) {
		reverted <- from
	})

	lc.Set(slog.LevelDebug, 60*time.Millisecond)
	assert.Equal(t, slog.LevelDebug, lc.Level())
	st := lc.Status()
	assert.Equal(t, "DEBUG", st.Level)
	assert.NotNil(t, st.ExpiresAt)

	select {
	case from := <-reverted:
		assert.Equal(t, slog.LevelDebug, from)
	case <-time.After(1 * time.Second):
		t.Fatal("expected level to auto-revert to INFO")
	}

	assert.Equal(t, slog.LevelInfo, lc.Level())
	assert.Nil(t, lc.Status().ExpiresAt)
}

func TestIngressSanitizationAcrossStdoutStoreAndSSE(t *testing.T) {
	dir := t.TempDir()
	var stdoutBuf bytes.Buffer
	mgr, err := NewManager(ManagerOptions{
		LogsDir:      dir,
		InitialLevel: slog.LevelInfo,
		Stdout:       &stdoutBuf,
		LocationFn:   func() *time.Location { return time.UTC },
	})
	require.NoError(t, err)
	defer mgr.Close()

	ch, unsub := mgr.Broadcaster.Subscribe(8)
	defer unsub()

	mgr.Logger.With("component", "telegram").Info(
		"Failed calling https://api.telegram.org/bot123456:ABC-DEF/sendMessage?apikey=topsecret with Basic dXNlcjpwYXNz",
		slog.String("password", "hunter2"),
		slog.String("authorization", "Bearer tok_xyz"),
	)

	// 1. Live SSE entry is sanitized
	var live Entry
	select {
	case live = <-ch:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("expected live SSE entry")
	}
	for _, secret := range []string{"123456:ABC-DEF", "topsecret", "dXNlcjpwYXNz", "hunter2", "tok_xyz"} {
		assert.NotContains(t, live.Message, secret)
		assert.NotContains(t, live.Context, secret)
		assert.NotContains(t, stdoutBuf.String(), secret)
	}

	// 2. Persisted SQLite entry is sanitized
	res, err := mgr.Store.Query(QueryFilter{PageSize: 10}, time.UTC)
	require.NoError(t, err)
	require.Equal(t, 1, res.TotalEntries)
	for _, secret := range []string{"123456:ABC-DEF", "topsecret", "dXNlcjpwYXNz", "hunter2", "tok_xyz"} {
		assert.NotContains(t, res.Entries[0].Message, secret)
		assert.NotContains(t, res.Entries[0].Context, secret)
	}
}

func TestHandlerWithAttrsAndWithGroupScoping(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(ManagerOptions{
		LogsDir:      dir,
		InitialLevel: slog.LevelInfo,
		Stdout:       io.Discard,
		LocationFn:   func() *time.Location { return time.UTC },
	})
	require.NoError(t, err)
	defer mgr.Close()

	// Attribute "a" added BEFORE WithGroup("g") must remain at root, while "b" nests under "g".
	// Empty-key inline group slog.Group("", ...) must inline its attrs.
	mgr.Logger.With("a", 1).WithGroup("g").Info("scoped msg",
		slog.Int("b", 2),
		slog.Group("", slog.String("inlined", "yes")),
	)

	res, err := mgr.Store.Query(QueryFilter{PageSize: 10}, time.UTC)
	require.NoError(t, err)
	require.Equal(t, 1, res.TotalEntries)

	var ctxMap map[string]any
	require.NoError(t, json.Unmarshal([]byte(res.Entries[0].Context), &ctxMap))
	assert.Equal(t, float64(1), ctxMap["a"], "attr added before WithGroup must stay at root")
	gMap, ok := ctxMap["g"].(map[string]any)
	require.True(t, ok, "group 'g' should be a nested object")
	assert.Equal(t, float64(2), gMap["b"])
	assert.Equal(t, "yes", gMap["inlined"])
	_, hasEmptyKey := gMap[""]
	assert.False(t, hasEmptyKey, "empty-key group must be inlined, not stored under ''")
}

func TestStoreInsertQueryCursorAndTimeFilters(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(StoreOptions{
		LogsDir:       dir,
		FlushInterval: 10 * time.Millisecond,
	})
	require.NoError(t, err)
	defer store.Close()

	base := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 7; i++ {
		store.Enqueue(Entry{
			Timestamp: base.Add(time.Duration(i) * time.Minute).UnixMilli(),
			Level:     "INFO",
			LevelNum:  int(slog.LevelInfo),
			Component: "scheduler",
			Message:   fmt.Sprintf("event-%d", i),
		})
	}
	store.Flush()

	// Cursor pagination: page 1 (3 items)
	p1, err := store.Query(QueryFilter{PageSize: 3}, time.UTC)
	require.NoError(t, err)
	require.Len(t, p1.Entries, 3)
	assert.True(t, p1.HasMore)
	assert.Equal(t, "event-6", p1.Entries[0].Message)
	assert.Equal(t, "event-4", p1.Entries[2].Message)

	// Cursor pagination: next batch using BeforeID
	p2, err := store.Query(QueryFilter{BeforeID: p1.NextBeforeID, PageSize: 3}, time.UTC)
	require.NoError(t, err)
	require.Len(t, p2.Entries, 3)
	assert.True(t, p2.HasMore)
	assert.Equal(t, "event-3", p2.Entries[0].Message)
	assert.Equal(t, "event-1", p2.Entries[2].Message)

	// Final batch
	p3, err := store.Query(QueryFilter{BeforeID: p2.NextBeforeID, PageSize: 3}, time.UTC)
	require.NoError(t, err)
	require.Len(t, p3.Entries, 1)
	assert.False(t, p3.HasMore)
	assert.Equal(t, "event-0", p3.Entries[0].Message)

	// Time window filter (Since + Until)
	since := base.Add(2 * time.Minute)
	until := base.Add(4 * time.Minute)
	tw, err := store.Query(QueryFilter{Since: &since, Until: &until, PageSize: 20}, time.UTC)
	require.NoError(t, err)
	assert.Equal(t, 3, tw.TotalEntries)
}

func TestStoreFTSPunctuationAndRetention(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(ManagerOptions{
		LogsDir:          dir,
		InitialLevel:     slog.LevelDebug,
		MaxRetentionRows: 5,
		Stdout:           io.Discard,
		LocationFn:       func() *time.Location { return time.UTC },
	})
	require.NoError(t, err)
	defer mgr.Close()

	mgr.Logger.With("component", "prowlarr").Error("Indexer timeout: 504/gateway")
	res, err := mgr.Store.Query(QueryFilter{Search: "timeout: 504/gateway"}, time.UTC)
	require.NoError(t, err)
	assert.Equal(t, 1, res.TotalEntries)

	for i := 0; i < 10; i++ {
		mgr.Logger.Info(fmt.Sprintf("msg-%d", i))
	}
	mgr.Store.Flush()
	require.NoError(t, mgr.Store.Prune())

	after, err := mgr.Store.Query(QueryFilter{PageSize: 50}, time.UTC)
	require.NoError(t, err)
	assert.Equal(t, 5, after.TotalEntries)
}

func TestDedupWindowExpirationDistinctShowsAndBoundedSize(t *testing.T) {
	d := newDedupTracker(50 * time.Millisecond)
	t0 := time.Now()

	// 1. Burst within window is suppressed; after window expires, repeated_suppressed is reported.
	k1 := dedupKey{level: slog.LevelWarn, component: "scheduler", message: "down", showID: 1}
	emit, sup := d.allow(k1, t0)
	assert.True(t, emit)
	assert.Equal(t, 0, sup)

	for i := 0; i < 4; i++ {
		emit, _ = d.allow(k1, t0.Add(10*time.Millisecond))
		assert.False(t, emit)
	}

	// 2. Different showID with same message is NOT suppressed.
	k2 := dedupKey{level: slog.LevelWarn, component: "scheduler", message: "down", showID: 2}
	emit, _ = d.allow(k2, t0.Add(10*time.Millisecond))
	assert.True(t, emit)

	// 3. After window expires, next occurrence emits with repeated_suppressed=4.
	emit, sup = d.allow(k1, t0.Add(60*time.Millisecond))
	assert.True(t, emit)
	assert.Equal(t, 4, sup)

	// 4. Hard cap prevents unbounded growth even with > maxDedupKeys unique keys inside window.
	for i := 0; i < maxDedupKeys+100; i++ {
		d.allow(dedupKey{level: slog.LevelError, message: fmt.Sprintf("unique-%d", i)}, t0.Add(65*time.Millisecond))
	}
	assert.LessOrEqual(t, len(d.items), maxDedupKeys)
}

func TestTruncatePreviewUTF8SafeAndSanitizeJSON(t *testing.T) {
	// Multi-byte UTF-8 string ("é" is 2 bytes, "🎬" is 4 bytes)
	raw := "olá🎬mundo"
	for maxB := 1; maxB < len(raw); maxB++ {
		out := TruncatePreview(raw, maxB)
		assert.True(t, utf8.ValidString(out), "truncated output must remain valid UTF-8 for maxB=%d", maxB)
	}

	rawJSON := `{"url":"http://host/api?apikey=abc123&foo=bar","password":"hunter2","nested":{"token":"xyz"}}`
	out := SanitizeJSON(rawJSON)
	assert.NotContains(t, out, "abc123")
	assert.NotContains(t, out, "hunter2")
	assert.NotContains(t, out, "xyz")
	assert.Contains(t, out, "[REDACTED]")
	assert.Contains(t, out, "foo=bar")
}

func TestStoreConcurrentEnqueueQueryClearAndClose(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(StoreOptions{
		LogsDir:       dir,
		FlushInterval: 10 * time.Millisecond,
	})
	require.NoError(t, err)

	var wg sync.WaitGroup
	// Concurrent writers
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				store.Enqueue(Entry{
					Timestamp: time.Now().UTC().UnixMilli(),
					Level:     "INFO",
					LevelNum:  int(slog.LevelInfo),
					Component: "stress",
					Message:   fmt.Sprintf("w%d-%d", id, i),
				})
			}
		}(w)
	}
	// Concurrent readers
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			_, _ = store.Query(QueryFilter{PageSize: 20}, time.UTC)
		}
	}()
	// Concurrent Clear
	wg.Add(1)
	go func() {
		defer wg.Done()
		time.Sleep(15 * time.Millisecond)
		_ = store.Clear()
	}()

	wg.Wait()
	require.NoError(t, store.Close())
}

func TestLegacyLogFilesCleanup(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "gorgon-2026-12-01.log"), []byte("hello"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "gorgon-2026-12-02.log.gz"), []byte("compressed"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "logs.db"), []byte("keepme"), 0644))

	stats := LegacyLogFilesStats(dir)
	assert.Equal(t, 2, stats.Count)
	assert.Equal(t, int64(15), stats.TotalBytes)

	removed, err := CleanupLegacyLogFiles(dir)
	require.NoError(t, err)
	assert.Equal(t, 2, removed.Count)
	assert.Equal(t, 0, LegacyLogFilesStats(dir).Count)

	_, err = os.Stat(filepath.Join(dir, "logs.db"))
	assert.NoError(t, err, "logs.db must never be deleted by legacy cleanup")
}

func TestBroadcasterCloseTerminatesSubscribers(t *testing.T) {
	b := NewBroadcaster()
	ch, unsub := b.Subscribe(8)
	defer unsub()

	assert.Equal(t, 1, b.SubscriberCount())
	b.Publish(Entry{Level: "INFO", Message: "live event"})

	select {
	case got := <-ch:
		assert.Equal(t, "live event", got.Message)
	case <-time.After(500 * time.Millisecond):
		t.Fatal("expected live entry from broadcaster")
	}

	b.Close()
	assert.Equal(t, 0, b.SubscriberCount())
	_, open := <-ch
	assert.False(t, open, "Close() must close active subscriber channels")

	// Subscribing after Close returns a closed channel immediately.
	ch2, unsub2 := b.Subscribe(4)
	defer unsub2()
	_, open2 := <-ch2
	assert.False(t, open2)
}

func TestEmitSystemEventWritesToStdout(t *testing.T) {
	dir := t.TempDir()
	var stdoutBuf bytes.Buffer
	mgr, err := NewManager(ManagerOptions{
		LogsDir:      dir,
		InitialLevel: slog.LevelError,
		Stdout:       &stdoutBuf,
		LocationFn:   func() *time.Location { return time.UTC },
	})
	require.NoError(t, err)
	defer mgr.Close()

	mgr.EmitSystemEvent("Runtime log level updated", slog.String("component", "logging"), slog.String("level", "ERROR"))
	assert.Contains(t, stdoutBuf.String(), "Runtime log level updated")
}

func TestNewTraceID(t *testing.T) {
	a := NewTraceID("rss")
	b := NewTraceID("rss")
	assert.True(t, strings.HasPrefix(a, "rss-"))
	assert.Equal(t, len("rss-")+8, len(a))
	assert.NotEqual(t, a, b)
}
