package ga

import (
	"fmt"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/hlr"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/layout"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/vector"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func buildDefaultEnvelopeDims(bb math3d.BBox3) []DimCallout {
	return []DimCallout{
		{
			View:        hlr.ViewTop,
			Orientation: DimHorizontal,
			P1:          math3d.Vec3{X: bb.Min.X, Y: bb.Min.Y, Z: bb.Center().Z},
			P2:          math3d.Vec3{X: bb.Max.X, Y: bb.Min.Y, Z: bb.Center().Z},
			OffsetMM:    12.0,
			ChainGroup:  "envelope-x",
		},
		{
			View:        hlr.ViewTop,
			Orientation: DimVertical,
			P1:          math3d.Vec3{X: bb.Max.X, Y: bb.Min.Y, Z: bb.Center().Z},
			P2:          math3d.Vec3{X: bb.Max.X, Y: bb.Max.Y, Z: bb.Center().Z},
			OffsetMM:    12.0,
			ChainGroup:  "envelope-y",
		},
		{
			View:        hlr.ViewSide,
			Orientation: DimVertical,
			P1:          math3d.Vec3{X: bb.Max.X, Y: bb.Center().Y, Z: bb.Min.Z},
			P2:          math3d.Vec3{X: bb.Max.X, Y: bb.Center().Y, Z: bb.Max.Z},
			OffsetMM:    12.0,
			ChainGroup:  "envelope-z",
		},
	}
}

// renderDimensionChains draws ASME Y14.5 horizontal and vertical linear dimension
// chains with automatic tier spacing per (View, Orientation, ChainGroup).
func renderDimensionChains(
	doc *vector.SheetDocument,
	occ *layout.OccupancyIndex,
	viewports map[hlr.ViewType]ViewportRect,
	dims []DimCallout,
	units standards.UnitDisplayMode,
	tScale float64,
) int {
	type tierKey struct {
		view  hlr.ViewType
		orient DimOrientation
		group string
	}
	tierCounts := make(map[tierKey]int)
	placed := 0

	for _, d := range dims {
		vp, ok := viewports[d.View]
		if !ok {
			continue
		}
		q1 := vp.MapPoint(d.P1)
		q2 := vp.MapPoint(d.P2)
		orient := d.Orientation
		if orient == "" {
			if math.Abs(q2.X-q1.X) >= math.Abs(q2.Y-q1.Y) {
				orient = DimHorizontal
			} else {
				orient = DimVertical
			}
		}

		distM := d.P1.Dist(d.P2)
		label := d.Label
		if label == "" {
			label = layout.FormatDimValue(distM, units)
		}
		if d.ToleranceMM > 0 {
			label = fmt.Sprintf("%s ±%.2f", label, d.ToleranceMM)
		}

		tk := tierKey{view: d.View, orient: orient, group: d.ChainGroup}
		tier := tierCounts[tk]
		tierCounts[tk] = tier + 1

		off := d.OffsetMM
		if off == 0 {
			off = (10.0 + float64(tier)*8.5) * tScale
		} else if tier > 0 {
			sign := 1.0
			if off < 0 {
				sign = -1.0
			}
			off += sign * float64(tier) * 8.0 * tScale
		}

		if orient == DimHorizontal {
			yRef := math.Max(q1.Y, q2.Y)
			if off < 0 {
				yRef = math.Min(q1.Y, q2.Y)
			}
			if math.Abs(q2.X-q1.X) < 1e-3 {
				continue
			}
			occ.AddLinearDim(doc, q1.X, yRef, q2.X, yRef, off, label)
		} else {
			xRef := math.Max(q1.X, q2.X)
			if off < 0 {
				xRef = math.Min(q1.X, q2.X)
			}
			if math.Abs(q2.Y-q1.Y) < 1e-3 {
				continue
			}
			occ.AddLinearDim(doc, xRef, q1.Y, xRef, q2.Y, off, label)
		}
		placed++
	}
	return placed
}

// renderCalloutBalloons draws numbered ASME Y14.5 circular assembly callout balloons
// with leader lines and collision-free placement.
func renderCalloutBalloons(
	doc *vector.SheetDocument,
	occ *layout.OccupancyIndex,
	viewports map[hlr.ViewType]ViewportRect,
	balloons []BalloonCallout,
	tScale float64,
) int {
	r := 3.6 * tScale
	placed := 0

	// Radial candidate offsets when preferred balloon center collides.
	fallbacks := []math3d.Vec2{
		{X: 0, Y: 0},
		{X: 0, Y: 2.6 * r},
		{X: 2.6 * r, Y: 0},
		{X: -2.6 * r, Y: 0},
		{X: 0, Y: -2.6 * r},
		{X: 2.4 * r, Y: 2.4 * r},
		{X: -2.4 * r, Y: 2.4 * r},
		{X: 2.4 * r, Y: -2.4 * r},
		{X: -2.4 * r, Y: -2.4 * r},
	}

	for i, b := range balloons {
		vp, ok := viewports[b.View]
		if !ok {
			continue
		}
		anchor := vp.MapPoint(b.Anchor3D)
		off := b.LeaderOffsetMM
		if off.NormSq() < 1e-6 {
			off = math3d.Vec2{X: 14.0 * tScale, Y: 12.0 * tScale}
		}
		desired := anchor.Add(off)
		center := desired
		for _, fb := range fallbacks {
			cand := desired.Add(fb)
			box := vector.BBox2D{
				MinX: cand.X - r - 1.0,
				MinY: cand.Y - r - 1.0,
				MaxX: cand.X + r + 1.0,
				MaxY: cand.Y + r + 1.0,
			}
			if !occ.Collides(box) {
				occ.Add(box)
				center = cand
				break
			}
		}

		// Leader line from anchor point to balloon perimeter + small anchor dot.
		dir := center.Sub(anchor)
		if d := dir.Norm(); d > r+0.5 {
			edgePt := center.Sub(dir.Scale(r / d))
			doc.AddLine(standards.LayerDimGDT, anchor.X, anchor.Y, edgePt.X, edgePt.Y)
		}
		doc.AddCircle(standards.LayerDimGDT, anchor.X, anchor.Y, 0.7*tScale)
		doc.AddCircle(standards.LayerDimGDT, center.X, center.Y, r)

		num := b.ItemNumber
		if num <= 0 {
			num = i + 1
		}
		doc.AddText(standards.LayerDimGDT, center.X, center.Y-0.9*tScale, 2.6*tScale, vector.AlignCenter, fmt.Sprintf("%d", num), true)
		if b.Label != "" {
			occ.PlaceTextCollisionFree(doc, standards.LayerDimGDT, math3d.Vec2{X: center.X + r + 1.5*tScale, Y: center.Y - 0.8*tScale}, 2.2*tScale, vector.AlignLeft, b.Label)
		}
		placed++
	}
	return placed
}
