package video

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

// PrepareOutputMP4Path validates outPath against path traversal and symlinks,
// requires a .mp4 extension, resolves its absolute path, and ensures the
// parent directory exists safely.
func PrepareOutputMP4Path(outPath string) (string, error) {
	if err := safeio.ValidateSafePath(outPath); err != nil {
		return "", fmt.Errorf("video: invalid output path: %w", err)
	}
	clean := filepath.Clean(strings.TrimSpace(outPath))
	if !strings.EqualFold(filepath.Ext(clean), ".mp4") {
		return "", fmt.Errorf("video: output path %q must end with .mp4", outPath)
	}
	absOut, err := filepath.Abs(clean)
	if err != nil {
		return "", fmt.Errorf("video: resolve output path: %w", err)
	}
	if err := safeio.RejectSymlinkAncestors(absOut); err != nil {
		return "", fmt.Errorf("video: symlink ancestor rejected for %q: %w", outPath, err)
	}
	if fi, err := os.Lstat(absOut); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("video: output path %q must not be a symlink", outPath)
		}
		if fi.IsDir() {
			return "", fmt.Errorf("video: output path %q is a directory", outPath)
		}
	}
	if _, err := safeio.EnsureSafeDir(filepath.Dir(absOut)); err != nil {
		return "", fmt.Errorf("video: create output dir: %w", err)
	}
	return absOut, nil
}
