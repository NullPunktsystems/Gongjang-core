// Package loccount counts source lines of code across a repository and
// maintains an idempotent, dependency-free README summary header.
package loccount

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// LangStat holds line and file totals for a single recognized language.
type LangStat struct {
	Language     string `json:"language"`
	Files        int    `json:"files"`
	CodeLines    int    `json:"code_lines"`
	CommentLines int    `json:"comment_lines"`
	BlankLines   int    `json:"blank_lines"`
	TotalLines   int    `json:"total_lines"`
}

// Report aggregates line counts across all recognized source files under Root.
type Report struct {
	Root         string     `json:"root"`
	Languages    []LangStat `json:"languages"`
	Files        int        `json:"files"`
	CodeLines    int        `json:"code_lines"`
	CommentLines int        `json:"comment_lines"`
	BlankLines   int        `json:"blank_lines"`
	TotalLines   int        `json:"total_lines"`
}

type commentStyle struct {
	linePrefix  string
	blockStart  string
	blockEnd    string
	doubleQuote bool
	singleQuote bool
	backtick    bool
}

type langSpec struct {
	name  string
	style commentStyle
}

var skipDirs = map[string]struct{}{
	".git":             {},
	".worktrees":       {},
	".unslop-anything": {},
	"node_modules":     {},
	"vendor":           {},
	"dist":             {},
	"build":            {},
	".cache":           {},
	".direnv":          {},
	"__pycache__":      {},
}

var skipFileNames = map[string]struct{}{
	"go.sum":            {},
	"flake.lock":        {},
	"package-lock.json": {},
	"yarn.lock":         {},
	"pnpm-lock.yaml":    {},
	"cargo.lock":        {},
}

var skipExts = map[string]struct{}{
	".spv":   {},
	".png":   {},
	".jpg":   {},
	".jpeg":  {},
	".gif":   {},
	".webp":  {},
	".ico":   {},
	".mp4":   {},
	".mov":   {},
	".webm":  {},
	".mp3":   {},
	".wav":   {},
	".gz":    {},
	".zip":   {},
	".tar":   {},
	".woff":  {},
	".woff2": {},
	".ttf":   {},
	".otf":   {},
	".stl":   {},
	".step":  {},
	".stp":   {},
	".iges":  {},
	".igs":   {},
	".pdf":   {},
	".wasm":  {},
	".exe":   {},
	".so":    {},
	".dylib": {},
	".a":     {},
	".o":     {},
}

var (
	cLikeStyle = commentStyle{
		linePrefix:  "//",
		blockStart:  "/*",
		blockEnd:    "*/",
		doubleQuote: true,
		singleQuote: true,
	}
	goStyle = commentStyle{
		linePrefix:  "//",
		blockStart:  "/*",
		blockEnd:    "*/",
		doubleQuote: true,
		singleQuote: true,
		backtick:    true,
	}
	cssStyle = commentStyle{
		blockStart:  "/*",
		blockEnd:    "*/",
		doubleQuote: true,
		singleQuote: true,
	}
	htmlStyle = commentStyle{
		blockStart: "<!--",
		blockEnd:   "-->",
	}
	hashStyle = commentStyle{
		linePrefix:  "#",
		doubleQuote: true,
		singleQuote: true,
	}
	nixStyle = commentStyle{
		linePrefix:  "#",
		blockStart:  "/*",
		blockEnd:    "*/",
		doubleQuote: true,
	}
	sqlStyle = commentStyle{
		linePrefix:  "--",
		blockStart:  "/*",
		blockEnd:    "*/",
		doubleQuote: true,
		singleQuote: true,
	}
	jsonStyle = commentStyle{}
)

var extToLang = map[string]langSpec{
	".go":   {name: "Go", style: goStyle},
	".c":    {name: "C/GLSL", style: cLikeStyle},
	".h":    {name: "C/GLSL", style: cLikeStyle},
	".vert": {name: "C/GLSL", style: cLikeStyle},
	".frag": {name: "C/GLSL", style: cLikeStyle},
	".comp": {name: "C/GLSL", style: cLikeStyle},
	".glsl": {name: "C/GLSL", style: cLikeStyle},
	".html": {name: "Web", style: htmlStyle},
	".css":  {name: "Web", style: cssStyle},
	".js":   {name: "Web", style: goStyle},
	".ts":   {name: "Web", style: goStyle},
	".tsx":  {name: "Web", style: goStyle},
	".jsx":  {name: "Web", style: goStyle},
	".json": {name: "JSON", style: jsonStyle},
	".nix":  {name: "Nix/Shell", style: nixStyle},
	".sh":   {name: "Nix/Shell", style: hashStyle},
	".bash": {name: "Nix/Shell", style: hashStyle},
	".py":   {name: "Python", style: hashStyle},
	".sql":  {name: "SQL", style: sqlStyle},
}

// CountDir walks root deterministically and counts source lines of code
// across all recognized text source files.
func CountDir(root string) (Report, error) {
	if strings.TrimSpace(root) == "" {
		return Report{}, errors.New("root path must not be empty")
	}

	absRoot, err := filepath.Abs(root)
	if err != nil {
		return Report{}, fmt.Errorf("resolve root %q: %w", root, err)
	}

	info, err := os.Stat(absRoot)
	if err != nil {
		return Report{}, fmt.Errorf("stat root %q: %w", absRoot, err)
	}
	if !info.IsDir() {
		return Report{}, fmt.Errorf("root %q is not a directory", absRoot)
	}

	byLang := map[string]*LangStat{}

	walkErr := filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		name := d.Name()
		if d.IsDir() {
			if path != absRoot {
				if _, skip := skipDirs[name]; skip {
					return filepath.SkipDir
				}
			}
			return nil
		}

		// Skip symlinks and non-regular files to avoid escaping root or double-counting.
		if d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}

		spec, ok := classifyFile(name)
		if !ok {
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %q: %w", path, err)
		}
		if isBinaryOrInvalidUTF8(data) {
			return nil
		}

		code, comment, blank, total := countLines(data, spec.style)
		stat := byLang[spec.name]
		if stat == nil {
			stat = &LangStat{Language: spec.name}
			byLang[spec.name] = stat
		}
		stat.Files++
		stat.CodeLines += code
		stat.CommentLines += comment
		stat.BlankLines += blank
		stat.TotalLines += total

		return nil
	})
	if walkErr != nil {
		return Report{}, fmt.Errorf("walk %q: %w", absRoot, walkErr)
	}

	langs := make([]LangStat, 0, len(byLang))
	rep := Report{
		Root:      absRoot,
		Languages: langs,
	}
	for _, s := range byLang {
		langs = append(langs, *s)
		rep.Files += s.Files
		rep.CodeLines += s.CodeLines
		rep.CommentLines += s.CommentLines
		rep.BlankLines += s.BlankLines
		rep.TotalLines += s.TotalLines
	}

	sort.Slice(langs, func(i, j int) bool {
		if langs[i].CodeLines != langs[j].CodeLines {
			return langs[i].CodeLines > langs[j].CodeLines
		}
		return langs[i].Language < langs[j].Language
	})
	rep.Languages = langs

	return rep, nil
}

func classifyFile(name string) (langSpec, bool) {
	lower := strings.ToLower(name)
	if _, skip := skipFileNames[lower]; skip {
		return langSpec{}, false
	}
	if strings.HasSuffix(lower, ".min.js") || strings.HasSuffix(lower, ".min.css") || strings.HasSuffix(lower, ".obj.gz") {
		return langSpec{}, false
	}

	ext := filepath.Ext(lower)
	if _, skip := skipExts[ext]; skip {
		return langSpec{}, false
	}

	spec, ok := extToLang[ext]
	return spec, ok
}

func isBinaryOrInvalidUTF8(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return true
	}
	return !utf8.Valid(data)
}

func countLines(data []byte, style commentStyle) (code, comment, blank, total int) {
	if len(data) == 0 {
		return 0, 0, 0, 0
	}

	content := string(data)
	content = strings.TrimSuffix(content, "\n")
	lines := strings.Split(content, "\n")

	inBlock := false
	inBacktick := false

	for _, raw := range lines {
		line := strings.TrimSuffix(raw, "\r")
		total++

		if strings.TrimSpace(line) == "" {
			blank++
			continue
		}

		hasCode, hasComment := scanLine(line, style, &inBlock, &inBacktick)
		switch {
		case hasCode:
			code++
		case hasComment:
			comment++
		default:
			blank++
		}
	}

	return code, comment, blank, total
}

func scanLine(line string, style commentStyle, inBlock *bool, inBacktick *bool) (hasCode, hasComment bool) {
	var quote byte
	n := len(line)

	for i := 0; i < n; {
		if *inBlock {
			hasComment = true
			if style.blockEnd != "" && strings.HasPrefix(line[i:], style.blockEnd) {
				*inBlock = false
				i += len(style.blockEnd)
				continue
			}
			i++
			continue
		}

		if *inBacktick {
			hasCode = true
			if line[i] == '`' {
				*inBacktick = false
			}
			i++
			continue
		}

		if quote != 0 {
			hasCode = true
			if line[i] == '\\' && i+1 < n {
				i += 2
				continue
			}
			if line[i] == quote {
				quote = 0
			}
			i++
			continue
		}

		ch := line[i]
		if ch == ' ' || ch == '\t' {
			i++
			continue
		}

		if style.linePrefix != "" && strings.HasPrefix(line[i:], style.linePrefix) {
			hasComment = true
			return hasCode, hasComment
		}

		if style.blockStart != "" && strings.HasPrefix(line[i:], style.blockStart) {
			hasComment = true
			*inBlock = true
			i += len(style.blockStart)
			continue
		}

		if ch == '"' && style.doubleQuote {
			hasCode = true
			quote = '"'
			i++
			continue
		}
		if ch == '\'' && style.singleQuote {
			hasCode = true
			quote = '\''
			i++
			continue
		}
		if ch == '`' && style.backtick {
			hasCode = true
			*inBacktick = true
			i++
			continue
		}

		hasCode = true
		i++
	}

	return hasCode, hasComment
}
