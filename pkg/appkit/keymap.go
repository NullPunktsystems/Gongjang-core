package appkit

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/schema"
)

// KeyStroke is a normalized keyboard shortcut chord.
type KeyStroke struct {
	Ctrl  bool
	Shift bool
	Alt   bool
	Key   string
}

// Keymap resolves normalized keyboard chords to command IDs.
// Its zero value is ready to use.
type Keymap struct {
	mu       sync.RWMutex
	bindings map[KeyStroke]string
}

// NewKeymap creates an empty Keymap.
func NewKeymap() *Keymap {
	return &Keymap{
		bindings: make(map[KeyStroke]string),
	}
}

// ParseShortcut parses a human-readable shortcut string such as "Ctrl+K",
// "Ctrl+Shift+Z", "Tab", "B", "X", or "Shift+W" into a normalized KeyStroke.
func ParseShortcut(shortcut string) (KeyStroke, error) {
	raw := strings.TrimSpace(shortcut)
	if raw == "" {
		return KeyStroke{}, errors.New("appkit: empty shortcut")
	}

	var ks KeyStroke
	// Handle literal "+" key (e.g., "+" or "Ctrl++" or "Ctrl+Shift++").
	if raw == "+" {
		ks.Key = "+"
		return ks, nil
	}
	literalPlus := strings.HasSuffix(raw, "++")
	if literalPlus {
		raw = strings.TrimSuffix(raw, "++")
		ks.Key = "+"
	}

	parts := strings.Split(raw, "+")
	lastModIdx := len(parts) - 1
	if literalPlus {
		lastModIdx = len(parts)
	}
	for i, p := range parts {
		tok := strings.TrimSpace(p)
		if tok == "" {
			return KeyStroke{}, fmt.Errorf("appkit: malformed shortcut %q", shortcut)
		}
		if i < lastModIdx {
			switch strings.ToLower(tok) {
			case "ctrl", "control", "cmd", "meta", "super":
				ks.Ctrl = true
			case "shift":
				ks.Shift = true
			case "alt", "option":
				ks.Alt = true
			default:
				return KeyStroke{}, fmt.Errorf("appkit: unknown modifier %q in shortcut %q", tok, shortcut)
			}
			continue
		}
		ks.Key = normalizeKeyName(tok)
	}

	if ks.Key == "" {
		return KeyStroke{}, fmt.Errorf("appkit: shortcut %q missing key", shortcut)
	}
	return ks, nil
}

// Bind parses shortcut and maps it to commandID.
func (k *Keymap) Bind(shortcut, commandID string) error {
	commandID = strings.TrimSpace(commandID)
	if commandID == "" {
		return errors.New("appkit: empty command_id for key binding")
	}
	ks, err := ParseShortcut(shortcut)
	if err != nil {
		return err
	}
	k.mu.Lock()
	if k.bindings == nil {
		k.bindings = make(map[KeyStroke]string)
	}
	k.bindings[ks] = commandID
	k.mu.Unlock()
	return nil
}

// BindFromManifest registers all non-empty shortcuts declared in m.Menus,
// m.ToolRail, and m.Commands. Later entries with the same chord override earlier ones.
func (k *Keymap) BindFromManifest(m *schema.AppManifest) {
	if k == nil || m == nil {
		return
	}
	var bindMenuItems func(items []schema.MenuItemDef)
	bindMenuItems = func(items []schema.MenuItemDef) {
		for _, it := range items {
			if it.Divider {
				continue
			}
			if len(it.Submenu) > 0 {
				bindMenuItems(it.Submenu)
				continue
			}
			if it.Shortcut != "" && it.CommandID != "" {
				_ = k.Bind(it.Shortcut, it.CommandID)
			}
		}
	}
	for _, menu := range m.Menus {
		bindMenuItems(menu.Items)
	}
	for _, item := range m.ToolRail {
		if item.Shortcut != "" && item.CommandID != "" {
			_ = k.Bind(item.Shortcut, item.CommandID)
		}
	}
	for _, cmd := range m.Commands {
		if cmd.Shortcut != "" && cmd.ID != "" {
			_ = k.Bind(cmd.Shortcut, cmd.ID)
		}
	}
}

// Resolve looks up the command ID bound to (ctrl, shift, alt, keyName).
func (k *Keymap) Resolve(ctrl, shift, alt bool, keyName string) (string, bool) {
	if k == nil {
		return "", false
	}
	norm := normalizeKeyName(keyName)
	if norm == "" {
		return "", false
	}
	ks := KeyStroke{
		Ctrl:  ctrl,
		Shift: shift,
		Alt:   alt,
		Key:   norm,
	}
	k.mu.RLock()
	cmdID, ok := k.bindings[ks]
	k.mu.RUnlock()
	return cmdID, ok
}

func normalizeKeyName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "esc", "escape":
		return "ESCAPE"
	case "ret", "return", "enter":
		return "ENTER"
	case "tab":
		return "TAB"
	case "space", " ":
		return "SPACE"
	case "del", "delete":
		return "DELETE"
	case "bs", "backspace":
		return "BACKSPACE"
	case "up", "uparrow":
		return "UP"
	case "down", "downarrow":
		return "DOWN"
	case "left", "leftarrow":
		return "LEFT"
	case "right", "rightarrow":
		return "RIGHT"
	default:
		return strings.ToUpper(s)
	}
}
