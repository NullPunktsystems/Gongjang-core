//go:build linux && cgo

package gpuvk

import (
	"runtime"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

type readbackCopyPool struct {
	mu      sync.Mutex
	workers int
	workCh  chan struct{}
	doneCh  chan struct{}
	dst     []byte
	src     []byte
}

var (
	globalReadbackCopyOnce sync.Once
	globalReadbackCopy     readbackCopyPool
)

func getReadbackCopyPool() *readbackCopyPool {
	globalReadbackCopyOnce.Do(func() {
		n := min(max(runtime.GOMAXPROCS(0), 1), 6)
		globalReadbackCopy.workers = n
		if n > 1 {
			globalReadbackCopy.workCh = make(chan struct{}, n-1)
			globalReadbackCopy.doneCh = make(chan struct{}, n-1)
			for i := 1; i < n; i++ {
				id := i
				go func() {
					for range globalReadbackCopy.workCh {
						p := &globalReadbackCopy
						chunk := (len(p.src) + p.workers - 1) / p.workers
						s0 := id * chunk
						if s0 < len(p.src) {
							s1 := min(s0+chunk, len(p.src))
							swrast.StreamCopyBytes(p.dst[s0:s1], p.src[s0:s1])
						}
						p.doneCh <- struct{}{}
					}
				}()
			}
		}
	})
	return &globalReadbackCopy
}

func parallelCopyBytes(dst, src []byte) {
	n := len(src)
	if n < 2<<20 {
		copy(dst, src)
		return
	}
	p := getReadbackCopyPool()
	if p.workers <= 1 || !p.mu.TryLock() {
		copy(dst, src)
		return
	}
	p.dst = dst
	p.src = src
	helpers := p.workers - 1
	for i := 0; i < helpers; i++ {
		p.workCh <- struct{}{}
	}
	chunk := (n + p.workers - 1) / p.workers
	swrast.StreamCopyBytes(dst[:min(chunk, n)], src[:min(chunk, n)])
	for i := 0; i < helpers; i++ {
		<-p.doneCh
	}
	p.dst = nil
	p.src = nil
	p.mu.Unlock()
}
