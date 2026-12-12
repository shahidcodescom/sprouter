package cache

import (
	"container/list"
	"sync"
	"sync/atomic"
	"time"
)

// Stats captures point-in-time cache metrics.
type Stats struct {
	Entries    int     `json:"entries"`
	MaxEntries int     `json:"max_entries"`
	UsedBytes  int64   `json:"used_bytes"`
	MaxBytes   int64   `json:"max_bytes"`
	Hits       uint64  `json:"hits"`
	Misses     uint64  `json:"misses"`
	Evictions  uint64  `json:"evictions"`
	HitRate    float64 `json:"hit_rate"`
}

type entry[K comparable, V any] struct {
	key       K
	value     V
	sizeBytes int64
	expiresAt time.Time
}

// LRU is a thread-safe, bounded in-memory LRU cache with per-entry TTL expiration.
// It uses only the Go standard library so the application stays a single binary.
type LRU[K comparable, V any] struct {
	maxEntries int
	maxBytes   int64
	defaultTTL time.Duration

	mu        sync.Mutex
	items     map[K]*list.Element
	order     *list.List
	usedBytes int64

	hits      atomic.Uint64
	misses    atomic.Uint64
	evictions atomic.Uint64
}

// NewLRU constructs a bounded LRU cache. maxEntries <= 0 disables entry-count capping
// (except when maxBytes is also <= 0, in which case maxEntries defaults to 1024).
func NewLRU[K comparable, V any](maxEntries int, maxBytes int64, defaultTTL time.Duration) *LRU[K, V] {
	if maxEntries <= 0 && maxBytes <= 0 {
		maxEntries = 1024
	}
	return &LRU[K, V]{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		defaultTTL: defaultTTL,
		items:      make(map[K]*list.Element),
		order:      list.New(),
	}
}

func (c *LRU[K, V]) Get(key K) (V, bool) {
	var zero V
	if c == nil {
		return zero, false
	}

	now := time.Now()
	c.mu.Lock()
	elem, ok := c.items[key]
	if !ok {
		c.mu.Unlock()
		c.misses.Add(1)
		return zero, false
	}

	ent := elem.Value.(*entry[K, V])
	if !ent.expiresAt.IsZero() && !now.Before(ent.expiresAt) {
		c.removeElement(elem)
		c.evictions.Add(1)
		c.mu.Unlock()
		c.misses.Add(1)
		return zero, false
	}

	c.order.MoveToFront(elem)
	val := ent.value
	c.mu.Unlock()

	c.hits.Add(1)
	return val, true
}

func (c *LRU[K, V]) Set(key K, value V, sizeBytes int64, ttl time.Duration) {
	if c == nil {
		return
	}
	if sizeBytes < 0 {
		sizeBytes = 0
	}
	if c.maxBytes > 0 && sizeBytes > c.maxBytes {
		return
	}
	if ttl <= 0 {
		ttl = c.defaultTTL
	}
	var expiresAt time.Time
	if ttl > 0 {
		expiresAt = time.Now().Add(ttl)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if elem, ok := c.items[key]; ok {
		ent := elem.Value.(*entry[K, V])
		c.usedBytes -= ent.sizeBytes
		ent.value = value
		ent.sizeBytes = sizeBytes
		ent.expiresAt = expiresAt
		c.usedBytes += sizeBytes
		c.order.MoveToFront(elem)
	} else {
		ent := &entry[K, V]{
			key:       key,
			value:     value,
			sizeBytes: sizeBytes,
			expiresAt: expiresAt,
		}
		elem := c.order.PushFront(ent)
		c.items[key] = elem
		c.usedBytes += sizeBytes
	}

	c.evictIfNeeded()
}

func (c *LRU[K, V]) Delete(key K) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if elem, ok := c.items[key]; ok {
		c.removeElement(elem)
	}
	c.mu.Unlock()
}

func (c *LRU[K, V]) DeleteFunc(match func(K) bool) {
	if c == nil || match == nil {
		return
	}
	c.mu.Lock()
	for k, elem := range c.items {
		if match(k) {
			c.removeElement(elem)
		}
	}
	c.mu.Unlock()
}

func (c *LRU[K, V]) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.items = make(map[K]*list.Element)
	c.order.Init()
	c.usedBytes = 0
	c.mu.Unlock()
}

func (c *LRU[K, V]) Stats() Stats {
	if c == nil {
		return Stats{}
	}
	c.mu.Lock()
	entries := len(c.items)
	usedBytes := c.usedBytes
	c.mu.Unlock()

	hits := c.hits.Load()
	misses := c.misses.Load()
	total := hits + misses
	var hitRate float64
	if total > 0 {
		hitRate = float64(hits) * 100.0 / float64(total)
	}
	return Stats{
		Entries:    entries,
		MaxEntries: c.maxEntries,
		UsedBytes:  usedBytes,
		MaxBytes:   c.maxBytes,
		Hits:       hits,
		Misses:     misses,
		Evictions:  c.evictions.Load(),
		HitRate:    hitRate,
	}
}

func (c *LRU[K, V]) evictIfNeeded() {
	for (c.maxEntries > 0 && len(c.items) > c.maxEntries) || (c.maxBytes > 0 && c.usedBytes > c.maxBytes) {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		c.removeElement(oldest)
		c.evictions.Add(1)
	}
}

func (c *LRU[K, V]) removeElement(elem *list.Element) {
	ent := elem.Value.(*entry[K, V])
	delete(c.items, ent.key)
	c.order.Remove(elem)
	c.usedBytes -= ent.sizeBytes
	if c.usedBytes < 0 {
		c.usedBytes = 0
	}
}
