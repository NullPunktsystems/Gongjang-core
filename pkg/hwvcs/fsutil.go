package hwvcs

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// validateSafePath rejects empty paths, NUL bytes, and ".." traversal segments.
func validateSafePath(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("%w: empty path", ErrUnsafePath)
	}
	if strings.ContainsRune(raw, 0) {
		return fmt.Errorf("%w: path contains NUL byte", ErrUnsafePath)
	}
	for _, seg := range strings.FieldsFunc(raw, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return fmt.Errorf("%w: path traversal rejected in %q", ErrUnsafePath, raw)
		}
	}
	return nil
}

// rejectSymlinks fails if absPath or any existing ancestor is a symlink.
func rejectSymlinks(absPath string) error {
	cur := filepath.Clean(absPath)
	for {
		info, err := os.Lstat(cur)
		switch {
		case err == nil:
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("%w: refusing symlink %q", ErrUnsafePath, cur)
			}
		case !errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("hwvcs: lstat %q: %w", cur, err)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return nil
		}
		cur = parent
	}
}

func safeAbs(path string) (string, error) {
	if err := validateSafePath(path); err != nil {
		return "", err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("hwvcs: resolve path %q: %w", path, err)
	}
	if err := rejectSymlinks(abs); err != nil {
		return "", err
	}
	return abs, nil
}

// writeFileSafe atomically writes data to path (0600) via a same-directory
// temp file + rename, after traversal and symlink checks.
func writeFileSafe(path string, data []byte) error {
	if len(data) > MaxRepoFileBytes {
		return fmt.Errorf("%w: %d bytes", ErrRepoTooLarge, len(data))
	}
	abs, err := safeAbs(path)
	if err != nil {
		return err
	}
	dir := filepath.Dir(abs)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("hwvcs: create dir %q: %w", dir, err)
	}
	if err := rejectSymlinks(abs); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".hwvcs-tmp-*")
	if err != nil {
		return fmt.Errorf("hwvcs: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("hwvcs: write %q: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("hwvcs: sync %q: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("hwvcs: close %q: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, abs); err != nil {
		return fmt.Errorf("hwvcs: rename to %q: %w", abs, err)
	}
	committed = true
	return nil
}

// readFileSafe reads at most MaxRepoFileBytes from a regular, non-symlink file.
func readFileSafe(path string) ([]byte, error) {
	abs, err := safeAbs(path)
	if err != nil {
		return nil, err
	}
	pre, err := os.Lstat(abs)
	if err != nil {
		return nil, fmt.Errorf("hwvcs: stat %q: %w", abs, err)
	}
	if !pre.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %q is not a regular file", ErrUnsafePath, abs)
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil, fmt.Errorf("hwvcs: open %q: %w", abs, err)
	}
	defer f.Close()
	post, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("hwvcs: stat %q: %w", abs, err)
	}
	if !os.SameFile(pre, post) {
		return nil, fmt.Errorf("%w: %q changed while opening", ErrUnsafePath, abs)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxRepoFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("hwvcs: read %q: %w", abs, err)
	}
	if len(data) > MaxRepoFileBytes {
		return nil, fmt.Errorf("%w: file %q", ErrRepoTooLarge, path)
	}
	return data, nil
}
