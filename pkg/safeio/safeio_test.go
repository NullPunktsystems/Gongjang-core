package safeio

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestValidateSafePath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		path    string
		wantErr bool
	}{
		{"relative file", "out/board.gbr", false},
		{"absolute", "/tmp/x/y.txt", false},
		{"dots in name", "a/b..c/file.v1..txt", false},
		{"single dot", "./a/./b", false},
		{"empty", "", true},
		{"blank", "   ", true},
		{"nul", "a\x00b", true},
		{"parent", "../etc/passwd", true},
		{"mid parent", "a/../../b", true},
		{"backslash parent", `a\..\b`, true},
		{"trailing parent", "a/b/..", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := ValidateSafePath(tt.path)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ValidateSafePath(%q) err=%v, wantErr=%v", tt.path, err, tt.wantErr)
			}
			if err != nil && !errors.Is(err, ErrUnsafePath) {
				t.Fatalf("error %v does not wrap ErrUnsafePath", err)
			}
		})
	}
}

func TestValidateStem(t *testing.T) {
	t.Parallel()
	good := []string{"board-1", "A_b.c", "x"}
	bad := []string{"", ".", "..", "a..b", "a/b", `a\b`, "a b", "ünï", strings.Repeat("a", MaxStemLen+1)}
	for _, s := range good {
		if err := ValidateStem(s); err != nil {
			t.Errorf("ValidateStem(%q) = %v, want nil", s, err)
		}
	}
	for _, s := range bad {
		if err := ValidateStem(s); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("ValidateStem(%q) = %v, want ErrUnsafePath", s, err)
		}
	}
}

func TestRejectSymlinkAncestors(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(realDir, link); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	if err := RejectSymlinkAncestors(filepath.Join(realDir, "missing", "file")); err != nil {
		t.Fatalf("plain path rejected: %v", err)
	}
	if err := RejectSymlinkAncestors(filepath.Join(link, "missing", "file")); !errors.Is(err, ErrSymlink) {
		t.Fatalf("symlinked ancestor: got %v, want ErrSymlink", err)
	}
	if err := RejectSymlinkAncestors(link); !errors.Is(err, ErrSymlink) {
		t.Fatalf("symlink leaf: got %v, want ErrSymlink", err)
	}
}

func TestEnsureSafeDir(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	got, err := EnsureSafeDir(filepath.Join(root, "a", "b"))
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(got); err != nil || !info.IsDir() {
		t.Fatalf("dir not created: %v", err)
	}

	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureSafeDir(file); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("file as dir: got %v, want ErrUnsafePath", err)
	}
	if _, err := EnsureSafeDir(root + "/../x"); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("traversal: got %v", err)
	}
}

func TestWriteFileInDir(t *testing.T) {
	t.Parallel()
	dir, err := EnsureSafeDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path, err := WriteFileInDir(dir, "x.txt", []byte("hi"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "hi" {
		t.Fatalf("content = %q", b)
	}
	for _, name := range []string{"", ".", "..", "a/b", `a\b`, "a\x00"} {
		if _, err := WriteFileInDir(dir, name, nil, 0); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("filename %q: got %v, want ErrUnsafePath", name, err)
		}
	}
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(dir, "evil")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	if _, err := WriteFileInDir(dir, "evil", []byte("pwn"), 0); !errors.Is(err, ErrSymlink) {
		t.Fatalf("symlink target: got %v, want ErrSymlink", err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("victim overwritten: %q", b)
	}
}

func TestWriteFileAtomic(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	path := filepath.Join(root, "nested", "dir", "out.json")

	if err := WriteFileAtomic(path, []byte("v1"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(path, []byte("v2"), 0o640); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "v2" {
		t.Fatalf("content = %q, err = %v", b, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o640 {
		t.Fatalf("perm = %o, want 640", got)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("leftover temp files: %v", entries)
	}
}

func TestWriteFileAtomicDefaultPerm(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "f")
	if err := WriteFileAtomic(path, nil, 0); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != DefaultFilePerm {
		t.Fatalf("perm = %o", info.Mode().Perm())
	}
	// Overwriting with stricter or custom permissions applies fchmod on temp descriptor before rename.
	if err := WriteFileAtomic(path, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	info2, err := os.Stat(path)
	if err != nil || info2.Mode().Perm() != 0o600 {
		t.Fatalf("after overwrite perm = %v, err = %v", info2, err)
	}
}

func TestWriteFileAtomicRejects(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outside := t.TempDir()
	victim := filepath.Join(outside, "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "dirlink")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	if err := os.Symlink(victim, filepath.Join(root, "filelink")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "adir"), 0o700); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		path string
		want error
	}{
		{"traversal", root + "/x/../../escape", ErrUnsafePath},
		{"symlinked dir", filepath.Join(root, "dirlink", "victim"), ErrSymlink},
		{"symlinked file", filepath.Join(root, "filelink"), ErrSymlink},
		{"directory target", filepath.Join(root, "adir"), ErrNotRegular},
		{"empty", "", ErrUnsafePath},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := WriteFileAtomic(tt.path, []byte("pwn"), 0); !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		})
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("victim overwritten: %q", b)
	}
}

func TestWriteFileAtomicConcurrent(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "race.txt")
	const writers = 8
	payload := func(i int) []byte { return bytes.Repeat([]byte(fmt.Sprintf("%d", i)), 4096) }

	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- WriteFileAtomic(path, payload(i), 0)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := range writers {
		if bytes.Equal(got, payload(i)) {
			return
		}
	}
	t.Fatalf("final content is torn (len %d)", len(got))
}

func TestReadFileBounded(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	file := filepath.Join(root, "f.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := ReadFileBounded(file, 5)
	if err != nil || string(got) != "hello" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := ReadFileBounded(file, 4); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("limit: got %v, want ErrTooLarge", err)
	}
	if _, err := ReadFileBounded(file, 0); err == nil {
		t.Fatal("zero limit accepted")
	}
	if _, err := ReadFileBounded(root, 10); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("dir: got %v, want ErrNotRegular", err)
	}
	if _, err := ReadFileBounded(filepath.Join(root, "missing"), 10); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing: got %v", err)
	}
	if _, err := ReadFileBounded("a/../f", 10); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("traversal: got %v", err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(file, link); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	if _, err := ReadFileBounded(link, 10); !errors.Is(err, ErrSymlink) {
		t.Fatalf("symlink: got %v, want ErrSymlink", err)
	}
}
