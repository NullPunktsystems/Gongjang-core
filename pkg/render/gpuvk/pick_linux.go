//go:build linux && cgo

package gpuvk

/*
#include "vk_engine.h"
*/
import "C"

import (
	"math"
	"runtime"
	"unsafe"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
)

type pickCacheKey struct {
	sceneVersion        uint64
	uploadGen           uint64
	width               int
	height              int
	mvpBits             [16]uint32
	sliceEnabled        int32
	slicePlaneBits      [4]uint32
	skipTranslucentPick int32
}

func (r *Renderer) currentPickCacheKeyLocked() pickCacheKey {
	key := pickCacheKey{
		sceneVersion:        r.lastSceneVersion,
		uploadGen:           r.pickUploadGen,
		width:               int(r.lastParams.width),
		height:              int(r.lastParams.height),
		sliceEnabled:        int32(r.lastParams.sliceEnabled),
		skipTranslucentPick: int32(r.lastParams.skipTranslucentPick),
	}
	for i := 0; i < 16; i++ {
		key.mvpBits[i] = math.Float32bits(float32(r.lastParams.mvp[i]))
	}
	for i := 0; i < 4; i++ {
		key.slicePlaneBits[i] = math.Float32bits(float32(r.lastParams.slicePlane[i]))
	}
	return key
}

func (r *Renderer) ensurePickCacheLocked(w, h int) bool {
	if w < 1 || h < 1 || w > 16384 || h > 16384 {
		return false
	}
	key := r.currentPickCacheKeyLocked()
	need := w * h
	if r.pickCacheValid && r.pickCacheKey == key && r.pickCacheW == w && r.pickCacheH == h && len(r.pickCacheBuf) == need {
		return true
	}
	if cap(r.pickCacheBuf) < need {
		r.pickCacheBuf = make([]uint32, need)
	} else {
		r.pickCacheBuf = r.pickCacheBuf[:need]
	}
	var pinner runtime.Pinner
	defer pinner.Unpin()
	pinner.Pin(&r.pickCacheBuf[0])
	rc := C.vk_engine_pick_rect(r.eng, &r.lastParams, 0, 0, C.int(w), C.int(h), (*C.uint32_t)(unsafe.Pointer(&r.pickCacheBuf[0])))
	if rc != 0 {
		r.pickCacheValid = false
		return false
	}
	r.pickSubmissions++
	r.pickCacheKey = key
	r.pickCacheW = w
	r.pickCacheH = h
	r.pickCacheValid = true
	return true
}

func (r *Renderer) pickSubmissionCount() uint64 {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pickSubmissions
}

// PickAt returns (componentID, panelID) at pixel (x, y) for the most recently
// rendered frame, reading from a cached full-frame R32_UINT pick buffer keyed
// by scene version, geometry upload generation, camera MVP, dimensions, and
// pick-affecting flags so static hover/click queries avoid synchronous GPU stalls.
func (r *Renderer) PickAt(x, y int) (uint32, uint32) {
	if r == nil {
		return 0, 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.eng == nil || !r.lastFrameValid {
		return 0, 0
	}
	w := int(r.lastParams.width)
	h := int(r.lastParams.height)
	if w < 1 || h < 1 || x < 0 || y < 0 || x >= w || y >= h {
		return 0, 0
	}
	if !r.ensurePickCacheLocked(w, h) {
		return 0, 0
	}
	return pick.DecodePickID(r.pickCacheBuf[y*w+x])
}

// PickRect returns all encoded pick IDs within [x0..x1, y0..y1] for the most
// recently rendered frame, reusing the cached R32_UINT pick buffer when valid.
func (r *Renderer) PickRect(x0, y0, x1, y1 int) ([]uint32, int, int) {
	if r == nil {
		return nil, 0, 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.eng == nil || !r.lastFrameValid {
		return nil, 0, 0
	}
	w := int(r.lastParams.width)
	h := int(r.lastParams.height)
	if w < 1 || h < 1 {
		return nil, 0, 0
	}
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 >= w {
		x1 = w - 1
	}
	if y1 >= h {
		y1 = h - 1
	}
	rw := x1 - x0 + 1
	rh := y1 - y0 + 1
	if rw <= 0 || rh <= 0 {
		return nil, 0, 0
	}
	if !r.ensurePickCacheLocked(w, h) {
		return nil, 0, 0
	}
	buf := make([]uint32, rw*rh)
	for row := 0; row < rh; row++ {
		srcOff := (y0+row)*w + x0
		copy(buf[row*rw:(row+1)*rw], r.pickCacheBuf[srcOff:srcOff+rw])
	}
	return buf, rw, rh
}
