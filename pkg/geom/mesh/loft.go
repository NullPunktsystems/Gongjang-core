package mesh

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// CrossSectionSpec defines a single axial superellipse cross-section for
// lofted bodies (fuselages, hulls, nacelles, ducts, chassis shells).
type CrossSectionSpec struct {
	StationX        float64 // Axial station coordinate along +X (m)
	CenterY         float64 // Lateral centerline offset (m)
	CenterZ         float64 // Vertical centerline offset (m)
	HalfWidth       float64 // Y semi-axis (m)
	HalfHeight      float64 // Z semi-axis (m)
	SuperellipseExp float64 // Superellipse exponent (2 = ellipse, >2 = squircle, <2 = chined diamond)
	TopExp          float64 // Optional upper-half exponent override when > 0
	BottomExp       float64 // Optional lower-half exponent override when > 0
}

// SampleSuperellipseRing evaluates nCirc ordered points around a CrossSectionSpec
// in the Y-Z plane at StationX.
func SampleSuperellipseRing(sec CrossSectionSpec, nCirc int) []math3d.Vec3 {
	if nCirc < 4 {
		nCirc = 16
	}
	hw := math.Max(sec.HalfWidth, 1e-4)
	hh := math.Max(sec.HalfHeight, 1e-4)
	baseExp := sec.SuperellipseExp
	if baseExp <= 0 || math.IsNaN(baseExp) {
		baseExp = 2.0
	}

	ring := make([]math3d.Vec3, nCirc)
	dTh := 2.0 * math.Pi / float64(nCirc)
	for j := 0; j < nCirc; j++ {
		st, ct := math.Sincos(dTh * float64(j))
		exp := baseExp
		if st >= 0 && sec.TopExp > 0 {
			exp = sec.TopExp
		} else if st < 0 && sec.BottomExp > 0 {
			exp = sec.BottomExp
		}
		p := 2.0 / exp
		y := sec.CenterY + hw*signedPow(ct, p)
		z := sec.CenterZ + hh*signedPow(st, p)
		ring[j] = math3d.Vec3{X: sec.StationX, Y: y, Z: z}
	}
	return ring
}

func signedPow(v, p float64) float64 {
	if v == 0 {
		return 0
	}
	mag := math.Pow(math.Abs(v), p)
	if v < 0 {
		return -mag
	}
	return mag
}

// BuildSuperellipseBodyMesh lofts a watertight genus-0 PanelMesh across an
// ordered list of CrossSectionSpecs.
func BuildSuperellipseBodyMesh(sections []CrossSectionSpec, nCirc int, compID, surfID uint32) *PanelMesh {
	if len(sections) < 2 {
		return &PanelMesh{}
	}
	if nCirc < 4 {
		nCirc = 24
	}
	rings := make([][]math3d.Vec3, len(sections))
	for i, sec := range sections {
		rings[i] = SampleSuperellipseRing(sec, nCirc)
	}
	return BuildClosedLoftMesh(rings, compID, surfID)
}

// BuildTubeMesh sweeps circular cross-sections along a 3D centerline with
// parallel-transport frame propagation to avoid Frenet twist flips.
func BuildTubeMesh(centerline []math3d.Vec3, radii []float64, nCirc int, compID, surfID uint32) *PanelMesh {
	n := len(centerline)
	if n < 2 || len(radii) != n {
		return &PanelMesh{}
	}
	if nCirc < 4 {
		nCirc = 16
	}

	tangents := make([]math3d.Vec3, n)
	for i := 0; i < n; i++ {
		switch {
		case i == 0:
			tangents[i] = centerline[1].Sub(centerline[0]).Normalized()
		case i == n-1:
			tangents[i] = centerline[n-1].Sub(centerline[n-2]).Normalized()
		default:
			t := centerline[i+1].Sub(centerline[i-1])
			if t.NormSq() < 1e-12 {
				t = centerline[i].Sub(centerline[i-1])
			}
			tangents[i] = t.Normalized()
		}
		if tangents[i].NormSq() < 1e-12 {
			tangents[i] = math3d.Vec3{X: 1, Y: 0, Z: 0}
		}
	}

	// Pick an initial normal perpendicular to tangents[0].
	ref := math3d.Vec3{X: 0, Y: 0, Z: 1}
	if math.Abs(tangents[0].Dot(ref)) > 0.9 {
		ref = math3d.Vec3{X: 0, Y: 1, Z: 0}
	}
	uAxis := tangents[0].Cross(ref).Normalized()
	vAxis := tangents[0].Cross(uAxis).Normalized()

	cosTab := make([]float64, nCirc)
	sinTab := make([]float64, nCirc)
	dTh := 2.0 * math.Pi / float64(nCirc)
	for j := 0; j < nCirc; j++ {
		sinTab[j], cosTab[j] = math.Sincos(dTh * float64(j))
	}

	rings := make([][]math3d.Vec3, n)
	for i := 0; i < n; i++ {
		if i > 0 {
			// Parallel-transport uAxis onto the plane orthogonal to tangents[i].
			uProj := uAxis.Sub(tangents[i].Scale(uAxis.Dot(tangents[i])))
			if uProj.NormSq() > 1e-12 {
				uAxis = uProj.Normalized()
			}
			vAxis = tangents[i].Cross(uAxis).Normalized()
		}
		r := math.Max(radii[i], 1e-4)
		ring := make([]math3d.Vec3, nCirc)
		c := centerline[i]
		ru := uAxis.Scale(r)
		rv := vAxis.Scale(r)
		for j := 0; j < nCirc; j++ {
			ring[j] = c.Add(ru.Scale(cosTab[j])).Add(rv.Scale(sinTab[j]))
		}
		rings[i] = ring
	}
	return BuildClosedLoftMesh(rings, compID, surfID)
}

// BuildBoxMesh creates a watertight 6-quad axis-aligned box from minPt to maxPt.
func BuildBoxMesh(minPt, maxPt math3d.Vec3, compID, surfID uint32) *PanelMesh {
	x0, y0, z0 := minPt.X, minPt.Y, minPt.Z
	x1, y1, z1 := maxPt.X, maxPt.Y, maxPt.Z
	if x1 < x0 {
		x0, x1 = x1, x0
	}
	if y1 < y0 {
		y0, y1 = y1, y0
	}
	if z1 < z0 {
		z0, z1 = z1, z0
	}
	m := &PanelMesh{
		Vertices: []math3d.Vec3{
			{X: x0, Y: y0, Z: z0}, // 0
			{X: x1, Y: y0, Z: z0}, // 1
			{X: x1, Y: y1, Z: z0}, // 2
			{X: x0, Y: y1, Z: z0}, // 3
			{X: x0, Y: y0, Z: z1}, // 4
			{X: x1, Y: y0, Z: z1}, // 5
			{X: x1, Y: y1, Z: z1}, // 6
			{X: x0, Y: y1, Z: z1}, // 7
		},
	}
	m.addQuad(0, 3, 2, 1, compID, surfID) // -Z
	m.addQuad(4, 5, 6, 7, compID, surfID) // +Z
	m.addQuad(0, 1, 5, 4, compID, surfID) // -Y
	m.addQuad(2, 3, 7, 6, compID, surfID) // +Y
	m.addQuad(0, 4, 7, 3, compID, surfID) // -X
	m.addQuad(1, 2, 6, 5, compID, surfID) // +X
	return m
}
