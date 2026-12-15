package video

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

// PrepareOutputMP4Path validates outPath against path traversal, requires a
// .mp4 extension, resolves its absolute path, and ensures the parent directory
// exists.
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
	if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
		return "", fmt.Errorf("video: create output dir: %w", err)
	}
	return absOut, nil
}
