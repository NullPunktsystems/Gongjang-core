// Package archguard enforces repository architecture limits, such as the
// per-file line cap.
package archguard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// DefaultMaxLines is the hard cap on lines per source file.
const DefaultMaxLines = 1000

// Config controls a line-cap check.
type Config struct {
	MaxLines        int
	Extensions      []string
	ExcludeSuffixes []string
	SkipDirs        []string
	IncludeTests    bool
	// Budget maps slash-separated relative paths to their recorded high-water
	// line count. Nil means strict: every file must be <= MaxLines.
	Budget map[string]int
}

// DefaultConfig returns the default strict configuration.
func DefaultConfig() Config {
	return Config{
		MaxLines: DefaultMaxLines,
		Extensions: []string{".go", ".ts", ".tsx", ".js", ".jsx", ".css", ".frag",
			".vert", ".comp", ".glsl", ".py", ".c", ".h", ".sh", ".nix"},
		ExcludeSuffixes: []string{"_generated.go", ".pb.go", "_string.go"},
		SkipDirs: []string{".git", ".worktrees", "node_modules", "vendor", "dist",
			"build", ".cache", ".unslop-anything", "third_party", "testdata"},
		IncludeTests: true,
	}
}

// Violation is a file over its limit.
type Violation struct {
	Path  string `json:"path"`
	Lines int    `json:"lines"`
	Limit int    `json:"limit"`
}

func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if c.MaxLines <= 0 {
		c.MaxLines = d.MaxLines
	}
	if c.Extensions == nil {
		c.Extensions = d.Extensions
	}
	if c.ExcludeSuffixes == nil {
		c.ExcludeSuffixes = d.ExcludeSuffixes
	}
	if c.SkipDirs == nil {
		c.SkipDirs = d.SkipDirs
	}
	return c
}

func (c Config) counts(name string) bool {
	if !c.IncludeTests && (strings.HasSuffix(name, "_test.go") ||
		strings.Contains(name, ".test.") || strings.Contains(name, ".spec.")) {
		return false
	}
	for _, s := range c.ExcludeSuffixes {
		if strings.HasSuffix(name, s) {
			return false
		}
	}
	ext := filepath.Ext(name)
	for _, e := range c.Extensions {
		if e == ext {
			return true
		}
	}
	return false
}

func (c Config) skipDir(name string) bool {
	for _, s := range c.SkipDirs {
		if s == name {
			return true
		}
	}
	return false
}

func countLines(data []byte) int {
	n := bytes.Count(data, []byte{'\n'})
	if len(data) > 0 && data[len(data)-1] != '\n' {
		n++
	}
	return n
}

// CheckDir walks root deterministically and returns sorted violations.
// Symlinks that resolve outside root are rejected with an error; symlinks
// to directories are not followed.
func CheckDir(root string, cfg Config) ([]Violation, error) {
	cfg = cfg.withDefaults()
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve root: %w", err)
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve root: %w", err)
	}
	var out []Violation
	err = filepath.WalkDir(realRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != realRoot && cfg.skipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !cfg.counts(d.Name()) {
			return nil
		}
		target := p
		if d.Type()&fs.ModeSymlink != 0 {
			target, err = filepath.EvalSymlinks(p)
			if err != nil {
				return fmt.Errorf("resolve symlink %s: %w", p, err)
			}
			if rel, rerr := filepath.Rel(realRoot, target); rerr != nil || rel == ".." ||
				strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return fmt.Errorf("symlink %s points outside root", p)
			}
			if fi, serr := os.Stat(target); serr != nil || fi.IsDir() {
				return nil
			}
		}
		data, err := os.ReadFile(target)
		if err != nil {
			return fmt.Errorf("read %s: %w", p, err)
		}
		rel, err := filepath.Rel(realRoot, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		n := countLines(data)
		limit := cfg.MaxLines
		if cfg.Budget != nil {
			if b, ok := cfg.Budget[rel]; ok && b > limit {
				limit = b
			}
		}
		if n > limit {
			out = append(out, Violation{Path: rel, Lines: n, Limit: limit})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// FormatViolations renders compiler-style diagnostics, one per line.
func FormatViolations(violations []Violation) string {
	var b strings.Builder
	for _, v := range violations {
		fmt.Fprintf(&b, "%s:%d: exceeds max %d lines (got %d) — split by concern or extract data to JSON\n",
			v.Path, v.Limit+1, v.Limit, v.Lines)
	}
	return b.String()
}

// LoadBudget reads a budget JSON file (path -> line count).
func LoadBudget(path string) (map[string]int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read budget: %w", err)
	}
	m := map[string]int{}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse budget %s: %w", path, err)
	}
	return m, nil
}

// WriteBudget records every file currently over cfg.MaxLines as a high-water
// mark. encoding/json sorts map keys, so output is deterministic.
func WriteBudget(path, root string, cfg Config) error {
	cfg.Budget = nil
	vs, err := CheckDir(root, cfg)
	if err != nil {
		return err
	}
	m := make(map[string]int, len(vs))
	for _, v := range vs {
		m[v.Path] = v.Lines
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("encode budget: %w", err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("write budget: %w", err)
	}
	return nil
}
