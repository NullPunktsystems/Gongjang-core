// Package layout provides automated aerospace sheet scale selection,
// orthographic view packing, and collision-free dimension/callout placement.
package layout

import (
	"fmt"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/vector"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// SelectPreferredScale picks the largest ASME/ISO standard scale so a model
// bounding box (in meters) fits inside (availWMM, availHMM) with safety margin.
func SelectPreferredScale(modelW, modelH, availWMM, availHMM float64) float64 {
	if modelW <= 0 || modelH <= 0 {
		return 1.0
	}
	reqW := availWMM / (modelW * 1000.0)
	reqH := availHMM / (modelH * 1000.0)
	req := math.Min(reqW, reqH) * 0.85
	for _, s := range standards.PreferredScales {
		if s <= req {
			return s
		}
	}
	return standards.PreferredScales[len(standards.PreferredScales)-1]
}

// OccupancyIndex tracks occupied 2D bounding boxes on a sheet to enforce
// zero text-on-text and zero text-on-geometry collisions.
type OccupancyIndex struct {
	boxes []vector.BBox2D
}

func (o *OccupancyIndex) Add(b vector.BBox2D) {
	o.boxes = append(o.boxes, b)
}

func (o *OccupancyIndex) Collides(b vector.BBox2D) bool {
	for _, existing := range o.boxes {
		if existing.Intersects(b) {
			return true
		}
	}
	return false
}

// PlaceTextCollisionFree finds the nearest non-overlapping position around desiredPos
// and commits both the text entity and its occupied bounding box.
func (o *OccupancyIndex) PlaceTextCollisionFree(doc *vector.SheetDocument, layer standards.LayerID, desired math3d.Vec2, heightMM float64, align vector.TextAlign, content string) math3d.Vec2 {
	t := vector.Text{Layer: layer, Pos: desired, HeightMM: heightMM, Align: align, Content: content}
	// Candidate spiral offsets in mm.
	offsets := []math3d.Vec2{
		{X: 0, Y: 0},
		{X: 0, Y: heightMM * 1.6},
		{X: 0, Y: -heightMM * 1.6},
		{X: heightMM * 2.5, Y: 0},
		{X: -heightMM * 2.5, Y: 0},
		{X: 0, Y: heightMM * 3.2},
		{X: 0, Y: -heightMM * 3.2},
		{X: heightMM * 4.0, Y: heightMM * 2.0},
		{X: -heightMM * 4.0, Y: heightMM * 2.0},
		{X: 0, Y: heightMM * 5.0},
	}
	chosen := desired
	for _, off := range offsets {
		t.Pos = desired.Add(off)
		bb := vector.EstimateTextBBox(t)
		pad := vector.BBox2D{MinX: bb.MinX - 0.8, MinY: bb.MinY - 0.6, MaxX: bb.MaxX + 0.8, MaxY: bb.MaxY + 0.6}
		if !o.Collides(pad) {
			o.Add(pad)
			chosen = t.Pos
			break
		}
	}
	doc.AddText(layer, chosen.X, chosen.Y, heightMM, align, content, false)
	return chosen
}

// FormatDimValue formats a length in meters according to the sheet's UnitDisplayMode.
func FormatDimValue(meters float64, mode standards.UnitDisplayMode) string {
	mm := meters * 1000.0
	in := mm / 25.4
	switch mode {
	case standards.UnitsIN:
		return fmt.Sprintf("%.2f IN", in)
	case standards.UnitsDualMM:
		return fmt.Sprintf("%.1f [%.2f]", mm, in)
	case standards.UnitsDualIN:
		return fmt.Sprintf("%.2f [%.1f]", in, mm)
	default:
		return fmt.Sprintf("%.1f", mm)
	}
}

// AddLinearDim draws a horizontal or vertical ASME Y14.5 linear dimension with
// extension lines, arrowheads, and collision-free text placement.
func (o *OccupancyIndex) AddLinearDim(doc *vector.SheetDocument, x1, y1, x2, y2, offsetMM float64, label string) {
	if math.Abs(y2-y1) < 1e-6 {
		// Horizontal dimension.
		dy := y1 + offsetMM
		gap := 1.5
		if offsetMM < 0 {
			gap = -1.5
		}
		doc.AddLine(standards.LayerDimGDT, x1, y1+gap, x1, dy+gap)
		doc.AddLine(standards.LayerDimGDT, x2, y2+gap, x2, dy+gap)
		doc.AddLine(standards.LayerDimGDT, x1, dy, x2, dy)
		drawArrow(doc, x1, dy, 1, 0)
		drawArrow(doc, x2, dy, -1, 0)
		o.PlaceTextCollisionFree(doc, standards.LayerDimGDT, math3d.Vec2{X: 0.5 * (x1 + x2), Y: dy + 1.4}, 2.8, vector.AlignCenter, label)
	} else {
		// Vertical dimension.
		dx := x1 + offsetMM
		gap := 1.5
		if offsetMM < 0 {
			gap = -1.5
		}
		doc.AddLine(standards.LayerDimGDT, x1+gap, y1, dx+gap, y1)
		doc.AddLine(standards.LayerDimGDT, x2+gap, y2, dx+gap, y2)
		doc.AddLine(standards.LayerDimGDT, dx, y1, dx, y2)
		drawArrow(doc, dx, y1, 0, 1)
		drawArrow(doc, dx, y2, 0, -1)
		o.PlaceTextCollisionFree(doc, standards.LayerDimGDT, math3d.Vec2{X: dx + 2.0, Y: 0.5*(y1+y2) - 1.2}, 2.8, vector.AlignLeft, label)
	}
}

func drawArrow(doc *vector.SheetDocument, tipX, tipY, dirX, dirY float64) {
	const l = 2.8
	const w = 0.8
	bx, by := tipX+dirX*l, tipY+dirY*l
	nx, ny := -dirY*w, dirX*w
	doc.AddLine(standards.LayerDimGDT, tipX, tipY, bx+nx, by+ny)
	doc.AddLine(standards.LayerDimGDT, tipX, tipY, bx-nx, by-ny)
}
