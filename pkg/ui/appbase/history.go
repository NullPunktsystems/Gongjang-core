// Package appbase provides zero-bloat shared desktop application state:
// generic undo/redo history, atomic JSON preferences, expiring toast queues,
// and responsive compact-label helpers for Nullpunkt Gio applications.
package appbase

import (
	"sync"
	"time"
)

type historyEntry[T any] struct {
	state      T
	label      string
	coalesceID string
	timestamp  time.Time
}

// History is a thread-safe generic undo/redo stack with optional deep-cloning,
// edit coalescing within a configurable window, bounded capacity, and dirty tracking.
type History[T any] struct {
	mu             sync.RWMutex
	entries        []historyEntry[T]
	cursor         int // index of current state (-1 when empty)
	savedRevision  uint64
	revisions      []uint64
	nextRevision   uint64
	maxEntries     int
	coalesceWindow time.Duration
	cloneFn        func(T) T
	nowFn          func() time.Time
}

// HistoryOption customizes a History stack.
type HistoryOption[T any] func(*History[T])

// WithCloneFunc supplies a deep-copy function invoked on Push, Current, Undo, and Redo.
func WithCloneFunc[T any](fn func(T) T) HistoryOption[T] {
	return func(h *History[T]) { h.cloneFn = fn }
}

// WithMaxCapacity sets the maximum retained history depth (default 100).
func WithMaxCapacity[T any](n int) HistoryOption[T] {
	return func(h *History[T]) {
		if n > 0 {
			h.maxEntries = n
		}
	}
}

// WithCoalesceWindow sets the duration within which consecutive pushes sharing
// the same non-empty coalesceID merge into one undo step (default 350ms).
func WithCoalesceWindow[T any](d time.Duration) HistoryOption[T] {
	return func(h *History[T]) {
		if d >= 0 {
			h.coalesceWindow = d
		}
	}
}

// WithClock overrides the time source (useful for deterministic unit tests).
func WithClock[T any](fn func() time.Time) HistoryOption[T] {
	return func(h *History[T]) {
		if fn != nil {
			h.nowFn = fn
		}
	}
}

// NewHistory creates a History initialized with initialState (marked clean).
func NewHistory[T any](initialState T, label string, opts ...HistoryOption[T]) *History[T] {
	h := &History[T]{
		cursor:         0,
		maxEntries:     100,
		coalesceWindow: 350 * time.Millisecond,
		nowFn:          time.Now,
		nextRevision:   1,
		savedRevision:  1,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(h)
		}
	}
	h.entries = []historyEntry[T]{{
		state:     h.clone(initialState),
		label:     label,
		timestamp: h.nowFn(),
	}}
	h.revisions = []uint64{1}
	return h
}

func (h *History[T]) clone(v T) T {
	if h.cloneFn != nil {
		return h.cloneFn(v)
	}
	return v
}

// Push records a new state snapshot, dropping any redo branch after the cursor.
// If coalesceID is non-empty and matches the current entry within coalesceWindow,
// the current entry is updated in place instead of creating a separate undo step.
func (h *History[T]) Push(state T, label, coalesceID string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	now := h.nowFn()
	cp := h.clone(state)

	if h.cursor >= 0 && h.cursor < len(h.entries) && coalesceID != "" {
		cur := &h.entries[h.cursor]
		if cur.coalesceID == coalesceID && h.cursor == len(h.entries)-1 && now.Sub(cur.timestamp) <= h.coalesceWindow {
			cur.state = cp
			if label != "" {
				cur.label = label
			}
			cur.timestamp = now
			h.nextRevision++
			h.revisions[h.cursor] = h.nextRevision
			return
		}
	}

	// Truncate redo tail.
	if h.cursor+1 < len(h.entries) {
		h.entries = h.entries[:h.cursor+1]
		h.revisions = h.revisions[:h.cursor+1]
	}

	h.nextRevision++
	h.entries = append(h.entries, historyEntry[T]{
		state:      cp,
		label:      label,
		coalesceID: coalesceID,
		timestamp:  now,
	})
	h.revisions = append(h.revisions, h.nextRevision)

	if len(h.entries) > h.maxEntries {
		drop := len(h.entries) - h.maxEntries
		h.entries = append([]historyEntry[T](nil), h.entries[drop:]...)
		h.revisions = append([]uint64(nil), h.revisions[drop:]...)
	}
	h.cursor = len(h.entries) - 1
}

// CanUndo reports whether at least one previous state exists.
func (h *History[T]) CanUndo() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.cursor > 0
}

// CanRedo reports whether at least one undone state exists.
func (h *History[T]) CanRedo() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.cursor >= 0 && h.cursor+1 < len(h.entries)
}

// Undo steps back one entry and returns a clone of the restored state.
func (h *History[T]) Undo() (T, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cursor <= 0 {
		var zero T
		return zero, false
	}
	h.cursor--
	return h.clone(h.entries[h.cursor].state), true
}

// Redo steps forward one entry and returns a clone of the restored state.
func (h *History[T]) Redo() (T, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cursor < 0 || h.cursor+1 >= len(h.entries) {
		var zero T
		return zero, false
	}
	h.cursor++
	return h.clone(h.entries[h.cursor].state), true
}

// Current returns a clone of the state at the active cursor.
func (h *History[T]) Current() T {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.cursor < 0 || h.cursor >= len(h.entries) {
		var zero T
		return zero
	}
	return h.clone(h.entries[h.cursor].state)
}

// Label returns the human-readable label of the current entry.
func (h *History[T]) Label() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.cursor < 0 || h.cursor >= len(h.entries) {
		return ""
	}
	return h.entries[h.cursor].label
}

// UndoLabel returns the label that will be undone next, or empty string.
func (h *History[T]) UndoLabel() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.cursor <= 0 {
		return ""
	}
	return h.entries[h.cursor].label
}

// RedoLabel returns the label that will be redone next, or empty string.
func (h *History[T]) RedoLabel() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.cursor < 0 || h.cursor+1 >= len(h.entries) {
		return ""
	}
	return h.entries[h.cursor+1].label
}

// MarkSaved marks the current revision as clean (saved to disk).
func (h *History[T]) MarkSaved() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cursor >= 0 && h.cursor < len(h.revisions) {
		h.savedRevision = h.revisions[h.cursor]
	}
}

// Dirty reports whether the current state differs from the last MarkSaved revision.
func (h *History[T]) Dirty() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.cursor < 0 || h.cursor >= len(h.revisions) {
		return false
	}
	return h.revisions[h.cursor] != h.savedRevision
}

// Len returns the number of snapshots currently stored.
func (h *History[T]) Len() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.entries)
}
