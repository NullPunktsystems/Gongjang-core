package video

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareOutputMP4Path(t *testing.T) {
	if _, err := PrepareOutputMP4Path("../escape.mp4"); err == nil {
		t.Fatalf("expected error for traversal path")
	}
	if _, err := PrepareOutputMP4Path("out.mov"); err == nil {
		t.Fatalf("expected error for non-mp4 extension")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "sub", "showcase.mp4")
	got, err := PrepareOutputMP4Path(target)
	if err != nil {
		t.Fatalf("PrepareOutputMP4Path failed: %v", err)
	}
	if got != target {
		t.Fatalf("got %q, want %q", got, target)
	}

	// Symlink ancestor directory must be rejected
	realDir := filepath.Join(dir, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	linkDir := filepath.Join(dir, "linkdir")
	if err := os.Symlink(realDir, linkDir); err == nil {
		if _, err := PrepareOutputMP4Path(filepath.Join(linkDir, "out.mp4")); err == nil {
			t.Fatalf("expected symlink ancestor dir to be rejected")
		}
	}

	// Leaf symlink must be rejected
	realFile := filepath.Join(realDir, "target.mp4")
	if err := os.WriteFile(realFile, []byte("x"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	leafLink := filepath.Join(dir, "leaf.mp4")
	if err := os.Symlink(realFile, leafLink); err == nil {
		if _, err := PrepareOutputMP4Path(leafLink); err == nil {
			t.Fatalf("expected leaf symlink to be rejected")
		}
	}
}
