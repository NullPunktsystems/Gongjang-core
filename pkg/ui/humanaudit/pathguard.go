package humanaudit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// AllowedTempRoots returns the deduplicated list of absolute, symlink-resolved
// temporary root directories permitted for human-mode audit outputs.
func AllowedTempRoots(extra ...string) []string {
	candidates := make([]string, 0, 2+len(extra))
	if tmp := strings.TrimSpace(os.TempDir()); tmp != "" {
		candidates = append(candidates, tmp)
	}
	if runtime.GOOS != "windows" {
		candidates = append(candidates, "/tmp")
	}
	for _, ex := range extra {
		if trimmed := strings.TrimSpace(ex); trimmed != "" {
			candidates = append(candidates, trimmed)
		}
	}

	seen := make(map[string]struct{}, len(candidates)*2)
	out := make([]string, 0, len(candidates)*2)
	add := func(p string) {
		abs, err := filepath.Abs(filepath.Clean(p))
		if err != nil || abs == "" {
			return
		}
		if _, dup := seen[abs]; !dup {
			seen[abs] = struct{}{}
			out = append(out, abs)
		}
		if resolved, err := filepath.EvalSymlinks(abs); err == nil && resolved != "" {
			resolved = filepath.Clean(resolved)
			if _, dup := seen[resolved]; !dup {
				seen[resolved] = struct{}{}
				out = append(out, resolved)
			}
		}
	}
	for _, c := range candidates {
		add(c)
	}
	return out
}

// HasPathTraversal reports whether p contains NUL bytes or any ".." path
// traversal segment (checked across both POSIX '/' and Windows '\' separators).
func HasPathTraversal(p string) bool {
	if strings.ContainsRune(p, 0) {
		return true
	}
	norm := strings.ReplaceAll(p, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// IsWithinRoot reports whether candidate is equal to or nested inside root.
func IsWithinRoot(root, candidate string) bool {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(candidate) == "" {
		return false
	}
	absRoot, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return false
	}
	absCand, err := filepath.Abs(filepath.Clean(candidate))
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absCand)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// VerifyTempContainedPath validates that p contains no traversal segments and
// resolves (after following existing ancestor symlinks) inside one of
// AllowedTempRoots(extraRoots...).
func VerifyTempContainedPath(p string, extraRoots ...string) (string, error) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return "", errors.New("humanaudit: empty path")
	}
	if HasPathTraversal(trimmed) {
		return "", fmt.Errorf("humanaudit: path traversal rejected in %q", p)
	}
	abs, err := filepath.Abs(filepath.Clean(trimmed))
	if err != nil {
		return "", fmt.Errorf("humanaudit: resolve path %q: %w", p, err)
	}
	if fi, lerr := os.Lstat(abs); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("humanaudit: leaf symlink rejected at %q", p)
	}
	resolved, err := resolveExistingAncestors(abs)
	if err != nil {
		return "", fmt.Errorf("humanaudit: resolve symlinks for %q: %w", p, err)
	}
	roots := AllowedTempRoots(extraRoots...)
	for _, r := range roots {
		if IsWithinRoot(r, resolved) {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("humanaudit: path %q escapes allowed temp roots", p)
}

// SanitizeOutputDir validates and ensures an audit output directory inside the
// allowed temporary roots. When raw is empty, it defaults to
// filepath.Join(os.TempDir(), defaultSubdir). Relative paths without traversal
// are anchored inside os.TempDir().
func SanitizeOutputDir(raw, defaultSubdir string, extraRoots ...string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	var target string
	if trimmed == "" {
		sub := strings.TrimSpace(defaultSubdir)
		if sub == "" {
			sub = "humanaudit"
		}
		if HasPathTraversal(sub) || filepath.IsAbs(sub) {
			return "", fmt.Errorf("humanaudit: invalid default subdir %q", defaultSubdir)
		}
		target = filepath.Join(os.TempDir(), sub)
	} else {
		if HasPathTraversal(trimmed) {
			return "", fmt.Errorf("humanaudit: path traversal rejected in %q", raw)
		}
		if filepath.IsAbs(trimmed) {
			target = trimmed
		} else {
			target = filepath.Join(os.TempDir(), trimmed)
		}
	}

	verified, err := VerifyTempContainedPath(target, extraRoots...)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(verified, 0o700); err != nil {
		return "", fmt.Errorf("humanaudit: create output dir %q: %w", verified, err)
	}
	return verified, nil
}

// resolveExistingAncestors resolves symlinks on the deepest existing ancestor
// of abs and re-joins any non-existent trailing path components.
func resolveExistingAncestors(abs string) (string, error) {
	cur := abs
	var tail []string
	for {
		if _, err := os.Lstat(cur); err == nil {
			resolved, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", err
			}
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return filepath.Clean(resolved), nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(abs), nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}
