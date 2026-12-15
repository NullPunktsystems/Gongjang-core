package compute

import (
	"runtime"
	"sync"
	"sync/atomic"
)

// ResolveWorkerCount clamps a requested worker count against n items and GOMAXPROCS.
// workers <= 0 defaults to runtime.GOMAXPROCS(0); workers == 1 forces sequential execution.
func ResolveWorkerCount(n, workers int) int {
	if n <= 1 || workers == 1 {
		return 1
	}
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	if workers < 1 {
		return 1
	}
	if workers > n {
		return n
	}
	return workers
}

// RunIndexedParallel executes fn(0..n-1) across a bounded worker pool using
// atomic dynamic work-stealing so uneven workloads stay load-balanced.
// Every worker writes only to its own index-addressed slot.
func RunIndexedParallel(n, workers int, fn func(i int)) {
	if n <= 0 || fn == nil {
		return
	}
	w := ResolveWorkerCount(n, workers)
	if w <= 1 {
		for i := 0; i < n; i++ {
			fn(i)
		}
		return
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(w)
	for g := 0; g < w; g++ {
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1) - 1)
				if i >= n {
					return
				}
				fn(i)
			}
		}()
	}
	wg.Wait()
}
