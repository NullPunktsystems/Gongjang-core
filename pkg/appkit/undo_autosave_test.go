package appkit

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestUndoRingBoundedAndConcurrent(t *testing.T) {
	t.Parallel()

	ring := NewUndoRing[int](4)
	for i := 1; i <= 6; i++ {
		ring.Push("step", i)
	}
	// Capacity 4 retains [3, 4, 5, 6] with cursor at 6.
	if ring.UndoDepth() != 3 || ring.RedoDepth() != 0 {
		t.Fatalf("depths: undo=%d redo=%d, want 3/0", ring.UndoDepth(), ring.RedoDepth())
	}
	e, ok := ring.Undo()
	if !ok || e.State != 5 {
		t.Fatalf("Undo = (%+v, %v), want state=5", e, ok)
	}
	e, ok = ring.Redo()
	if !ok || e.State != 6 {
		t.Fatalf("Redo = (%+v, %v), want state=6", e, ok)
	}
	_, _ = ring.Undo()
	ring.Push("branch", 99)
	if ring.CanRedo() {
		t.Fatal("expected redo branch cleared after Push")
	}
	if e, ok := ring.JumpTo(0); !ok || e.State != 3 {
		t.Fatalf("JumpTo(0) = (%+v, %v), want 3", e, ok)
	}

	// Concurrent Push/Undo/Redo under -race.
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				ring.Push("edit", id*100+i)
				_, _ = ring.Undo()
				_, _ = ring.Redo()
				_ = ring.Entries()
			}
		}(g)
	}
	wg.Wait()
}

func TestDebouncedAutosaveCoalesceAndStop(t *testing.T) {
	t.Parallel()

	var count atomic.Int32
	as := NewDebouncedAutosave(15*time.Millisecond, func() error {
		count.Add(1)
		return nil
	})
	as.Start()
	for i := 0; i < 10; i++ {
		as.MarkDirty()
	}
	if err := as.Stop(true); err != nil {
		t.Fatalf("Stop(true): %v", err)
	}
	if count.Load() < 1 {
		t.Fatalf("expected at least 1 flushed save, got %d", count.Load())
	}
	saves, dirty, lastErr := as.Stats()
	if saves < 1 || dirty || lastErr != nil {
		t.Fatalf("unexpected stats: saves=%d dirty=%v err=%v", saves, dirty, lastErr)
	}
}

func TestDebouncedAutosaveSerializesConcurrentFlushes(t *testing.T) {
	t.Parallel()

	var active atomic.Int32
	var maxActive atomic.Int32
	as := NewDebouncedAutosave(5*time.Millisecond, func() error {
		cur := active.Add(1)
		for {
			prev := maxActive.Load()
			if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(2 * time.Millisecond)
		active.Add(-1)
		return nil
	})
	as.Start()
	defer func() { _ = as.Stop(true) }()

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				as.MarkDirty()
				if err := as.FlushNow(); err != nil {
					t.Errorf("FlushNow failed: %v", err)
				}
			}
		}()
	}
	wg.Wait()

	if got := maxActive.Load(); got != 1 {
		t.Fatalf("concurrent saveFn invocations overlapped: maxActive=%d, want 1", got)
	}
}

func BenchmarkUndoRing_PushUndoRedo(b *testing.B) {
	ring := NewUndoRing[int](64)
	ring.Push("init", 0)
	b.ReportAllocs()
	for i := 1; b.Loop(); i++ {
		ring.Push("edit", i)
		_, _ = ring.Undo()
		_, _ = ring.Redo()
	}
}
