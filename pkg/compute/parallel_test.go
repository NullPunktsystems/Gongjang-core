package compute

import "testing"

func TestRunIndexedParallelDeterminism(t *testing.T) {
	const n = 257
	seq := make([]int, n)
	RunIndexedParallel(n, 1, func(i int) {
		seq[i] = i*i + 3*i + 1
	})

	par := make([]int, n)
	RunIndexedParallel(n, 0, func(i int) {
		par[i] = i*i + 3*i + 1
	})

	for i := 0; i < n; i++ {
		if par[i] != seq[i] {
			t.Fatalf("index %d mismatch: got %d, want %d", i, par[i], seq[i])
		}
	}

	if got := ResolveWorkerCount(0, 4); got != 1 {
		t.Fatalf("ResolveWorkerCount(0, 4) = %d, want 1", got)
	}
	if got := ResolveWorkerCount(3, 8); got != 3 {
		t.Fatalf("ResolveWorkerCount(3, 8) = %d, want 3", got)
	}
}
