package loccount_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/loccount"
)

func TestCountDir_LanguagesAndComments(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	writeTestFile(t, root, "main.go", strings.Join([]string{
		"// package comment",
		"package main",
		"",
		"/* multi-line",
		"   block comment */",
		"func main() {",
		`	url := "https://example.com/a//b"`,
		"	println(url) // trailing comment",
		"}",
		"",
	}, "\n"))

	writeTestFile(t, root, "shader.frag", strings.Join([]string{
		"// GLSL fragment shader",
		"#version 450",
		"/* block",
		"comment */",
		"void main() {}",
		"",
	}, "\n"))

	writeTestFile(t, root, "app.js", strings.Join([]string{
		"// js comment",
		"const x = 1;",
		"/* inline */ const y = 2;",
		"",
	}, "\n"))

	writeTestFile(t, root, "index.html", strings.Join([]string{
		"<!-- header comment -->",
		"<div>hello</div>",
		"<!-- multi",
		"line -->",
		"",
	}, "\n"))

	writeTestFile(t, root, "flake.nix", strings.Join([]string{
		"# nix comment",
		"/* nix block */",
		"{",
		`  description = "test";`,
		"}",
		"",
	}, "\n"))

	writeTestFile(t, root, "config.json", strings.Join([]string{
		"{",
		`  "enabled": true`,
		"}",
		"",
	}, "\n"))

	writeTestFile(t, root, "script.py", strings.Join([]string{
		"# python comment",
		"x = 42",
		"",
	}, "\n"))

	writeTestFile(t, root, "schema.sql", strings.Join([]string{
		"-- sql comment",
		"SELECT 1;",
		"",
	}, "\n"))

	rep, err := loccount.CountDir(root)
	if err != nil {
		t.Fatalf("CountDir(%q) error = %v", root, err)
	}

	wantByLang := map[string]loccount.LangStat{
		"Go":        {Language: "Go", Files: 1, CodeLines: 5, CommentLines: 3, BlankLines: 1, TotalLines: 9},
		"C/GLSL":    {Language: "C/GLSL", Files: 1, CodeLines: 2, CommentLines: 3, BlankLines: 0, TotalLines: 5},
		"Web":       {Language: "Web", Files: 2, CodeLines: 3, CommentLines: 4, BlankLines: 0, TotalLines: 7},
		"Nix/Shell": {Language: "Nix/Shell", Files: 1, CodeLines: 3, CommentLines: 2, BlankLines: 0, TotalLines: 5},
		"JSON":      {Language: "JSON", Files: 1, CodeLines: 3, CommentLines: 0, BlankLines: 0, TotalLines: 3},
		"Python":    {Language: "Python", Files: 1, CodeLines: 1, CommentLines: 1, BlankLines: 0, TotalLines: 2},
		"SQL":       {Language: "SQL", Files: 1, CodeLines: 1, CommentLines: 1, BlankLines: 0, TotalLines: 2},
	}

	if len(rep.Languages) != len(wantByLang) {
		t.Fatalf("len(Languages) = %d, want %d (%+v)", len(rep.Languages), len(wantByLang), rep.Languages)
	}

	for _, got := range rep.Languages {
		want, ok := wantByLang[got.Language]
		if !ok {
			t.Errorf("unexpected language %q", got.Language)
			continue
		}
		if got != want {
			t.Errorf("lang %s = %+v, want %+v", got.Language, got, want)
		}
	}

	if rep.Files != 8 || rep.CodeLines != 18 || rep.CommentLines != 14 || rep.BlankLines != 1 || rep.TotalLines != 33 {
		t.Errorf("totals = %+v, want files=8 code=18 comment=14 blank=1 total=33", rep)
	}
}

func TestCountDir_SkipsIgnoredDirsBinariesLockfilesAndMarkdown(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	writeTestFile(t, root, "main.go", "package main\nfunc main() {}\n")
	writeTestFile(t, root, "README.md", "# Title\n\nSome markdown text\n")
	writeTestFile(t, root, "go.sum", "example.com/mod v1.0.0 h1:abc=\n")
	writeTestFile(t, root, "flake.lock", `{"nodes": {}}`+"\n")
	writeTestFile(t, root, "package-lock.json", `{"lockfileVersion": 3}`+"\n")
	writeTestFile(t, root, "bundle.min.js", "var a=1;var b=2;\n")
	writeTestFile(t, root, "shader.spv", "not actually source")
	writeTestFile(t, root, "image.png", "fake png")
	writeTestFile(t, root, "model.obj.gz", "fake gzip")
	writeTestFile(t, root, "binary.go", string([]byte{'p', 'a', 'c', 0x00, 'k'}))
	writeTestFile(t, root, "badutf8.go", string([]byte{0xff, 0xfe, 0xfd}))

	for _, dir := range []string{".git", ".worktrees", "node_modules", "vendor", "dist", "build", ".cache"} {
		writeTestFile(t, root, filepath.Join(dir, "ignored.go"), "package ignored\nfunc f() {}\n")
	}

	rep, err := loccount.CountDir(root)
	if err != nil {
		t.Fatalf("CountDir(%q) error = %v", root, err)
	}

	if rep.Files != 1 || rep.CodeLines != 2 {
		t.Fatalf("got files=%d code=%d, want files=1 code=2 (report=%+v)", rep.Files, rep.CodeLines, rep)
	}
}

func TestFormatReadmeBlock(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		rep  loccount.Report
		want string
	}{
		{
			name: "three languages with comma formatting",
			rep: loccount.Report{
				Files:     164,
				CodeLines: 42180,
				Languages: []loccount.LangStat{
					{Language: "Go", CodeLines: 38410},
					{Language: "C/GLSL", CodeLines: 2140},
					{Language: "Nix/Shell", CodeLines: 1630},
				},
			},
			want: "<!-- LOC:START -->\n> **Codebase:** 42,180 lines of code (38,410 Go · 2,140 C/GLSL · 1,630 Nix/Shell) across 164 source files\n<!-- LOC:END -->",
		},
		{
			name: "more than four languages folds remainder into Other",
			rep: loccount.Report{
				Files:     10,
				CodeLines: 1000,
				Languages: []loccount.LangStat{
					{Language: "Go", CodeLines: 600},
					{Language: "C/GLSL", CodeLines: 200},
					{Language: "Web", CodeLines: 100},
					{Language: "JSON", CodeLines: 60},
					{Language: "SQL", CodeLines: 40},
				},
			},
			want: "<!-- LOC:START -->\n> **Codebase:** 1,000 lines of code (600 Go · 200 C/GLSL · 100 Web · 100 Other) across 10 source files\n<!-- LOC:END -->",
		},
		{
			name: "empty repository",
			rep:  loccount.Report{Languages: []loccount.LangStat{}},
			want: "<!-- LOC:START -->\n> **Codebase:** 0 lines of code across 0 source files\n<!-- LOC:END -->",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := loccount.FormatReadmeBlock(tt.rep)
			if got != tt.want {
				t.Errorf("FormatReadmeBlock() =\n%s\nwant:\n%s", got, tt.want)
			}
			if strings.Contains(got, "shields.io") {
				t.Errorf("output must not contain shields.io URLs: %s", got)
			}
		})
	}
}

func TestUpdateReadme_InsertReplaceAndIdempotent(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	readmePath := filepath.Join(root, "README.md")
	initial := "# Example Project\n\nA crisp industrial tool.\n"
	writeTestFile(t, root, "README.md", initial)

	rep1 := loccount.Report{
		Root:      root,
		Files:     12,
		CodeLines: 1250,
		Languages: []loccount.LangStat{
			{Language: "Go", CodeLines: 1250},
		},
	}

	changed, err := loccount.UpdateReadme(readmePath, rep1)
	if err != nil {
		t.Fatalf("first UpdateReadme error = %v", err)
	}
	if !changed {
		t.Fatal("first UpdateReadme changed = false, want true")
	}

	afterFirst, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatalf("read README after first update: %v", err)
	}
	wantFirst := "# Example Project\n\n" +
		"<!-- LOC:START -->\n" +
		"> **Codebase:** 1,250 lines of code (1,250 Go) across 12 source files\n" +
		"<!-- LOC:END -->\n\n" +
		"A crisp industrial tool.\n"
	if string(afterFirst) != wantFirst {
		t.Fatalf("after first update =\n%q\nwant:\n%q", string(afterFirst), wantFirst)
	}

	// Second run with same report must be idempotent.
	changed, err = loccount.UpdateReadme(readmePath, rep1)
	if err != nil {
		t.Fatalf("second UpdateReadme error = %v", err)
	}
	if changed {
		t.Fatal("second UpdateReadme changed = true, want false")
	}

	// CheckReadme must report up to date.
	ok, err := loccount.CheckReadme(readmePath, rep1)
	if err != nil {
		t.Fatalf("CheckReadme error = %v", err)
	}
	if !ok {
		t.Fatal("CheckReadme = false, want true")
	}

	// Updating with new counts replaces block in-place.
	rep2 := loccount.Report{
		Root:      root,
		Files:     15,
		CodeLines: 1800,
		Languages: []loccount.LangStat{
			{Language: "Go", CodeLines: 1500},
			{Language: "C/GLSL", CodeLines: 300},
		},
	}

	ok, err = loccount.CheckReadme(readmePath, rep2)
	if err != nil {
		t.Fatalf("CheckReadme stale error = %v", err)
	}
	if ok {
		t.Fatal("CheckReadme stale = true, want false")
	}

	changed, err = loccount.UpdateReadme(readmePath, rep2)
	if err != nil {
		t.Fatalf("third UpdateReadme error = %v", err)
	}
	if !changed {
		t.Fatal("third UpdateReadme changed = false, want true")
	}

	afterThird, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatalf("read README after third update: %v", err)
	}
	if !strings.Contains(string(afterThird), "1,800 lines of code (1,500 Go · 300 C/GLSL) across 15 source files") {
		t.Errorf("unexpected updated README:\n%s", string(afterThird))
	}
}

func TestUpdateReadme_PathSafety(t *testing.T) {
	t.Parallel()

	parent := t.TempDir()
	root := filepath.Join(parent, "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	outside := filepath.Join(parent, "outside.md")
	if err := os.WriteFile(outside, []byte("# Outside\n"), 0o644); err != nil {
		t.Fatalf("write outside: %v", err)
	}

	rep := loccount.Report{Root: root}

	// Reject explicit .. traversal.
	if _, err := loccount.UpdateReadme(filepath.Join(root, "..", "outside.md"), rep); err == nil {
		t.Error("expected error for .. traversal, got nil")
	}

	// Reject direct path outside root.
	if _, err := loccount.UpdateReadme(outside, rep); err == nil {
		t.Error("expected error for path outside root, got nil")
	}

	// Reject symlink pointing outside root.
	linkPath := filepath.Join(root, "README.md")
	if err := os.Symlink(outside, linkPath); err != nil {
		t.Fatalf("create symlink: %v", err)
	}
	if _, err := loccount.UpdateReadme(linkPath, rep); err == nil {
		t.Error("expected error for escaping symlink, got nil")
	}
}

func writeTestFile(t *testing.T, root string, rel string, content string) {
	t.Helper()
	full := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", filepath.Dir(full), err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %q: %v", full, err)
	}
}
