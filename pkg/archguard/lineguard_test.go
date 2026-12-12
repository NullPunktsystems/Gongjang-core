package archguard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, root, rel string, lines int) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.Repeat("x\n", lines)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckDir(t *testing.T) {
	root := t.TempDir()
	write(t, root, "ok.go", 1000)
	write(t, root, "z_big.go", 1001)
	write(t, root, "a/big.ts", 1420)
	write(t, root, "data.json", 5000)
	write(t, root, "README.md", 5000)
	write(t, root, "x_generated.go", 5000)
	write(t, root, "x.pb.go", 5000)
	write(t, root, ".worktrees/w/big.go", 5000)
	write(t, root, "node_modules/p/big.js", 5000)
	vs, err := CheckDir(root, DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 2 || vs[0].Path != "a/big.ts" || vs[1].Path != "z_big.go" {
		t.Fatalf("unexpected violations: %+v", vs)
	}
	if vs[0].Lines != 1420 || vs[0].Limit != 1000 {
		t.Fatalf("bad counts: %+v", vs[0])
	}
}

func TestSkipTests(t *testing.T) {
	root := t.TempDir()
	write(t, root, "big_test.go", 1500)
	cfg := DefaultConfig()
	if vs, _ := CheckDir(root, cfg); len(vs) != 1 {
		t.Fatalf("tests should be enforced: %+v", vs)
	}
	cfg.IncludeTests = false
	if vs, _ := CheckDir(root, cfg); len(vs) != 0 {
		t.Fatalf("tests should be skipped: %+v", vs)
	}
}

func TestBudgetRatchet(t *testing.T) {
	root := t.TempDir()
	write(t, root, "legacy.go", 1200)
	bp := filepath.Join(root, ".lineguard-budget.json")
	if err := WriteBudget(bp, root, DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	b, err := LoadBudget(bp)
	if err != nil || b["legacy.go"] != 1200 || len(b) != 1 {
		t.Fatalf("budget = %v, err %v", b, err)
	}
	cfg := DefaultConfig()
	cfg.Budget = b
	if vs, _ := CheckDir(root, cfg); len(vs) != 0 {
		t.Fatalf("at budget should pass: %+v", vs)
	}
	write(t, root, "legacy.go", 1201)
	vs, _ := CheckDir(root, cfg)
	if len(vs) != 1 || vs[0].Limit != 1200 {
		t.Fatalf("growth should fail: %+v", vs)
	}
	write(t, root, "legacy.go", 900)
	write(t, root, "fresh.go", 1001)
	vs, _ = CheckDir(root, cfg)
	if len(vs) != 1 || vs[0].Path != "fresh.go" {
		t.Fatalf("new big file should fail: %+v", vs)
	}
	cfg.Budget = nil
	write(t, root, "legacy.go", 1200)
	if vs, _ := CheckDir(root, cfg); len(vs) != 2 {
		t.Fatalf("strict should fail both: %+v", vs)
	}
}

func TestSymlinkOutsideRoot(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	write(t, outside, "o.go", 3)
	if err := os.Symlink(filepath.Join(outside, "o.go"), filepath.Join(root, "link.go")); err != nil {
		t.Skip("symlinks unsupported")
	}
	if _, err := CheckDir(root, DefaultConfig()); err == nil {
		t.Fatal("expected error for escaping symlink")
	}
}

func TestFormatViolations(t *testing.T) {
	got := FormatViolations([]Violation{{Path: "a/b.go", Lines: 1420, Limit: 1000}})
	want := "a/b.go:1001: exceeds max 1000 lines (got 1420) — split by concern or extract data to JSON\n"
	if got != want {
		t.Fatalf("got %q", got)
	}
}

func TestLoadBudgetErrors(t *testing.T) {
	if _, err := LoadBudget(filepath.Join(t.TempDir(), "none.json")); err == nil {
		t.Fatal("expected missing-file error")
	}
	p := filepath.Join(t.TempDir(), "b.json")
	_ = os.WriteFile(p, []byte("{bad"), 0o644)
	if _, err := LoadBudget(p); err == nil {
		t.Fatal("expected parse error")
	}
}
