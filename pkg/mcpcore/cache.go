package mcpcore

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	"fmt"
	"sync"
	"time"
)

// DefaultCacheCapacity is used when NewCache receives a non-positive capacity.
const DefaultCacheCapacity = 512

// Cache is a concurrency-safe bounded LRU cache with optional per-entry TTL.
type Cache[V any] struct {
	mu       sync.Mutex
	capacity int
	ttl      time.Duration
	now      func() time.Time
	ll       *list.List
	items    map[string]*list.Element
	hits     uint64
	misses   uint64
}

type cacheEntry[V any] struct {
	key     string
	value   V
	expires time.Time
}

// NewCache creates a cache holding at most capacity entries. A non-positive
// ttl disables expiry.
func NewCache[V any](capacity int, ttl time.Duration) *Cache[V] {
	if capacity <= 0 {
		capacity = DefaultCacheCapacity
	}
	return &Cache[V]{
		capacity: capacity,
		ttl:      ttl,
		now:      time.Now,
		ll:       list.New(),
		items:    make(map[string]*list.Element),
	}
}

// Get returns the live value for key and marks it most recently used.
func (c *Cache[V]) Get(key string) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var zero V
	el, ok := c.items[key]
	if !ok {
		c.misses++
		return zero, false
	}
	ent := el.Value.(*cacheEntry[V])
	if c.expired(ent) {
		c.removeElement(el)
		c.misses++
		return zero, false
	}
	c.ll.MoveToFront(el)
	c.hits++
	return ent.value, true
}

// Put stores value under key, evicting the least recently used entry when
// over capacity.
func (c *Cache[V]) Put(key string, value V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var expires time.Time
	if c.ttl > 0 {
		expires = c.now().Add(c.ttl)
	}
	if el, ok := c.items[key]; ok {
		ent := el.Value.(*cacheEntry[V])
		ent.value, ent.expires = value, expires
		c.ll.MoveToFront(el)
		return
	}
	c.items[key] = c.ll.PushFront(&cacheEntry[V]{key: key, value: value, expires: expires})
	for c.ll.Len() > c.capacity {
		c.removeElement(c.ll.Back())
	}
}

// Delete removes key and reports whether it was present.
func (c *Cache[V]) Delete(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if ok {
		c.removeElement(el)
	}
	return ok
}

// Len returns the number of stored entries, including expired ones not yet
// evicted.
func (c *Cache[V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}

// Purge removes every entry.
func (c *Cache[V]) Purge() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	clear(c.items)
}

// Stats returns cumulative hit and miss counts.
func (c *Cache[V]) Stats() (hits, misses uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hits, c.misses
}

func (c *Cache[V]) expired(ent *cacheEntry[V]) bool {
	return !ent.expires.IsZero() && !c.now().Before(ent.expires)
}

func (c *Cache[V]) removeElement(el *list.Element) {
	ent := c.ll.Remove(el).(*cacheEntry[V])
	delete(c.items, ent.key)
}

// CacheKey returns a hex SHA-256 digest of the JSON encoding of parts.
// encoding/json sorts map keys, so equal maps yield equal keys.
func CacheKey(parts ...any) (string, error) {
	raw, err := fastjson.Marshal(parts)
	if err != nil {
		return "", fmt.Errorf("mcpcore: cache key: %w", err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
