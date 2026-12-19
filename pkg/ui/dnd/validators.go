package dnd

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Default per-category hard byte caps for native OS drag-and-drop payloads.
const (
	MaxDropTextAssetBytes = 8 << 20   // 8 MiB
	MaxDropPNGBytes       = 64 << 20  // 64 MiB
	MaxDropCADBytes       = 256 << 20 // 256 MiB
	MaxDropProjectBytes   = 512 << 20 // 512 MiB

	MaxDropPNGDimensionPx = 16384
	MaxDropPNGTotalPixels = 64_000_000
	DefaultDropQueueCap   = 16
	DefaultMaxSTLTris     = 5_000_000
)

var (
	// ErrDropQueueFull is returned when the bounded async drop queue is at capacity.
	ErrDropQueueFull = errors.New("dnd: background import queue is full")
	// ErrDropRouterClosed is returned when submitting drops to a closed router.
	ErrDropRouterClosed = errors.New("dnd: router is closed")
	// ErrUnsupportedDropExt is returned for unrecognized dropped file extensions.
	ErrUnsupportedDropExt = errors.New("dnd: unsupported file extension")
)

var pngMagicHeader = [8]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

// DropActionKind identifies the semantic import action triggered by a dropped file.
type DropActionKind string

// ExtensionRule configures size caps, directory allowance, and deep validation
// for a single lowercase extension (e.g. ".step", ".png").
type ExtensionRule struct {
	Action         DropActionKind
	MaxBytes       int64
	AllowDirectory bool
	// Validate runs on the background worker after path/symlink/size checks pass.
	// It may return an optional domain-parsed payload stored in ValidatedDrop.Parsed.
	Validate func(path string, maxBytes int64, isDir bool) (any, error)
}

// ExtensionRegistry maps normalized lowercase file extensions (including leading dot)
// to their ExtensionRule.
type ExtensionRegistry map[string]ExtensionRule

// Lookup resolves the ExtensionRule for a file path.
func (reg ExtensionRegistry) Lookup(path string) (ExtensionRule, string, error) {
	ext := strings.ToLower(strings.TrimSpace(filepath.Ext(strings.TrimSpace(path))))
	if len(reg) == 0 || ext == "" {
		return ExtensionRule{}, ext, fmt.Errorf("%w: %q", ErrUnsupportedDropExt, ext)
	}
	rule, ok := reg[ext]
	if !ok {
		return ExtensionRule{}, ext, fmt.Errorf("%w: %q", ErrUnsupportedDropExt, ext)
	}
	return rule, ext, nil
}

// DropValidationOptions configures filesystem containment and extension rules for dropped paths.
type DropValidationOptions struct {
	// AllowedRoot restricts resolved files and symlinks to stay inside this root directory
	// when non-empty. When empty, symlinks are still confined to their parent directory
	// unless AllowUnconfinedSymlinks is true.
	AllowedRoot             string
	AllowUnconfinedSymlinks bool
	Extensions              ExtensionRegistry
	// Metadata carries caller-defined routing metadata (e.g. target plane/envelope)
	// forwarded unchanged to ValidatedDrop.Metadata.
	Metadata any
}

// ValidatedDrop holds sanitized metadata and optional pre-parsed payload of a dropped file.
type ValidatedDrop struct {
	Action      DropActionKind
	Extension   string
	CleanPath   string
	SizeBytes   int64
	IsDirectory bool
	Parsed      any
	Metadata    any
}

// ParseDropPayload decodes XDND / Wayland text/uri-list payloads and newline-separated
// macOS / Windows / Linux path lists into clean filesystem paths, rejecting NUL bytes,
// non-file URI schemes, and '..' traversal tokens before touching disk.
func ParseDropPayload(raw string) ([]string, error) {
	if strings.ContainsRune(raw, 0) {
		return nil, errors.New("dnd: payload contains NUL byte")
	}
	if strings.Contains(strings.ToLower(raw), "%00") {
		return nil, errors.New("dnd: payload contains percent-encoded NUL byte")
	}

	var out []string
	sc := bufio.NewScanner(strings.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimRight(sc.Text(), "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		decoded, err := DecodeDropEntry(line)
		if err != nil {
			return nil, err
		}
		if decoded != "" {
			out = append(out, decoded)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("dnd: scan drop payload: %w", err)
	}
	if len(out) == 0 {
		return nil, errors.New("dnd: empty drop payload")
	}
	return out, nil
}

// DecodeDropEntry decodes a single file:// URI or filesystem path while rejecting
// control characters, remote URI hosts, and path traversal segments.
func DecodeDropEntry(entry string) (string, error) {
	if err := RejectControlAndTraversal(entry); err != nil {
		return "", err
	}
	if isWindowsDrivePath(entry) {
		return entry, nil
	}
	if idx := strings.Index(entry, "://"); idx > 0 {
		scheme := strings.ToLower(entry[:idx])
		if scheme != "file" {
			return "", fmt.Errorf("dnd: unsupported URI scheme %q (only file:// allowed)", scheme)
		}
		u, err := url.Parse(entry)
		if err != nil {
			return "", fmt.Errorf("dnd: malformed file URI %q: %w", entry, err)
		}
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			return "", fmt.Errorf("dnd: remote file URI host %q is not permitted", u.Host)
		}
		unescaped, err := url.PathUnescape(u.Path)
		if err != nil {
			return "", fmt.Errorf("dnd: invalid percent-encoding in URI %q: %w", entry, err)
		}
		if len(unescaped) >= 3 && unescaped[0] == '/' && isWindowsDrivePath(unescaped[1:]) {
			unescaped = unescaped[1:]
		}
		if err := RejectControlAndTraversal(unescaped); err != nil {
			return "", err
		}
		return unescaped, nil
	}
	lower := strings.ToLower(entry)
	if strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "data:") {
		return "", fmt.Errorf("dnd: unsupported URI %q", entry)
	}
	return entry, nil
}

func isWindowsDrivePath(p string) bool {
	if len(p) < 3 {
		return false
	}
	c := p[0]
	isAlpha := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
	return isAlpha && p[1] == ':' && (p[2] == '/' || p[2] == '\\')
}

// RejectControlAndTraversal rejects empty paths, ASCII control bytes, and '..' segments.
func RejectControlAndTraversal(p string) error {
	if strings.TrimSpace(p) == "" {
		return errors.New("dnd: empty file path")
	}
	for i := 0; i < len(p); i++ {
		if p[i] < 0x20 || p[i] == 0x7f {
			return errors.New("dnd: control character in file path")
		}
	}
	slash := strings.ReplaceAll(p, "\\", "/")
	for _, seg := range strings.Split(slash, "/") {
		if seg == ".." {
			return fmt.Errorf("dnd: path traversal ('..') rejected in %q", p)
		}
	}
	return nil
}

// ValidateAndClassifyDrop enforces path safety, symlink containment, per-extension size caps,
// and rule-provided content validation without touching UI state.
func ValidateAndClassifyDrop(rawPath string, opts DropValidationOptions) (ValidatedDrop, error) {
	trimmed := strings.TrimSpace(rawPath)
	if strings.HasPrefix(strings.ToLower(trimmed), "file://") {
		var err error
		trimmed, err = DecodeDropEntry(trimmed)
		if err != nil {
			return ValidatedDrop{}, err
		}
	} else if err := RejectControlAndTraversal(trimmed); err != nil {
		return ValidatedDrop{}, err
	}

	rule, ext, err := opts.Extensions.Lookup(trimmed)
	if err != nil {
		return ValidatedDrop{}, err
	}

	absPath, err := filepath.Abs(filepath.Clean(trimmed))
	if err != nil {
		return ValidatedDrop{}, fmt.Errorf("dnd: resolve path %q: %w", trimmed, err)
	}

	linfo, err := os.Lstat(absPath)
	if err != nil {
		return ValidatedDrop{}, fmt.Errorf("dnd: stat %q: %w", absPath, err)
	}
	isSymlink := linfo.Mode()&os.ModeSymlink != 0

	resolvedPath, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return ValidatedDrop{}, fmt.Errorf("dnd: unresolved or broken symlink %q: %w", absPath, err)
	}

	if root := strings.TrimSpace(opts.AllowedRoot); root != "" {
		absRoot, err := filepath.Abs(filepath.Clean(root))
		if err != nil {
			return ValidatedDrop{}, fmt.Errorf("dnd: invalid allowed root: %w", err)
		}
		resolvedRoot, err := filepath.EvalSymlinks(absRoot)
		if err != nil {
			return ValidatedDrop{}, fmt.Errorf("dnd: resolve allowed root: %w", err)
		}
		if !isPathWithinBase(resolvedPath, resolvedRoot) {
			return ValidatedDrop{}, fmt.Errorf("dnd: target %q escapes allowed root %q", absPath, resolvedRoot)
		}
	} else if isSymlink && !opts.AllowUnconfinedSymlinks {
		parentResolved, err := filepath.EvalSymlinks(filepath.Dir(absPath))
		if err != nil || !isPathWithinBase(resolvedPath, parentResolved) {
			return ValidatedDrop{}, fmt.Errorf("dnd: symlink %q points outside target directory", absPath)
		}
	}

	info, err := os.Stat(resolvedPath)
	if err != nil {
		return ValidatedDrop{}, fmt.Errorf("dnd: stat target %q: %w", resolvedPath, err)
	}

	out := ValidatedDrop{
		Action:    rule.Action,
		Extension: ext,
		CleanPath: resolvedPath,
		Metadata:  opts.Metadata,
	}

	if info.IsDir() {
		if !rule.AllowDirectory {
			return ValidatedDrop{}, fmt.Errorf("dnd: expected regular file for %s, got directory", ext)
		}
		out.IsDirectory = true
		if rule.Validate != nil {
			parsed, err := rule.Validate(resolvedPath, rule.MaxBytes, true)
			if err != nil {
				return ValidatedDrop{}, err
			}
			out.Parsed = parsed
		}
		return out, nil
	}

	if !info.Mode().IsRegular() {
		return ValidatedDrop{}, fmt.Errorf("dnd: %q is not a regular file", resolvedPath)
	}
	if info.Size() <= 0 {
		return ValidatedDrop{}, fmt.Errorf("dnd: file %q is empty", filepath.Base(resolvedPath))
	}
	if rule.MaxBytes > 0 && info.Size() > rule.MaxBytes {
		return ValidatedDrop{}, fmt.Errorf("dnd: %s (%d bytes) exceeds %d byte limit for %s", filepath.Base(resolvedPath), info.Size(), rule.MaxBytes, ext)
	}
	out.SizeBytes = info.Size()

	if rule.Validate != nil {
		parsed, err := rule.Validate(resolvedPath, rule.MaxBytes, false)
		if err != nil {
			return ValidatedDrop{}, err
		}
		out.Parsed = parsed
	}
	return out, nil
}

func isPathWithinBase(target, base string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	slash := filepath.ToSlash(rel)
	return slash != ".." && !strings.HasPrefix(slash, "../") && !filepath.IsAbs(rel)
}

// ReadBoundedFile reads a non-empty file strictly up to maxBytes.
func ReadBoundedFile(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("dnd: open %q: %w", filepath.Base(path), err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("dnd: read %q: %w", filepath.Base(path), err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("dnd: %q exceeds %d byte limit", filepath.Base(path), maxBytes)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("dnd: %q is empty", filepath.Base(path))
	}
	return data, nil
}

// RejectBinaryTextBytes rejects NUL bytes, invalid UTF-8, and non-whitespace control bytes.
func RejectBinaryTextBytes(label string, data []byte) error {
	if bytes.IndexByte(data, 0) >= 0 {
		return fmt.Errorf("dnd: binary NUL byte rejected in %s", label)
	}
	if !utf8.Valid(data) {
		return fmt.Errorf("dnd: invalid UTF-8 bytes rejected in %s", label)
	}
	for _, b := range data {
		if b < 0x20 && b != '\n' && b != '\r' && b != '\t' {
			return fmt.Errorf("dnd: binary control byte 0x%02x rejected in %s", b, label)
		}
	}
	return nil
}

// ValidateProjectDir checks that dir contains at least one recognized marker file or JSON file.
func ValidateProjectDir(dir string, markers []string) error {
	for _, name := range markers {
		if st, err := os.Stat(filepath.Join(dir, name)); err == nil && st.Mode().IsRegular() {
			return nil
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("dnd: read project directory: %w", err)
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			return nil
		}
	}
	return errors.New("dnd: project directory contains no recognized manifest or vault")
}

// ValidateContainerHeader verifies a project/vault container file starts with an allowed
// magic prefix or contains a non-empty JSON object when allowJSON is true.
func ValidateContainerHeader(path string, maxBytes int64, magicPrefixes [][]byte, allowJSON bool) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("dnd: open container file: %w", err)
	}
	defer f.Close()

	head := make([]byte, 4096)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("dnd: read container header: %w", err)
	}
	head = head[:n]
	if len(head) < 4 {
		return errors.New("dnd: container file too short")
	}

	for _, prefix := range magicPrefixes {
		if len(prefix) > 0 && bytes.HasPrefix(head, prefix) {
			return nil
		}
	}

	if allowJSON {
		trimmed := bytes.TrimSpace(head)
		if len(trimmed) > 0 && trimmed[0] == '{' {
			limit := maxBytes
			if limit <= 0 || limit > 32<<20 {
				limit = 32 << 20
			}
			raw, err := ReadBoundedFile(path, limit)
			if err != nil {
				return err
			}
			var probe map[string]any
			if err := json.Unmarshal(raw, &probe); err != nil {
				return fmt.Errorf("dnd: corrupt JSON container: %w", err)
			}
			if len(probe) == 0 {
				return errors.New("dnd: empty JSON object in container")
			}
			return nil
		}
	}

	return errors.New("dnd: unrecognized or corrupt container header")
}

// ValidateCADHeader verifies ISO 10303-21 STEP (.step/.stp) or binary/ASCII STL (.stl) headers.
func ValidateCADHeader(path, ext string, maxBytes int64, maxTriangles uint64) error {
	if maxTriangles == 0 {
		maxTriangles = DefaultMaxSTLTris
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("dnd: open CAD file: %w", err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("dnd: stat CAD file: %w", err)
	}
	if maxBytes > 0 && info.Size() > maxBytes {
		return fmt.Errorf("dnd: CAD file exceeds %d byte limit", maxBytes)
	}

	head := make([]byte, min(int64(8192), info.Size()))
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("dnd: read CAD header: %w", err)
	}
	head = head[:n]

	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".step", ".stp":
		if bytes.IndexByte(head, 0) >= 0 {
			return errors.New("dnd: binary NUL byte rejected in STEP file")
		}
		text := string(head)
		if !strings.Contains(text, "ISO-10303-21;") || !strings.Contains(text, "HEADER;") {
			return errors.New("dnd: missing ISO-10303-21 STEP header")
		}
		return nil
	case ".stl":
		if info.Size() >= 84 && len(head) >= 84 {
			triCount := uint64(binary.LittleEndian.Uint32(head[80:84]))
			if triCount > 0 && triCount <= maxTriangles && int64(84+50*triCount) == info.Size() {
				if len(head) >= 134 {
					for off := 84; off < 120; off += 4 {
						v := math.Float32frombits(binary.LittleEndian.Uint32(head[off : off+4]))
						if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
							return errors.New("dnd: non-finite float32 vertex in binary STL")
						}
					}
				}
				return nil
			}
		}
		if err := RejectBinaryTextBytes("ASCII STL", head); err != nil {
			return errors.New("dnd: corrupt STL header (neither valid binary STL nor ASCII STL)")
		}
		lower := strings.ToLower(strings.TrimSpace(string(head)))
		if !strings.HasPrefix(lower, "solid") || !strings.Contains(lower, "facet") || !strings.Contains(lower, "vertex") {
			return errors.New("dnd: missing facet/vertex records in ASCII STL")
		}
		return nil
	default:
		return fmt.Errorf("dnd: unsupported CAD extension %q", ext)
	}
}

// ValidatePNGFile validates PNG magic signature, dimensions, and total pixel safety caps.
func ValidatePNGFile(path string, maxBytes int64) (image.Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return image.Config{}, fmt.Errorf("dnd: open PNG: %w", err)
	}
	defer f.Close()

	var magic [8]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return image.Config{}, fmt.Errorf("dnd: PNG too short: %w", err)
	}
	if magic != pngMagicHeader {
		return image.Config{}, errors.New("dnd: invalid PNG magic signature")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return image.Config{}, fmt.Errorf("dnd: seek PNG: %w", err)
	}

	limit := maxBytes
	if limit <= 0 {
		limit = MaxDropPNGBytes
	}
	cfg, err := png.DecodeConfig(io.LimitReader(f, limit))
	if err != nil {
		return image.Config{}, fmt.Errorf("dnd: corrupt PNG header: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > MaxDropPNGDimensionPx || cfg.Height > MaxDropPNGDimensionPx {
		return image.Config{}, fmt.Errorf("dnd: PNG dimensions %dx%d out of bounds (max %d)", cfg.Width, cfg.Height, MaxDropPNGDimensionPx)
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxDropPNGTotalPixels {
		return image.Config{}, fmt.Errorf("dnd: PNG pixel count %dx%d exceeds safety cap", cfg.Width, cfg.Height)
	}
	return cfg, nil
}
