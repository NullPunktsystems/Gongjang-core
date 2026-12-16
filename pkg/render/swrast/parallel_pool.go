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
	rowTaskLiquidLens
)

type rowWorkerPool struct {
	mu      sync.Mutex
	workers int
	workCh  chan struct{}
	doneCh  chan struct{}

	kind   rowTaskKind
	totalY int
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
	offset    int

	// Embedded by value so parallel lens dispatch allocates 0 bytes on heap.
	lens liquidLensTask
}

var (
	globalRowPoolOnce sync.Once
	globalRowPool     rowWorkerPool
)

func getRowPool() *rowWorkerPool {
	globalRowPoolOnce.Do(func() {
		// Cap at 6 physical cores to avoid SMT hyperthread contention and stragglers.
		n := min(max(runtime.GOMAXPROCS(0), 1), 6)
		globalRowPool.workers = n
		if n > 1 {
			globalRowPool.workCh = make(chan struct{}, n-1)
			globalRowPool.doneCh = make(chan struct{}, n-1)
			for i := 0; i < n-1; i++ {
				go globalRowPool.workerLoop()
			}
		}
	})
	return &globalRowPool
}

func (p *rowWorkerPool) workerLoop() {
	for range p.workCh {
		p.drainTiles()
		p.doneCh <- struct{}{}
	}
}

// drainTiles dynamically steals 16..32-row tiles until the image is complete,
// eliminating straggler stalls when background tasks contend for CPU cores.
func (p *rowWorkerPool) drainTiles() {
	step := int32(p.tileH)
	limit := int32(p.totalY)
	for {
		y1 := p.nextY.Add(step)
		y0 := y1 - step
		if y0 >= limit {
			return
		}
		if y1 > limit {
			y1 = limit
		}
		p.runChunk(int(y0), int(y1))
	}
}

func (p *rowWorkerPool) dispatch(kind rowTaskKind, totalY, tileH, maxHelpers int) {
	p.kind = kind
	p.totalY = totalY
	p.tileH = max(tileH, 8)
	p.nextY.Store(0)
	helpers := min(p.workers-1, maxHelpers)
	for i := 0; i < helpers; i++ {
		p.workCh <- struct{}{}
	}
	p.drainTiles()
	for i := 0; i < helpers; i++ {
		<-p.doneCh
	}
}

func (p *rowWorkerPool) runChunk(y0, y1 int) {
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
	case rowTaskLiquidLens:
		p.lens.renderRows(y0, y1)
	}
}
