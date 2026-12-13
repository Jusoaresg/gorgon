package logging

import "sync"

// Entry represents a single structured log record persisted in logs.db and
// streamed to live-tail subscribers.
type Entry struct {
	ID        int64  `db:"id" json:"id"`
	Timestamp int64  `db:"timestamp" json:"timestamp"` // Unix milliseconds (UTC)
	Time      string `db:"-" json:"time"`              // Formatted in app timezone for display
	Level     string `db:"level" json:"level"`
	LevelNum  int    `db:"level_num" json:"level_num"`
	Component string `db:"component" json:"component"`
	Message   string `db:"message" json:"message"`
	Context   string `db:"context" json:"context,omitempty"`
	ShowID    int64  `db:"show_id" json:"show_id,omitempty"`
	EpisodeID int64  `db:"episode_id" json:"episode_id,omitempty"`
	TraceID   string `db:"trace_id" json:"trace_id,omitempty"`
}

// Broadcaster fans out live log entries to connected SSE/WebSocket subscribers
// without ever blocking the logging hot path.
type Broadcaster struct {
	mu     sync.RWMutex
	subs   map[chan Entry]struct{}
	closed bool
}

func NewBroadcaster() *Broadcaster {
	return &Broadcaster{
		subs: make(map[chan Entry]struct{}),
	}
}

// Subscribe registers a new listener channel and returns an unsubscribe func.
// If the broadcaster is already closed, the returned channel is already closed.
func (b *Broadcaster) Subscribe(bufferSize int) (<-chan Entry, func()) {
	if bufferSize <= 0 {
		bufferSize = 128
	}
	ch := make(chan Entry, bufferSize)

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		close(ch)
		return ch, func() {}
	}
	b.subs[ch] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			b.mu.Lock()
			if _, exists := b.subs[ch]; exists {
				delete(b.subs, ch)
				close(ch)
			}
			b.mu.Unlock()
		})
	}
	return ch, unsub
}

// Publish sends an entry to all current subscribers, dropping if a subscriber's
// buffer is full so slow clients never stall logging.
func (b *Broadcaster) Publish(e Entry) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return
	}
	for ch := range b.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

// Close terminates all active subscriber channels so streaming HTTP handlers
// (such as SSE /logs/stream) exit immediately during graceful shutdown.
func (b *Broadcaster) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for ch := range b.subs {
		delete(b.subs, ch)
		close(ch)
	}
}

// SubscriberCount returns the number of active live-tail listeners.
func (b *Broadcaster) SubscriberCount() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subs)
}
