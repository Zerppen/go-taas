package auth

import (
	"sync"
	"time"
)

// quotaFallbackTTL bounds how long the last successfully resolved quota may
// stand in for a failing read. The window is deliberately short: a stale
// limit is safer than an unlimited one during a transient database error, but
// it must not outlive an operator's adjustment for long.
const quotaFallbackTTL = 5 * time.Minute

// quotaFallbackEntry is one last-known hot-path quota tuple.
type quotaFallbackEntry struct {
	limits    hotPathLimits
	expiresAt time.Time
}

// quotaFallbackCache keeps the last good quota per attribution scope in
// process memory. It is a resilience aid, not the source of truth: a miss
// makes the caller fail closed rather than silently read unlimited.
type quotaFallbackCache struct {
	mu      sync.RWMutex
	entries map[string]quotaFallbackEntry
}

func quotaFallbackKey(orgID, projectID, userID string) string {
	return orgID + "\x00" + projectID + "\x00" + userID
}

func (c *quotaFallbackCache) get(key string) (hotPathLimits, bool) {
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok {
		return hotPathLimits{}, false
	}
	if time.Now().After(entry.expiresAt) {
		c.mu.Lock()
		delete(c.entries, key)
		c.mu.Unlock()
		return hotPathLimits{}, false
	}
	return entry.limits, true
}

func (c *quotaFallbackCache) set(key string, limits hotPathLimits) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]quotaFallbackEntry, 64)
	}
	c.entries[key] = quotaFallbackEntry{
		limits:    limits,
		expiresAt: time.Now().Add(quotaFallbackTTL),
	}
}
