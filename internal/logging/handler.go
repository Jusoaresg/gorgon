package logging

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"
)

const (
	defaultDedupWindow = 2 * time.Minute
	maxDedupKeys       = 256
)

type dedupKey struct {
	level     slog.Level
	component string
	message   string
	showID    int64
	episodeID int64
	errText   string
}

type dedupState struct {
	firstSeen  time.Time
	lastSeen   time.Time
	suppressed int
}

type dedupTracker struct {
	mu     sync.Mutex
	window time.Duration
	items  map[dedupKey]*dedupState
}

func newDedupTracker(window time.Duration) *dedupTracker {
	if window <= 0 {
		window = defaultDedupWindow
	}
	return &dedupTracker{
		window: window,
		items:  make(map[dedupKey]*dedupState),
	}
}

// allow decides whether a WARN/ERROR entry should be emitted now.
// Returns (emitNow, previouslySuppressedCount).
func (d *dedupTracker) allow(key dedupKey, now time.Time) (bool, int) {
	if key.level < slog.LevelWarn {
		return true, 0
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if st, exists := d.items[key]; exists {
		if now.Sub(st.firstSeen) >= d.window {
			suppressed := st.suppressed
			st.firstSeen = now
			st.lastSeen = now
			st.suppressed = 0
			return true, suppressed
		}
		st.lastSeen = now
		st.suppressed++
		return false, 0
	}

	// Evict expired entries first, then oldest entry if still at hard cap.
	if len(d.items) >= maxDedupKeys {
		for k, st := range d.items {
			if now.Sub(st.lastSeen) >= d.window {
				delete(d.items, k)
			}
		}
	}
	for len(d.items) >= maxDedupKeys {
		var oldestKey dedupKey
		var oldestTime time.Time
		first := true
		for k, st := range d.items {
			if first || st.lastSeen.Before(oldestTime) {
				oldestKey = k
				oldestTime = st.lastSeen
				first = false
			}
		}
		delete(d.items, oldestKey)
	}

	d.items[key] = &dedupState{firstSeen: now, lastSeen: now}
	return true, 0
}

type scopedAttr struct {
	groups []string
	attr   slog.Attr
}

// Handler is a slog.Handler that:
//   - respects a dynamic LevelController (LevelVar),
//   - sanitizes sensitive credentials on ingress before stdout/store/SSE,
//   - preserves slog WithAttrs + WithGroup scoping semantics,
//   - deduplicates rapid identical WARN/ERROR bursts with bounded memory,
//   - fans out records to stdout, the SQLite Store, and the live Broadcaster.
type Handler struct {
	level        *LevelController
	stdout       slog.Handler
	stdoutBypass slog.Handler
	store        *Store
	broadcaster  *Broadcaster
	dedup        *dedupTracker
	locationFn   func() *time.Location

	groups []string
	attrs  []scopedAttr
}

// NewHandler constructs the root slog.Handler for Gorgon.
func NewHandler(
	level *LevelController,
	stdout io.Writer,
	store *Store,
	broadcaster *Broadcaster,
	locationFn func() *time.Location,
) *Handler {
	replaceLevel := func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.LevelKey {
			if lvl, ok := a.Value.Any().(slog.Level); ok {
				return slog.String(slog.LevelKey, LevelName(lvl))
			}
		}
		return a
	}

	var stdoutHandler slog.Handler
	var stdoutBypass slog.Handler
	if stdout != nil {
		stdoutHandler = slog.NewJSONHandler(stdout, &slog.HandlerOptions{
			Level:       level.LevelVar(),
			ReplaceAttr: replaceLevel,
		})
		stdoutBypass = slog.NewJSONHandler(stdout, &slog.HandlerOptions{
			Level:       LevelTrace,
			ReplaceAttr: replaceLevel,
		})
	}

	return &Handler{
		level:        level,
		stdout:       stdoutHandler,
		stdoutBypass: stdoutBypass,
		store:        store,
		broadcaster:  broadcaster,
		dedup:        newDedupTracker(defaultDedupWindow),
		locationFn:   locationFn,
	}
}

func (h *Handler) Enabled(_ context.Context, l slog.Level) bool {
	return l >= h.level.Level()
}

func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	return h.EmitRecord(ctx, r, false)
}

// EmitRecord sanitizes and emits a slog.Record to stdout, Store, and Broadcaster.
// When bypassLevel is true, level filtering and deduplication are skipped (used
// for system audit events such as runtime log-level changes).
func (h *Handler) EmitRecord(ctx context.Context, r slog.Record, bypassLevel bool) error {
	if !bypassLevel && !h.Enabled(ctx, r.Level) {
		return nil
	}

	now := r.Time
	if now.IsZero() {
		now = time.Now()
	}

	cleanMsg := SanitizeString(r.Message)
	attrsMap := make(map[string]any)
	var component string
	var showID int64
	var episodeID int64
	var traceID string
	var errText string

	if len(h.groups) > 0 {
		component = h.groups[0]
	}

	collectAttr := func(groups []string, a slog.Attr) {
		a = SanitizeAttr(a)
		if a.Equal(slog.Attr{}) {
			return
		}
		extractMeta(a, &component, &showID, &episodeID, &traceID, &errText)
		insertAttr(attrsMap, groups, a)
	}

	for _, sa := range h.attrs {
		collectAttr(sa.groups, sa.attr)
	}

	sanitizedRec := slog.NewRecord(now, r.Level, cleanMsg, r.PC)
	r.Attrs(func(a slog.Attr) bool {
		clean := SanitizeAttr(a)
		if !clean.Equal(slog.Attr{}) {
			extractMeta(clean, &component, &showID, &episodeID, &traceID, &errText)
			insertAttr(attrsMap, h.groups, clean)
			sanitizedRec.AddAttrs(clean)
		}
		return true
	})

	if !bypassLevel {
		key := dedupKey{
			level:     r.Level,
			component: component,
			message:   cleanMsg,
			showID:    showID,
			episodeID: episodeID,
			errText:   errText,
		}
		emit, suppressed := h.dedup.allow(key, now)
		if !emit {
			return nil
		}
		if suppressed > 0 {
			attrsMap["repeated_suppressed"] = suppressed
			sanitizedRec.AddAttrs(slog.Int("repeated_suppressed", suppressed))
		}
	}

	if bypassLevel {
		if h.stdoutBypass != nil {
			_ = h.stdoutBypass.Handle(ctx, sanitizedRec)
		}
	} else if h.stdout != nil {
		_ = h.stdout.Handle(ctx, sanitizedRec)
	}

	var contextJSON string
	if len(attrsMap) > 0 {
		if b, err := json.Marshal(attrsMap); err == nil {
			contextJSON = string(b)
		}
	}

	loc := time.Local
	if h.locationFn != nil {
		if l := h.locationFn(); l != nil {
			loc = l
		}
	}

	entry := Entry{
		Timestamp: now.UTC().UnixMilli(),
		Time:      now.In(loc).Format("2006-01-02 15:04:05"),
		Level:     LevelName(r.Level),
		LevelNum:  int(r.Level),
		Component: component,
		Message:   cleanMsg,
		Context:   contextJSON,
		ShowID:    showID,
		EpisodeID: episodeID,
		TraceID:   traceID,
	}

	if h.store != nil {
		h.store.Enqueue(entry)
	}
	if h.broadcaster != nil {
		h.broadcaster.Publish(entry)
	}
	return nil
}

func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	clone := h.clone()
	curGroups := make([]string, len(clone.groups))
	copy(curGroups, clone.groups)

	cleanAttrs := make([]slog.Attr, 0, len(attrs))
	for _, a := range attrs {
		ca := SanitizeAttr(a)
		if ca.Equal(slog.Attr{}) {
			continue
		}
		cleanAttrs = append(cleanAttrs, ca)
		clone.attrs = append(clone.attrs, scopedAttr{
			groups: curGroups,
			attr:   ca,
		})
	}

	if clone.stdout != nil && len(cleanAttrs) > 0 {
		clone.stdout = clone.stdout.WithAttrs(cleanAttrs)
	}
	if clone.stdoutBypass != nil && len(cleanAttrs) > 0 {
		clone.stdoutBypass = clone.stdoutBypass.WithAttrs(cleanAttrs)
	}
	return clone
}

func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	clone := h.clone()
	clone.groups = append(clone.groups, name)
	if clone.stdout != nil {
		clone.stdout = clone.stdout.WithGroup(name)
	}
	if clone.stdoutBypass != nil {
		clone.stdoutBypass = clone.stdoutBypass.WithGroup(name)
	}
	return clone
}

func (h *Handler) clone() *Handler {
	groups := make([]string, len(h.groups))
	copy(groups, h.groups)
	attrs := make([]scopedAttr, len(h.attrs))
	copy(attrs, h.attrs)
	return &Handler{
		level:        h.level,
		stdout:       h.stdout,
		stdoutBypass: h.stdoutBypass,
		store:        h.store,
		broadcaster:  h.broadcaster,
		dedup:        h.dedup,
		locationFn:   h.locationFn,
		groups:       groups,
		attrs:        attrs,
	}
}

func extractMeta(a slog.Attr, component *string, showID, episodeID *int64, traceID, errText *string) {
	if a.Value.Kind() == slog.KindGroup {
		for _, sub := range a.Value.Group() {
			extractMeta(sub, component, showID, episodeID, traceID, errText)
		}
		return
	}
	key := strings.ToLower(a.Key)
	switch key {
	case "component", "module":
		if s := attrString(a.Value); s != "" {
			*component = s
		}
	case "show_id", "showid":
		if id, ok := attrInt64(a.Value); ok && id > 0 {
			*showID = id
		}
	case "episode_id", "episodeid":
		if id, ok := attrInt64(a.Value); ok && id > 0 {
			*episodeID = id
		}
	case "trace_id", "job_id":
		if s := attrString(a.Value); s != "" {
			*traceID = s
		}
	case "error", "err":
		if s := attrString(a.Value); s != "" {
			*errText = s
		}
	}
}

func insertAttr(dst map[string]any, groups []string, a slog.Attr) {
	target := dst
	for _, g := range groups {
		next, ok := target[g].(map[string]any)
		if !ok {
			next = make(map[string]any)
			target[g] = next
		}
		target = next
	}
	// Per slog.Handler contract, an empty-key group inlines its attributes.
	if a.Value.Kind() == slog.KindGroup && a.Key == "" {
		for _, sub := range a.Value.Group() {
			insertAttr(target, nil, sub)
		}
		return
	}
	if a.Key == "" {
		return
	}
	target[a.Key] = attrToAny(a.Value)
}

func attrToAny(v slog.Value) any {
	v = v.Resolve()
	switch v.Kind() {
	case slog.KindGroup:
		m := make(map[string]any)
		for _, sub := range v.Group() {
			insertAttr(m, nil, sub)
		}
		return m
	case slog.KindTime:
		return v.Time().Format(time.RFC3339)
	case slog.KindDuration:
		return v.Duration().String()
	case slog.KindInt64:
		return v.Int64()
	case slog.KindUint64:
		return v.Uint64()
	case slog.KindFloat64:
		return v.Float64()
	case slog.KindBool:
		return v.Bool()
	case slog.KindString:
		return v.String()
	default:
		if err, ok := v.Any().(error); ok {
			return SanitizeString(err.Error())
		}
		return SanitizeString(fmt.Sprint(v.Any()))
	}
}

func attrString(v slog.Value) string {
	v = v.Resolve()
	if v.Kind() == slog.KindString {
		return v.String()
	}
	return fmt.Sprint(v.Any())
}

func attrInt64(v slog.Value) (int64, bool) {
	v = v.Resolve()
	switch v.Kind() {
	case slog.KindInt64:
		return v.Int64(), true
	case slog.KindUint64:
		return int64(v.Uint64()), true
	default:
		return 0, false
	}
}
