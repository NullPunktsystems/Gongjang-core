package components

import (
	"image"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"
)

// OpCacheKey uniquely identifies a memoized Gio op-list snapshot. Any change
// in content Version, viewport Size, ThemeID, or display Metric triggers a
// fresh build; otherwise CachedOpPanel replays the recorded op.CallOp directly.
type OpCacheKey struct {
	Version uint64
	Size    image.Point
	ThemeID uint32
	Metric  unit.Metric
}

// CachedOpPanel memoizes static or infrequently-changing Gio UI subtrees via
// op.Record / op.CallOp so high-frequency ticks (such as LiveHUDTicker) replay
// unchanged docks and inspectors in nanoseconds without re-shaping text or
// re-running widget layout.
//
// CachedOpPanel is intended for single-goroutine UI frame layout (matching
// Gio's layout.Context ownership model).
type CachedOpPanel struct {
	ops      op.Ops
	call     op.CallOp
	lastKey  OpCacheKey
	lastDims layout.Dimensions
	valid    bool
	hits     uint64
	misses   uint64
}

// Layout returns the cached op-list replay when key matches the previous
// recording; otherwise it invokes build against an internal op.Ops buffer,
// caches the resulting op.CallOp, and replays it into gtx.Ops.
func (c *CachedOpPanel) Layout(
	gtx layout.Context,
	key OpCacheKey,
	build func(layout.Context) layout.Dimensions,
) layout.Dimensions {
	if c == nil || build == nil {
		return layout.Dimensions{}
	}
	if key.Metric == (unit.Metric{}) {
		key.Metric = gtx.Metric
	}
	if key.Size == (image.Point{}) {
		key.Size = gtx.Constraints.Max
	}

	if c.valid && c.lastKey == key {
		c.hits++
		if gtx.Ops != nil {
			c.call.Add(gtx.Ops)
		}
		return c.lastDims
	}

	c.misses++
	c.ops.Reset()
	cgtx := gtx
	cgtx.Ops = &c.ops
	macro := op.Record(&c.ops)
	dims := build(cgtx)
	c.call = macro.Stop()
	c.lastKey = key
	c.lastDims = dims
	c.valid = true

	if gtx.Ops != nil {
		c.call.Add(gtx.Ops)
	}
	return dims
}

// Invalidate drops the cached op-list so the next Layout call rebuilds.
func (c *CachedOpPanel) Invalidate() {
	if c == nil {
		return
	}
	c.valid = false
}

// Valid reports whether a recorded op-list is currently cached.
func (c *CachedOpPanel) Valid() bool {
	return c != nil && c.valid
}

// Stats returns cumulative cache hits and misses.
func (c *CachedOpPanel) Stats() (hits, misses uint64) {
	if c == nil {
		return 0, 0
	}
	return c.hits, c.misses
}
