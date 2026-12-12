// Package cadmesh provides procedural, watertight, outward-CCW-wound 3D CAD
// mesh builders for standardized mechatronics parts, turbine/propeller engines,
// enclosures, ducts, plumbing, and cutaway hardware assemblies.
package cadmesh

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

const defaultSmoothCreaseAngleDeg = 42.0

func signPow(v, p float64) float64 {
	if v == 0 {
		return 0
	}
	mag := math.Pow(math.Abs(v), p)
	if v < 0 {
		return -mag
	}
	return mag
}

func appendTri(mb *scene.MeshBuffer, p0, p1, p2 math3d.Vec3, compID, panelID uint32) {
	n := p1.Sub(p0).Cross(p2.Sub(p0)).Normalized()
	base := uint32(len(mb.Positions) / 3)
	mb.Positions = append(mb.Positions,
		float32(p0.X), float32(p0.Y), float32(p0.Z),
		float32(p1.X), float32(p1.Y), float32(p1.Z),
		float32(p2.X), float32(p2.Y), float32(p2.Z),
	)
	nx, ny, nz := float32(n.X), float32(n.Y), float32(n.Z)
	mb.Normals = append(mb.Normals,
		nx, ny, nz,
		nx, ny, nz,
		nx, ny, nz,
	)
	mb.Indices = append(mb.Indices, base, base+1, base+2)
	mb.ComponentID = append(mb.ComponentID, compID)
	mb.PanelID = append(mb.PanelID, panelID)
}

func appendQuad(mb *scene.MeshBuffer, p0, p1, p2, p3 math3d.Vec3, compID uint32, panelID *uint32) {
	pid := *panelID
	appendTri(mb, p0, p1, p2, compID, pid)
	appendTri(mb, p0, p2, p3, compID, pid)
	*panelID++
}

// appendBox appends a closed axis-aligned outward-CCW-wound box centered at c.
func appendBox(mb *scene.MeshBuffer, c math3d.Vec3, lx, ly, lz float64, compID uint32, panelID *uint32) {
	hx, hy, hz := 0.5*lx, 0.5*ly, 0.5*lz
	x0, x1 := c.X-hx, c.X+hx
	y0, y1 := c.Y-hy, c.Y+hy
	z0, z1 := c.Z-hz, c.Z+hz

	appendQuad(mb,
		math3d.Vec3{X: x0, Y: y0, Z: z0},
		math3d.Vec3{X: x0, Y: y0, Z: z1},
		math3d.Vec3{X: x0, Y: y1, Z: z1},
		math3d.Vec3{X: x0, Y: y1, Z: z0},
		compID, panelID)
	appendQuad(mb,
		math3d.Vec3{X: x1, Y: y0, Z: z0},
		math3d.Vec3{X: x1, Y: y1, Z: z0},
		math3d.Vec3{X: x1, Y: y1, Z: z1},
		math3d.Vec3{X: x1, Y: y0, Z: z1},
		compID, panelID)
	appendQuad(mb,
		math3d.Vec3{X: x0, Y: y0, Z: z0},
		math3d.Vec3{X: x1, Y: y0, Z: z0},
		math3d.Vec3{X: x1, Y: y0, Z: z1},
		math3d.Vec3{X: x0, Y: y0, Z: z1},
		compID, panelID)
	appendQuad(mb,
		math3d.Vec3{X: x0, Y: y1, Z: z0},
		math3d.Vec3{X: x0, Y: y1, Z: z1},
		math3d.Vec3{X: x1, Y: y1, Z: z1},
		math3d.Vec3{X: x1, Y: y1, Z: z0},
		compID, panelID)
	appendQuad(mb,
		math3d.Vec3{X: x0, Y: y0, Z: z0},
		math3d.Vec3{X: x0, Y: y1, Z: z0},
		math3d.Vec3{X: x1, Y: y1, Z: z0},
		math3d.Vec3{X: x1, Y: y0, Z: z0},
		compID, panelID)
	appendQuad(mb,
		math3d.Vec3{X: x0, Y: y0, Z: z1},
		math3d.Vec3{X: x1, Y: y0, Z: z1},
		math3d.Vec3{X: x1, Y: y1, Z: z1},
		math3d.Vec3{X: x0, Y: y1, Z: z1},
		compID, panelID)
}

func appendHWBox(mb *scene.MeshBuffer, center, size math3d.Vec3, compID uint32, panelID *uint32) {
	appendBox(mb, center, size.X, size.Y, size.Z, compID, panelID)
}

func appendOrientedBox(
	mb *scene.MeshBuffer,
	c, ax, ay, az math3d.Vec3,
	hx, hy, hz float64,
	compID uint32,
	panelID *uint32,
	panelFlags uint32,
) {
	u := ax.Scale(hx)
	v := ay.Scale(hy)
	w := az.Scale(hz)
	p := func(su, sv, sw float64) math3d.Vec3 {
		return c.Add(u.Scale(su)).Add(v.Scale(sv)).Add(w.Scale(sw))
	}
	b0, b1, b2, b3 := p(-1, -1, -1), p(1, -1, -1), p(1, 1, -1), p(-1, 1, -1)
	t0, t1, t2, t3 := p(-1, -1, 1), p(1, -1, 1), p(1, 1, 1), p(-1, 1, 1)

	startIdx := len(mb.PanelID)
	appendOrientedPrism(mb, b0, b1, b2, b3, t0, t1, t2, t3, compID, panelID)
	if panelFlags != 0 {
		for i := startIdx; i < len(mb.PanelID); i++ {
			mb.PanelID[i] |= panelFlags
		}
	}
}

// appendOrientedPrism appends a closed outward-CCW-wound hexahedron connecting
// a 4-vertex base loop (b0..b3) and a 4-vertex top loop (t0..t3).
func appendOrientedPrism(
	mb *scene.MeshBuffer,
	b0, b1, b2, b3 math3d.Vec3,
	t0, t1, t2, t3 math3d.Vec3,
	compID uint32,
	panelID *uint32,
) {
	appendQuad(mb, t0, t1, t2, t3, compID, panelID)
	appendQuad(mb, b0, b3, b2, b1, compID, panelID)
	appendQuad(mb, b0, b1, t1, t0, compID, panelID)
	appendQuad(mb, b1, b2, t2, t1, compID, panelID)
	appendQuad(mb, b2, b3, t3, t2, compID, panelID)
	appendQuad(mb, b3, b0, t0, t3, compID, panelID)
}

func rotateVecEulerXYZ(v, rotDeg math3d.Vec3) math3d.Vec3 {
	rx := rotDeg.X * math.Pi / 180.0
	ry := rotDeg.Y * math.Pi / 180.0
	rz := rotDeg.Z * math.Pi / 180.0
	x, y, z := v.X, v.Y, v.Z
	if rx != 0 {
		cx, sx := math.Cos(rx), math.Sin(rx)
		y, z = y*cx-z*sx, y*sx+z*cx
	}
	if ry != 0 {
		cy, sy := math.Cos(ry), math.Sin(ry)
		x, z = x*cy+z*sy, -x*sy+z*cy
	}
	if rz != 0 {
		cz, sz := math.Cos(rz), math.Sin(rz)
		x, y = x*cz-y*sz, x*sz+y*cz
	}
	return math3d.Vec3{X: x, Y: y, Z: z}
}

func rotateMeshBufferAbout(mb *scene.MeshBuffer, center, rotDeg math3d.Vec3) {
	if mb == nil || (rotDeg.X == 0 && rotDeg.Y == 0 && rotDeg.Z == 0) {
		return
	}
	for i := 0; i+2 < len(mb.Positions); i += 3 {
		rel := math3d.Vec3{
			X: float64(mb.Positions[i]) - center.X,
			Y: float64(mb.Positions[i+1]) - center.Y,
			Z: float64(mb.Positions[i+2]) - center.Z,
		}
		rot := rotateVecEulerXYZ(rel, rotDeg).Add(center)
		mb.Positions[i] = float32(rot.X)
		mb.Positions[i+1] = float32(rot.Y)
		mb.Positions[i+2] = float32(rot.Z)
	}
	for i := 0; i+2 < len(mb.Normals); i += 3 {
		n := math3d.Vec3{
			X: float64(mb.Normals[i]),
			Y: float64(mb.Normals[i+1]),
			Z: float64(mb.Normals[i+2]),
		}
		rn := rotateVecEulerXYZ(n, rotDeg).Normalized()
		mb.Normals[i] = float32(rn.X)
		mb.Normals[i+1] = float32(rn.Y)
		mb.Normals[i+2] = float32(rn.Z)
	}
	mb.ComputeBBox()
	mb.ComputeSmoothNormals(defaultSmoothCreaseAngleDeg)
}

func hwEllipseRing(x, cy, cz, ry, rz float64, nSeg int) []math3d.Vec3 {
	ring := make([]math3d.Vec3, nSeg)
	for k := 0; k < nSeg; k++ {
		th := 2.0 * math.Pi * float64(k) / float64(nSeg)
		ring[k] = math3d.Vec3{X: x, Y: cy + ry*math.Cos(th), Z: cz + rz*math.Sin(th)}
	}
	return ring
}

func hwSuperEllipseRing(x, cy, cz, ry, rz, exp float64, nSeg int) []math3d.Vec3 {
	ring := make([]math3d.Vec3, nSeg)
	inv := 2.0 / exp
	for k := 0; k < nSeg; k++ {
		th := 2.0 * math.Pi * float64(k) / float64(nSeg)
		ring[k] = math3d.Vec3{
			X: x,
			Y: cy + ry*signPow(math.Cos(th), inv),
			Z: cz + rz*signPow(math.Sin(th), inv),
		}
	}
	return ring
}

func hwChinedRing(x, cy, cz, ry, rz float64) []math3d.Vec3 {
	return []math3d.Vec3{
		{X: x, Y: cy + ry, Z: cz - rz*0.15},
		{X: x, Y: cy + ry*0.72, Z: cz + rz*0.78},
		{X: x, Y: cy + ry*0.25, Z: cz + rz},
		{X: x, Y: cy - ry*0.25, Z: cz + rz},
		{X: x, Y: cy - ry*0.72, Z: cz + rz*0.78},
		{X: x, Y: cy - ry, Z: cz - rz*0.15},
		{X: x, Y: cy - ry*0.80, Z: cz - rz},
		{X: x, Y: cy + ry*0.80, Z: cz - rz},
	}
}

func appendLoftedRings(mb *scene.MeshBuffer, rings [][]math3d.Vec3, compID uint32, panelID *uint32, capFront, capBack bool) {
	if len(rings) < 2 || len(rings[0]) < 3 {
		return
	}
	nSeg := len(rings[0])
	for i := 1; i < len(rings); i++ {
		prev, cur := rings[i-1], rings[i]
		for k := 0; k < nSeg; k++ {
			kn := (k + 1) % nSeg
			appendQuad(mb, prev[k], prev[kn], cur[kn], cur[k], compID, panelID)
		}
	}
	if capFront {
		r0 := rings[0]
		var c math3d.Vec3
		for _, p := range r0 {
			c = c.Add(p)
		}
		c = c.Scale(1.0 / float64(nSeg))
		pid := *panelID
		for k := 0; k < nSeg; k++ {
			kn := (k + 1) % nSeg
			appendTri(mb, c, r0[kn], r0[k], compID, pid)
		}
		*panelID++
	}
	if capBack {
		rN := rings[len(rings)-1]
		var c math3d.Vec3
		for _, p := range rN {
			c = c.Add(p)
		}
		c = c.Scale(1.0 / float64(nSeg))
		pid := *panelID
		for k := 0; k < nSeg; k++ {
			kn := (k + 1) % nSeg
			appendTri(mb, c, rN[k], rN[kn], compID, pid)
		}
		*panelID++
	}
}

func appendOrientedCylinder(mb *scene.MeshBuffer, p0, p1 math3d.Vec3, r0, r1 float64, nSeg int, compID uint32, panelID *uint32) {
	axis := p1.Sub(p0)
	length := axis.Norm()
	if length < 1e-6 {
		return
	}
	ax := axis.Scale(1.0 / length)
	ref := math3d.Vec3{X: 0, Y: 0, Z: 1}
	if math.Abs(ax.Z) > 0.9 {
		ref = math3d.Vec3{X: 1, Y: 0, Z: 0}
	}
	u := ref.Cross(ax).Normalized()
	v := ax.Cross(u).Normalized()

	ring0 := make([]math3d.Vec3, nSeg)
	ring1 := make([]math3d.Vec3, nSeg)
	for k := 0; k < nSeg; k++ {
		th := 2.0 * math.Pi * float64(k) / float64(nSeg)
		ct, st := math.Cos(th), math.Sin(th)
		dir := u.Scale(ct).Add(v.Scale(st))
		ring0[k] = p0.Add(dir.Scale(r0))
		ring1[k] = p1.Add(dir.Scale(r1))
	}
	appendLoftedRings(mb, [][]math3d.Vec3{ring0, ring1}, compID, panelID, true, true)
}

func appendOrientedStrut(mb *scene.MeshBuffer, p0, p1 math3d.Vec3, halfW, halfT float64, compID uint32, panelID *uint32) {
	axis := p1.Sub(p0)
	length := axis.Norm()
	if length < 1e-6 {
		return
	}
	ax := axis.Scale(1.0 / length)
	ref := math3d.Vec3{X: 0, Y: 1, Z: 0}
	if math.Abs(ax.Y) > 0.9 {
		ref = math3d.Vec3{X: 0, Y: 0, Z: 1}
	}
	u := ref.Cross(ax).Normalized()
	v := ax.Cross(u).Normalized()

	mkRing := func(p math3d.Vec3) []math3d.Vec3 {
		return []math3d.Vec3{
			p.Add(u.Scale(halfW)).Add(v.Scale(halfT)),
			p.Add(u.Scale(-halfW)).Add(v.Scale(halfT)),
			p.Add(u.Scale(-halfW)).Add(v.Scale(-halfT)),
			p.Add(u.Scale(halfW)).Add(v.Scale(-halfT)),
		}
	}
	appendLoftedRings(mb, [][]math3d.Vec3{mkRing(p0), mkRing(p1)}, compID, panelID, true, true)
}

func appendAerodynamicFin(mb *scene.MeshBuffer, rootLE, rootTE, tipLE, tipTE math3d.Vec3, halfThick float64, compID uint32, panelID *uint32) {
	chordRoot := rootTE.Sub(rootLE)
	spanVec := tipLE.Sub(rootLE)
	normal := chordRoot.Cross(spanVec).Normalized()
	if normal.Norm() < 1e-6 {
		return
	}
	rootMid := rootLE.Add(chordRoot.Scale(0.35))
	tipMid := tipLE.Add(tipTE.Sub(tipLE).Scale(0.35))
	tVec := normal.Scale(halfThick)

	rMidU, rMidL := rootMid.Add(tVec), rootMid.Sub(tVec)
	tMidU, tMidL := tipMid.Add(tVec), tipMid.Sub(tVec)

	appendQuad(mb, rootLE, rMidU, tMidU, tipLE, compID, panelID)
	appendQuad(mb, rMidU, rootTE, tipTE, tMidU, compID, panelID)
	appendQuad(mb, tipLE, tMidL, rMidL, rootLE, compID, panelID)
	appendQuad(mb, tMidL, tipTE, rootTE, rMidL, compID, panelID)
	pid := *panelID
	appendTri(mb, tipLE, tMidU, tMidL, compID, pid)
	appendTri(mb, tMidU, tipTE, tMidL, compID, pid)
	*panelID++
}

func appendGroovedTire(mb *scene.MeshBuffer, center math3d.Vec3, outerR, innerR, width float64, nSeg int, compID uint32, panelID *uint32) {
	halfW := width * 0.5
	midR := 0.5 * (outerR + innerR)
	profile := []struct {
		dy, r float64
	}{
		{-halfW, innerR},
		{-halfW * 0.92, outerR * 0.94},
		{-halfW * 0.35, outerR},
		{0.0, outerR * 0.97},
		{halfW * 0.35, outerR},
		{halfW * 0.92, outerR * 0.94},
		{halfW, innerR},
	}
	rings := make([][]math3d.Vec3, len(profile))
	for i, pr := range profile {
		ring := make([]math3d.Vec3, nSeg)
		for k := 0; k < nSeg; k++ {
			th := 2.0 * math.Pi * float64(k) / float64(nSeg)
			ring[k] = math3d.Vec3{
				X: center.X + pr.r*math.Cos(th),
				Y: center.Y + pr.dy,
				Z: center.Z + pr.r*math.Sin(th),
			}
		}
		rings[i] = ring
	}
	appendLoftedRings(mb, rings, compID, panelID, true, true)
	appendOrientedCylinder(
		mb,
		math3d.Vec3{X: center.X, Y: center.Y - halfW*0.75, Z: center.Z},
		math3d.Vec3{X: center.X, Y: center.Y + halfW*0.75, Z: center.Z},
		midR*0.48,
		midR*0.48,
		10,
		compID,
		panelID,
	)
}
