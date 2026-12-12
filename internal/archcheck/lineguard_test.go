package archcheck_test

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/archguard"
)

func TestSourceFileLineCap(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("failed to resolve caller path")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))

	cfg := archguard.DefaultConfig()
	cfg.MaxLines = 1000
	cfg.Budget = nil

	violations, err := archguard.CheckDir(repoRoot, cfg)
	if err != nil {
		t.Fatalf("archguard.CheckDir(%q): %v", repoRoot, err)
	}
	if len(violations) > 0 {
		t.Fatalf("source files exceed %d-line hard cap:\n%s", cfg.MaxLines, archguard.FormatViolations(violations))
	}
}
