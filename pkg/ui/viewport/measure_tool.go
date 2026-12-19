package viewport

import (
	"fmt"
	"math"
	"strings"

	"github.com/NullPunktsystems/santokki/f32"

	coremeasure "github.com/NullPunktsystems/Gongjang-core/pkg/cad/measure"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/units"
)

// MeasureReadout holds the computed 3D caliper deltas, Euclidean distance,
// ground-clearance elevation angle, and snap metadata between two assembly
// parts or world points (all internal values in SI meters).
type MeasureReadout struct {
	Valid                   bool
	LabelA                  string
	LabelB                  string
	PointA                  math3d.Vec3
	PointB                  math3d.Vec3
	DX                      float64
	DY                      float64
	DZ                      float64
	DistM                   float64
	GroundClearanceAngleDeg float64
	Snapped                 bool
	SnapKind                string // "vertex", "surface", "pivot", "plane"
}

func toCoreUnitSystem(sys units.UnitSystem) coremeasure.UnitSystem {
	switch sys {
	case units.SystemAviation:
		return coremeasure.UnitAviation
	case units.SystemImperial:
		return coremeasure.UnitImperial
	default:
		return coremeasure.UnitSI
	}
}

func vec3IsFinite(v math3d.Vec3) bool {
	_, err := coremeasure.ComputeDelta([3]float64{v.X, v.Y, v.Z}, [3]float64{})
	return err == nil
}

// ComputeMeasureDelta delegates 3D delta and Euclidean distance calculation to
// Gongjang-core/pkg/cad/measure, rejecting non-finite (NaN/Inf) coordinates, and
// computes the ground-clearance elevation angle from the horizontal XY plane (#56).
func ComputeMeasureDelta(a, b math3d.Vec3, labelA, labelB string) MeasureReadout {
	d, err := coremeasure.ComputeDelta([3]float64{a.X, a.Y, a.Z}, [3]float64{b.X, b.Y, b.Z})
	if err != nil || math.IsNaN(d.Euclidean) || math.IsInf(d.Euclidean, 0) {
		return MeasureReadout{}
	}
	horiz := math.Hypot(d.DX, d.DY)
	var groundAngleDeg float64
	if d.Euclidean > 1e-9 {
		groundAngleDeg = math.Atan2(math.Abs(d.DZ), horiz) * (180.0 / math.Pi)
	}
	return MeasureReadout{
		Valid:                   true,
		LabelA:                  strings.TrimSpace(labelA),
		LabelB:                  strings.TrimSpace(labelB),
		PointA:                  a,
		PointB:                  b,
		DX:                      d.DX,
		DY:                      d.DY,
		DZ:                      d.DZ,
		DistM:                   d.Euclidean,
		GroundClearanceAngleDeg: groundAngleDeg,
	}
}

// FormatMeasureLength delegates length formatting to Gongjang-core/pkg/cad/measure.
func FormatMeasureLength(meters float64, sys units.UnitSystem) string {
	return coremeasure.FormatLength(meters, toCoreUnitSystem(sys))
}

// FormatMeasureDelta formats a signed axis delta via Gongjang-core/pkg/cad/measure.
func FormatMeasureDelta(meters float64, sys units.UnitSystem) string {
	s := coremeasure.FormatLength(math.Abs(meters), toCoreUnitSystem(sys))
	if s == "—" {
		return s
	}
	if meters < 0 {
		return "-" + s
	}
	return "+" + s
}

// FormatMeasureSummary formats a crisp single-line Industrial CAD caliper readout.
func FormatMeasureSummary(r MeasureReadout, sys units.UnitSystem) string {
	if !r.Valid {
		return "CALIPER: —"
	}
	prefix := "CALIPER"
	if r.LabelA != "" && r.LabelB != "" {
		prefix = fmt.Sprintf("CALIPER %s -> %s", r.LabelA, r.LabelB)
	}
	return fmt.Sprintf(
		"%s | |Δ| %s · ΔX %s · ΔY %s · ΔZ %s · ∠ %.1f°",
		prefix,
		FormatMeasureLength(r.DistM, sys),
		FormatMeasureDelta(r.DX, sys),
		FormatMeasureDelta(r.DY, sys),
		FormatMeasureDelta(r.DZ, sys),
		r.GroundClearanceAngleDeg,
	)
}

// SnapMeasurePointToScene snaps a 2D viewport click to the nearest 3D mesh vertex
// within snapRadiusPx or to the nearest ray-triangle surface intersection on sc (#56).
func SnapMeasurePointToScene(
	cam camera.State,
	screenPos f32.Point,
	physW, physH int,
	sc *scene.Scene,
	snapRadiusPx float64,
) (pt math3d.Vec3, snapKind string, ok bool) {
	if sc == nil || physW < 2 || physH < 2 {
		return math3d.Vec3{}, "", false
	}
	if snapRadiusPx <= 0 {
		snapRadiusPx = 12.0
	}

	// 1. Vertex snap against primary OML mesh (nearest screen vertex within snapRadiusPx).
	if sc.Primary != nil && len(sc.Primary.Positions) >= 3 {
		bestPx := snapRadiusPx
		bestDepth := math.MaxFloat64
		eye := cam.Eye()
		var bestPt math3d.Vec3
		foundVert := false
		pos := sc.Primary.Positions
		for i := 0; i+2 < len(pos); i += 3 {
			v := math3d.Vec3{X: float64(pos[i]), Y: float64(pos[i+1]), Z: float64(pos[i+2])}
			sp, okP := ProjectWorldToScreen(cam, v, physW, physH)
			if !okP {
				continue
			}
			dPx := math.Hypot(float64(sp.X-screenPos.X), float64(sp.Y-screenPos.Y))
			if dPx > snapRadiusPx {
				continue
			}
			depth := v.Sub(eye).Norm()
			if !foundVert || dPx < bestPx-1.5 || (math.Abs(dPx-bestPx) <= 1.5 && depth < bestDepth) {
				bestPx = dPx
				bestDepth = depth
				bestPt = v
				foundVert = true
			}
		}
		if foundVert && vec3IsFinite(bestPt) {
			return bestPt, "vertex", true
		}
	}

	// 2. Surface snap via Möller–Trumbore ray-triangle intersection.
	ndcX := (2.0*float64(screenPos.X)/float64(physW)) - 1.0
	ndcY := 1.0 - (2.0*float64(screenPos.Y)/float64(physH))
	aspect := float64(physW) / float64(physH)
	rayOrig, rayDir := cam.RayFromNDC(ndcX, ndcY, aspect)
	if rayDir.Norm() < 1e-9 {
		return math3d.Vec3{}, "", false
	}
	rayDir = rayDir.Normalized()

	bestT := math.MaxFloat64
	foundSurf := false
	testMesh := func(mb *scene.MeshBuffer) {
		if mb == nil || len(mb.Positions) < 9 || len(mb.Indices) < 3 {
			return
		}
		pos := mb.Positions
		idx := mb.Indices
		nTris := len(idx) / 3
		for i := 0; i < nTris; i++ {
			i0 := int(idx[3*i]) * 3
			i1 := int(idx[3*i+1]) * 3
			i2 := int(idx[3*i+2]) * 3
			if i0 < 0 || i1 < 0 || i2 < 0 || i0+2 >= len(pos) || i1+2 >= len(pos) || i2+2 >= len(pos) {
				continue
			}
			v0 := math3d.Vec3{X: float64(pos[i0]), Y: float64(pos[i0+1]), Z: float64(pos[i0+2])}
			v1 := math3d.Vec3{X: float64(pos[i1]), Y: float64(pos[i1+1]), Z: float64(pos[i1+2])}
			v2 := math3d.Vec3{X: float64(pos[i2]), Y: float64(pos[i2+1]), Z: float64(pos[i2+2])}
			if t, hit := rayTriangleIntersect(rayOrig, rayDir, v0, v1, v2); hit && t > 1e-5 && t < bestT {
				bestT = t
				foundSurf = true
			}
		}
	}
	testMesh(sc.Primary)
	for i := range sc.HardwareParts {
		testMesh(sc.HardwareParts[i].Mesh)
	}
	if foundSurf {
		hitPt := rayOrig.Add(rayDir.Scale(bestT))
		if vec3IsFinite(hitPt) {
			return hitPt, "surface", true
		}
	}
	return math3d.Vec3{}, "", false
}

func rayTriangleIntersect(orig, dir, v0, v1, v2 math3d.Vec3) (float64, bool) {
	const eps = 1e-7
	e1 := v1.Sub(v0)
	e2 := v2.Sub(v0)
	p := dir.Cross(e2)
	det := e1.Dot(p)
	if math.Abs(det) < eps {
		return 0, false
	}
	invDet := 1.0 / det
	tVec := orig.Sub(v0)
	u := tVec.Dot(p) * invDet
	if u < 0 || u > 1 {
		return 0, false
	}
	q := tVec.Cross(e1)
	v := dir.Dot(q) * invDet
	if v < 0 || u+v > 1 {
		return 0, false
	}
	t := e2.Dot(q) * invDet
	if t <= eps {
		return 0, false
	}
	return t, true
}
