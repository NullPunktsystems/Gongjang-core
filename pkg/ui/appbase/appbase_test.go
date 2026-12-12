package appbase

import (
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestHistoryUndoRedoCoalesceAndDirty(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	type doc struct{ Vals []int }
	cloneDoc := func(d doc) doc {
		return doc{Vals: append([]int(nil), d.Vals...)}
	}

	h := NewHistory(doc{Vals: []int{1}}, "init",
		WithCloneFunc(cloneDoc),
		WithMaxCapacity[doc](4),
		WithCoalesceWindow[doc](500*time.Millisecond),
		WithClock[doc](clock),
	)
	if h.Dirty() || h.CanUndo() || h.CanRedo() {
		t.Fatal("initial history should be clean with no undo/redo")
	}

	// Two rapid slider drags with same coalesceID merge into one undo step.
	h.Push(doc{Vals: []int{1, 2}}, "drag", "slider-1")
	now = now.Add(200 * time.Millisecond)
	h.Push(doc{Vals: []int{1, 3}}, "drag", "slider-1")
	if h.Len() != 2 || !h.Dirty() {
		t.Fatalf("coalesce failed: len=%d dirty=%v", h.Len(), h.Dirty())
	}

	// Push outside coalesce window creates a new step.
	now = now.Add(1 * time.Second)
	h.Push(doc{Vals: []int{1, 3, 4}}, "add", "")
	if h.Len() != 3 {
		t.Fatalf("len = %d, want 3", h.Len())
	}

	got, ok := h.Undo()
	if !ok || len(got.Vals) != 2 || got.Vals[1] != 3 {
		t.Fatalf("Undo returned %+v (ok=%v), want [1 3]", got, ok)
	}
	if !h.CanRedo() || h.RedoLabel() != "add" {
		t.Fatalf("expected CanRedo=true and RedoLabel='add', got %q", h.RedoLabel())
	}

	got, ok = h.Redo()
	if !ok || len(got.Vals) != 3 {
		t.Fatalf("Redo returned %+v (ok=%v)", got, ok)
	}
	h.MarkSaved()
	if h.Dirty() {
		t.Fatal("expected clean after MarkSaved")
	}
}

func TestPreferencesAtomicRoundTripAndCompactLabel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs.json")

	// Missing file loads defaults without error.
	p, err := LoadPreferences(path)
	if err != nil || p.ThemeMode != "dark" {
		t.Fatalf("LoadPreferences missing: p=%+v err=%v", p, err)
	}

	p.ThemeMode = "light"
	p.WorkspaceMode = "cad"
	p.PanelWidths["inspector"] = 320
	p.AddRecent("/a.proj")
	p.AddRecent("/b.proj")
	p.AddRecent("/a.proj") // deduplicated to front

	if err := SavePreferences(path, p); err != nil {
		t.Fatalf("SavePreferences: %v", err)
	}
	loaded, err := LoadPreferences(path)
	if err != nil {
		t.Fatalf("LoadPreferences: %v", err)
	}
	if loaded.ThemeMode != "light" || len(loaded.RecentFiles) != 2 || loaded.RecentFiles[0] != "/a.proj" {
		t.Fatalf("unexpected loaded prefs: %+v", loaded)
	}
	if loaded.PanelWidths["inspector"] != 320 {
		t.Fatalf("panel width mismatch: %v", loaded.PanelWidths)
	}

	if got := CompactLabel("Run Simulation", "Run", 90, 120); got != "Run" {
		t.Fatalf("CompactLabel narrow = %q, want 'Run'", got)
	}
	if got := CompactLabel("Run Simulation", "Run", 140, 120); got != "Run Simulation" {
		t.Fatalf("CompactLabel wide = %q, want 'Run Simulation'", got)
	}
}

func TestToastQueueExpiryAndConcurrency(t *testing.T) {
	q := NewToastQueue(3)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	q.nowFn = func() time.Time { return now }

	id1 := q.Push(ToastInfo, "one", 2*time.Second)
	q.Push(ToastSuccess, "two", 5*time.Second)
	if len(q.Active()) != 2 {
		t.Fatalf("expected 2 active toasts")
	}
	q.Dismiss(id1)
	if len(q.Active()) != 1 {
		t.Fatalf("expected 1 toast after dismiss")
	}
	now = now.Add(6 * time.Second)
	if len(q.Active()) != 0 {
		t.Fatalf("expected 0 toasts after expiry")
	}

	// Concurrent push/read -race check.
	q.nowFn = time.Now
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 25 {
				q.Push(ToastInfo, "msg", time.Second)
				_ = q.Active()
			}
		}()
	}
	wg.Wait()
}
