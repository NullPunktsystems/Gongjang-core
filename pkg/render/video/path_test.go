package video

import (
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
}
