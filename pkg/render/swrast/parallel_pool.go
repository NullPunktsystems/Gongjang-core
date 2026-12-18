package swrast

import (
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

type rowTaskKind uint8

const (
	rowTaskDownsampleHalf rowTaskKind = iota + 1
	rowTaskDownsampleQuarter
	rowTaskKawase
	rowTaskLightFrostedFused
	rowTaskLightFrostedRects
	rowTaskLiquidLens
	rowTaskLiquidLensBatch
	rowTaskClearBg
	rowTaskRasterTiles
	rowTaskProjectMesh
)

const maxLensBatchTiles = 128

type lensBatchTile struct {
	taskIdx int16
	y0      int32
	y1      int32
}

type rowWorkerPool struct {
	mu      sync.Mutex
	workers int
	workCh  chan int
	doneCh  chan struct{}

	kind   rowTaskKind
	totalY int
	baseY  int
	tileH  int
	nextY  atomic.Int32

	// Blur task state
	srcPix    []byte
	srcStride int
	srcW      int
	srcH      int
	dstPix    []byte
	dstStride int
	dstW      int
	dstH      int
	rx0       int
	rx1       int
	offset    int

	// Per-worker reusable 3-row L1 ring buffers for fused LightFrosted blur (0 allocs/frame).
	ringBufs [][]uint32

	// Embedded by value so parallel lens dispatch allocates 0 bytes on heap.
	lens liquidLensTask

	// Fixed-capacity batch state for multi-lens parallel dispatch (0 allocs/frame).
	batchTasks    [32]liquidLensTask
	batchTiles    [maxLensBatchTiles]lensBatchTile
	batchNumTiles int32

	// Multi-rect fused light-frosted state (0 allocs/frame).
	blurRects    [64]blurRectTile
	blurNumTiles int32

	// Persistent swrast clear & tile-rasterization state (0 allocs/frame).
	clearFB       *Framebuffer
	rastFB        *Framebuffer
	rastTris      []projTri
	rastBins      [][]int
	rastSctx      shadeRenderCtx
	rastNumStrips int32
	rastXEnd      int
	rastDecalHits atomic.Int64

	// Parallel projectMesh state (0 allocs/frame).
	projMesh     *scene.MeshBuffer
	projScene    *scene.Scene
	projFailing  map[uint32]bool
	projLiv      *livery.LiverySpec
	projCompName map[uint32]string
	projVP       camera.Mat4
	projW        int
	projH        int
	projOpts     Options
	projOut      []projTri
	projCounts   [16]int
	projChunks   int
}

type blurRectTile struct {
	rx0, rx1 int32
	y0, y1   int32
}

var (
	globalRowPoolOnce sync.Once
	globalRowPool     rowWorkerPool
)

func getRowPool() *rowWorkerPool {
	globalRowPoolOnce.Do(func() {
		// Cap at 6 physical cores to avoid SMT hyperthread contention and straggler stalls.
		n := min(max(runtime.GOMAXPROCS(0), 1), 12)
		globalRowPool.workers = n
		globalRowPool.ringBufs = make([][]uint32, n)
		if n > 1 {
			globalRowPool.workCh = make(chan int, n-1)
			globalRowPool.doneCh = make(chan struct{}, n-1)
			for i := 1; i < n; i++ {
				go globalRowPool.workerLoop()
			}
		}
	})
	return &globalRowPool
}

func (p *rowWorkerPool) workerLoop() {
	for workerID := range p.workCh {
		p.drainTiles(workerID)
		p.doneCh <- struct{}{}
	}
}

func (p *rowWorkerPool) ensureRing(workerID, rowLen int) []uint32 {
	need := rowLen * 3
	buf := p.ringBufs[workerID]
	if cap(buf) < need {
		buf = make([]uint32, need)
		p.ringBufs[workerID] = buf
	} else {
		buf = buf[:need]
	}
	return buf
}

// drainTiles dynamically steals row tiles (or batch lens tiles) until complete,
// eliminating straggler stalls when background tasks contend for CPU cores.
func (p *rowWorkerPool) drainTiles(workerID int) {
	if p.kind == rowTaskLiquidLensBatch {
		limit := p.batchNumTiles
		for {
			idx := p.nextY.Add(1) - 1
			if idx >= limit {
				return
			}
			tl := p.batchTiles[idx]
			p.batchTasks[tl.taskIdx].renderRows(int(tl.y0), int(tl.y1))
		}
	}
	if p.kind == rowTaskLightFrostedRects {
		limit := p.blurNumTiles
		ring := p.ensureRing(workerID, p.dstW)
		for {
			idx := p.nextY.Add(1) - 1
			if idx >= limit {
				return
			}
			tl := p.blurRects[idx]
			lightFrostedFusedRows(p.srcPix, p.srcStride, p.srcW, p.srcH, p.dstPix, p.dstStride, p.dstW, p.dstH, int(tl.rx0), int(tl.rx1), int(tl.y0), int(tl.y1), ring)
		}
	}
	if p.kind == rowTaskProjectMesh {
		nChunks := p.projChunks
		nTris := p.projMesh.TriangleCount()
		start := workerID * nTris / nChunks
		end := (workerID + 1) * nTris / nChunks
		if start < end {
			chunkOut := projectMeshRange(
				p.projOut[start:start:end],
				p.projMesh,
				p.projScene,
				p.projFailing,
				p.projLiv,
				p.projCompName,
				p.projVP,
				p.projW,
				p.projH,
				p.projOpts,
				start,
				end,
			)
			p.projCounts[workerID] = len(chunkOut)
		} else {
			p.projCounts[workerID] = 0
		}
		return
	}
	if p.kind == rowTaskRasterTiles {
		limit := p.rastNumStrips
		fb := p.rastFB
		tris := p.rastTris
		bins := p.rastBins
		sctx := p.rastSctx
		xEnd := p.rastXEnd
		const stripH = 16
		var localHits int64
		for {
			s := int(p.nextY.Add(1) - 1)
			if int32(s) >= limit {
				break
			}
			list := bins[s]
			if len(list) == 0 {
				continue
			}
			yStart := s * stripH
			yEnd := min(fb.Height-1, yStart+stripH-1)
			for _, ti := range list {
				localHits += rasterTriInTile(fb, &tris[ti], 0, yStart, xEnd, yEnd, sctx)
			}
		}
		if localHits > 0 {
			p.rastDecalHits.Add(localHits)
		}
		return
	}
	step := int32(p.tileH)
	limit := int32(p.totalY)
	baseY := p.baseY
	for {
		y1 := p.nextY.Add(step)
		y0 := y1 - step
		if y0 >= limit {
			return
		}
		if y1 > limit {
			y1 = limit
		}
		p.runChunk(workerID, baseY+int(y0), baseY+int(y1))
	}
}

func (p *rowWorkerPool) dispatch(kind rowTaskKind, totalY, tileH, maxHelpers int) {
	p.dispatchOffset(kind, 0, totalY, tileH, maxHelpers)
}

func (p *rowWorkerPool) dispatchOffset(kind rowTaskKind, baseY, totalY, tileH, maxHelpers int) {
	p.kind = kind
	p.baseY = baseY
	p.totalY = totalY
	p.tileH = max(tileH, 8)
	p.nextY.Store(0)
	helpers := min(p.workers-1, maxHelpers)
	for i := 0; i < helpers; i++ {
		p.workCh <- i + 1
	}
	p.drainTiles(0)
	for i := 0; i < helpers; i++ {
		<-p.doneCh
	}
}

func (p *rowWorkerPool) dispatchBatch(numTiles, maxHelpers int) {
	p.kind = rowTaskLiquidLensBatch
	p.batchNumTiles = int32(numTiles)
	p.nextY.Store(0)
	helpers := min(p.workers-1, maxHelpers)
	for i := 0; i < helpers; i++ {
		p.workCh <- i + 1
	}
	p.drainTiles(0)
	for i := 0; i < helpers; i++ {
		<-p.doneCh
	}
}

func (p *rowWorkerPool) dispatchBlurRectTiles(numTiles, maxHelpers int) {
	p.kind = rowTaskLightFrostedRects
	p.blurNumTiles = int32(numTiles)
	p.nextY.Store(0)
	helpers := min(p.workers-1, maxHelpers)
	for i := 0; i < helpers; i++ {
		p.workCh <- i + 1
	}
	p.drainTiles(0)
	for i := 0; i < helpers; i++ {
		<-p.doneCh
	}
}

func (p *rowWorkerPool) dispatchProjectMesh(nChunks int) {
	p.kind = rowTaskProjectMesh
	p.projChunks = nChunks
	helpers := nChunks - 1
	for i := 0; i < helpers; i++ {
		p.workCh <- i + 1
	}
	p.drainTiles(0)
	for i := 0; i < helpers; i++ {
		<-p.doneCh
	}
}

func (p *rowWorkerPool) dispatchRasterTiles(numStrips, maxHelpers int) int64 {
	p.kind = rowTaskRasterTiles
	p.rastNumStrips = int32(numStrips)
	p.nextY.Store(0)
	p.rastDecalHits.Store(0)
	helpers := min(p.workers-1, maxHelpers)
	for i := 0; i < helpers; i++ {
		p.workCh <- i + 1
	}
	p.drainTiles(0)
	for i := 0; i < helpers; i++ {
		<-p.doneCh
	}
	return p.rastDecalHits.Load()
}

func (p *rowWorkerPool) runChunk(workerID, y0, y1 int) {
	if y0 >= y1 {
		return
	}
	switch p.kind {
	case rowTaskDownsampleHalf:
		downsampleHalfRows(p.srcPix, p.srcStride, p.srcW, p.srcH, p.dstPix, p.dstStride, p.dstW, y0, y1)
	case rowTaskDownsampleQuarter:
		downsampleQuarterRows(p.srcPix, p.srcStride, p.srcW, p.srcH, p.dstPix, p.dstStride, p.dstW, y0, y1)
	case rowTaskKawase:
		kawasePassRows(p.srcPix, p.srcStride, p.dstPix, p.dstStride, p.srcW, p.srcH, p.offset, y0, y1)
	case rowTaskLightFrostedFused:
		ring := p.ensureRing(workerID, p.dstW)
		lightFrostedFusedRows(p.srcPix, p.srcStride, p.srcW, p.srcH, p.dstPix, p.dstStride, p.dstW, p.dstH, p.rx0, p.rx1, y0, y1, ring)
	case rowTaskLiquidLens:
		p.lens.renderRows(y0, y1)
	case rowTaskClearBg:
		clearBackgroundRows(p.clearFB, y0, y1)
	}
}
