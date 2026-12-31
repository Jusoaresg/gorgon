package service

import (
	"sync"
	"time"
)

const recentResponseTTL = 10 * time.Minute

// recentResponses is shared because a new service is created for each request.
var recentResponses = &responseCache{entries: make(map[string]cachedResponse)}

type cachedResponse struct {
	body    []byte
	expires time.Time
}

// responseCache keeps raw answers, so each caller decodes its own copy.
type responseCache struct {
	mu      sync.Mutex
	entries map[string]cachedResponse
}

func (c *responseCache) get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || time.Now().After(entry.expires) {
		return nil, false
	}
	return entry.body, true
}

func (c *responseCache) put(key string, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for k, entry := range c.entries {
		if now.After(entry.expires) {
			delete(c.entries, k)
		}
	}
	c.entries[key] = cachedResponse{body: body, expires: now.Add(recentResponseTTL)}
}
