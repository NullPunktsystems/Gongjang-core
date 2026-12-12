package scene

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func appendTri(mb *MeshBuffer, a, b, c math3d.Vec3, compID, panelID uint32) {
	mb.AppendTriangle(a, b, c, compID, panelID)
}

// AppendTriangle appends a single CCW triangle with computed outward unit normal.
func (m *MeshBuffer) AppendTriangle(a, b, c math3d.Vec3, compID, panelID uint32) {
	e1 := b.Sub(a)
	e2 := c.Sub(a)
	n := e1.Cross(e2)
	nl := math.Sqrt(n.X*n.X + n.Y*n.Y + n.Z*n.Z)
	if math.IsNaN(nl) || math.IsInf(nl, 0) || nl < 1e-12 {
		n = math3d.Vec3{Z: 1}
	} else {
		n = n.Scale(1.0 / nl)
	}
	base := uint32(len(m.Positions) / 3)
	m.Positions = append(m.Positions,
		float32(a.X), float32(a.Y), float32(a.Z),
		float32(b.X), float32(b.Y), float32(b.Z),
		float32(c.X), float32(c.Y), float32(c.Z),
	)
	nx, ny, nz := float32(n.X), float32(n.Y), float32(n.Z)
	m.Normals = append(m.Normals, nx, ny, nz, nx, ny, nz, nx, ny, nz)
	m.Indices = append(m.Indices, base, base+1, base+2)
	m.ComponentID = append(m.ComponentID, compID)
	m.PanelID = append(m.PanelID, panelID)
}

// AppendQuad appends a watertight CCW quad split into two triangles.
func (m *MeshBuffer) AppendQuad(a, b, c, d math3d.Vec3, compID, panelID uint32) {
	m.AppendTriangle(a, b, c, compID, panelID)
	m.AppendTriangle(a, c, d, compID, panelID)
}

// AppendBox appends an axis-aligned solid box centered at center with dimensions (dx, dy, dz).
func (m *MeshBuffer) AppendBox(center math3d.Vec3, dx, dy, dz float64, compID uint32) {
	hx, hy, hz := dx*0.5, dy*0.5, dz*0.5
	x0, x1 := center.X-hx, center.X+hx
	y0, y1 := center.Y-hy, center.Y+hy
	z0, z1 := center.Z-hz, center.Z+hz

	p000 := math3d.Vec3{X: x0, Y: y0, Z: z0}
	p100 := math3d.Vec3{X: x1, Y: y0, Z: z0}
	p110 := math3d.Vec3{X: x1, Y: y1, Z: z0}
	p010 := math3d.Vec3{X: x0, Y: y1, Z: z0}
	p001 := math3d.Vec3{X: x0, Y: y0, Z: z1}
	p101 := math3d.Vec3{X: x1, Y: y0, Z: z1}
	p111 := math3d.Vec3{X: x1, Y: y1, Z: z1}
	p011 := math3d.Vec3{X: x0, Y: y1, Z: z1}

	m.AppendQuad(p001, p101, p111, p011, compID, 1) // +Z
	m.AppendQuad(p000, p010, p110, p100, compID, 2) // -Z
	m.AppendQuad(p100, p110, p111, p101, compID, 3) // +X
	m.AppendQuad(p000, p001, p011, p010, compID, 4) // -X
	m.AppendQuad(p010, p011, p111, p110, compID, 5) // +Y
	m.AppendQuad(p000, p100, p101, p001, compID, 6) // -Y
}

// AppendCylinderX appends a watertight cylinder along the X axis from x0 to x1 with radius r.
func (m *MeshBuffer) AppendCylinderX(x0, x1, cy, cz, r float64, segs int, compID uint32) {
	if segs < 8 {
		segs = 8
	}
	c0 := math3d.Vec3{X: x0, Y: cy, Z: cz}
	c1 := math3d.Vec3{X: x1, Y: cy, Z: cz}
	for i := 0; i < segs; i++ {
		a0 := 2 * math.Pi * float64(i) / float64(segs)
		a1 := 2 * math.Pi * float64(i+1) / float64(segs)
		p00 := math3d.Vec3{X: x0, Y: cy + r*math.Cos(a0), Z: cz + r*math.Sin(a0)}
		p01 := math3d.Vec3{X: x0, Y: cy + r*math.Cos(a1), Z: cz + r*math.Sin(a1)}
		p10 := math3d.Vec3{X: x1, Y: cy + r*math.Cos(a0), Z: cz + r*math.Sin(a0)}
		p11 := math3d.Vec3{X: x1, Y: cy + r*math.Cos(a1), Z: cz + r*math.Sin(a1)}
		m.AppendQuad(p00, p10, p11, p01, compID, uint32(i+1))
		m.AppendTriangle(c0, p01, p00, compID, 1)
		m.AppendTriangle(c1, p10, p11, compID, 2)
	}
}

// AppendHollowRingX appends a hollow annular cylinder (outer radius rOut, inner bore rIn) along X.
func (m *MeshBuffer) AppendHollowRingX(x0, x1, cy, cz, rOut, rIn float64, segs int, compID uint32) {
	if segs < 12 {
		segs = 12
	}
	if rIn <= 0 || rIn >= rOut {
		m.AppendCylinderX(x0, x1, cy, cz, rOut, segs, compID)
		return
	}
	for i := 0; i < segs; i++ {
		a0 := 2 * math.Pi * float64(i) / float64(segs)
		a1 := 2 * math.Pi * float64(i+1) / float64(segs)
		c0, s0 := math.Cos(a0), math.Sin(a0)
		c1, s1 := math.Cos(a1), math.Sin(a1)

		o00 := math3d.Vec3{X: x0, Y: cy + rOut*c0, Z: cz + rOut*s0}
		o01 := math3d.Vec3{X: x0, Y: cy + rOut*c1, Z: cz + rOut*s1}
		o10 := math3d.Vec3{X: x1, Y: cy + rOut*c0, Z: cz + rOut*s0}
		o11 := math3d.Vec3{X: x1, Y: cy + rOut*c1, Z: cz + rOut*s1}

		i00 := math3d.Vec3{X: x0, Y: cy + rIn*c0, Z: cz + rIn*s0}
		i01 := math3d.Vec3{X: x0, Y: cy + rIn*c1, Z: cz + rIn*s1}
		i10 := math3d.Vec3{X: x1, Y: cy + rIn*c0, Z: cz + rIn*s0}
		i11 := math3d.Vec3{X: x1, Y: cy + rIn*c1, Z: cz + rIn*s1}

		m.AppendQuad(o00, o10, o11, o01, compID, uint32(i+1)) // outer wall
		m.AppendQuad(i00, i01, i11, i10, compID, uint32(i+1)) // inner bore
		m.AppendQuad(o00, o01, i01, i00, compID, 1)           // front face (-X)
		m.AppendQuad(o10, i10, i11, o11, compID, 2)           // aft face (+X)
	}
}

// BuildSampleIndustrialAssembly constructs a parametric machined CNC mounting
// bracket + flanged drive housing + 4 gusset ribs + stepped drive shaft in meters.
// Demonstrates Gongjang Core's CAD solid primitives, hard-edge extraction, and 3D-to-2D HLR.
func BuildSampleIndustrialAssembly(lengthM, flangeDiaM, boreDiaM float64) *MeshBuffer {
	if lengthM < 0.25 {
		lengthM = 0.25
	}
	if flangeDiaM < 0.16 {
		flangeDiaM = 0.16
	}
	if boreDiaM <= 0 || boreDiaM >= flangeDiaM*0.75 {
		boreDiaM = flangeDiaM * 0.42
	}
	mb := &MeshBuffer{RevisionID: "gongjang-sample-v1"}
	rFlange := flangeDiaM * 0.5
	rHub := flangeDiaM * 0.34
	rBore := boreDiaM * 0.5

	// 1. Machined base mounting plate (-X face datum A)
	mb.AppendBox(math3d.Vec3{X: -lengthM * 0.46, Y: 0, Z: 0}, lengthM*0.08, flangeDiaM*1.25, flangeDiaM*1.25, 1)
	// 2. Main hollow turbine/actuator housing collar
	mb.AppendHollowRingX(-lengthM*0.42, lengthM*0.20, 0, 0, rHub, rBore, 32, 2)
	// 3. Forward bolted flange ring
	mb.AppendHollowRingX(-lengthM*0.42, -lengthM*0.33, 0, 0, rFlange, rBore, 32, 3)
	// 4. Aft stepped flange ring
	mb.AppendHollowRingX(lengthM*0.14, lengthM*0.22, 0, 0, rFlange*0.88, rBore, 32, 3)
	// 5. Output drive shaft protruding aft (+X)
	mb.AppendCylinderX(lengthM*0.20, lengthM*0.50, 0, 0, rBore*0.72, 28, 4)
	// 6. 4 structural mounting gusset ribs around housing
	ribLen := lengthM * 0.48
	ribX := -lengthM * 0.11
	ribT := math.Max(0.014, flangeDiaM*0.06)
	ribH := (rFlange - rHub) * 0.92
	if ribH > 0.01 {
		mb.AppendBox(math3d.Vec3{X: ribX, Y: rHub + ribH*0.42, Z: 0}, ribLen, ribH, ribT, 5)
		mb.AppendBox(math3d.Vec3{X: ribX, Y: -(rHub + ribH*0.42), Z: 0}, ribLen, ribH, ribT, 5)
		mb.AppendBox(math3d.Vec3{X: ribX, Y: 0, Z: rHub + ribH*0.42}, ribLen, ribT, ribH, 5)
		mb.AppendBox(math3d.Vec3{X: ribX, Y: 0, Z: -(rHub + ribH*0.42)}, ribLen, ribT, ribH, 5)
	}

	mb.ComputeBBox()
	mb.ComputeSmoothNormals(36.0)
	return mb
}
