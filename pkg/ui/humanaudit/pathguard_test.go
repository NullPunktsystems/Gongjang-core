package humanaudit

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHasPathTraversal(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"/tmp/audit/shot.png", false},
		{"dir/foo..bar/file.json", false},
		{"../escape", true},
		{"/tmp/ok/../../etc/passwd", true},
		{`a\..\b`, true},
		{"/tmp/bad\x00name", true},
	}
	for _, tc := range cases {
		if got := HasPathTraversal(tc.in); got != tc.want {
			t.Errorf("HasPathTraversal(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestIsWithinRoot(t *testing.T) {
	t.Parallel()
	if !IsWithinRoot("/tmp/audit", "/tmp/audit") {
		t.Fatalf("exact root should be within root")
	}
	if !IsWithinRoot("/tmp/audit", "/tmp/audit/sub/file.png") {
		t.Fatalf("child path should be within root")
	}
	if IsWithinRoot("/tmp/audit", "/tmp/audit2/file.png") {
		t.Fatalf("sibling prefix should NOT be within root")
	}
	if IsWithinRoot("/tmp/audit", "/etc/passwd") {
		t.Fatalf("/etc/passwd should NOT be within root")
	}
	if IsWithinRoot("", "/tmp/audit") || IsWithinRoot("/tmp/audit", "") {
		t.Fatalf("empty root or candidate should return false")
	}
}

func TestAllowedTempRootsAndVerifyTempContainedPath(t *testing.T) {
	t.Parallel()

	extra := t.TempDir()
	roots := AllowedTempRoots(extra, extra)
	if len(roots) == 0 {
		t.Fatalf("expected non-empty AllowedTempRoots")
	}

	okPath := filepath.Join(extra, "shots", "frame.png")
	got, err := VerifyTempContainedPath(okPath, extra)
	if err != nil {
		t.Fatalf("VerifyTempContainedPath valid path failed: %v", err)
	}
	if !IsWithinRoot(extra, got) {
		t.Fatalf("verified path %q not within %q", got, extra)
	}

	if _, err := VerifyTempContainedPath("/etc/passwd", extra); err == nil {
		t.Fatalf("expected /etc/passwd to be rejected")
	}
	if _, err := VerifyTempContainedPath(extra+"/../escape", extra); err == nil {
		t.Fatalf("expected raw traversal path to be rejected")
	}
	if _, err := VerifyTempContainedPath("/tmp/foo/../bar", extra); err == nil {
		t.Fatalf("expected raw /tmp/foo/../bar traversal path to be rejected")
	}

	// Symlink escape inside allowed root must be rejected.
	linkPath := filepath.Join(extra, "etc-link")
	if err := os.Symlink("/etc", linkPath); err == nil {
		if _, err := VerifyTempContainedPath(filepath.Join(linkPath, "passwd"), extra); err == nil {
			t.Fatalf("expected symlink escape to /etc/passwd to be rejected")
		}
	}

	// Pre-planted leaf symlink (even pointing inside allowed root) must be rejected (CVE-SWARM-2026-004).
	victimFile := filepath.Join(extra, "victim.txt")
	if err := os.WriteFile(victimFile, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write victim file: %v", err)
	}
	leafLink := filepath.Join(extra, "planted_leaf.png")
	if err := os.Symlink(victimFile, leafLink); err == nil {
		if _, err := VerifyTempContainedPath(leafLink, extra); err == nil {
			t.Fatalf("expected pre-planted leaf symlink to be rejected")
		}
	}
	danglingLink := filepath.Join(extra, "dangling_leaf.png")
	if err := os.Symlink(filepath.Join(extra, "nonexistent.png"), danglingLink); err == nil {
		if _, err := VerifyTempContainedPath(danglingLink, extra); err == nil {
			t.Fatalf("expected dangling leaf symlink to be rejected")
		}
	}
}

func TestSanitizeOutputDir(t *testing.T) {
	t.Parallel()

	extra := t.TempDir()
	out, err := SanitizeOutputDir(filepath.Join(extra, "run1"), "default_audit", extra)
	if err != nil {
		t.Fatalf("SanitizeOutputDir valid abs failed: %v", err)
	}
	if st, err := os.Stat(out); err != nil || !st.IsDir() {
		t.Fatalf("expected created directory at %q, err=%v", out, err)
	}

	defOut, err := SanitizeOutputDir("", "humanaudit_test_default")
	if err != nil {
		t.Fatalf("SanitizeOutputDir default failed: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(defOut) })
	if !IsWithinRoot(os.TempDir(), defOut) {
		t.Fatalf("default output dir %q not inside os.TempDir()", defOut)
	}

	if _, err := SanitizeOutputDir("../escape", "default_audit"); err == nil {
		t.Fatalf("expected traversal output dir to fail")
	}
	if _, err := SanitizeOutputDir("/etc/cron.d", "default_audit"); err == nil {
		t.Fatalf("expected /etc/cron.d output dir to fail")
	}
}
