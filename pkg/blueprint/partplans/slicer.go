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
// project onto its local body plane at 1:1 mm scale with an optional inner
// lightening cutout.
type BulkheadRingSpec struct {
	Label           string
	Ring3D          []math3d.Vec3
	WallThicknessMM float64
	OffsetXMM       float64
	OffsetYMM       float64
	OpenLoop        bool        // Open canopy arch / half-shell: emit open OML contour and skip inner cutout
	PlaneNormal     math3d.Vec3 // Optional local plane normal; auto-fitted from Ring3D when zero
	PlaneUp         math3d.Vec3 // Optional preferred local +Y axis in the 2D drawing plane
}

// SliceFoilRibs converts normalized foil rib profiles into 1:1 mm closed OML
// cutting contours (Layer: "OML") plus optional rectangular spar cutouts
// (Layer: "CUTOUT").
func SliceFoilRibs(ribs []FoilRibSpec) []CuttingContour {
	contours := make([]CuttingContour, 0, len(ribs)*3)
	for idx, rib := range ribs {
		if rib.ChordMM <= 1e-3 || math.IsNaN(rib.ChordMM) || math.IsInf(rib.ChordMM, 0) ||
			math.IsNaN(rib.OffsetXMM) || math.IsInf(rib.OffsetXMM, 0) ||
			math.IsNaN(rib.OffsetYMM) || math.IsInf(rib.OffsetYMM, 0) ||
			len(rib.ProfilePts) < 3 {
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
		if math.IsNaN(sparW) || math.IsInf(sparW, 0) || sparW <= 0 {
			sparW = math.Max(4.0, 0.03*rib.ChordMM)
		}
		for _, spar := range [2]struct {
			suffix string
			frac   float64
		}{{"SPAR_FRONT", rib.FrontSparFrac}, {"SPAR_REAR", rib.RearSparFrac}} {
			if math.IsNaN(spar.frac) || math.IsInf(spar.frac, 0) || spar.frac <= 0.02 || spar.frac >= 0.98 {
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

// fitBulkheadPlane computes an orthonormal (axisU, axisV) basis spanning the
// local cross-section plane of valid 3D ring points. When hintNormal is zero,
// the plane normal is estimated via Newell's method (with a chord-pair fallback)
// and sign-canonicalized so standard Y-Z rings map cleanly to (+Y, +Z).
func fitBulkheadPlane(
	valid []math3d.Vec3,
	centroid, hintNormal, hintUp math3d.Vec3,
	openLoop bool,
) (axisU, axisV math3d.Vec3) {
	var n math3d.Vec3
	hasExplicitNormal := hintNormal.IsFinite() && hintNormal.NormSq() > 1e-12
	if hasExplicitNormal {
		n = hintNormal.Normalized()
	} else {
		limit := len(valid)
		if openLoop {
			limit = len(valid) - 1
		}
		for i := 0; i < limit; i++ {
			a := valid[i].Sub(centroid)
			b := valid[(i+1)%len(valid)].Sub(centroid)
			n = n.Add(a.Cross(b))
		}
		if n.NormSq() <= 1e-12 {
			// Fallback: cross product of farthest point and most orthogonal chord.
			bestA := 0
			bestD2 := -1.0
			for i, p := range valid {
				if d2 := p.Sub(centroid).NormSq(); d2 > bestD2 {
					bestD2 = d2
					bestA = i
				}
			}
			va := valid[bestA].Sub(centroid)
			bestCross := math3d.Vec3{}
			bestC2 := 0.0
			for _, p := range valid {
				cr := va.Cross(p.Sub(centroid))
				if c2 := cr.NormSq(); c2 > bestC2 {
					bestC2 = c2
					bestCross = cr
				}
			}
			if bestC2 > 1e-12 {
				n = bestCross
			} else {
				n = math3d.Vec3{X: 1}
			}
		}
		n = n.Normalized()
		ax, ay, az := math.Abs(n.X), math.Abs(n.Y), math.Abs(n.Z)
		if (ax >= ay && ax >= az && n.X < 0) ||
			(ay > ax && ay >= az && n.Y < 0) ||
			(az > ax && az > ay && n.Z < 0) {
			n = n.Scale(-1)
		}
	}

	refUp := math3d.Vec3{Z: 1}
	if math.Abs(n.Z) >= 0.95 {
		refUp = math3d.Vec3{Y: 1}
	}
	if hintUp.IsFinite() && hintUp.NormSq() > 1e-12 {
		cand := hintUp.Normalized()
		if math.Abs(cand.Dot(n)) < 0.999 {
			refUp = cand
		}
	}
	axisV = refUp.Sub(n.Scale(refUp.Dot(n))).Normalized()
	axisU = axisV.Cross(n).Normalized()
	return axisU, axisV
}

// SliceBodyBulkheads projects 3D lofted cross-section rings (in meters) onto
// their local body planes at 1:1 mm scale, emitting OML contours (Layer: "OML")
// and inward-offset inner lightening contours (Layer: "CUTOUT") for closed
// rings when radius exceeds 1.5 * WallThicknessMM. OpenLoop canopy arches emit
// an open OML contour (Closed: false) with no inner cutout ring.
func SliceBodyBulkheads(bulkheads []BulkheadRingSpec) []CuttingContour {
	contours := make([]CuttingContour, 0, len(bulkheads)*2)
	for idx, bh := range bulkheads {
		minPts := 3
		if bh.OpenLoop {
			minPts = 2
		}
		if len(bh.Ring3D) < minPts {
			continue
		}
		label := bh.Label
		if label == "" {
			label = fmt.Sprintf("BULKHEAD_%02d", idx+1)
		}
		var sum math3d.Vec3
		valid := make([]math3d.Vec3, 0, len(bh.Ring3D))
		for _, p := range bh.Ring3D {
			if !p.IsFinite() {
				continue
			}
			sum = sum.Add(p)
			valid = append(valid, p)
		}
		if len(valid) < minPts {
			continue
		}
		centroid := sum.Scale(1.0 / float64(len(valid)))
		axisU, axisV := fitBulkheadPlane(valid, centroid, bh.PlaneNormal, bh.PlaneUp, bh.OpenLoop)

		outer := make([]math3d.Vec2, 0, len(valid))
		var maxR float64
		for _, p := range valid {
			rel := p.Sub(centroid)
			duMM := rel.Dot(axisU) * 1000.0
			dvMM := rel.Dot(axisV) * 1000.0
			if r := math.Hypot(duMM, dvMM); r > maxR {
				maxR = r
			}
			outer = append(outer, math3d.Vec2{
				X: bh.OffsetXMM + duMM,
				Y: bh.OffsetYMM + dvMM,
			})
		}
		contours = append(contours, CuttingContour{
			Label:  label,
			Layer:  "OML",
			Closed: !bh.OpenLoop,
			Points: outer,
		})

		if bh.OpenLoop {
			continue
		}
		wallMM := bh.WallThicknessMM
		if wallMM > 0 && maxR > wallMM*1.5 {
			scale := math.Max(0.25, (maxR-wallMM)/maxR)
			inner := make([]math3d.Vec2, 0, len(valid))
			for _, p := range valid {
				rel := p.Sub(centroid)
				duMM := rel.Dot(axisU) * 1000.0 * scale
				dvMM := rel.Dot(axisV) * 1000.0 * scale
				inner = append(inner, math3d.Vec2{
					X: bh.OffsetXMM + duMM,
					Y: bh.OffsetYMM + dvMM,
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
