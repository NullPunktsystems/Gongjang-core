package partplans

import (
	"fmt"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// FoilRibSpec describes one 2D foil/airfoil rib station to slice into 1:1 mm
// CNC/laser cutting contours. ProfilePts is an ordered closed loop of
// normalized coordinates (X in [0..1] chord, Y in [-0.5..0.5] thickness).
type FoilRibSpec struct {
	Label         string
	ChordMM       float64
	ProfilePts    []math3d.Vec2
	OffsetXMM     float64
	OffsetYMM     float64
	FrontSparFrac float64
	RearSparFrac  float64
	SparWidthMM   float64
}

// BulkheadRingSpec describes one 3D lofted cross-section ring (in meters) to
// project onto the Y-Z plane at 1:1 mm scale with an optional inner lightening cutout.
type BulkheadRingSpec struct {
	Label           string
	Ring3D          []math3d.Vec3
	WallThicknessMM float64
	OffsetXMM       float64
	OffsetYMM       float64
}

// SliceFoilRibs converts normalized foil rib profiles into 1:1 mm closed OML
// cutting contours (Layer: "OML") plus optional rectangular spar cutouts
// (Layer: "CUTOUT").
func SliceFoilRibs(ribs []FoilRibSpec) []CuttingContour {
	contours := make([]CuttingContour, 0, len(ribs)*3)
	for idx, rib := range ribs {
		if rib.ChordMM <= 1e-3 || math.IsNaN(rib.ChordMM) || math.IsInf(rib.ChordMM, 0) || len(rib.ProfilePts) < 3 {
			continue
		}
		label := rib.Label
		if label == "" {
			label = fmt.Sprintf("RIB_%02d", idx+1)
		}
		pts := make([]math3d.Vec2, 0, len(rib.ProfilePts))
		for _, p := range rib.ProfilePts {
			if math.IsNaN(p.X) || math.IsNaN(p.Y) || math.IsInf(p.X, 0) || math.IsInf(p.Y, 0) {
				continue
			}
			pts = append(pts, math3d.Vec2{
				X: rib.OffsetXMM + p.X*rib.ChordMM,
				Y: rib.OffsetYMM + p.Y*rib.ChordMM,
			})
		}
		if len(pts) < 3 {
			continue
		}
		contours = append(contours, CuttingContour{
			Label:  label,
			Layer:  "OML",
			Closed: true,
			Points: pts,
		})

		sparW := rib.SparWidthMM
		if sparW <= 0 {
			sparW = math.Max(4.0, 0.03*rib.ChordMM)
		}
		for _, spar := range [2]struct {
			suffix string
			frac   float64
		}{{"SPAR_FRONT", rib.FrontSparFrac}, {"SPAR_REAR", rib.RearSparFrac}} {
			if spar.frac <= 0.02 || spar.frac >= 0.98 {
				continue
			}
			yMin, yMax, ok := foilYBoundsAtFrac(rib.ProfilePts, spar.frac)
			if !ok {
				continue
			}
			localThickMM := (yMax - yMin) * rib.ChordMM
			if localThickMM <= 1e-3 {
				continue
			}
			sparH := math.Max(4.0, 0.65*localThickMM)
			if sparH > 0.90*localThickMM {
				sparH = 0.90 * localThickMM
			}
			cx := rib.OffsetXMM + spar.frac*rib.ChordMM
			cy := rib.OffsetYMM + 0.5*(yMin+yMax)*rib.ChordMM
			contours = append(contours, CuttingContour{
				Label:  fmt.Sprintf("%s_%s", label, spar.suffix),
				Layer:  "CUTOUT",
				Closed: true,
				Points: []math3d.Vec2{
					{X: cx - 0.5*sparW, Y: cy - 0.5*sparH},
					{X: cx + 0.5*sparW, Y: cy - 0.5*sparH},
					{X: cx + 0.5*sparW, Y: cy + 0.5*sparH},
					{X: cx - 0.5*sparW, Y: cy + 0.5*sparH},
				},
			})
		}
	}
	return contours
}

// foilYBoundsAtFrac finds the lower and upper normalized Y intersections of the
// closed profile loop at chord fraction xFrac in (0, 1).
func foilYBoundsAtFrac(pts []math3d.Vec2, xFrac float64) (yMin, yMax float64, ok bool) {
	yMin = math.Inf(1)
	yMax = math.Inf(-1)
	n := len(pts)
	for i := 0; i < n; i++ {
		a, b := pts[i], pts[(i+1)%n]
		if (a.X <= xFrac && b.X >= xFrac) || (b.X <= xFrac && a.X >= xFrac) {
			dx := b.X - a.X
			var y float64
			if math.Abs(dx) < 1e-12 {
				y = 0.5 * (a.Y + b.Y)
			} else {
				t := (xFrac - a.X) / dx
				y = a.Y + t*(b.Y-a.Y)
			}
			if y < yMin {
				yMin = y
			}
			if y > yMax {
				yMax = y
			}
			ok = true
		}
	}
	return yMin, yMax, ok && yMax > yMin
}

// SliceBodyBulkheads projects 3D lofted cross-section rings (in meters) onto
// the Y-Z plane at 1:1 mm scale, emitting closed OML contours (Layer: "OML")
// and inward-offset inner lightening contours (Layer: "CUTOUT") when radius
// exceeds 1.5 * WallThicknessMM.
func SliceBodyBulkheads(bulkheads []BulkheadRingSpec) []CuttingContour {
	contours := make([]CuttingContour, 0, len(bulkheads)*2)
	for idx, bh := range bulkheads {
		if len(bh.Ring3D) < 3 {
			continue
		}
		label := bh.Label
		if label == "" {
			label = fmt.Sprintf("BULKHEAD_%02d", idx+1)
		}
		var cy, cz float64
		valid := make([]math3d.Vec3, 0, len(bh.Ring3D))
		for _, p := range bh.Ring3D {
			if !p.IsFinite() {
				continue
			}
			cy += p.Y
			cz += p.Z
			valid = append(valid, p)
		}
		if len(valid) < 3 {
			continue
		}
		invN := 1.0 / float64(len(valid))
		cy *= invN
		cz *= invN

		outer := make([]math3d.Vec2, 0, len(valid))
		var maxR float64
		for _, p := range valid {
			dyMM := (p.Y - cy) * 1000.0
			dzMM := (p.Z - cz) * 1000.0
			if r := math.Hypot(dyMM, dzMM); r > maxR {
				maxR = r
			}
			outer = append(outer, math3d.Vec2{
				X: bh.OffsetXMM + dyMM,
				Y: bh.OffsetYMM + dzMM,
			})
		}
		contours = append(contours, CuttingContour{
			Label:  label,
			Layer:  "OML",
			Closed: true,
			Points: outer,
		})

		wallMM := bh.WallThicknessMM
		if wallMM > 0 && maxR > wallMM*1.5 {
			scale := math.Max(0.25, (maxR-wallMM)/maxR)
			inner := make([]math3d.Vec2, 0, len(valid))
			for _, p := range valid {
				dyMM := (p.Y - cy) * 1000.0 * scale
				dzMM := (p.Z - cz) * 1000.0 * scale
				inner = append(inner, math3d.Vec2{
					X: bh.OffsetXMM + dyMM,
					Y: bh.OffsetYMM + dzMM,
				})
			}
			contours = append(contours, CuttingContour{
				Label:  label + "_INNER",
				Layer:  "CUTOUT",
				Closed: true,
				Points: inner,
			})
		}
	}
	return contours
}
