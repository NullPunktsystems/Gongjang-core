// Package safeio provides hardened file-system primitives for writing
// user-influenced output paths: raw path validation that runs before
// filepath.Clean can hide traversal, symlink-ancestor rejection, O_NOFOLLOW
// writes, atomic replace-by-rename, and size-bounded reads.
package safeio

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// Sentinel errors. Every error returned by this package that stems from a
// policy rejection wraps exactly one of these, so callers can use errors.Is.
var (
	ErrUnsafePath = errors.New("safeio: unsafe path")
	ErrSymlink    = errors.New("safeio: symlink rejected")
	ErrTooLarge   = errors.New("safeio: file exceeds size limit")
	ErrNotRegular = errors.New("safeio: not a regular file")
)

// MaxStemLen bounds the length of filename stems accepted by ValidateStem.
const MaxStemLen = 128

// DefaultFilePerm is applied when a zero permission is passed to a writer.
const DefaultFilePerm os.FileMode = 0o600

func isSep(r rune) bool { return r == '/' || r == '\\' }

// ValidateSafePath rejects empty paths, NUL bytes, and any ".." segment
// (with either separator) in the raw, uncleaned path.
func ValidateSafePath(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("%w: empty path", ErrUnsafePath)
	}
	if strings.ContainsRune(raw, 0) {
		return fmt.Errorf("%w: path contains NUL byte", ErrUnsafePath)
	}
	for _, seg := range strings.FieldsFunc(raw, isSep) {
		if seg == ".." {
			return fmt.Errorf("%w: path traversal in %q", ErrUnsafePath, raw)
		}
	}
	return nil
}

// ValidateStem ensures a filename stem contains only [A-Za-z0-9._-], is at
// most MaxStemLen bytes, and cannot traverse directories.
func ValidateStem(stem string) error {
	if stem == "" || len(stem) > MaxStemLen || stem == "." || strings.Contains(stem, "..") {
		return fmt.Errorf("%w: invalid stem %q", ErrUnsafePath, stem)
	}
	for _, r := range stem {
		valid := (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '.' || r == '_' || r == '-'
		if !valid {
			return fmt.Errorf("%w: invalid character %q in stem %q", ErrUnsafePath, r, stem)
		}
	}
	return nil
}

// RejectSymlinkAncestors walks path and every existing ancestor with
// os.Lstat and rejects any symlink. The deepest existing ancestor is also
// resolved with filepath.EvalSymlinks to catch indirections Lstat cannot see.
// Relative paths are made absolute first.
func RejectSymlinkAncestors(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("safeio: resolve %q: %w", path, err)
	}
	cur := filepath.Clean(abs)
	var deepestExisting string
	for {
		info, err := os.Lstat(cur)
		switch {
		case err == nil:
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("%w: %q", ErrSymlink, cur)
			}
			if deepestExisting == "" {
				deepestExisting = cur
			}
		case !os.IsNotExist(err):
			return fmt.Errorf("safeio: lstat %q: %w", cur, err)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	if deepestExisting == "" {
		return nil
	}
	resolved, err := filepath.EvalSymlinks(deepestExisting)
	if err != nil {
		return fmt.Errorf("safeio: resolve %q: %w", deepestExisting, err)
	}
	if filepath.Clean(resolved) != deepestExisting {
		return fmt.Errorf("%w: %q resolves to %q", ErrSymlink, deepestExisting, resolved)
	}
	return nil
}

// EnsureSafeDir validates dir against traversal and symlinks, creates it
// (mode 0750) if missing, and returns its verified absolute path.
func EnsureSafeDir(dir string) (string, error) {
	if err := ValidateSafePath(dir); err != nil {
		return "", err
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("safeio: resolve dir %q: %w", dir, err)
	}
	if err := RejectSymlinkAncestors(absDir); err != nil {
		return "", err
	}
	info, err := os.Lstat(absDir)
	switch {
	case err == nil && !info.IsDir():
		return "", fmt.Errorf("%w: %q is not a directory", ErrUnsafePath, absDir)
	case err != nil && !os.IsNotExist(err):
		return "", fmt.Errorf("safeio: stat dir %q: %w", absDir, err)
	}
	if err := os.MkdirAll(absDir, 0o750); err != nil {
		return "", fmt.Errorf("safeio: create dir %q: %w", absDir, err)
	}
	resolved, err := filepath.EvalSymlinks(absDir)
	if err != nil {
		return "", fmt.Errorf("safeio: resolve created dir %q: %w", absDir, err)
	}
	if filepath.Clean(resolved) != filepath.Clean(absDir) {
		return "", fmt.Errorf("%w: directory %q resolved to %q", ErrSymlink, absDir, resolved)
	}
	return resolved, nil
}

// checkTarget verifies filename is a single clean path element inside dir
// that is neither a symlink nor a directory, and returns the joined path.
func checkTarget(dir, filename string) (string, error) {
	if filename == "" || filename == "." || filename == ".." ||
		strings.ContainsAny(filename, `/\`) || strings.ContainsRune(filename, 0) {
		return "", fmt.Errorf("%w: invalid filename %q", ErrUnsafePath, filename)
	}
	target := filepath.Join(dir, filename)
	if rel, err := filepath.Rel(dir, target); err != nil || rel != filename {
		return "", fmt.Errorf("%w: %q escapes %q", ErrUnsafePath, target, dir)
	}
	info, err := os.Lstat(target)
	switch {
	case err == nil && info.Mode()&os.ModeSymlink != 0:
		return "", fmt.Errorf("%w: refusing to write through %q", ErrSymlink, target)
	case err == nil && info.IsDir():
		return "", fmt.Errorf("%w: target %q is a directory", ErrNotRegular, target)
	case err != nil && !os.IsNotExist(err):
		return "", fmt.Errorf("safeio: lstat target %q: %w", target, err)
	}
	return target, nil
}

// WriteFileInDir writes data to dir/filename in place using O_NOFOLLOW so a
// symlink swapped in after validation is not followed. dir must come from
// EnsureSafeDir. It returns the written path.
func WriteFileInDir(dir, filename string, data []byte, perm os.FileMode) (string, error) {
	if perm == 0 {
		perm = DefaultFilePerm
	}
	target, err := checkTarget(dir, filename)
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|oNoFollow, perm)
	if err != nil {
		return "", fmt.Errorf("safeio: open %q: %w", target, err)
	}
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		return "", fmt.Errorf("safeio: write %q: %w", target, writeErr)
	}
	if closeErr != nil {
		return "", fmt.Errorf("safeio: close %q: %w", target, closeErr)
	}
	return target, nil
}

// WriteFileAtomic validates path, creates missing parent directories, and
// replaces the file atomically: data goes to an O_EXCL temp file in the same
// directory, is fsynced, and is renamed over the target. Readers observe
// either the old or the new content, never a partial write. A zero perm
// means DefaultFilePerm.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	if perm == 0 {
		perm = DefaultFilePerm
	}
	if err := ValidateSafePath(path); err != nil {
		return err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("safeio: resolve path %q: %w", path, err)
	}
	if err := RejectSymlinkAncestors(abs); err != nil {
		return err
	}
	dir, err := EnsureSafeDir(filepath.Dir(abs))
	if err != nil {
		return err
	}
	target, err := checkTarget(dir, filepath.Base(abs))
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(abs)+".tmp-*")
	if err != nil {
		return fmt.Errorf("safeio: create temp in %q: %w", dir, err)
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("safeio: chmod %q: %w", tmpName, err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("safeio: write %q: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("safeio: sync %q: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("safeio: close %q: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return fmt.Errorf("safeio: rename %q -> %q: %w", tmpName, target, err)
	}
	committed = true
	syncDir(dir)
	return nil
}

// syncDir makes a completed rename durable. Directory fsync is unsupported
// on some platforms, so failures are ignored.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// ReadFileBounded reads a regular file of at most maxBytes. The final path
// component must not be a symlink, and FIFOs, devices, and directories are
// rejected before opening so the call cannot block.
func ReadFileBounded(path string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, fmt.Errorf("safeio: maxBytes must be positive, got %d", maxBytes)
	}
	if err := ValidateSafePath(path); err != nil {
		return nil, err
	}
	pre, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("safeio: stat %q: %w", path, err)
	}
	if pre.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: %q", ErrSymlink, path)
	}
	if !pre.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %q", ErrNotRegular, path)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|oNoFollow, 0)
	if err != nil {
		return nil, fmt.Errorf("safeio: open %q: %w", path, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("safeio: fstat %q: %w", path, err)
	}
	if !os.SameFile(pre, info) {
		return nil, fmt.Errorf("%w: %q changed during open", ErrUnsafePath, path)
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("%w: %q is %d bytes (limit %d)", ErrTooLarge, path, info.Size(), maxBytes)
	}
	limit := maxBytes
	if limit < math.MaxInt64 {
		limit++
	}
	data, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return nil, fmt.Errorf("safeio: read %q: %w", path, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: %q exceeds %d bytes", ErrTooLarge, path, maxBytes)
	}
	return data, nil
}
