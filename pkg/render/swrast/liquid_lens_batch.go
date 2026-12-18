package swrast

import (
	"image"
	"image/color"
	"math"
	"sync"
)

// LiquidLensRequest describes one Liquid Glass lens to render as part of a parallel batch.
type LiquidLensRequest struct {
	Dst      *image.RGBA
	Backdrop *image.RGBA
	FullSize image.Point
	Origin   image.Point
	Size     image.Point
	Params   LiquidLensParams
	Clear    bool
}

// RenderLiquidLensesBatch renders all requests in a single work-stealing parallel batch
// (0 allocs when Dst buffers are pre-allocated), splitting large sidebars into row tiles
// and executing small floating pills concurrently across CPU cores with one barrier.
func RenderLiquidLensesBatch(reqs []LiquidLensRequest) {
	n := len(reqs)
	if n == 0 {
		return
	}
	if n == 1 {
		r := &reqs[0]
		r.Dst = RenderLiquidLens(r.Dst, r.Backdrop, r.FullSize, r.Origin, r.Size, r.Params)
		return
	}

	pool := getRowPool()
	if pool.workers > 1 && n <= len(pool.batchTasks) && pool.mu.TryLock() {
		numTasks := 0
		numTiles := 0
		for i := range reqs {
			r := &reqs[i]
			w, h := r.Size.X, r.Size.Y
			if w < 1 || h < 1 {
				r.Dst = nil
				continue
			}
			r.Dst = prepareLiquidLensTask(&pool.batchTasks[numTasks], r.Dst, r.Backdrop, r.FullSize, r.Origin, r.Size, r.Params)
			tIdx := int16(numTasks)
			numTasks++

			// Split tall sheets into ~48-row work-stealing tiles; keep pills as single tiles.
			tileH := h
			if w*h >= 24000 && h >= 96 {
				tileH = 48
			}
			for y := 0; y < h && numTiles < maxLensBatchTiles; y += tileH {
				y1 := min(y+tileH, h)
				if numTiles == maxLensBatchTiles-1 {
					y1 = h
				}
				pool.batchTiles[numTiles] = lensBatchTile{
					taskIdx: tIdx,
					y0:      int32(y),
					y1:      int32(y1),
				}
				numTiles++
			}
		}
		if numTiles > 0 {
			pool.dispatchBatch(numTiles, min(pool.workers-1, max(0, numTiles-1)))
		}
		for i := 0; i < numTasks; i++ {
			pool.batchTasks[i].dpix = nil
			pool.batchTasks[i].bPix = nil
			pool.batchTasks[i].plan = nil
			pool.batchTasks[i].tones = nil
		}
		pool.mu.Unlock()
		return
	}

	for i := range reqs {
		r := &reqs[i]
		r.Dst = RenderLiquidLens(r.Dst, r.Backdrop, r.FullSize, r.Origin, r.Size, r.Params)
	}
}

// GetBatch resolves a batch of Liquid Glass lenses against the LRU cache, rendering all
// cache misses in ONE parallel work-stealing batch (0 B/op on steady-state orbit frames).
// Results are written into reqs[i].Dst.
func (c *LiquidLensCache) GetBatch(backdropVersion uint64, reqs []LiquidLensRequest) {
	n := len(reqs)
	if n == 0 {
		return
	}
	if c == nil || backdropVersion == 0 {
		RenderLiquidLensesBatch(reqs)
		return
	}

	var missSlotIdx [32]int
	var missReqIdx [32]int
	var missReqs [32]LiquidLensRequest
	var missKeys [32]liquidLensCacheKey
	missCount := 0

	c.mu.Lock()
	defer c.mu.Unlock()

	for i := range reqs {
		r := &reqs[i]
		if r.Size.X < 1 || r.Size.Y < 1 {
			r.Dst = nil
			continue
		}
		key := liquidLensCacheKey{
			backdropVersion: backdropVersion,
			origin:          r.Origin,
			size:            r.Size,
			radiusQ:         int32(math.Round(float64(r.Params.Radius) * 4.0)),
			tint:            r.Params.Tint,
			dark:            r.Params.Dark,
			clear:           r.Clear,
		}

		c.clock++
		hit := false
		freeIdx := -1
		sameSizeIdx := -1
		sameSizeOldest := ^uint64(0)
		sameSizeCount := 0
		anyStaleIdx := -1
		anyStaleOldest := ^uint64(0)
		globalIdx := 0
		globalOldest := ^uint64(0)

		for si := range c.slots {
			s := &c.slots[si]
			if !s.valid {
				if freeIdx < 0 {
					freeIdx = si
				}
				continue
			}
			if s.key == key {
				s.stamp = c.clock
				r.Dst = s.img
				hit = true
				break
			}
			if s.stamp < globalOldest {
				globalOldest = s.stamp
				globalIdx = si
			}
			if s.key.size == r.Size {
				sameSizeCount++
				if s.key.backdropVersion != backdropVersion && s.stamp < sameSizeOldest {
					sameSizeOldest = s.stamp
					sameSizeIdx = si
				}
			}
			if s.key.backdropVersion != backdropVersion && s.stamp < anyStaleOldest {
				anyStaleOldest = s.stamp
				anyStaleIdx = si
			}
		}
		if hit {
			continue
		}

		evictIdx := globalIdx
		switch {
		case sameSizeCount >= 2 && sameSizeIdx >= 0:
			evictIdx = sameSizeIdx
		case freeIdx >= 0:
			evictIdx = freeIdx
		case sameSizeIdx >= 0:
			evictIdx = sameSizeIdx
		case anyStaleIdx >= 0:
			evictIdx = anyStaleIdx
		}

		slot := &c.slots[evictIdx]
		// Claim slot immediately so subsequent misses in the same batch don't reuse it.
		slot.key = key
		slot.stamp = c.clock
		slot.valid = true

		if missCount < len(missReqs) {
			missSlotIdx[missCount] = evictIdx
			missReqIdx[missCount] = i
			missKeys[missCount] = key
			mr := *r
			mr.Dst = slot.img
			missReqs[missCount] = mr
			missCount++
		} else {
			slot.img = RenderLiquidLens(slot.img, r.Backdrop, r.FullSize, r.Origin, r.Size, r.Params)
			r.Dst = slot.img
		}
	}

	if missCount > 0 {
		RenderLiquidLensesBatch(missReqs[:missCount])
		for m := 0; m < missCount; m++ {
			img := missReqs[m].Dst
			c.slots[missSlotIdx[m]].img = img
			c.slots[missSlotIdx[m]].key = missKeys[m]
			reqs[missReqIdx[m]].Dst = img
		}
	}
}

const liquidLensCacheSlots = 48

type liquidLensCacheKey struct {
	backdropVersion uint64
	origin          image.Point
	size            image.Point
	radiusQ         int32
	tint            color.NRGBA
	dark            bool
	clear           bool
}

type liquidLensSlot struct {
	valid bool
	key   liquidLensCacheKey
	stamp uint64
	img   *image.RGBA
}

// LiquidLensCache is a thread-safe, bounded 48-slot LRU cache of rendered Liquid Glass lenses.
// Size-affinity eviction reuses matching *image.RGBA buffers across double-buffered orbit frames
// (0 B/op, 0 allocs/op on both idle hits and interactive orbit frames).
type LiquidLensCache struct {
	mu    sync.Mutex
	clock uint64
	slots [liquidLensCacheSlots]liquidLensSlot
}

// Get returns a cached Liquid Glass lens image for the given key or renders and caches a new one.
// When backdropVersion == 0, caching is bypassed.
func (c *LiquidLensCache) Get(backdrop *image.RGBA, backdropVersion uint64, fullSize, origin, size image.Point, p LiquidLensParams, clear bool) *image.RGBA {
	if size.X < 1 || size.Y < 1 {
		return nil
	}
	if c == nil || backdropVersion == 0 {
		return RenderLiquidLens(nil, backdrop, fullSize, origin, size, p)
	}
	key := liquidLensCacheKey{
		backdropVersion: backdropVersion,
		origin:          origin,
		size:            size,
		radiusQ:         int32(math.Round(float64(p.Radius) * 4.0)),
		tint:            p.Tint,
		dark:            p.Dark,
		clear:           clear,
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.clock++
	freeIdx := -1
	sameSizeIdx := -1
	sameSizeOldest := ^uint64(0)
	sameSizeCount := 0
	anyStaleIdx := -1
	anyStaleOldest := ^uint64(0)
	globalIdx := 0
	globalOldest := ^uint64(0)

	for i := range c.slots {
		s := &c.slots[i]
		if !s.valid {
			if freeIdx < 0 {
				freeIdx = i
			}
			continue
		}
		if s.key == key {
			s.stamp = c.clock
			return s.img
		}
		if s.stamp < globalOldest {
			globalOldest = s.stamp
			globalIdx = i
		}
		if s.key.size == size {
			sameSizeCount++
			if s.key.backdropVersion != backdropVersion && s.stamp < sameSizeOldest {
				sameSizeOldest = s.stamp
				sameSizeIdx = i
			}
		}
		if s.key.backdropVersion != backdropVersion && s.stamp < anyStaleOldest {
			anyStaleOldest = s.stamp
			anyStaleIdx = i
		}
	}

	evictIdx := globalIdx
	switch {
	case sameSizeCount >= 2 && sameSizeIdx >= 0:
		evictIdx = sameSizeIdx
	case freeIdx >= 0:
		evictIdx = freeIdx
	case sameSizeIdx >= 0:
		evictIdx = sameSizeIdx
	case anyStaleIdx >= 0:
		evictIdx = anyStaleIdx
	}

	slot := &c.slots[evictIdx]
	slot.img = RenderLiquidLens(slot.img, backdrop, fullSize, origin, size, p)
	slot.key = key
	slot.stamp = c.clock
	slot.valid = true
	return slot.img
}
