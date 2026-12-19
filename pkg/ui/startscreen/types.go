// Package startscreen provides a domain-agnostic Project Hub and encrypted
// vault lock modal for Gongjang applications.
package startscreen

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/NullPunktsystems/santokki/layout"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// MinPasswordLen is the shortest passphrase accepted for a new encrypted project.
const MinPasswordLen = 8

// Validation errors returned by ValidateNewProject.
var (
	ErrNameRequired     = errors.New("project name is required")
	ErrPasswordShort    = errors.New("passphrase must be at least 8 characters")
	ErrPasswordMismatch = errors.New("passphrases do not match")
)

// TemplateCard describes one starting template offered by the hub.
type TemplateCard struct {
	ID          string
	Title       string
	Description string
	Tag         string
}

// ProjectEntry is one project file discovered by the host application.
type ProjectEntry struct {
	Name      string
	Path      string
	Modified  time.Time
	SizeBytes int64
	Encrypted bool
}

// CreateRequest carries the new-project form fields to the host.
type CreateRequest struct {
	Name       string
	TemplateID string
	Encrypt    bool
	Password   string
}

// Config parameterizes the Project Hub and Vault Lock Modal for a host app.
type Config struct {
	AppName    string
	FileExt    string
	Subtitle   string
	StorageDir string
	Templates  []TemplateCard

	// HeaderRight optionally renders a right-aligned status widget in the top bar
	// (for example, the shared licenseui.StatusPill).
	HeaderRight func(gtx layout.Context, th *theme.Theme) layout.Dimensions
	// AppIcon optionally renders a custom application logo in the top-left of the
	// title bar at sizePx (24dp) instead of the default vertical accent stripe.
	AppIcon func(gtx layout.Context, sizePx int) layout.Dimensions

	// OnOpenLocal opens an unencrypted project directly.
	OnOpenLocal func(ProjectEntry) error
	// OnCreateProject creates a new project from the inspector form.
	OnCreateProject func(CreateRequest) error
	// OnRenameProject renames an existing project to newName.
	OnRenameProject func(entry ProjectEntry, newName string) error
	// OnDeleteProject permanently removes an existing project from disk.
	OnDeleteProject func(entry ProjectEntry) error
	// OnDuplicateProject creates a copy of an existing project on disk.
	OnDuplicateProject func(entry ProjectEntry) error
	// OnRevealProject opens the project's containing directory in the OS file manager.
	OnRevealProject func(entry ProjectEntry) error
	// OnUnlock unlocks an encrypted project with the supplied passphrase.
	OnUnlock func(entry ProjectEntry, password string) error
	// OnLock encrypts or re-keys an open project with the supplied passphrase.
	OnLock func(entry ProjectEntry, password string) error
	// OnRefresh optionally reloads the project list when Refresh is clicked.
	OnRefresh func() []ProjectEntry
	// OnOpenFile optionally opens a file picker from the browser header.
	OnOpenFile func()
	// OnBlankWorkspace optionally opens a blank workspace from the title bar.
	OnBlankWorkspace func() error
	// OnThemeToggle optionally notifies the host after toggling Dark/Light theme.
	OnThemeToggle func(dark bool)
	// OnInvalidate optionally wakes the host Gio window (e.g. w.Invalidate) when
	// asynchronous PBKDF2 vault create/open/lock/unlock operations finish.
	OnInvalidate func()
}

// PasswordStrength scores a candidate passphrase from 0 (empty) to 4.
func PasswordStrength(pw string) (int, string, components.Tone) {
	if pw == "" {
		return 0, "Empty", components.ToneNeutral
	}
	var lower, upper, digit, symbol bool
	for _, r := range pw {
		switch {
		case unicode.IsLower(r):
			lower = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsDigit(r):
			digit = true
		default:
			symbol = true
		}
	}
	classes := 0
	for _, ok := range [...]bool{lower, upper, digit, symbol} {
		if ok {
			classes++
		}
	}
	n := utf8.RuneCountInString(pw)
	score := 1
	if n >= 8 && classes >= 2 {
		score = 2
	}
	if n >= 12 && classes >= 3 {
		score = 3
	}
	if n >= 16 && classes >= 3 {
		score = 4
	}
	switch score {
	case 1:
		return 1, "Weak", components.ToneCritical
	case 2:
		return 2, "Fair", components.ToneCaution
	case 3:
		return 3, "Strong", components.ToneNeutral
	default:
		return 4, "Very strong", components.ToneNeutral
	}
}

// ShortenPath left-truncates p to at most maxRunes runes while preserving
// trailing path segments and UTF-8 validity.
func ShortenPath(p string, maxRunes int) string {
	if maxRunes < 4 {
		maxRunes = 4
	}
	runes := []rune(p)
	if len(runes) <= maxRunes {
		return p
	}
	tail := runes[len(runes)-(maxRunes-1):]
	if i := strings.IndexAny(string(tail), `/\`); i > 0 && i < len(tail)-1 {
		return "…" + string(tail)[i:]
	}
	return "…" + string(tail)
}

// FilterProjects returns entries whose name or path matches query
// (case-insensitive). An empty query returns entries unchanged.
func FilterProjects(entries []ProjectEntry, query string) []ProjectEntry {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return entries
	}
	out := make([]ProjectEntry, 0, len(entries))
	for _, e := range entries {
		if strings.Contains(strings.ToLower(e.Name), q) ||
			strings.Contains(strings.ToLower(e.Path), q) {
			out = append(out, e)
		}
	}
	return out
}

// FilterTemplates returns templates whose title, description, or tag matches
// query (case-insensitive). An empty query returns cards unchanged.
func FilterTemplates(cards []TemplateCard, query string) []TemplateCard {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return cards
	}
	out := make([]TemplateCard, 0, len(cards))
	for _, c := range cards {
		hay := strings.ToLower(c.Title + " " + c.Description + " " + c.Tag)
		if strings.Contains(hay, q) {
			out = append(out, c)
		}
	}
	return out
}

// ValidateNewProject validates the new-project form fields.
func ValidateNewProject(name string, encrypt bool, password, confirm string) error {
	if strings.TrimSpace(name) == "" {
		return ErrNameRequired
	}
	if !encrypt {
		return nil
	}
	if utf8.RuneCountInString(password) < MinPasswordLen {
		return ErrPasswordShort
	}
	if subtle.ConstantTimeCompare([]byte(password), []byte(confirm)) != 1 {
		return ErrPasswordMismatch
	}
	return nil
}

// FormatBytes formats a byte count into a compact human-readable string.
func FormatBytes(n int64) string {
	switch {
	case n < 0:
		return "0 B"
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/float64(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
