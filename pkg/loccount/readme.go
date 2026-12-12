package loccount

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	// MarkerStart opens the managed LOC summary block in README files.
	MarkerStart = "<!-- LOC:START -->"
	// MarkerEnd closes the managed LOC summary block in README files.
	MarkerEnd = "<!-- LOC:END -->"

	maxBreakdownLangs = 4
)

// FormatReadmeBlock renders a single-line industrial README summary block
// wrapped in LOC:START and LOC:END HTML comments.
func FormatReadmeBlock(rep Report) string {
	nonZero := make([]LangStat, 0, len(rep.Languages))
	for _, s := range rep.Languages {
		if s.CodeLines > 0 {
			nonZero = append(nonZero, s)
		}
	}

	sort.Slice(nonZero, func(i, j int) bool {
		if nonZero[i].CodeLines != nonZero[j].CodeLines {
			return nonZero[i].CodeLines > nonZero[j].CodeLines
		}
		return nonZero[i].Language < nonZero[j].Language
	})

	parts := make([]string, 0, maxBreakdownLangs)
	if len(nonZero) <= maxBreakdownLangs {
		for _, s := range nonZero {
			parts = append(parts, fmt.Sprintf("%s %s", formatInt(s.CodeLines), s.Language))
		}
	} else {
		for _, s := range nonZero[:maxBreakdownLangs-1] {
			parts = append(parts, fmt.Sprintf("%s %s", formatInt(s.CodeLines), s.Language))
		}
		otherLines := 0
		for _, s := range nonZero[maxBreakdownLangs-1:] {
			otherLines += s.CodeLines
		}
		parts = append(parts, fmt.Sprintf("%s Other", formatInt(otherLines)))
	}

	lineWord := "lines"
	if rep.CodeLines == 1 {
		lineWord = "line"
	}
	fileWord := "files"
	if rep.Files == 1 {
		fileWord = "file"
	}

	var summary string
	if len(parts) > 0 {
		summary = fmt.Sprintf(
			"> **Codebase:** %s %s of code (%s) across %s source %s",
			formatInt(rep.CodeLines),
			lineWord,
			strings.Join(parts, " · "),
			formatInt(rep.Files),
			fileWord,
		)
	} else {
		summary = fmt.Sprintf(
			"> **Codebase:** %s %s of code across %s source %s",
			formatInt(rep.CodeLines),
			lineWord,
			formatInt(rep.Files),
			fileWord,
		)
	}

	return MarkerStart + "\n" + summary + "\n" + MarkerEnd
}

// UpdateReadme inserts or replaces the managed LOC summary block in readmePath.
// It returns changed=false without modifying the file when the content is already up to date.
func UpdateReadme(readmePath string, rep Report) (bool, error) {
	safePath, err := validateReadmePath(readmePath, rep.Root)
	if err != nil {
		return false, err
	}

	info, err := os.Stat(safePath)
	if err != nil {
		return false, fmt.Errorf("stat readme %q: %w", safePath, err)
	}

	raw, err := os.ReadFile(safePath)
	if err != nil {
		return false, fmt.Errorf("read readme %q: %w", safePath, err)
	}

	original := string(raw)
	updated, err := applyReadmeBlock(original, FormatReadmeBlock(rep))
	if err != nil {
		return false, err
	}
	if updated == original {
		return false, nil
	}

	if err := os.WriteFile(safePath, []byte(updated), info.Mode().Perm()); err != nil {
		return false, fmt.Errorf("write readme %q: %w", safePath, err)
	}

	return true, nil
}

// CheckReadme reports whether readmePath already contains an up-to-date LOC summary block.
func CheckReadme(readmePath string, rep Report) (bool, error) {
	safePath, err := validateReadmePath(readmePath, rep.Root)
	if err != nil {
		return false, err
	}

	raw, err := os.ReadFile(safePath)
	if err != nil {
		return false, fmt.Errorf("read readme %q: %w", safePath, err)
	}

	original := string(raw)
	if !strings.Contains(original, MarkerStart) || !strings.Contains(original, MarkerEnd) {
		return false, nil
	}

	updated, err := applyReadmeBlock(original, FormatReadmeBlock(rep))
	if err != nil {
		return false, err
	}

	return updated == original, nil
}

func applyReadmeBlock(content string, block string) (string, error) {
	startIdx := strings.Index(content, MarkerStart)
	endIdx := strings.Index(content, MarkerEnd)

	if startIdx >= 0 || endIdx >= 0 {
		if startIdx < 0 || endIdx < 0 || endIdx < startIdx {
			return "", errors.New("malformed LOC markers in README")
		}
		afterEnd := endIdx + len(MarkerEnd)
		return content[:startIdx] + block + content[afterEnd:], nil
	}

	if strings.TrimSpace(content) == "" {
		return block + "\n", nil
	}

	lines := strings.Split(content, "\n")
	h1Idx := -1
	for i, line := range lines {
		trimmed := strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(trimmed, "# ") {
			h1Idx = i
			break
		}
	}

	if h1Idx < 0 {
		return block + "\n\n" + strings.TrimLeft(content, "\r\n"), nil
	}

	prefix := strings.Join(lines[:h1Idx+1], "\n")
	restIdx := h1Idx + 1
	for restIdx < len(lines) && strings.TrimSpace(lines[restIdx]) == "" {
		restIdx++
	}

	if restIdx >= len(lines) {
		return prefix + "\n\n" + block + "\n", nil
	}

	suffix := strings.Join(lines[restIdx:], "\n")
	return prefix + "\n\n" + block + "\n\n" + suffix, nil
}

func validateReadmePath(readmePath string, root string) (string, error) {
	if strings.TrimSpace(readmePath) == "" {
		return "", errors.New("readme path must not be empty")
	}
	if strings.ContainsRune(readmePath, 0) {
		return "", errors.New("readme path contains NUL byte")
	}

	if hasDotDotSegment(readmePath) {
		return "", fmt.Errorf("readme path %q must not contain parent traversal", readmePath)
	}

	absReadme, err := filepath.Abs(readmePath)
	if err != nil {
		return "", fmt.Errorf("resolve readme path %q: %w", readmePath, err)
	}

	resolvedReadme, err := filepath.EvalSymlinks(absReadme)
	if err != nil {
		return "", fmt.Errorf("resolve readme symlinks %q: %w", absReadme, err)
	}

	if root != "" {
		absRoot, err := filepath.Abs(root)
		if err != nil {
			return "", fmt.Errorf("resolve root %q: %w", root, err)
		}
		resolvedRoot, err := filepath.EvalSymlinks(absRoot)
		if err != nil {
			return "", fmt.Errorf("resolve root symlinks %q: %w", absRoot, err)
		}
		rel, err := filepath.Rel(resolvedRoot, resolvedReadme)
		if err != nil {
			return "", fmt.Errorf("relativize %q against %q: %w", resolvedReadme, resolvedRoot, err)
		}
		if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("readme path %q escapes root %q", readmePath, root)
		}
	}

	return resolvedReadme, nil
}

func hasDotDotSegment(p string) bool {
	slashed := filepath.ToSlash(p)
	for _, seg := range strings.Split(slashed, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func formatInt(n int) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.Itoa(n)
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}

	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	rem := len(s) % 3
	if rem == 0 {
		rem = 3
	}
	b.WriteString(s[:rem])
	for i := rem; i < len(s); i += 3 {
		b.WriteByte(',')
		b.WriteString(s[i : i+3])
	}
	return b.String()
}
