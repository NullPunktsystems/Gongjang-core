// Package humanaudit provides the shared domain-agnostic --human-mode usability
// audit report schema, check evaluation, screenshot analysis, and synthetic
// viewport driver primitives for Gongjang applications.
package humanaudit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	png "github.com/NullPunktsystems/Gongjang-core/pkg/fastpng"
	"math"
	"os"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// Standard usability audit check status strings.
const (
	StatusPass = "PASS"
	StatusFail = "FAIL"
)

// PassFail maps a boolean check outcome to StatusPass or StatusFail.
func PassFail(ok bool) string {
	if ok {
		return StatusPass
	}
	return StatusFail
}

// CameraSnapshot captures a 3D camera pose in human-readable degrees and meters.
type CameraSnapshot struct {
	Distance float64     `json:"distance"`
	YawDeg   float64     `json:"yaw_deg"`
	PitchDeg float64     `json:"pitch_deg"`
	Target   math3d.Vec3 `json:"target"`
}

// ScreenshotInfo describes a saved post-action viewport PNG and its non-blank
// pixel variance diagnostics.
type ScreenshotInfo struct {
	Step           string  `json:"step,omitempty"`
	Path           string  `json:"path"`
	Width          int     `json:"width"`
	Height         int     `json:"height"`
	PNGBytes       int     `json:"png_bytes"`
	NonBlank       bool    `json:"non_blank"`
	PixelStdDev    float64 `json:"pixel_stddev"`
	DistinctColors int     `json:"distinct_colors"`
	PNGSHA256      string  `json:"png_sha256,omitempty"`
}

// ScreenBBox holds the projected 2D screen-space bounding box of a 3D entity
// in both physical pixels and normalized [0,1] viewport coordinates.
type ScreenBBox struct {
	CompID  uint32  `json:"comp_id"`
	ID      string  `json:"id"`
	Kind    string  `json:"kind"`
	MinX    float64 `json:"min_x_px"`
	MinY    float64 `json:"min_y_px"`
	MaxX    float64 `json:"max_x_px"`
	MaxY    float64 `json:"max_y_px"`
	CenterX float64 `json:"center_x_px"`
	CenterY float64 `json:"center_y_px"`
	NormCX  float64 `json:"norm_cx"`
	NormCY  float64 `json:"norm_cy"`
	Visible bool    `json:"visible"`
}

// ActionResult records the outcome and latency of one injected human action.
type ActionResult struct {
	Action    string         `json:"action"`
	LatencyMs float64        `json:"latency_ms"`
	Details   map[string]any `json:"details,omitempty"`
}

// TelemetryReport is the shared response envelope for synthetic human
// interaction sessions across Gongjang apps. Domain-specific metrics (physics,
// DRC, electrical, etc.) live in Metrics.
type TelemetryReport struct {
	AppName         string          `json:"app_name,omitempty"`
	BeforeCamera    *CameraSnapshot `json:"before_camera,omitempty"`
	AfterCamera     *CameraSnapshot `json:"after_camera,omitempty"`
	ViewportWidth   int             `json:"viewport_width"`
	ViewportHeight  int             `json:"viewport_height"`
	ActiveTab       string          `json:"active_tab,omitempty"`
	RendererBackend string          `json:"renderer_backend"`
	FrameTimeMs     float64         `json:"frame_time_ms"`
	ActionLatencyMs float64         `json:"action_latency_ms"`
	SelectedIDs     []string        `json:"selected_ids,omitempty"`
	ScreenBBoxes    []ScreenBBox    `json:"screen_bboxes,omitempty"`
	Warnings        []string        `json:"warnings,omitempty"`
	Metrics         map[string]any  `json:"metrics,omitempty"`
	Screenshot      *ScreenshotInfo `json:"screenshot,omitempty"`
	ActionResults   []ActionResult  `json:"action_results"`
}

// UsabilityCheck is one PASS/FAIL row inside an AuditReport.
type UsabilityCheck struct {
	Name       string         `json:"name"`
	Status     string         `json:"status"` // "PASS" or "FAIL"
	Summary    string         `json:"summary"`
	Measured   map[string]any `json:"measured,omitempty"`
	Thresholds map[string]any `json:"thresholds,omitempty"`
}

// AuditReport is the domain-agnostic --human-mode usability audit report.
type AuditReport struct {
	AppName         string           `json:"app_name,omitempty"`
	OverallPass     bool             `json:"overall_pass"`
	PassedChecks    int              `json:"passed_checks"`
	TotalChecks     int              `json:"total_checks"`
	SubjectID       string           `json:"subject_id,omitempty"`
	RendererBackend string           `json:"renderer_backend"`
	FrameTimeMs     float64          `json:"frame_time_ms"`
	TotalElapsedMs  float64          `json:"total_elapsed_ms"`
	Checks          []UsabilityCheck `json:"checks"`
	Metrics         map[string]any   `json:"metrics,omitempty"`
	Screenshots     []ScreenshotInfo `json:"screenshots,omitempty"`
}

// EvaluateChecks tallies PASS checks and reports whether every check passed.
// An empty check slice returns (false, 0, 0).
func EvaluateChecks(checks []UsabilityCheck) (overallPass bool, passed int, total int) {
	total = len(checks)
	for _, c := range checks {
		if strings.EqualFold(strings.TrimSpace(c.Status), StatusPass) {
			passed++
		}
	}
	return total > 0 && passed == total, passed, total
}

// BuildAuditReport evaluates checks and assembles a complete AuditReport.
func BuildAuditReport(
	appName, subjectID, backend string,
	frameMs, totalElapsedMs float64,
	checks []UsabilityCheck,
	metrics map[string]any,
	shots []ScreenshotInfo,
) AuditReport {
	overall, passed, total := EvaluateChecks(checks)
	return AuditReport{
		AppName:         appName,
		OverallPass:     overall,
		PassedChecks:    passed,
		TotalChecks:     total,
		SubjectID:       subjectID,
		RendererBackend: backend,
		FrameTimeMs:     SanitizeFinite(frameMs),
		TotalElapsedMs:  SanitizeFinite(totalElapsedMs),
		Checks:          checks,
		Metrics:         metrics,
		Screenshots:     shots,
	}
}

// FormatJSON marshals report as indented UTF-8 JSON.
func FormatJSON(report AuditReport) ([]byte, error) {
	return json.MarshalIndent(report, "", "  ")
}

// ParseAuditReportJSON unmarshals an AuditReport from JSON.
func ParseAuditReportJSON(data []byte) (AuditReport, error) {
	var r AuditReport
	if err := json.Unmarshal(data, &r); err != nil {
		return AuditReport{}, err
	}
	return r, nil
}

// FormatMarkdown renders a concise Markdown summary table for report.
func FormatMarkdown(r AuditReport) string {
	var b strings.Builder
	title := r.AppName
	if strings.TrimSpace(title) == "" {
		title = "Gongjang"
	}
	fmt.Fprintf(&b, "# %s Usability Audit — %s\n\n", title, PassFail(r.OverallPass))
	fmt.Fprintf(&b, "- **Checks**: %d/%d passed\n", r.PassedChecks, r.TotalChecks)
	if r.SubjectID != "" {
		fmt.Fprintf(&b, "- **Subject**: `%s`\n", r.SubjectID)
	}
	if r.RendererBackend != "" {
		fmt.Fprintf(&b, "- **Backend**: `%s` (frame %.2f ms, total %.2f ms)\n", r.RendererBackend, r.FrameTimeMs, r.TotalElapsedMs)
	}
	b.WriteString("\n| Check | Status | Summary |\n")
	b.WriteString("| :--- | :---: | :--- |\n")
	for _, c := range r.Checks {
		summary := strings.ReplaceAll(c.Summary, "|", "\\|")
		fmt.Fprintf(&b, "| `%s` | **%s** | %s |\n", c.Name, c.Status, summary)
	}
	if len(r.Screenshots) > 0 {
		b.WriteString("\n## Screenshots\n\n")
		for _, sc := range r.Screenshots {
			fmt.Fprintf(&b, "- `%s` (%dx%d, stddev=%.2f, colors=%d, non_blank=%v)\n",
				sc.Step, sc.Width, sc.Height, sc.PixelStdDev, sc.DistinctColors, sc.NonBlank)
		}
	}
	return b.String()
}

// AnalyzeImageVariance samples img on a ~96x96 grid and returns luminance
// standard deviation and quantized 5-bit RGB distinct color count.
func AnalyzeImageVariance(img *image.RGBA) (stddev float64, distinctColors int) {
	if img == nil {
		return 0, 0
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	stepX := max(1, w/96)
	stepY := max(1, h/96)
	var sum, sumSq float64
	var count int
	colors := make(map[uint32]struct{}, 64)
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			off := img.PixOffset(x, y)
			r := float64(img.Pix[off])
			g := float64(img.Pix[off+1])
			bl := float64(img.Pix[off+2])
			lum := 0.299*r + 0.587*g + 0.114*bl
			sum += lum
			sumSq += lum * lum
			count++
			q := (uint32(img.Pix[off]>>3) << 10) | (uint32(img.Pix[off+1]>>3) << 5) | uint32(img.Pix[off+2]>>3)
			colors[q] = struct{}{}
		}
	}
	if count == 0 {
		return 0, 0
	}
	mean := sum / float64(count)
	variance := math.Max(0, sumSq/float64(count)-mean*mean)
	return math.Sqrt(variance), len(colors)
}

// SaveAndAnalyzePNG encodes img to path as PNG and computes variance + SHA-256 diagnostics.
func SaveAndAnalyzePNG(img *image.RGBA, path, step string) (ScreenshotInfo, error) {
	if img == nil {
		return ScreenshotInfo{}, errors.New("nil viewport image")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return ScreenshotInfo{}, fmt.Errorf("encode png: %w", err)
	}
	raw := buf.Bytes()
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return ScreenshotInfo{}, fmt.Errorf("write png %q: %w", path, err)
	}
	digest := sha256.Sum256(raw)
	stddev, distinct := AnalyzeImageVariance(img)
	return ScreenshotInfo{
		Step:           step,
		Path:           path,
		Width:          img.Bounds().Dx(),
		Height:         img.Bounds().Dy(),
		PNGBytes:       len(raw),
		NonBlank:       stddev > 2.0 && distinct > 4,
		PixelStdDev:    stddev,
		DistinctColors: distinct,
		PNGSHA256:      hex.EncodeToString(digest[:]),
	}, nil
}

// IsFinite reports whether v is neither NaN nor Inf.
func IsFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// AllFinite reports whether every value in vals is finite.
func AllFinite(vals ...float64) bool {
	for _, v := range vals {
		if !IsFinite(v) {
			return false
		}
	}
	return true
}

// SanitizeFinite returns 0 for NaN or Inf and v otherwise.
func SanitizeFinite(v float64) float64 {
	if !IsFinite(v) {
		return 0
	}
	return v
}
