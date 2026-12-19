package server

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSignOffReadRegularFileNoFollowRejectsSymlinkAndOversized(t *testing.T) {
	dir := t.TempDir()
	realFile := filepath.Join(dir, "real.step")
	if err := os.WriteFile(realFile, []byte("ISO-10303-21;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkFile := filepath.Join(dir, "link.step")
	if err := os.Symlink(realFile, linkFile); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	if _, err := readRegularFileNoFollow(linkFile, 1024); err == nil {
		t.Fatalf("expected symlink to be rejected")
	}
	if _, err := readRegularFileNoFollow(realFile, 4); err == nil {
		t.Fatalf("expected oversized file to be rejected")
	}
	got, err := readRegularFileNoFollow(realFile, 1024)
	if err != nil || string(got) != "ISO-10303-21;\n" {
		t.Fatalf("expected regular file read to succeed, got %q err=%v", string(got), err)
	}
	if _, _, _, err := ComputeBundleDigests(linkFile, realFile); err == nil {
		t.Fatalf("expected ComputeBundleDigests to reject symlink stepPath")
	}
}
