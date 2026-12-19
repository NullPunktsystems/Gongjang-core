// Package filedialog provides native OS file pickers across Linux
// (xdg-desktop-portal D-Bus -> zenity -> kdialog -> Gio browser), Windows
// (modal COM IFileOpenDialog/IFileSaveDialog -> comdlg32 -> Gio browser), and
// macOS (AppKit NSOpenPanel/NSSavePanel -> Gio browser).
package filedialog

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf16"
)

// ErrCanceled is returned when the user dismisses the native file dialog.
var ErrCanceled = errors.New("filedialog: selection canceled")

// ErrUnavailable is returned when no native file dialog backend is available.
var ErrUnavailable = errors.New("filedialog: no native file dialog available")

// Mode identifies whether a file dialog is opening an existing file or saving.
type Mode uint8

const (
	ModeOpen Mode = iota
	ModeSave
)

// Request describes a file open/save dialog invocation for fallback browsers.
type Request struct {
	Mode        Mode
	Title       string
	InitialDir  string
	DefaultName string
	FilterLabel string
	Pattern     string
}

// Entry describes one directory or file row displayed by the Gio fallback browser.
type Entry struct {
	Name      string
	Path      string
	IsDir     bool
	SizeBytes int64
}

var (
	fallbackMu     sync.RWMutex
	fallbackPicker func(Request) (string, error)
)

// RegisterFallbackPicker registers an in-app fallback picker (such as
// (*Browser).Pick) used automatically when no OS native file dialog backend
// (zenity/kdialog) is available. Pass nil to clear the fallback.
func RegisterFallbackPicker(fn func(Request) (string, error)) {
	fallbackMu.Lock()
	fallbackPicker = fn
	fallbackMu.Unlock()
}

func invokeFallbackPicker(req Request) (string, error) {
	fallbackMu.RLock()
	fn := fallbackPicker
	fallbackMu.RUnlock()
	if fn == nil {
		return "", ErrUnavailable
	}
	return fn(req)
}

// PickOpenFile opens a native OS file-selection dialog and returns the chosen
// file path. Returns ErrCanceled if dismissed or ErrUnavailable if no supported
// dialog backend is available.
func PickOpenFile(title, filterLabel, pattern string) (string, error) {
	return pickOpenFile(title, filterLabel, pattern)
}

// PickSaveFile opens a native OS save-file dialog and returns the chosen output
// path. defaultName optionally pre-populates the filename field. Returns
// ErrCanceled if dismissed or ErrUnavailable if no supported dialog backend is
// available.
func PickSaveFile(title, defaultName, filterLabel, pattern string) (string, error) {
	return pickSaveFile(title, defaultName, filterLabel, pattern)
}

// commandSpec describes a resolved external dialog command and its arguments.
type commandSpec struct {
	bin  string
	args []string
}

func isAllFilesPattern(pattern string) bool {
	pats := parseFilterPatterns(pattern)
	if len(pats) == 0 {
		return true
	}
	for _, p := range pats {
		if p == "*" || p == "*.*" {
			return true
		}
	}
	return false
}

// MatchesFilter reports whether filename matches any glob token in pattern
// (case-insensitive). An empty pattern or "*"/"*.*" matches every file.
func MatchesFilter(name, pattern string) bool {
	if isAllFilesPattern(pattern) {
		return true
	}
	lowerName := strings.ToLower(strings.TrimSpace(name))
	if lowerName == "" {
		return false
	}
	for _, p := range parseFilterPatterns(pattern) {
		if ok, err := filepath.Match(strings.ToLower(p), lowerName); err == nil && ok {
			return true
		}
	}
	return false
}

// EnforceSaveExtension ensures chosen ends with one of the extensions listed
// in pattern (case-insensitive). If chosen lacks a matching extension, the
// first clean extension from pattern is appended.
func EnforceSaveExtension(chosen, pattern string) string {
	trimmed := strings.TrimSpace(chosen)
	if trimmed == "" {
		return ""
	}
	exts := extractMacExtensions(pattern)
	if len(exts) == 0 {
		return trimmed
	}
	cur := strings.ToLower(strings.TrimPrefix(filepath.Ext(trimmed), "."))
	for _, ext := range exts {
		if cur == ext {
			return trimmed
		}
	}
	return trimmed + "." + exts[0]
}

func formatZenityArgs(title, filterLabel, pattern string) []string {
	t := strings.TrimSpace(title)
	if t == "" {
		t = "Open File"
	}
	args := []string{"--file-selection", "--title=" + t}
	pat := strings.TrimSpace(pattern)
	if pat != "" {
		lbl := strings.TrimSpace(filterLabel)
		if lbl == "" {
			lbl = "Files (" + pat + ")"
		}
		args = append(args, fmt.Sprintf("--file-filter=%s|%s", lbl, pat))
		if !isAllFilesPattern(pat) {
			args = append(args, "--file-filter=All Files (*)|*")
		}
	}
	return args
}

func formatZenitySaveArgs(title, defaultName, filterLabel, pattern string) []string {
	t := strings.TrimSpace(title)
	if t == "" {
		t = "Save File"
	}
	args := []string{"--file-selection", "--save", "--confirm-overwrite", "--title=" + t}
	if name := strings.TrimSpace(defaultName); name != "" {
		args = append(args, "--filename="+name)
	}
	pat := strings.TrimSpace(pattern)
	if pat != "" {
		lbl := strings.TrimSpace(filterLabel)
		if lbl == "" {
			lbl = "Files (" + pat + ")"
		}
		args = append(args, fmt.Sprintf("--file-filter=%s|%s", lbl, pat))
		if !isAllFilesPattern(pat) {
			args = append(args, "--file-filter=All Files (*)|*")
		}
	}
	return args
}

func formatKDialogArgs(title, filterLabel, pattern string) []string {
	args := []string{"--getopenfilename", "."}
	pat := strings.TrimSpace(pattern)
	if pat != "" {
		lbl := strings.TrimSpace(filterLabel)
		if lbl == "" {
			lbl = pat
		}
		filterArg := fmt.Sprintf("%s|%s", pat, lbl)
		if !isAllFilesPattern(pat) {
			filterArg += "\n*|All Files (*)"
		}
		args = append(args, filterArg)
	}
	if t := strings.TrimSpace(title); t != "" {
		args = append(args, "--title", t)
	}
	return args
}

func formatKDialogSaveArgs(title, defaultName, filterLabel, pattern string) []string {
	target := strings.TrimSpace(defaultName)
	if target == "" {
		target = "."
	}
	args := []string{"--getsavefilename", target}
	pat := strings.TrimSpace(pattern)
	if pat != "" {
		lbl := strings.TrimSpace(filterLabel)
		if lbl == "" {
			lbl = pat
		}
		filterArg := fmt.Sprintf("%s|%s", pat, lbl)
		if !isAllFilesPattern(pat) {
			filterArg += "\n*|All Files (*)"
		}
		args = append(args, filterArg)
	}
	if t := strings.TrimSpace(title); t != "" {
		args = append(args, "--title", t)
	}
	return args
}

func resolveOpenDialog(lookPath func(string) (string, error), title, filterLabel, pattern string) (commandSpec, error) {
	if bin, err := lookPath("zenity"); err == nil && strings.TrimSpace(bin) != "" {
		return commandSpec{bin: bin, args: formatZenityArgs(title, filterLabel, pattern)}, nil
	}
	if bin, err := lookPath("kdialog"); err == nil && strings.TrimSpace(bin) != "" {
		return commandSpec{bin: bin, args: formatKDialogArgs(title, filterLabel, pattern)}, nil
	}
	return commandSpec{}, ErrUnavailable
}

func resolveSaveDialog(lookPath func(string) (string, error), title, defaultName, filterLabel, pattern string) (commandSpec, error) {
	if bin, err := lookPath("zenity"); err == nil && strings.TrimSpace(bin) != "" {
		return commandSpec{bin: bin, args: formatZenitySaveArgs(title, defaultName, filterLabel, pattern)}, nil
	}
	if bin, err := lookPath("kdialog"); err == nil && strings.TrimSpace(bin) != "" {
		return commandSpec{bin: bin, args: formatKDialogSaveArgs(title, defaultName, filterLabel, pattern)}, nil
	}
	return commandSpec{}, ErrUnavailable
}

// parseFilterPatterns splits a whitespace-, comma-, or semicolon-separated
// glob pattern list (e.g. "*.step *.stp" or "*.dat;*.txt") into clean tokens.
func parseFilterPatterns(pattern string) []string {
	fields := strings.FieldsFunc(pattern, func(r rune) bool {
		return r == ' ' || r == '\t' || r == ';' || r == ','
	})
	out := make([]string, 0, len(fields))
	seen := make(map[string]struct{}, len(fields))
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if _, dup := seen[f]; dup {
			continue
		}
		seen[f] = struct{}{}
		out = append(out, f)
	}
	return out
}

// buildWin32FilterUTF16 builds a Win32 OPENFILENAMEW lpstrFilter double-NUL-
// terminated UTF-16 buffer containing the requested filter pair (if any)
// followed by "All Files (*.*)\x00*.*\x00\x00".
func buildWin32FilterUTF16(filterLabel, pattern string) []uint16 {
	var parts []string
	pats := parseFilterPatterns(pattern)
	if len(pats) > 0 {
		winPat := strings.Join(pats, ";")
		lbl := strings.TrimSpace(filterLabel)
		if lbl == "" {
			lbl = "Files (" + winPat + ")"
		}
		parts = append(parts, stripNUL(lbl), stripNUL(winPat))
	}
	parts = append(parts, "All Files (*.*)", "*.*")

	var out []uint16
	for _, p := range parts {
		out = append(out, utf16.Encode([]rune(p))...)
		out = append(out, 0)
	}
	out = append(out, 0)
	return out
}

// defaultWin32Ext extracts the first bare extension (without leading "*.") from
// pattern for OPENFILENAMEW.lpstrDefExt (e.g. "*.aperture *.zip" -> "aperture").
func defaultWin32Ext(pattern string) string {
	exts := extractMacExtensions(pattern)
	if len(exts) == 0 {
		return ""
	}
	return exts[0]
}

// escapeAppleScriptString sanitizes and escapes a string for safe inclusion
// inside an AppleScript double-quoted literal (stripping NUL/CR/LF control
// characters and escaping backslashes and double quotes).
func escapeAppleScriptString(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == 0 || r == '\r' || r == '\n' {
			continue
		}
		if r == '\\' || r == '"' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// extractMacExtensions extracts clean alphanumeric file extensions (without
// leading "*." or ".") from glob patterns for AppleScript "of type {...}".
func extractMacExtensions(pattern string) []string {
	pats := parseFilterPatterns(pattern)
	out := make([]string, 0, len(pats))
	seen := make(map[string]struct{}, len(pats))
	for _, p := range pats {
		ext := strings.TrimPrefix(p, "*")
		ext = strings.TrimPrefix(ext, ".")
		ext = strings.TrimSpace(ext)
		if ext == "" || ext == "*" {
			continue
		}
		if !isSafeExtension(ext) {
			continue
		}
		lower := strings.ToLower(ext)
		if _, dup := seen[lower]; dup {
			continue
		}
		seen[lower] = struct{}{}
		out = append(out, lower)
	}
	return out
}

func isSafeExtension(ext string) bool {
	for _, r := range ext {
		isAlphaNum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !isAlphaNum && r != '_' && r != '-' {
			return false
		}
	}
	return len(ext) > 0
}

// buildMacOpenScript builds an AppleScript snippet for native macOS open-file
// selection with safe prompt escaping and optional extension filtering.
func buildMacOpenScript(title, pattern string) string {
	t := strings.TrimSpace(title)
	if t == "" {
		t = "Open File"
	}
	var b strings.Builder
	b.WriteString(`POSIX path of (choose file with prompt "`)
	b.WriteString(escapeAppleScriptString(t))
	b.WriteByte('"')
	if exts := extractMacExtensions(pattern); len(exts) > 0 {
		b.WriteString(" of type {")
		for i, ext := range exts {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteByte('"')
			b.WriteString(ext)
			b.WriteByte('"')
		}
		b.WriteByte('}')
	}
	b.WriteByte(')')
	return b.String()
}

// buildMacSaveScript builds an AppleScript snippet for native macOS save-file
// selection with safe prompt and default-name escaping.
func buildMacSaveScript(title, defaultName string) string {
	t := strings.TrimSpace(title)
	if t == "" {
		t = "Save File"
	}
	var b strings.Builder
	b.WriteString(`POSIX path of (choose file name with prompt "`)
	b.WriteString(escapeAppleScriptString(t))
	b.WriteByte('"')
	if name := strings.TrimSpace(defaultName); name != "" {
		b.WriteString(` default name "`)
		b.WriteString(escapeAppleScriptString(name))
		b.WriteByte('"')
	}
	b.WriteByte(')')
	return b.String()
}

// portalFilterRule matches an xdg-desktop-portal FileChooser filter rule (us):
// Type 0 = glob pattern, Type 1 = MIME type.
type portalFilterRule struct {
	Type    uint32
	Pattern string
}

// portalFilterSpec matches an xdg-desktop-portal FileChooser filter entry (sa(us)).
type portalFilterSpec struct {
	Name  string
	Rules []portalFilterRule
}

// buildPortalFilterSpecs builds xdg-desktop-portal FileChooser filter entries.
func buildPortalFilterSpecs(filterLabel, pattern string) []portalFilterSpec {
	pats := parseFilterPatterns(pattern)
	if len(pats) == 0 {
		return nil
	}
	lbl := strings.TrimSpace(filterLabel)
	if lbl == "" {
		lbl = "Files (" + strings.Join(pats, " ") + ")"
	}
	rules := make([]portalFilterRule, 0, len(pats))
	for _, p := range pats {
		rules = append(rules, portalFilterRule{Type: 0, Pattern: stripNUL(p)})
	}
	specs := []portalFilterSpec{
		{Name: stripNUL(lbl), Rules: rules},
	}
	if !isAllFilesPattern(pattern) {
		specs = append(specs, portalFilterSpec{
			Name:  "All Files (*)",
			Rules: []portalFilterRule{{Type: 0, Pattern: "*"}},
		})
	}
	return specs
}

// portalRequestObjectPath constructs the predictable xdg-desktop-portal Request
// D-Bus object path from the caller's unique bus name (e.g. ":1.42") and token.
func portalRequestObjectPath(senderName, token string) string {
	sanitized := strings.TrimPrefix(strings.TrimSpace(senderName), ":")
	sanitized = strings.ReplaceAll(sanitized, ".", "_")
	return "/org/freedesktop/portal/desktop/request/" + sanitized + "/" + stripNUL(token)
}

// parsePortalFileURI decodes a file:// URI returned by xdg-desktop-portal.
func parsePortalFileURI(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ErrCanceled
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("filedialog: invalid portal URI %q: %w", trimmed, err)
	}
	if !strings.EqualFold(u.Scheme, "file") {
		return "", fmt.Errorf("filedialog: unsupported portal URI scheme %q", u.Scheme)
	}
	decoded, err := url.PathUnescape(u.Path)
	if err != nil {
		return "", fmt.Errorf("filedialog: decode portal URI path: %w", err)
	}
	decoded = strings.TrimSpace(decoded)
	if decoded == "" {
		return "", ErrCanceled
	}
	return decoded, nil
}

func stripNUL(s string) string {
	return strings.ReplaceAll(s, "\x00", "")
}
