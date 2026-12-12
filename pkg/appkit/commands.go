// Package appkit provides pure-Go (CGO_ENABLED=0, zero Gio imports)
// data-driven application runtime primitives shared across Nullpunkt desktop
// and headless applications: CommandBus, Keymap, context-aware workspace chrome,
// and automatic Discord Rich Presence wiring.
package appkit

import (
	"sort"
	"strings"
	"sync"
)

type commandEntry struct {
	fn      func()
	checked func() bool
}

// CommandBus is a thread-safe registry mapping string command IDs to executable
// handlers and optional boolean state providers (for menu checkmarks and toggles).
// Its zero value is ready to use.
type CommandBus struct {
	mu       sync.RWMutex
	handlers map[string]commandEntry
}

// NewCommandBus creates an initialized CommandBus.
func NewCommandBus() *CommandBus {
	return &CommandBus{
		handlers: make(map[string]commandEntry),
	}
}

// Register binds a command ID to fn. Empty IDs or nil callbacks are ignored.
func (b *CommandBus) Register(id string, fn func()) {
	b.RegisterToggle(id, fn, nil)
}

// RegisterToggle binds a command ID to fn along with an optional checked state
// predicate used for menu checkmarks and toggle buttons.
func (b *CommandBus) RegisterToggle(id string, fn func(), checked func() bool) {
	id = strings.TrimSpace(id)
	if id == "" || fn == nil {
		return
	}
	b.mu.Lock()
	if b.handlers == nil {
		b.handlers = make(map[string]commandEntry)
	}
	b.handlers[id] = commandEntry{
		fn:      fn,
		checked: checked,
	}
	b.mu.Unlock()
}

// Dispatch invokes the handler registered for id outside the bus lock so
// handlers may safely dispatch or register other commands without deadlocking.
// Returns false if no handler is registered for id.
func (b *CommandBus) Dispatch(id string) bool {
	if b == nil {
		return false
	}
	b.mu.RLock()
	entry, ok := b.handlers[strings.TrimSpace(id)]
	b.mu.RUnlock()
	if !ok || entry.fn == nil {
		return false
	}
	entry.fn()
	return true
}

// IsChecked returns the current boolean toggle state for id, or false if id is
// not registered or has no state predicate.
func (b *CommandBus) IsChecked(id string) bool {
	if b == nil {
		return false
	}
	b.mu.RLock()
	entry, ok := b.handlers[strings.TrimSpace(id)]
	b.mu.RUnlock()
	if !ok || entry.checked == nil {
		return false
	}
	return entry.checked()
}

// Has reports whether a handler is registered for id.
func (b *CommandBus) Has(id string) bool {
	if b == nil {
		return false
	}
	b.mu.RLock()
	_, ok := b.handlers[strings.TrimSpace(id)]
	b.mu.RUnlock()
	return ok
}

// ListIDs returns all registered command IDs in sorted order.
func (b *CommandBus) ListIDs() []string {
	if b == nil {
		return []string{}
	}
	b.mu.RLock()
	ids := make([]string, 0, len(b.handlers))
	for id := range b.handlers {
		ids = append(ids, id)
	}
	b.mu.RUnlock()
	sort.Strings(ids)
	return ids
}
