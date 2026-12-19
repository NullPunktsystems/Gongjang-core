package uiplay

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"path/filepath"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/fastpng"
	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

func isInteractiveRole(role string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "button", "tab", "input", "slider", "checkbox", "toggle", "dropdown", "radio", "menuitem":
		return true
	default:
		return false
	}
}

func rectsOverlap(a, b [4]int) bool {
	if a[2] <= 0 || a[3] <= 0 || b[2] <= 0 || b[3] <= 0 {
		return false
	}
	return a[0] < b[0]+b[2] && a[0]+a[2] > b[0] &&
		a[1] < b[1]+b[3] && a[1]+a[3] > b[1]
}

// AuditWidgets checks visible widgets for interactive overlaps, viewport clipping,
// and degenerate/unreadable hitboxes, returning annotated copies and issues.
func AuditWidgets(widgets []WidgetInfo, viewW, viewH int) ([]WidgetInfo, []VisualIssue) {
	out := make([]WidgetInfo, len(widgets))
	copy(out, widgets)
	var issues []VisualIssue

	for i := range out {
		out[i].Clipped = false
		out[i].Overlaps = nil
		if !out[i].Visible {
			continue
		}
		r := out[i].Rect
		if r[2] < 4 || r[3] < 4 {
			issues = append(issues, VisualIssue{
				Severity: "warning",
				Kind:     "ZERO_AREA_WIDGET",
				WidgetID: out[i].ID,
				Detail:   fmt.Sprintf("widget %q (%s) has tiny/zero hitbox %dx%d", out[i].ID, out[i].Label, r[2], r[3]),
			})
		}
		if viewW > 0 && viewH > 0 {
			if r[0] < 0 || r[1] < 0 || r[0]+r[2] > viewW || r[1]+r[3] > viewH {
				out[i].Clipped = true
				issues = append(issues, VisualIssue{
					Severity: "error",
					Kind:     "CLIPPED_WIDGET",
					WidgetID: out[i].ID,
					Detail:   fmt.Sprintf("widget %q rect [%d,%d,%d,%d] extends outside viewport %dx%d", out[i].ID, r[0], r[1], r[2], r[3], viewW, viewH),
				})
			}
		}
	}

	// Pairwise interactive overlap detection.
	for i := 0; i < len(out); i++ {
		if !out[i].Visible || !isInteractiveRole(out[i].Role) {
			continue
		}
		for j := i + 1; j < len(out); j++ {
			if !out[j].Visible || !isInteractiveRole(out[j].Role) {
				continue
			}
			if rectsOverlap(out[i].Rect, out[j].Rect) {
				out[i].Overlaps = append(out[i].Overlaps, out[j].ID)
				out[j].Overlaps = append(out[j].Overlaps, out[i].ID)
				issues = append(issues, VisualIssue{
					Severity: "error",
					Kind:     "OVERLAPPING_WIDGET",
					WidgetID: out[i].ID,
					Detail:   fmt.Sprintf("interactive widgets %q and %q overlap", out[i].ID, out[j].ID),
				})
			}
		}
	}

	return out, issues
}

// AuditFrame checks an RGBA framebuffer for blank/monochrome viewport failure.
func AuditFrame(img *image.RGBA) []VisualIssue {
	if img == nil || img.Bounds().Empty() {
		return []VisualIssue{{
			Severity: "error",
			Kind:     "BLANK_VIEWPORT",
			Detail:   "framebuffer is nil or empty",
		}}
	}
	b := img.Bounds()
	pix := img.Pix
	if len(pix) < 4 {
		return []VisualIssue{{
			Severity: "error",
			Kind:     "BLANK_VIEWPORT",
			Detail:   "framebuffer has no pixels",
		}}
	}
	r0, g0, b0, a0 := pix[0], pix[1], pix[2], pix[3]
	stride := img.Stride
	stepY := max(1, b.Dy()/64)
	stepX := max(1, b.Dx()/64)
	varied := false
	for y := 0; y < b.Dy() && !varied; y += stepY {
		row := y * stride
		for x := 0; x < b.Dx(); x += stepX {
			off := row + x*4
			if pix[off] != r0 || pix[off+1] != g0 || pix[off+2] != b0 || pix[off+3] != a0 {
				varied = true
				break
			}
		}
	}
	if !varied {
		return []VisualIssue{{
			Severity: "error",
			Kind:     "BLANK_VIEWPORT",
			Detail:   fmt.Sprintf("viewport %dx%d is monochrome (%d,%d,%d,%d)", b.Dx(), b.Dy(), r0, g0, b0, a0),
		}}
	}
	return nil
}

// FrameHash returns the hex SHA-256 hash of an RGBA framebuffer.
func FrameHash(img *image.RGBA) string {
	if img == nil {
		return ""
	}
	sum := sha256.Sum256(img.Pix)
	return hex.EncodeToString(sum[:])
}

// DiffFrames computes changed pixel count, changed fraction, and before/after hashes.
func DiffFrames(before, after *image.RGBA) (changed int, ratio float64, beforeHash, afterHash string) {
	beforeHash = FrameHash(before)
	afterHash = FrameHash(after)
	if before == nil || after == nil {
		return 0, 0, beforeHash, afterHash
	}
	n := min(len(before.Pix), len(after.Pix)) / 4
	if n == 0 {
		return 0, 0, beforeHash, afterHash
	}
	bp, ap := before.Pix, after.Pix
	for i := 0; i < n*4; i += 4 {
		if bp[i] != ap[i] || bp[i+1] != ap[i+1] || bp[i+2] != ap[i+2] || bp[i+3] != ap[i+3] {
			changed++
		}
	}
	return changed, float64(changed) / float64(n), beforeHash, afterHash
}

// WriteSafePNG encodes img to PNG and writes it atomically via safeio,
// rejecting path traversal, symlinks, and non-.png destinations.
func WriteSafePNG(path string, img *image.RGBA) (int, error) {
	if img == nil {
		return 0, fmt.Errorf("uiplay: nil image")
	}
	if strings.ToLower(filepath.Ext(strings.TrimSpace(path))) != ".png" {
		return 0, fmt.Errorf("uiplay: screenshot path must end in .png: %q", path)
	}
	var buf bytes.Buffer
	if err := fastpng.EncodeFast(&buf, img); err != nil {
		return 0, fmt.Errorf("uiplay: encode png: %w", err)
	}
	if err := safeio.WriteFileAtomic(path, buf.Bytes(), 0o600); err != nil {
		return 0, fmt.Errorf("uiplay: write png: %w", err)
	}
	return buf.Len(), nil
}

// FindWidget resolves a widget query by exact ID, case-insensitive ID, exact label,
// or case-insensitive label substring.
func FindWidget(widgets []WidgetInfo, query string) *WidgetInfo {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil
	}
	qLow := strings.ToLower(q)
	for i := range widgets {
		if widgets[i].ID == q {
			w := widgets[i]
			return &w
		}
	}
	for i := range widgets {
		if strings.ToLower(widgets[i].ID) == qLow {
			w := widgets[i]
			return &w
		}
	}
	for i := range widgets {
		if strings.EqualFold(widgets[i].Label, q) {
			w := widgets[i]
			return &w
		}
	}
	for i := range widgets {
		if strings.Contains(strings.ToLower(widgets[i].Label), qLow) ||
			strings.Contains(strings.ToLower(widgets[i].ID), qLow) {
			w := widgets[i]
			return &w
		}
	}
	return nil
}

func widgetCenter(w WidgetInfo) (int, int) {
	return w.Rect[0] + w.Rect[2]/2, w.Rect[1] + w.Rect[3]/2
}
