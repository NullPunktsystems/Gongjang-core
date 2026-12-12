package mcpcore

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestCacheLRUEviction(t *testing.T) {
	t.Parallel()
	c := NewCache[int](2, 0)
	c.Put("a", 1)
	c.Put("b", 2)
	if v, ok := c.Get("a"); !ok || v != 1 {
		t.Fatalf("Get(a) = %v, %v", v, ok)
	}
	c.Put("c", 3) // evicts b, the least recently used
	if _, ok := c.Get("b"); ok {
		t.Fatal("b not evicted")
	}
	if _, ok := c.Get("a"); !ok {
		t.Fatal("a evicted despite recent use")
	}
	c.Put("a", 10)
	if v, _ := c.Get("a"); v != 10 {
		t.Fatalf("update lost: %d", v)
	}
	if c.Len() != 2 {
		t.Fatalf("Len = %d", c.Len())
	}
	hits, misses := c.Stats()
	if hits != 3 || misses != 1 {
		t.Fatalf("stats = %d/%d", hits, misses)
	}
}

func TestCacheTTL(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	c := NewCache[string](4, time.Minute)
	c.now = func() time.Time { return now }
	c.Put("k", "v")
	now = now.Add(59 * time.Second)
	if _, ok := c.Get("k"); !ok {
		t.Fatal("expired early")
	}
	now = now.Add(time.Second)
	if _, ok := c.Get("k"); ok {
		t.Fatal("not expired at TTL")
	}
	if c.Len() != 0 {
		t.Fatal("expired entry not removed")
	}
}

func TestCacheDeletePurgeDefaults(t *testing.T) {
	t.Parallel()
	c := NewCache[int](0, 0)
	if c.capacity != DefaultCacheCapacity {
		t.Fatalf("capacity = %d", c.capacity)
	}
	c.Put("a", 1)
	c.Put("b", 2)
	if !c.Delete("a") || c.Delete("a") {
		t.Fatal("Delete mismatch")
	}
	c.Purge()
	if c.Len() != 0 {
		t.Fatal("Purge left entries")
	}
	if _, ok := c.Get("b"); ok {
		t.Fatal("purged entry returned")
	}
}

func TestCacheKey(t *testing.T) {
	t.Parallel()
	k1, err := CacheKey("tool", map[string]any{"a": 1, "b": 2})
	if err != nil {
		t.Fatal(err)
	}
	k2, _ := CacheKey("tool", map[string]any{"b": 2, "a": 1})
	k3, _ := CacheKey("tool", map[string]any{"a": 2})
	if k1 != k2 || k1 == k3 || len(k1) != 64 {
		t.Fatalf("keys: %s %s %s", k1, k2, k3)
	}
	if _, err := CacheKey(make(chan int)); err == nil {
		t.Fatal("unencodable key accepted")
	}
}

func TestCacheConcurrent(t *testing.T) {
	t.Parallel()
	c := NewCache[int](16, time.Hour)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 200 {
				k := fmt.Sprintf("k%d", (g*i)%40)
				c.Put(k, i)
				c.Get(k)
				if i%50 == 0 {
					c.Delete(k)
				}
			}
		}()
	}
	wg.Wait()
	if c.Len() > 16 {
		t.Fatalf("capacity exceeded: %d", c.Len())
	}
}
