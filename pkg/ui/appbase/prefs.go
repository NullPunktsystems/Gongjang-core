package appbase

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

const (
	maxPrefsBytes  = 1 << 20 // 1 MiB
	maxRecentFiles = 20
)

// Preferences stores persisted desktop IDE user settings.
type Preferences struct {
	ThemeMode     string             `json:"theme_mode"`     // "dark" or "light"
	WorkspaceMode string             `json:"workspace_mode"` // app-defined active workspace
	RecentFiles   []string           `json:"recent_files,omitempty"`
	PanelWidths   map[string]float32 `json:"panel_widths,omitempty"`
}

// DefaultPreferences returns clean default desktop preferences.
func DefaultPreferences() Preferences {
	return Preferences{
		ThemeMode:     "dark",
		WorkspaceMode: "default",
		PanelWidths:   make(map[string]float32),
	}
}

// AddRecent prepends path to RecentFiles, deduplicating and capping length.
func (p *Preferences) AddRecent(path string) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return
	}
	out := make([]string, 0, min(len(p.RecentFiles)+1, maxRecentFiles))
	out = append(out, trimmed)
	for _, existing := range p.RecentFiles {
		if existing == trimmed {
			continue
		}
		if len(out) >= maxRecentFiles {
			break
		}
		out = append(out, existing)
	}
	p.RecentFiles = out
}

// LoadPreferences reads JSON preferences from path using safeio bounded reads.
// Missing files return DefaultPreferences() with nil error.
func LoadPreferences(path string) (Preferences, error) {
	prefs := DefaultPreferences()
	data, err := safeio.ReadFileBounded(path, maxPrefsBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return prefs, nil
		}
		return prefs, fmt.Errorf("appbase: load preferences: %w", err)
	}
	if err := json.Unmarshal(data, &prefs); err != nil {
		return DefaultPreferences(), fmt.Errorf("appbase: decode preferences: %w", err)
	}
	if prefs.ThemeMode != "light" && prefs.ThemeMode != "dark" {
		prefs.ThemeMode = "dark"
	}
	if prefs.PanelWidths == nil {
		prefs.PanelWidths = make(map[string]float32)
	}
	return prefs, nil
}

// SavePreferences writes prefs atomically as indented JSON via safeio.WriteFileAtomic.
func SavePreferences(path string, prefs Preferences) error {
	data, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return fmt.Errorf("appbase: encode preferences: %w", err)
	}
	data = append(data, '\n')
	if err := safeio.WriteFileAtomic(path, data, 0o600); err != nil {
		return fmt.Errorf("appbase: save preferences: %w", err)
	}
	return nil
}

// ToastSeverity classifies an ephemeral notification banner.
type ToastSeverity string

const (
	ToastInfo    ToastSeverity = "info"
	ToastSuccess ToastSeverity = "success"
	ToastWarning ToastSeverity = "warning"
	ToastError   ToastSeverity = "error"
)

// Toast is a single expiring notification message.
type Toast struct {
	ID        uint64
	Severity  ToastSeverity
	Message   string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// ToastQueue manages thread-safe expiring status notifications.
type ToastQueue struct {
	mu      sync.Mutex
	items   []Toast
	nextID  uint64
	maxSize int
	nowFn   func() time.Time
}

// NewToastQueue creates a ToastQueue retaining at most maxSize active items (default 5).
func NewToastQueue(maxSize int) *ToastQueue {
	if maxSize <= 0 {
		maxSize = 5
	}
	return &ToastQueue{
		maxSize: maxSize,
		nowFn:   time.Now,
	}
}

// Push appends a new toast expiring after ttl (default 4s) and returns its ID.
func (q *ToastQueue) Push(sev ToastSeverity, msg string, ttl time.Duration) uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	if ttl <= 0 {
		ttl = 4 * time.Second
	}
	now := q.nowFn()
	q.pruneLocked(now)
	q.nextID++
	q.items = append(q.items, Toast{
		ID:        q.nextID,
		Severity:  sev,
		Message:   msg,
		CreatedAt: now,
		ExpiresAt: now.Add(ttl),
	})
	if len(q.items) > q.maxSize {
		q.items = append([]Toast(nil), q.items[len(q.items)-q.maxSize:]...)
	}
	return q.nextID
}

// Active prunes expired notifications and returns a snapshot of active toasts.
func (q *ToastQueue) Active() []Toast {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pruneLocked(q.nowFn())
	out := make([]Toast, len(q.items))
	copy(out, q.items)
	return out
}

// Dismiss removes the toast with id if present.
func (q *ToastQueue) Dismiss(id uint64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range q.items {
		if q.items[i].ID == id {
			q.items = append(q.items[:i], q.items[i+1:]...)
			return
		}
	}
}

func (q *ToastQueue) pruneLocked(now time.Time) {
	kept := q.items[:0]
	for _, it := range q.items {
		if now.Before(it.ExpiresAt) {
			kept = append(kept, it)
		}
	}
	q.items = kept
}

// CompactLabel returns short when availDp is below threshDp (and short is non-empty),
// otherwise full. Prevents toolbar/tab label clipping on narrow panels.
func CompactLabel(full, short string, availDp, threshDp float32) string {
	if short != "" && availDp < threshDp {
		return short
	}
	return full
}
