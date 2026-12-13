package logging

import (
	"log/slog"
	"strings"
	"sync"
	"time"
)

// LevelTrace is more verbose than slog.LevelDebug (-4) and is intended for
// short-lived diagnostic sessions (e.g., truncated HTTP payloads).
const LevelTrace = slog.Level(-8)

// LevelStatus describes the active runtime log level and any pending auto-revert.
type LevelStatus struct {
	Level            string     `json:"level"`
	ExpiresAt        *time.Time `json:"expires_at,omitempty"`
	RemainingSeconds int        `json:"remaining_seconds"`
}

// ParseLevelStrict converts a level name (case-insensitive) to a slog.Level,
// returning ok=false for empty or unrecognized values.
func ParseLevelStrict(s string) (slog.Level, bool) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "TRACE":
		return LevelTrace, true
	case "DEBUG":
		return slog.LevelDebug, true
	case "INFO":
		return slog.LevelInfo, true
	case "WARN", "WARNING":
		return slog.LevelWarn, true
	case "ERROR":
		return slog.LevelError, true
	default:
		return slog.LevelInfo, false
	}
}

// ParseLevel converts a level name (case-insensitive) to a slog.Level.
// Unknown values default to slog.LevelInfo.
func ParseLevel(s string) slog.Level {
	lvl, _ := ParseLevelStrict(s)
	return lvl
}

// LevelName returns the canonical uppercase label for a slog.Level.
func LevelName(l slog.Level) string {
	switch {
	case l <= LevelTrace:
		return "TRACE"
	case l < slog.LevelInfo:
		return "DEBUG"
	case l < slog.LevelWarn:
		return "INFO"
	case l < slog.LevelError:
		return "WARN"
	default:
		return "ERROR"
	}
}

// LevelController manages a dynamic slog.LevelVar with optional auto-revert
// back to INFO so temporary DEBUG/TRACE sessions cannot be left on indefinitely.
type LevelController struct {
	levelVar  slog.LevelVar
	mu        sync.Mutex
	expiresAt *time.Time
	timer     *time.Timer
	onRevert  func(from slog.Level)
}

// NewLevelController creates a LevelController initialized to initialLevel.
func NewLevelController(initialLevel slog.Level) *LevelController {
	lc := &LevelController{}
	lc.levelVar.Set(initialLevel)
	return lc
}

// LevelVar exposes the underlying slog.LevelVar for slog.HandlerOptions.
func (lc *LevelController) LevelVar() *slog.LevelVar {
	return &lc.levelVar
}

// SetOnRevert registers an optional callback fired when a temporary level expires.
func (lc *LevelController) SetOnRevert(fn func(from slog.Level)) {
	lc.mu.Lock()
	defer lc.mu.Unlock()
	lc.onRevert = fn
}

// Level returns the current slog.Level.
func (lc *LevelController) Level() slog.Level {
	return lc.levelVar.Level()
}

// Set updates the active log level. If ttl > 0 and level < slog.LevelInfo
// (i.e. DEBUG or TRACE), the level will automatically revert to INFO after ttl.
func (lc *LevelController) Set(level slog.Level, ttl time.Duration) {
	lc.mu.Lock()
	defer lc.mu.Unlock()

	if lc.timer != nil {
		lc.timer.Stop()
		lc.timer = nil
	}
	lc.expiresAt = nil
	lc.levelVar.Set(level)

	if ttl > 0 && level < slog.LevelInfo {
		exp := time.Now().Add(ttl)
		lc.expiresAt = &exp
		from := level
		lc.timer = time.AfterFunc(ttl, func() {
			lc.mu.Lock()
			// Only revert if this timer is still the active one.
			if lc.expiresAt == nil || !lc.expiresAt.Equal(exp) {
				lc.mu.Unlock()
				return
			}
			lc.expiresAt = nil
			lc.timer = nil
			lc.levelVar.Set(slog.LevelInfo)
			cb := lc.onRevert
			lc.mu.Unlock()

			if cb != nil {
				cb(from)
			}
		})
	}
}

// Status returns the current level and remaining auto-revert duration (if any).
func (lc *LevelController) Status() LevelStatus {
	lc.mu.Lock()
	defer lc.mu.Unlock()

	st := LevelStatus{
		Level: LevelName(lc.levelVar.Level()),
	}
	if lc.expiresAt != nil {
		exp := *lc.expiresAt
		st.ExpiresAt = &exp
		rem := int(time.Until(exp).Seconds())
		if rem < 0 {
			rem = 0
		}
		st.RemainingSeconds = rem
	}
	return st
}

// Stop cancels any active auto-revert timer.
func (lc *LevelController) Stop() {
	lc.mu.Lock()
	defer lc.mu.Unlock()
	if lc.timer != nil {
		lc.timer.Stop()
		lc.timer = nil
	}
	lc.expiresAt = nil
}
