package scene

import (
	"math"
	"sync"
	"sync/atomic"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

const (
	compFNVOffset64A uint64 = 14695981039346656037
	compFNVPrime64A  uint64 = 1099511628211
	compFNVOffset64B uint64 = 0x9e3779b97f4a7c15
	compFNVPrime64B  uint64 = 0xbf58476d1ce4e5b9

	DefaultComponentCacheCap      = 256
	DefaultComponentCacheMaxBytes = 48 << 20 // 48 MiB
	DefaultComponentMaxEntryBytes = 24 << 20 // 24 MiB
)

// CompHash128 is a 128-bit content digest key for cached parametric scene
// components.
type CompHash128 [2]uint64

// CompHasher incrementally computes a collision-resistant 128-bit content hash
// with zero heap allocations and canonical NaN/-0.0 handling.
type CompHasher struct {
	h1 uint64
	h2 uint64
}

// NewCompHasher starts a new 128-bit component hash seeded with tag.
func NewCompHasher(tag uint64) CompHasher {
	h := CompHasher{h1: compFNVOffset64A, h2: compFNVOffset64B}
	h.U64(tag)
	return h
}

// U64 mixes a uint64 into the hash state.
func (h *CompHasher) U64(v uint64) {
	h.h1 ^= v
	h.h1 *= compFNVPrime64A
	h.h2 ^= v + 0x9e3779b97f4a7c15 + (h.h2 << 6) + (h.h2 >> 2)
	h.h2 *= compFNVPrime64B
}

// U32 mixes a uint32 into the hash state.
func (h *CompHasher) U32(v uint32) {
	h.U64(uint64(v))
}

// Bool mixes a boolean into the hash state.
func (h *CompHasher) Bool(b bool) {
	if b {
		h.U64(1)
	} else {
		h.U64(0)
	}
}

// F64 mixes a float64 into the hash state with canonical NaN and -0.0 encoding.
func (h *CompHasher) F64(v float64) {
	if math.IsNaN(v) {
		h.U64(0x7ff8000000000001)
		return
	}
	if v == 0 {
		h.U64(0)
		return
	}
	h.U64(math.Float64bits(v))
}

// Str mixes a length-prefixed string into the hash state.
func (h *CompHasher) Str(s string) {
	h.U64(uint64(len(s)))
	for i := range len(s) {
		h.h1 ^= uint64(s[i])
		h.h1 *= compFNVPrime64A
		h.h2 ^= uint64(s[i]) + uint64(i)*31
		h.h2 *= compFNVPrime64B
	}
}

// Vec3 mixes a 3D vector into the hash state.
func (h *CompHasher) Vec3(v math3d.Vec3) {
	h.F64(v.X)
	h.F64(v.Y)
	h.F64(v.Z)
}

// Sum returns the finalized 128-bit digest.
func (h CompHasher) Sum() CompHash128 {
	return CompHash128{h.h1, h.h2}
}

// ComponentCacheStats summarizes occupancy and hit-rate counters for a
// ComponentCache.
type ComponentCacheStats struct {
	Count      int
	TotalBytes int
	Hits       uint64
	Misses     uint64
	Evictions  uint64
}

// ComponentCache is a concurrency-safe, byte- and entry-bounded FIFO cache
// keyed by CompHash128 for memoizing expensive parametric geometry builds.
type ComponentCache[V any] struct {
	mu            sync.RWMutex
	maxEntries    int
	maxTotalBytes int
	maxEntryBytes int
	sizeFn        func(V) int

	entries    map[CompHash128]V
	entryBytes map[CompHash128]int
	ring       []CompHash128
	ringPos    int
	ringTail   int
	count      int
	totalBytes int
	hits       atomic.Uint64
	misses     atomic.Uint64
	evictions  uint64
}

// NewComponentCache constructs a bounded ComponentCache. Non-positive limits
// fall back to DefaultComponentCacheCap / DefaultComponentCacheMaxBytes /
// DefaultComponentMaxEntryBytes.
func NewComponentCache[V any](maxEntries, maxTotalBytes, maxEntryBytes int, sizeFn func(V) int) *ComponentCache[V] {
	if maxEntries <= 0 {
		maxEntries = DefaultComponentCacheCap
	}
	if maxTotalBytes <= 0 {
		maxTotalBytes = DefaultComponentCacheMaxBytes
	}
	if maxEntryBytes <= 0 {
		maxEntryBytes = DefaultComponentMaxEntryBytes
	}
	if maxEntryBytes > maxTotalBytes {
		maxEntryBytes = maxTotalBytes
	}
	return &ComponentCache[V]{
		maxEntries:    maxEntries,
		maxTotalBytes: maxTotalBytes,
		maxEntryBytes: maxEntryBytes,
		sizeFn:        sizeFn,
		entries:       make(map[CompHash128]V, maxEntries),
		entryBytes:    make(map[CompHash128]int, maxEntries),
		ring:          make([]CompHash128, maxEntries),
	}
}

// Get retrieves the cached value for k if present.
func (c *ComponentCache[V]) Get(k CompHash128) (V, bool) {
	var zero V
	if c == nil {
		return zero, false
	}
	c.mu.RLock()
	v, ok := c.entries[k]
	c.mu.RUnlock()
	if ok {
		c.hits.Add(1)
	} else {
		c.misses.Add(1)
	}
	return v, ok
}

func (c *ComponentCache[V]) evictOldestLocked() {
	if c.count == 0 {
		return
	}
	oldKey := c.ring[c.ringTail]
	c.ringTail = (c.ringTail + 1) % c.maxEntries
	c.count--
	c.evictions++
	if sz, ok := c.entryBytes[oldKey]; ok {
		c.totalBytes -= sz
		delete(c.entryBytes, oldKey)
	}
	delete(c.entries, oldKey)
}

// Put inserts or updates k with v, evicting oldest entries as needed to stay
// within entry and byte budgets. Entries larger than maxEntryBytes are skipped.
func (c *ComponentCache[V]) Put(k CompHash128, v V) {
	if c == nil {
		return
	}
	sz := 0
	if c.sizeFn != nil {
		sz = max(c.sizeFn(v), 0)
	}
	if sz > c.maxEntryBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if oldSz, exists := c.entryBytes[k]; exists {
		c.totalBytes += sz - oldSz
		c.entryBytes[k] = sz
		c.entries[k] = v
		for c.totalBytes > c.maxTotalBytes && c.count > 1 {
			c.evictOldestLocked()
		}
		return
	}
	for (c.count >= c.maxEntries || c.totalBytes+sz > c.maxTotalBytes) && c.count > 0 {
		c.evictOldestLocked()
	}
	c.ring[c.ringPos] = k
	c.ringPos = (c.ringPos + 1) % c.maxEntries
	c.count++
	c.entries[k] = v
	c.entryBytes[k] = sz
	c.totalBytes += sz
}

// Reset clears all cached entries and resets occupancy counters.
func (c *ComponentCache[V]) Reset() {
	if c == nil {
		return
	}
	c.mu.Lock()
	clear(c.entries)
	clear(c.entryBytes)
	c.totalBytes = 0
	c.ringPos = 0
	c.ringTail = 0
	c.count = 0
	c.mu.Unlock()
}

// Stats returns a snapshot of cache occupancy and hit/miss/eviction counters.
func (c *ComponentCache[V]) Stats() ComponentCacheStats {
	if c == nil {
		return ComponentCacheStats{}
	}
	c.mu.RLock()
	st := ComponentCacheStats{
		Count:      c.count,
		TotalBytes: c.totalBytes,
		Hits:       c.hits.Load(),
		Misses:     c.misses.Load(),
		Evictions:  c.evictions,
	}
	c.mu.RUnlock()
	return st
}
