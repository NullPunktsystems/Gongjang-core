package scene

import (
	"math"
	"sync"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestCompHasherDeterminismAndCanonicalFloats(t *testing.T) {
	h1 := NewCompHasher(42)
	h1.Str("part_a")
	h1.F64(0.0)
	h1.F64(math.NaN())
	h1.Vec3(math3d.Vec3{X: 1, Y: 2, Z: 3})

	h2 := NewCompHasher(42)
	h2.Str("part_a")
	h2.F64(math.Copysign(0.0, -1.0)) // -0.0 must equal +0.0
	h2.F64(math.NaN())
	h2.Vec3(math3d.Vec3{X: 1, Y: 2, Z: 3})

	if h1.Sum() != h2.Sum() {
		t.Fatalf("canonical float hash mismatch: %v vs %v", h1.Sum(), h2.Sum())
	}
}

func TestComponentCacheEvictionAndConcurrency(t *testing.T) {
	cache := NewComponentCache[[]byte](4, 64, 32, func(b []byte) int { return len(b) })

	// Oversized entry (>32 bytes) must be skipped.
	kBig := NewCompHasher(999).Sum()
	cache.Put(kBig, make([]byte, 40))
	if _, ok := cache.Get(kBig); ok {
		t.Fatal("oversized entry should not be cached")
	}

	// Byte-budget eviction (64 bytes max, 20 bytes each -> keeps at most 3).
	for i := range 5 {
		h := NewCompHasher(uint64(i))
		cache.Put(h.Sum(), make([]byte, 20))
	}
	st := cache.Stats()
	if st.Count > 3 || st.TotalBytes > 64 || st.Evictions == 0 {
		t.Fatalf("unexpected cache stats after eviction: %+v", st)
	}

	// Concurrent Get/Put/Reset under -race.
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 50 {
				k := NewCompHasher(uint64(id*100 + i%6)).Sum()
				cache.Put(k, make([]byte, 12))
				_, _ = cache.Get(k)
			}
		}(g)
	}
	wg.Wait()
	cache.Reset()
	if st := cache.Stats(); st.Count != 0 || st.TotalBytes != 0 {
		t.Fatalf("Reset did not clear cache: %+v", st)
	}
}

func BenchmarkComponentCacheGetHit(b *testing.B) {
	cache := NewComponentCache[[]byte](64, 1<<20, 64<<10, func(v []byte) int { return len(v) })
	k := NewCompHasher(1).Sum()
	cache.Put(k, make([]byte, 1024))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, ok := cache.Get(k); !ok {
			b.Fatal("expected hit")
		}
	}
}
