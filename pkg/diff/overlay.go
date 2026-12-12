package diff

import (
	"encoding/json"
	"fmt"
	"html"
	"math"
	"strings"
)

// DiffMarker represents a 2D/3D viewport overlay callout for one structural change.
type DiffMarker struct {
	ID       string     `json:"id"`
	Kind     EntityKind `json:"kind"`
	Change   ChangeKind `json:"change"`
	Pos      [3]float64 `json:"pos"`
	PrevPos  [3]float64 `json:"prev_pos,omitempty"`
	Size     [3]float64 `json:"size,omitempty"`
	ColorHex string     `json:"color_hex"`
	Label    string     `json:"label"`
}

// MarkerColor returns the semantic engineering diff hex color for a ChangeKind.
func MarkerColor(ck ChangeKind) string {
	switch ck {
	case ChangeAdded:
		return "#3DA86A" // Nominal added
	case ChangeRemoved:
		return "#D45858" // Critical removed
	case ChangeMoved:
		return "#E86F3A" // Signal orange moved
	default:
		return "#D99B38" // Caution modified
	}
}

// BuildMarkers converts a Report into deterministic 2D/3D DiffMarkers suitable for
// rendering in CAD, PCB, or schematic viewports.
func BuildMarkers(rep *Report) []DiffMarker {
	if rep == nil || len(rep.Changes) == 0 {
		return nil
	}
	out := make([]DiffMarker, 0, len(rep.Changes))
	for _, ch := range rep.Changes {
		m := DiffMarker{
			ID:       ch.ID,
			Kind:     ch.Kind,
			Change:   ch.Change,
			ColorHex: MarkerColor(ch.Change),
			Label:    ch.Detail,
		}
		if ch.After != nil {
			m.Pos = ch.After.Pos
			m.Size = ch.After.Size
			if ch.Before != nil {
				m.PrevPos = ch.Before.Pos
			}
		} else if ch.Before != nil {
			m.Pos = ch.Before.Pos
			m.Size = ch.Before.Size
		}
		out = append(out, m)
	}
	return out
}

// ExportReportJSON marshals rep as deterministic indented JSON.
func ExportReportJSON(rep *Report) ([]byte, error) {
	if rep == nil {
		return nil, fmt.Errorf("diff: nil report")
	}
	return json.MarshalIndent(rep, "", "  ")
}

// RenderDiffSummarySVG renders a deterministic, self-contained 2D XY diff overview
// SVG showing added, removed, modified, and moved entities plus a legend.
func RenderDiffSummarySVG(rep *Report, title string, width, height int) string {
	if width < 240 {
		width = 800
	}
	if height < 180 {
		height = 500
	}
	if title == "" {
		title = "Structural Diff Summary"
	}
	markers := BuildMarkers(rep)

	minX, maxX := math.Inf(1), math.Inf(-1)
	minY, maxY := math.Inf(1), math.Inf(-1)
	for _, m := range markers {
		for _, pt := range [][3]float64{m.Pos, m.PrevPos} {
			if pt == ([3]float64{}) && m.Change != ChangeMoved {
				continue
			}
			minX = math.Min(minX, pt[0])
			maxX = math.Max(maxX, pt[0])
			minY = math.Min(minY, pt[1])
			maxY = math.Max(maxY, pt[1])
		}
	}
	if math.IsInf(minX, 1) {
		minX, maxX, minY, maxY = -10, 10, -10, 10
	}
	spanX := math.Max(1e-3, maxX-minX)
	spanY := math.Max(1e-3, maxY-minY)
	pad := 56.0
	plotW := float64(width) - 2*pad
	plotH := float64(height) - 2*pad - 24.0
	scale := math.Min(plotW/spanX, plotH/spanY)

	mapX := func(x float64) float64 { return pad + (x-minX)*scale }
	mapY := func(y float64) float64 { return float64(height) - pad - (y-minY)*scale }

	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d">`, width, height, width, height)
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#131415"/>`, width, height)
	fmt.Fprintf(&b, `<text x="16" y="24" fill="#F2F4F7" font-family="monospace" font-size="14" font-weight="bold">%s</text>`, html.EscapeString(title))
	fmt.Fprintf(&b, `<text x="16" y="42" fill="#BDC4CE" font-family="monospace" font-size="11">%s</text>`, html.EscapeString(rep.SummaryText()))

	for _, m := range markers {
		cx, cy := mapX(m.Pos[0]), mapY(m.Pos[1])
		if m.Change == ChangeMoved {
			px, py := mapX(m.PrevPos[0]), mapY(m.PrevPos[1])
			fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="1.5" stroke-dasharray="4 3"/>`, px, py, cx, cy, m.ColorHex)
		}
		fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="10" height="10" fill="none" stroke="%s" stroke-width="2"/>`, cx-5, cy-5, m.ColorHex)
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" fill="#F2F4F7" font-family="monospace" font-size="10">%s</text>`, cx+8, cy+3, html.EscapeString(m.ID))
	}
	b.WriteString(`</svg>`)
	return b.String()
}
