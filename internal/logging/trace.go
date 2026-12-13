package logging

import (
	"crypto/rand"
	"encoding/hex"
)

// NewTraceID returns a compact, readable correlation identifier (e.g. "rss-a4f8c21b")
// used to group all log entries emitted by a single job or search execution.
func NewTraceID(prefix string) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	id := hex.EncodeToString(b[:])
	if prefix == "" {
		return id
	}
	return prefix + "-" + id
}
