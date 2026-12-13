package gpuvk

import (
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"image"
	"image/color"
	"math"
	"strings"
)

// appendSelectedCreaseLines extracts boundary and sharp crease edges (> 50 deg dihedral)
// of every selected component in sc and emits a crisp Flyout-style warm amber-gold (#FACC15) outline.
func appendSelectedCreaseLines(dst []lineVertex, m *scene.MeshBuffer, sc *scene.Scene) []lineVertex {
	if m == nil || sc == nil || sc.SelectedCompsFingerprint() == 0 || m.TriangleCount() == 0 {
		return dst
	}
	type vKey [3]int32
	type edgeKey struct {
		comp uint32
		a, b vKey
	}
	type edgeInfo struct {
		p0, p1 [3]float32
		n0, n1 [3]float32
		count  int
		sharp  bool
	}
	quant := func(x, y, z float32) vKey {
		return vKey{
			int32(math.Round(float64(x) * 2000.0)),
			int32(math.Round(float64(y) * 2000.0)),
			int32(math.Round(float64(z) * 2000.0)),
		}
	}
	lessKey := func(a, b vKey) bool {
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		if a[1] != b[1] {
			return a[1] < b[1]
		}
		return a[2] < b[2]
	}

	edges := make(map[edgeKey]*edgeInfo, 256)
	nTris := m.TriangleCount()
	for t := 0; t < nTris; t++ {
		if t >= len(m.ComponentID) || !sc.IsComponentSelected(m.ComponentID[t]) {
			continue
		}
		compID := m.ComponentID[t]
		vi0, vi1, vi2 := m.Indices[t*3], m.Indices[t*3+1], m.Indices[t*3+2]
		p := [3][3]float32{
			{m.Positions[vi0*3], m.Positions[vi0*3+1], m.Positions[vi0*3+2]},
			{m.Positions[vi1*3], m.Positions[vi1*3+1], m.Positions[vi1*3+2]},
			{m.Positions[vi2*3], m.Positions[vi2*3+1], m.Positions[vi2*3+2]},
		}
		e1x, e1y, e1z := p[1][0]-p[0][0], p[1][1]-p[0][1], p[1][2]-p[0][2]
		e2x, e2y, e2z := p[2][0]-p[0][0], p[2][1]-p[0][1], p[2][2]-p[0][2]
		nx, ny, nz := e1y*e2z-e1z*e2y, e1z*e2x-e1x*e2z, e1x*e2y-e1y*e2x
		nLen := float32(math.Sqrt(float64(nx*nx + ny*ny + nz*nz)))
		if nLen <= 1e-6 {
			continue
		}
		nx, ny, nz = nx/nLen, ny/nLen, nz/nLen
		k := [3]vKey{
			quant(p[0][0], p[0][1], p[0][2]),
			quant(p[1][0], p[1][1], p[1][2]),
			quant(p[2][0], p[2][1], p[2][2]),
		}
		for e := 0; e < 3; e++ {
			i0, i1 := e, (e+1)%3
			ka, kb := k[i0], k[i1]
			if ka == kb {
				continue
			}
			pa, pb := p[i0], p[i1]
			if lessKey(kb, ka) {
				ka, kb = kb, ka
				pa, pb = pb, pa
			}
			ek := edgeKey{comp: compID, a: ka, b: kb}
			info, ok := edges[ek]
			if !ok {
				edges[ek] = &edgeInfo{p0: pa, p1: pb, n0: [3]float32{nx, ny, nz}, n1: [3]float32{nx, ny, nz}, count: 1}
			} else {
				info.count++
				info.n1 = [3]float32{nx, ny, nz}
				dot := info.n0[0]*nx + info.n0[1]*ny + info.n0[2]*nz
				if dot < 0.643 { // > ~50 degrees dihedral crease
					info.sharp = true
				}
			}
		}
	}

	const r, g, b, a = float32(250.0 / 255.0), float32(204.0 / 255.0), float32(21.0 / 255.0), float32(0.96)
	for _, info := range edges {
		if info.count == 1 || info.sharp {
			// Offset slightly along the bisector normal to prevent Z-fighting against either face.
			bx := info.n0[0] + info.n1[0]
			by := info.n0[1] + info.n1[1]
			bz := info.n0[2] + info.n1[2]
			bLen := float32(math.Sqrt(float64(bx*bx + by*by + bz*bz)))
			if bLen > 1e-4 {
				bx, by, bz = bx/bLen, by/bLen, bz/bLen
			} else {
				bx, by, bz = info.n0[0], info.n0[1], info.n0[2]
			}
			ox, oy, oz := bx*0.005, by*0.005, bz*0.005
			dst = append(dst,
				lineVertex{info.p0[0] + ox, info.p0[1] + oy, info.p0[2] + oz, r, g, b, a, 0},
				lineVertex{info.p1[0] + ox, info.p1[1] + oy, info.p1[2] + oz, r, g, b, a, 0},
			)
		}
	}
	return dst
}

func appendStationLoopLines(dst []lineVertex, loop []math3d.Vec3) []lineVertex {
	n := len(loop)
	segCount := n - 1
	if n >= 3 {
		segCount = n
	}
	const r, g, b, a = float32(168.0 / 255.0), float32(85.0 / 255.0), float32(247.0 / 255.0), float32(0.35)
	for i := 0; i < segCount; i++ {
		p0 := loop[i]
		p1 := loop[(i+1)%n]
		dst = append(dst,
			lineVertex{float32(p0.X), float32(p0.Y), float32(p0.Z), r, g, b, a, 0},
			lineVertex{float32(p1.X), float32(p1.Y), float32(p1.Z), r, g, b, a, 0},
		)
	}
	return dst
}

func appendActiveLoopLines(dst []lineVertex, loop []math3d.Vec3) []lineVertex {
	n := len(loop)
	segCount := n - 1
	if n >= 3 {
		segCount = n
	}
	const r, g, b, a = float32(232.0 / 255.0), float32(121.0 / 255.0), float32(249.0 / 255.0), float32(1.0)
	for i := 0; i < segCount; i++ {
		p0 := loop[i]
		p1 := loop[(i+1)%n]
		dst = append(dst,
			lineVertex{float32(p0.X), float32(p0.Y), float32(p0.Z), r, g, b, a, 0},
			lineVertex{float32(p1.X), float32(p1.Y), float32(p1.Z), r, g, b, a, 0},
		)
	}
	return dst
}

func gizmoScaleForCamera(g *scene.GizmoState, cam camera.State) float32 {
	if g != nil && g.Scale > 0 {
		return float32(g.Scale)
	}
	d := cam.Distance * 0.10
	if d < 0.55 {
		d = 0.55
	}
	if d > 2.0 {
		d = 2.0
	}
	return float32(d)
}

func buildGizmoVerts(g *scene.GizmoState, cam camera.State, forPick bool) []gpuVertex {
	if g == nil || !g.Visible {
		return nil
	}
	scale := gizmoScaleForCamera(g, cam)
	ox, oy, oz := float32(g.Origin.X), float32(g.Origin.Y), float32(g.Origin.Z)

	type axisSpec struct {
		ax, ay, az float32
		ux, uy, uz float32
		vx, vy, vz float32
		rB, gB, bB float32
		compID     uint32
	}
	// Desaturated industrial CAD RGB axis palette (X: #D94A4A, Y: #3CA85C, Z: #3B82F6)
	axes := [3]axisSpec{
		{1, 0, 0, 0, 1, 0, 0, 0, 1, 217.0 / 255.0, 74.0 / 255.0, 74.0 / 255.0, pick.CompGizmoX},
		{0, 1, 0, 0, 0, 1, 1, 0, 0, 60.0 / 255.0, 168.0 / 255.0, 92.0 / 255.0, pick.CompGizmoY},
		{0, 0, 1, 1, 0, 0, 0, 1, 0, 59.0 / 255.0, 130.0 / 255.0, 246.0 / 255.0, pick.CompGizmoZ},
	}

	const segs = 16
	shaftR := 0.018 * scale
	headLen := 0.22 * scale
	coneR := 0.055 * scale
	if forPick {
		shaftR *= 2.8
		coneR *= 1.8
	}
	shaftStart := 0.04 * scale
	coneBase := scale - headLen
	shaftEnd := coneBase + 0.02*scale
	coneTip := 1.0 * scale

	verts := make([]gpuVertex, 0, 3*segs*12+8*16*6)
	for ai, a := range axes {
		rB, gB, bB := a.rB, a.gB, a.bB
		if g.ActiveAxis == ai {
			rB = min32(1.0, rB*0.65+0.35)
			gB = min32(1.0, gB*0.65+0.35)
			bB = min32(1.0, bB*0.65+0.35)
		}
		pid := pick.EncodePickID(a.compID, 0)
		tipX, tipY, tipZ := ox+a.ax*coneTip, oy+a.ay*coneTip, oz+a.az*coneTip
		baseCX, baseCY, baseCZ := ox+a.ax*coneBase, oy+a.ay*coneBase, oz+a.az*coneBase

		for k := 0; k < segs; k++ {
			th0 := 2.0 * math.Pi * float64(k) / float64(segs)
			th1 := 2.0 * math.Pi * float64(k+1) / float64(segs)
			c0, s0 := float32(math.Cos(th0)), float32(math.Sin(th0))
			c1, s1 := float32(math.Cos(th1)), float32(math.Sin(th1))

			n0x, n0y, n0z := c0*a.ux+s0*a.vx, c0*a.uy+s0*a.vy, c0*a.uz+s0*a.vz
			n1x, n1y, n1z := c1*a.ux+s1*a.vx, c1*a.uy+s1*a.vy, c1*a.uz+s1*a.vz

			b0x, b0y, b0z := ox+a.ax*shaftStart+n0x*shaftR, oy+a.ay*shaftStart+n0y*shaftR, oz+a.az*shaftStart+n0z*shaftR
			b1x, b1y, b1z := ox+a.ax*shaftStart+n1x*shaftR, oy+a.ay*shaftStart+n1y*shaftR, oz+a.az*shaftStart+n1z*shaftR
			t0x, t0y, t0z := ox+a.ax*shaftEnd+n0x*shaftR, oy+a.ay*shaftEnd+n0y*shaftR, oz+a.az*shaftEnd+n0z*shaftR
			t1x, t1y, t1z := ox+a.ax*shaftEnd+n1x*shaftR, oy+a.ay*shaftEnd+n1y*shaftR, oz+a.az*shaftEnd+n1z*shaftR

			v := func(px, py, pz, nx, ny, nz float32) gpuVertex {
				return gpuVertex{px, py, pz, nx, ny, nz, rB, gB, bB, 1.0, -1.0, 0.35, 1.35, 0, rB, gB, bB, 0.25, pid}
			}
			verts = append(verts,
				v(b0x, b0y, b0z, n0x, n0y, n0z), v(t0x, t0y, t0z, n0x, n0y, n0z), v(t1x, t1y, t1z, n1x, n1y, n1z),
				v(b0x, b0y, b0z, n0x, n0y, n0z), v(t1x, t1y, t1z, n1x, n1y, n1z), v(b1x, b1y, b1z, n1x, n1y, n1z),
			)

			if g.Mode != scene.GizmoScale {
				cb0x, cb0y, cb0z := baseCX+n0x*coneR, baseCY+n0y*coneR, baseCZ+n0z*coneR
				cb1x, cb1y, cb1z := baseCX+n1x*coneR, baseCY+n1y*coneR, baseCZ+n1z*coneR
				cn0x, cn0y, cn0z := n0x*0.92+a.ax*0.39, n0y*0.92+a.ay*0.39, n0z*0.92+a.az*0.39
				cn1x, cn1y, cn1z := n1x*0.92+a.ax*0.39, n1y*0.92+a.ay*0.39, n1z*0.92+a.az*0.39
				verts = append(verts,
					v(cb0x, cb0y, cb0z, cn0x, cn0y, cn0z), v(tipX, tipY, tipZ, a.ax, a.ay, a.az), v(cb1x, cb1y, cb1z, cn1x, cn1y, cn1z),
					v(baseCX, baseCY, baseCZ, -a.ax, -a.ay, -a.az), v(cb1x, cb1y, cb1z, -a.ax, -a.ay, -a.az), v(cb0x, cb0y, cb0z, -a.ax, -a.ay, -a.az),
				)
			}
		}

		if g.Mode == scene.GizmoScale {
			halfC := float32(0.055) * scale
			if forPick {
				halfC *= 1.6
			}
			ccx := baseCX + a.ax*halfC
			ccy := baseCY + a.ay*halfC
			ccz := baseCZ + a.az*halfC
			pt := func(da, du, dv float32) (float32, float32, float32) {
				return ccx + a.ax*da + a.ux*du + a.vx*dv,
					ccy + a.ay*da + a.uy*du + a.vy*dv,
					ccz + a.az*da + a.uz*du + a.vz*dv
			}
			v := func(px, py, pz, nx, ny, nz float32) gpuVertex {
				return gpuVertex{px, py, pz, nx, ny, nz, rB, gB, bB, 1.0, -1.0, 0.35, 1.35, 0, rB, gB, bB, 0.25, pid}
			}
			addCubeQuad := func(p0x, p0y, p0z, p1x, p1y, p1z, p2x, p2y, p2z, p3x, p3y, p3z, nx, ny, nz float32) {
				verts = append(verts,
					v(p0x, p0y, p0z, nx, ny, nz), v(p1x, p1y, p1z, nx, ny, nz), v(p2x, p2y, p2z, nx, ny, nz),
					v(p0x, p0y, p0z, nx, ny, nz), v(p2x, p2y, p2z, nx, ny, nz), v(p3x, p3y, p3z, nx, ny, nz),
				)
			}
			c000x, c000y, c000z := pt(-halfC, -halfC, -halfC)
			c100x, c100y, c100z := pt(halfC, -halfC, -halfC)
			c110x, c110y, c110z := pt(halfC, halfC, -halfC)
			c010x, c010y, c010z := pt(-halfC, halfC, -halfC)
			c001x, c001y, c001z := pt(-halfC, -halfC, halfC)
			c101x, c101y, c101z := pt(halfC, -halfC, halfC)
			c111x, c111y, c111z := pt(halfC, halfC, halfC)
			c011x, c011y, c011z := pt(-halfC, halfC, halfC)

			addCubeQuad(c100x, c100y, c100z, c110x, c110y, c110z, c111x, c111y, c111z, c101x, c101y, c101z, a.ax, a.ay, a.az)
			addCubeQuad(c010x, c010y, c010z, c000x, c000y, c000z, c001x, c001y, c001z, c011x, c011y, c011z, -a.ax, -a.ay, -a.az)
			addCubeQuad(c010x, c010y, c010z, c011x, c011y, c011z, c111x, c111y, c111z, c110x, c110y, c110z, a.ux, a.uy, a.uz)
			addCubeQuad(c000x, c000y, c000z, c100x, c100y, c100z, c101x, c101y, c101z, c001x, c001y, c001z, -a.ux, -a.uy, -a.uz)
			addCubeQuad(c001x, c001y, c001z, c101x, c101y, c101z, c111x, c111y, c111z, c011x, c011y, c011z, a.vx, a.vy, a.vz)
			addCubeQuad(c000x, c000y, c000z, c010x, c010y, c010z, c110x, c110y, c110z, c100x, c100y, c100z, -a.vx, -a.vy, -a.vz)
		}
	}

	if !forPick {
		const stacks, slices = 8, 16
		sphR := 0.038 * scale
		for st := 0; st < stacks; st++ {
			phi0 := -math.Pi*0.5 + math.Pi*float64(st)/float64(stacks)
			phi1 := -math.Pi*0.5 + math.Pi*float64(st+1)/float64(stacks)
			cp0, sp0 := float32(math.Cos(phi0)), float32(math.Sin(phi0))
			cp1, sp1 := float32(math.Cos(phi1)), float32(math.Sin(phi1))
			for sl := 0; sl < slices; sl++ {
				th0 := 2.0 * math.Pi * float64(sl) / float64(slices)
				th1 := 2.0 * math.Pi * float64(sl+1) / float64(slices)
				ct0, st0 := float32(math.Cos(th0)), float32(math.Sin(th0))
				ct1, st1 := float32(math.Cos(th1)), float32(math.Sin(th1))

				n00x, n00y, n00z := cp0*ct0, cp0*st0, sp0
				n01x, n01y, n01z := cp0*ct1, cp0*st1, sp0
				n10x, n10y, n10z := cp1*ct0, cp1*st0, sp1
				n11x, n11y, n11z := cp1*ct1, cp1*st1, sp1

				v := func(nx, ny, nz float32) gpuVertex {
					return gpuVertex{
						ox + nx*sphR, oy + ny*sphR, oz + nz*sphR,
						nx, ny, nz,
						241.0 / 255.0, 245.0 / 255.0, 249.0 / 255.0, 1.0,
						-1.0, 0.35, 1.35, 0,
						1, 1, 1, 0.25, 0,
					}
				}
				verts = append(verts,
					v(n00x, n00y, n00z), v(n10x, n10y, n10z), v(n11x, n11y, n11z),
					v(n00x, n00y, n00z), v(n11x, n11y, n11z), v(n01x, n01y, n01z),
				)
			}
		}
	}
	return verts
}

func isAlwaysVisibleHardwareRole(role string) bool {
	r := strings.ToLower(role)
	if r == "hw_exhaust_plume" {
		return false
	}
	isExternal := strings.Contains(r, "hw_pylon") || strings.Contains(r, "hw_rail") ||
		strings.Contains(r, "hw_weapon") || strings.Contains(r, "hw_missile") ||
		strings.Contains(r, "hw_eots") || strings.Contains(r, "hw_gun") ||
		strings.Contains(r, "hw_probe") || strings.Contains(r, "hw_tailhook") ||
		strings.Contains(r, "hw_speedbrake") || strings.Contains(r, "external")
	isPropulsion := strings.Contains(r, "hw_engine") || strings.Contains(r, "hw_exhaust") ||
		strings.Contains(r, "hw_nozzle") || strings.Contains(r, "hw_intake") ||
		strings.Contains(r, "hw_inlet_duct") || strings.Contains(r, "hw_duct") ||
		strings.Contains(r, "nozzle")
	isCockpit := strings.Contains(r, "hw_cockpit") || strings.Contains(r, "hw_hud") ||
		strings.Contains(r, "cockpit") || strings.Contains(r, "ejection_seat") ||
		strings.Contains(r, "seat") || strings.Contains(r, "hud")
	return isExternal || isPropulsion || isCockpit
}

func movingPartStyle(role string, col color.RGBA, deflected bool) (rBase, gBase, bBase, alpha, specBoost, rimR, rimG, rimB, rimStrength float32) {
	r := strings.ToLower(role)
	alpha = 1.0
	specBoost = 1.0
	rBase, gBase, bBase = 166, 181, 198

	switch {
	case r == "hw_clash":
		rBase, gBase, bBase = 229, 62, 62
		specBoost = 1.35
		rimR, rimG, rimB, rimStrength = 255, 110, 110, 1.10
	case r == "hw_fuel_pipe":
		rBase, gBase, bBase = 232, 178, 52
		specBoost = 1.55
		rimR, rimG, rimB, rimStrength = 255, 224, 120, 0.45
	case r == "hw_inlet_duct":
		rBase, gBase, bBase = 76, 94, 114
		specBoost = 1.40
		rimR, rimG, rimB, rimStrength = 132, 168, 206, 0.38
	case r == "hw_exhaust_plume":
		if deflected {
			// Bright warning red-orange crimson glow for clashing/impinging heatbeam
			rBase, gBase, bBase = 255, 52, 38
			alpha = 165.0 / 255.0
			specBoost = 1.45
			rimR, rimG, rimB, rimStrength = 255, 118, 92, 0.95
		} else {
			// Crisp translucent amber-orange thermal jet glow in X-Ray mode
			rBase, gBase, bBase = 255, 132, 32
			alpha = 115.0 / 255.0
			specBoost = 1.35
			rimR, rimG, rimB, rimStrength = 255, 188, 96, 0.72
		}
	case r == "hw_exhaust_shroud":
		// Dark heat-tinted charred titanium / Inconel 718 afterburner nozzle.
		rBase, gBase, bBase = 62, 58, 64
		specBoost = 1.28
		rimR, rimG, rimB, rimStrength = 78, 74, 82, 0.18
	case r == "hw_engine":
		rBase, gBase, bBase = 224, 122, 47
		specBoost = 1.35
		rimR, rimG, rimB, rimStrength = 255, 168, 96, 0.45
	case r == "hw_duct":
		rBase, gBase, bBase = 91, 135, 184
		specBoost = 1.25
		rimR, rimG, rimB, rimStrength = 140, 185, 232, 0.38
	case r == "hw_fuel":
		rBase, gBase, bBase = 212, 167, 44
		specBoost = 1.10
		rimR, rimG, rimB, rimStrength = 248, 212, 104, 0.35
	case r == "hw_avionics":
		rBase, gBase, bBase = 46, 168, 184
		specBoost = 1.25
		rimR, rimG, rimB, rimStrength = 104, 224, 240, 0.42
	case r == "hw_cockpit":
		rBase, gBase, bBase = 60, 154, 110
		specBoost = 1.15
		rimR, rimG, rimB, rimStrength = 112, 218, 168, 0.40
	case r == "hw_weapons":
		rBase, gBase, bBase = 139, 108, 232
		specBoost = 1.20
		rimR, rimG, rimB, rimStrength = 188, 164, 255, 0.42
	case r == "hw_gear":
		rBase, gBase, bBase = 184, 194, 204
		specBoost = 1.45
		rimR, rimG, rimB, rimStrength = 224, 234, 244, 0.35
	case r == "hw_cockpit_hud":
		rBase, gBase, bBase = 64, 218, 148
		alpha = 110.0 / 255.0
		specBoost = 1.85
		rimR, rimG, rimB, rimStrength = 96, 236, 172, 0.35
	case strings.HasPrefix(r, "hw_cockpit_"):
		// Opaque tactical ACES II seat, tub, harness, and yellow ejection handle.
		rBase, gBase, bBase = 70, 78, 84
		alpha = 1.0
		specBoost = 0.72
		rimR, rimG, rimB, rimStrength = 42, 46, 54, 0.0
	case r == "hw_eots_prism":
		rBase, gBase, bBase = 58, 104, 148
		alpha = 185.0 / 255.0
		specBoost = 1.90
		rimR, rimG, rimB, rimStrength = 120, 180, 230, 0.30
	case strings.HasPrefix(r, "hw_engine_"):
		rBase, gBase, bBase = 132, 142, 154
		specBoost = 1.45
		rimR, rimG, rimB, rimStrength = 42, 46, 54, 0.0
	case strings.HasPrefix(r, "hw_gun_") || strings.HasPrefix(r, "hw_probe_") ||
		strings.HasPrefix(r, "hw_tailhook_") || strings.HasPrefix(r, "hw_weapon_") ||
		strings.HasPrefix(r, "hw_eots_"):
		rBase, gBase, bBase = 118, 128, 140
		specBoost = 1.35
		rimR, rimG, rimB, rimStrength = 42, 46, 54, 0.0
	case r == "hw_pylon":
		rBase, gBase, bBase = 122, 134, 150
		specBoost = 1.15
		rimR, rimG, rimB, rimStrength = 172, 186, 204, 0.32
	case strings.Contains(r, "tire") || strings.Contains(r, "wheel"):
		rBase, gBase, bBase = 30, 36, 43
		specBoost = 0.25
		rimR, rimG, rimB, rimStrength = 55, 65, 78, 0.22
	case strings.Contains(r, "canopy") || strings.Contains(r, "glass") || strings.Contains(r, "cockpit"):
		rBase, gBase, bBase = 218, 178, 78
		alpha = 0.24
		specBoost = 1.90
		rimR, rimG, rimB, rimStrength = 250, 215, 110, 0.55
	case strings.Contains(r, "nozzle") || strings.Contains(r, "tvc") || strings.Contains(r, "exhaust") || strings.Contains(r, "petal"):
		// Dark heat-tinted charred titanium / Inconel 718 afterburner nozzle.
		rBase, gBase, bBase = 62, 58, 64
		specBoost = 1.28
		rimR, rimG, rimB, rimStrength = 78, 74, 82, 0.18
	case strings.Contains(r, "strut") || strings.Contains(r, "oleo") || strings.Contains(r, "gear"):
		rBase, gBase, bBase = 200, 212, 224
		specBoost = 1.65
		rimR, rimG, rimB, rimStrength = 220, 235, 250, 0.30
	case strings.Contains(r, "speedbrake") || strings.Contains(r, "spoiler") || strings.Contains(r, "bay") || strings.Contains(r, "door"):
		rBase, gBase, bBase = 150, 168, 188
		specBoost = 1.05
		if deflected {
			rimR, rimG, rimB, rimStrength = 245, 158, 11, 0.65
		}
	case strings.Contains(r, "flap") || strings.Contains(r, "aileron") || strings.Contains(r, "elevator") ||
		strings.Contains(r, "elevon") || strings.Contains(r, "rudder") || strings.Contains(r, "canard") || strings.Contains(r, "slat"):
		rBase, gBase, bBase = 158, 176, 196
		specBoost = 1.05
		if deflected {
			rimR, rimG, rimB, rimStrength = 56, 189, 248, 0.65
		}
	default:
		if deflected {
			rimR, rimG, rimB, rimStrength = 56, 189, 248, 0.55
		}
	}

	if col.A > 0 {
		rBase, gBase, bBase = float32(col.R), float32(col.G), float32(col.B)
		if col.A == 255 {
			alpha = 1.0
		} else {
			alpha = float32(col.A) / 255.0
		}
	}
	return
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func min32(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

func clampU8f(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

func ensureRGBA(img *image.RGBA, w, h int) *image.RGBA {
	if img != nil && img.Bounds().Dx() == w && img.Bounds().Dy() == h {
		return img
	}
	return image.NewRGBA(image.Rect(0, 0, w, h))
}
