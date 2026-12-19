package appkit

import (
	"sync"
	"time"
)

// UndoEntry stores one labeled, timestamped snapshot in an UndoRing.
type UndoEntry[T any] struct {
	Seq       uint64
	Label     string
	Timestamp time.Time
	State     T
}

// UndoEntryMeta describes an UndoEntry without copying its state payload.
type UndoEntryMeta struct {
	Seq       uint64
	Label     string
	Timestamp time.Time
	Current   bool
}

// UndoRing is a thread-safe, bounded undo/redo history buffer reusable across
// all Nullpunkt desktop apps (pure Go, zero Gio imports).
// Evicted entries and truncated redo branches are zeroed immediately so large
// state pointers are never retained in backing arrays.
type UndoRing[T any] struct {
	mu      sync.Mutex
	maxSize int
	nextSeq uint64
	entries []UndoEntry[T]
	cursor  int // index of current active state; -1 when empty
}

// NewUndoRing creates an UndoRing capped at maxEntries (defaults to 64 if <= 0).
func NewUndoRing[T any](maxEntries int) *UndoRing[T] {
	if maxEntries <= 0 {
		maxEntries = 64
	}
	return &UndoRing[T]{
		maxSize: maxEntries,
		entries: make([]UndoEntry[T], 0, min(maxEntries, 64)),
		cursor:  -1,
	}
}

// Push records a new state snapshot after the current cursor, truncating any
// redo branch and evicting the oldest entry if the capacity cap is exceeded.
func (u *UndoRing[T]) Push(label string, state T) uint64 {
	u.mu.Lock()
	defer u.mu.Unlock()

	// Clear any truncated redo tail so dropped payloads can be GC'd.
	if u.cursor+1 < len(u.entries) {
		var zero UndoEntry[T]
		for i := u.cursor + 1; i < len(u.entries); i++ {
			u.entries[i] = zero
		}
		u.entries = u.entries[:u.cursor+1]
	}

	u.nextSeq++
	seq := u.nextSeq
	u.entries = append(u.entries, UndoEntry[T]{
		Seq:       seq,
		Label:     label,
		Timestamp: time.Now(),
		State:     state,
	})
	if len(u.entries) > u.maxSize {
		drop := len(u.entries) - u.maxSize
		copy(u.entries, u.entries[drop:])
		var zero UndoEntry[T]
		for i := len(u.entries) - drop; i < len(u.entries); i++ {
			u.entries[i] = zero
		}
		u.entries = u.entries[:u.maxSize]
	}
	u.cursor = len(u.entries) - 1
	return seq
}

// Undo steps back one entry and returns the restored entry.
func (u *UndoRing[T]) Undo() (UndoEntry[T], bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.cursor <= 0 {
		var zero UndoEntry[T]
		return zero, false
	}
	u.cursor--
	return u.entries[u.cursor], true
}

// Redo steps forward one entry and returns the restored entry.
func (u *UndoRing[T]) Redo() (UndoEntry[T], bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.cursor < 0 || u.cursor+1 >= len(u.entries) {
		var zero UndoEntry[T]
		return zero, false
	}
	u.cursor++
	return u.entries[u.cursor], true
}

// JumpTo moves the cursor directly to idx (0 <= idx < len) and returns that entry.
func (u *UndoRing[T]) JumpTo(idx int) (UndoEntry[T], bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if idx < 0 || idx >= len(u.entries) {
		var zero UndoEntry[T]
		return zero, false
	}
	u.cursor = idx
	return u.entries[idx], true
}

// CanUndo reports whether Undo will succeed.
func (u *UndoRing[T]) CanUndo() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.cursor > 0
}

// CanRedo reports whether Redo will succeed.
func (u *UndoRing[T]) CanRedo() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.cursor >= 0 && u.cursor+1 < len(u.entries)
}

// UndoDepth returns the number of available undo steps.
func (u *UndoRing[T]) UndoDepth() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.cursor <= 0 {
		return 0
	}
	return u.cursor
}

// RedoDepth returns the number of available redo steps.
func (u *UndoRing[T]) RedoDepth() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.cursor < 0 || u.cursor+1 >= len(u.entries) {
		return 0
	}
	return len(u.entries) - 1 - u.cursor
}

// Entries returns a metadata snapshot of all retained history entries.
func (u *UndoRing[T]) Entries() []UndoEntryMeta {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make([]UndoEntryMeta, len(u.entries))
	for i, e := range u.entries {
		out[i] = UndoEntryMeta{
			Seq:       e.Seq,
			Label:     e.Label,
			Timestamp: e.Timestamp,
			Current:   i == u.cursor,
		}
	}
	return out
}

// Clear drops all entries and releases references for garbage collection.
func (u *UndoRing[T]) Clear() {
	u.mu.Lock()
	defer u.mu.Unlock()
	var zero UndoEntry[T]
	for i := range u.entries {
		u.entries[i] = zero
	}
	u.entries = u.entries[:0]
	u.cursor = -1
}
