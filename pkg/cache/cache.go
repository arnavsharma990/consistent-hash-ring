// Package cache implements a thread-safe LRU cache with per-entry TTL and
// hit/miss statistics. It backs each simulated node of the cluster.
package cache

import (
	"container/list"
	"sync"
	"time"
)

// entry is one cached value.
type entry struct {
	key     string
	value   string
	expires time.Time // zero means no expiry
	elem    *list.Element
}

// Stats is a point-in-time view of cache activity.
type Stats struct {
	Hits        uint64  `json:"hits"`
	Misses      uint64  `json:"misses"`
	Sets        uint64  `json:"sets"`
	Deletes     uint64  `json:"deletes"`
	Evictions   uint64  `json:"evictions"`
	Expirations uint64  `json:"expirations"`
	Items       int     `json:"items"`
	Capacity    int     `json:"capacity"`
	HitRate     float64 `json:"hitRate"`
}

// Cache is a bounded LRU cache with TTL support. It is safe for concurrent
// use.
type Cache struct {
	mu       sync.Mutex
	capacity int
	ttl      time.Duration
	ll       *list.List
	items    map[string]*entry
	now      func() time.Time
	stats    Stats
}

// New returns a cache holding at most capacity entries. Entries expire after
// ttl unless a non-positive ttl disables expiry.
func New(capacity int, ttl time.Duration) *Cache {
	if capacity <= 0 {
		capacity = 1
	}
	return &Cache{
		capacity: capacity,
		ttl:      ttl,
		ll:       list.New(),
		items:    make(map[string]*entry, capacity),
		now:      time.Now,
	}
}

// SetClock replaces the clock used for expiry checks. Tests use it to make
// TTL behaviour deterministic; production code should not need it.
func (c *Cache) SetClock(now func() time.Time) {
	c.mu.Lock()
	c.now = now
	c.mu.Unlock()
}

// Get returns the value stored under key. Expired entries count as misses.
func (c *Cache) Get(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	e, ok := c.items[key]
	if !ok {
		c.stats.Misses++
		return "", false
	}
	if c.expired(e) {
		c.removeLocked(e)
		c.stats.Expirations++
		c.stats.Misses++
		return "", false
	}
	c.ll.MoveToFront(e.elem)
	c.stats.Hits++
	return e.value, true
}

// Peek returns the value under key without updating recency or statistics.
func (c *Cache) Peek(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	e, ok := c.items[key]
	if !ok || c.expired(e) {
		return "", false
	}
	return e.value, true
}

// Set stores value under key with the cache's default TTL.
func (c *Cache) Set(key, value string) {
	c.SetWithTTL(key, value, c.ttl)
}

// SetWithTTL stores value under key with an explicit TTL. A non-positive
// ttl stores the entry without expiry.
func (c *Cache) SetWithTTL(key, value string, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	expires := time.Time{}
	if ttl > 0 {
		expires = c.now().Add(ttl)
	}

	if e, ok := c.items[key]; ok {
		e.value = value
		e.expires = expires
		c.ll.MoveToFront(e.elem)
		c.stats.Sets++
		return
	}

	e := &entry{key: key, value: value, expires: expires}
	e.elem = c.ll.PushFront(e)
	c.items[key] = e
	c.stats.Sets++

	for len(c.items) > c.capacity {
		oldest := c.ll.Back()
		if oldest == nil {
			break
		}
		c.removeLocked(oldest.Value.(*entry))
		c.stats.Evictions++
	}
}

// Delete removes key and reports whether it was present.
func (c *Cache) Delete(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	e, ok := c.items[key]
	if !ok {
		return false
	}
	c.removeLocked(e)
	c.stats.Deletes++
	return true
}

// Len returns the number of live entries.
func (c *Cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.expireAllLocked()
	return len(c.items)
}

// Capacity returns the maximum number of entries.
func (c *Cache) Capacity() int { return c.capacity }

// Keys returns the live keys, most recently used first.
func (c *Cache) Keys() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.expireAllLocked()
	out := make([]string, 0, len(c.items))
	for e := c.ll.Front(); e != nil; e = e.Next() {
		out = append(out, e.Value.(*entry).key)
	}
	return out
}

// Purge drops all entries, keeping statistics.
func (c *Cache) Purge() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.ll.Init()
	c.items = make(map[string]*entry, c.capacity)
}

// Stats returns a copy of the cache counters plus current occupancy.
func (c *Cache) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.expireAllLocked()
	s := c.stats
	s.Items = len(c.items)
	s.Capacity = c.capacity
	if total := s.Hits + s.Misses; total > 0 {
		s.HitRate = float64(s.Hits) / float64(total)
	}
	return s
}

// expired reports whether e is past its TTL. Callers hold the lock.
func (c *Cache) expired(e *entry) bool {
	return !e.expires.IsZero() && !c.now().Before(e.expires)
}

// removeLocked unlinks e from both the list and the map. Callers hold the
// lock.
func (c *Cache) removeLocked(e *entry) {
	c.ll.Remove(e.elem)
	delete(c.items, e.key)
}

// expireAllLocked sweeps expired entries. Callers hold the lock.
func (c *Cache) expireAllLocked() {
	for _, e := range c.items {
		if c.expired(e) {
			c.removeLocked(e)
			c.stats.Expirations++
		}
	}
}
