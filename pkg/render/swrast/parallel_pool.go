package swrast

import (
	"runtime"
	"sync"
	"sync/atomic"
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
		n := min(max(runtime.GOMAXPROCS(0), 1), 6)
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
	}
}
