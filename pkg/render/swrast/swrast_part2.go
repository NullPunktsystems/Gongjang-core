package swrast

import (
	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/colormap"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"image/color"
	"math"
	"unsafe"
)

func projectMesh(
	out []projTri,
	m *scene.MeshBuffer,
	aero *scene.AeroOverlay,
	sc *scene.Scene,
	failingComps map[uint32]bool,
	liv *livery.LiverySpec,
	compNames map[uint32]string,
	vp camera.Mat4,
	w, h int,
	opts Options,
	lut *colormap.LUT,
	isGhost bool,
) []projTri {
	nTris := m.TriangleCount()

	// Parallel fast path for large standard CAD meshes (zero heap allocations once out has capacity).
	if nTris >= 2048 && !isGhost && (opts.Shading != ShadingColormap || aero == nil || len(aero.Values) == 0) {
		pool := getRowPool()
		if pool.workers > 1 && pool.mu.TryLock() {
			baseLen := len(out)
			need := baseLen + nTris
			if cap(out) < need {
				grown := make([]projTri, baseLen, need)
				copy(grown, out)
				out = grown
			}
			nChunks := min(pool.workers, len(pool.projCounts))
			pool.projMesh = m
			pool.projScene = sc
			pool.projFailing = failingComps
			pool.projLiv = liv
			pool.projCompName = compNames
			pool.projVP = vp
			pool.projW = w
			pool.projH = h
			pool.projOpts = opts
			pool.projOut = out[baseLen : baseLen+nTris]
			pool.dispatchProjectMesh(nChunks)
			dstOff := baseLen
			for c := 0; c < nChunks; c++ {
				start := c * nTris / nChunks
				cnt := pool.projCounts[c]
				if cnt > 0 {
					if dstOff != baseLen+start {
						copy(out[dstOff:dstOff+cnt], out[baseLen+start:baseLen+start+cnt])
					}
					dstOff += cnt
				}
			}
			pool.projMesh = nil
			pool.projScene = nil
			pool.projFailing = nil
			pool.projLiv = nil
			pool.projCompName = nil
			pool.projOut = nil
			pool.mu.Unlock()
			return out[:dstOff]
		}
	}

	eye := opts.Camera.Eye()
	eyeX, eyeY, eyeZ := float32(eye.X), float32(eye.Y), float32(eye.Z)

	valSpan := float32(1.0)
	if aero != nil && aero.MaxVal > aero.MinVal {
		valSpan = aero.MaxVal - aero.MinVal
	}

	// Pre-average PerPanel scalars (e.g. Cp / RCS) onto spatially welded vertices
	// so ShadingColormap renders silky-smooth continuous contour gradients instead
	// of flat faceted triangle stripes.
	type posKey [3]int32
	quantPos := func(x, y, z float32) posKey {
		return posKey{
			int32(math.Round(float64(x) * 1000.0)),
			int32(math.Round(float64(y) * 1000.0)),
			int32(math.Round(float64(z) * 1000.0)),
		}
	}
	var smoothVertScalar map[posKey]float32
	if !isGhost && opts.Shading == ShadingColormap && aero != nil && aero.PerPanel && len(aero.Values) > 0 {
		sums := make(map[posKey]float64, nTris)
		cnts := make(map[posKey]int32, nTris)
		nVerts := len(m.Positions) / 3
		for t := 0; t < nTris && t < len(aero.Values); t++ {
			v := float64(aero.Values[t])
			for k := 0; k < 3; k++ {
				vi := int(m.Indices[t*3+k])
				if vi < 0 || vi >= nVerts {
					continue
				}
				pk := quantPos(m.Positions[vi*3], m.Positions[vi*3+1], m.Positions[vi*3+2])
				sums[pk] += v
				cnts[pk]++
			}
		}
		smoothVertScalar = make(map[posKey]float32, len(sums))
		for pk, sum := range sums {
			smoothVertScalar[pk] = float32(sum / float64(cnts[pk]))
		}
	}

	halfW := float32(w) * 0.5
	halfH := float32(h) * 0.5

	nVerts := len(m.Positions) / 3
	for t := 0; t < nTris; t++ {
		vi0 := m.Indices[t*3]
		vi1 := m.Indices[t*3+1]
		vi2 := m.Indices[t*3+2]
		if int(vi0) >= nVerts || int(vi1) >= nVerts || int(vi2) >= nVerts {
			continue
		}

		p0x, p0y, p0z := m.Positions[vi0*3], m.Positions[vi0*3+1], m.Positions[vi0*3+2]
		p1x, p1y, p1z := m.Positions[vi1*3], m.Positions[vi1*3+1], m.Positions[vi1*3+2]
		p2x, p2y, p2z := m.Positions[vi2*3], m.Positions[vi2*3+1], m.Positions[vi2*3+2]

		// Optional cross-section slicing plane clip
		var hasClip bool
		var clip0, clip1, clip2 float32
		if opts.SlicePlane != nil {
			pl := *opts.SlicePlane
			clip0 = pl[0]*p0x + pl[1]*p0y + pl[2]*p0z + pl[3]
			clip1 = pl[0]*p1x + pl[1]*p1y + pl[2]*p1z + pl[3]
			clip2 = pl[0]*p2x + pl[1]*p2y + pl[2]*p2z + pl[3]
			if clip0 < 0 && clip1 < 0 && clip2 < 0 {
				continue
			}
			hasClip = clip0 < 0 || clip1 < 0 || clip2 < 0
		}

		c0x, c0y, c0z, c0w := vp.TransformPoint(p0x, p0y, p0z)
		c1x, c1y, c1z, c1w := vp.TransformPoint(p1x, p1y, p1z)
		c2x, c2y, c2z, c2w := vp.TransformPoint(p2x, p2y, p2z)
		if !(c0w > 1e-4) || !(c1w > 1e-4) || !(c2w > 1e-4) {
			continue
		}

		sx0 := (c0x/c0w + 1.0) * halfW
		sy0 := (1.0 - c0y/c0w) * halfH
		sz0 := c0z / c0w
		sx1 := (c1x/c1w + 1.0) * halfW
		sy1 := (1.0 - c1y/c1w) * halfH
		sz1 := c1z / c1w
		sx2 := (c2x/c2w + 1.0) * halfW
		sy2 := (1.0 - c2y/c2w) * halfH
		sz2 := c2z / c2w
		if math.IsNaN(float64(sx0+sy0+sx1+sy1+sx2+sy2)) || math.IsInf(float64(sx0+sy0+sx1+sy1+sx2+sy2), 0) {
			continue
		}

		minX := max(0, int(math.Floor(float64(min3(sx0, sx1, sx2)))))
		minY := max(0, int(math.Floor(float64(min3(sy0, sy1, sy2)))))
		maxX := min(w-1, int(math.Ceil(float64(max3(sx0, sx1, sx2)))))
		maxY := min(h-1, int(math.Ceil(float64(max3(sy0, sy1, sy2)))))
		if minX > maxX || minY > maxY {
			continue
		}

		// Compute geometric flat face normal and crease-aware per-vertex smooth normals.
		// When a vertex normal deviates > 42 deg from the geometric face normal
		// (sharp wing LE/TE, tip caps, stealth chines), fall back to the flat face
		// normal for that vertex so curved skins shade butter-smooth while sharp
		// edges stay razor-crisp.
		e1x, e1y, e1z := p1x-p0x, p1y-p0y, p1z-p0z
		e2x, e2y, e2z := p2x-p0x, p2y-p0y, p2z-p0z
		fnx := e1y*e2z - e1z*e2y
		fny := e1z*e2x - e1x*e2z
		fnz := e1x*e2y - e1y*e2x
		fnLenSq := fnx*fnx + fny*fny + fnz*fnz
		if fnLenSq > 1e-12 {
			invFN := fastInvSqrt32(fnLenSq)
			fnx, fny, fnz = fnx*invFN, fny*invFN, fnz*invFN
		} else {
			fnx, fny, fnz = 0, 0, 1
		}

		// View vector from triangle centroid toward camera eye for two-sided orientation
		vx := eyeX - (p0x+p1x+p2x)*(1.0/3.0)
		vy := eyeY - (p0y+p1y+p2y)*(1.0/3.0)
		vz := eyeZ - (p0z+p1z+p2z)*(1.0/3.0)
		vLenSq := vx*vx + vy*vy + vz*vz
		if vLenSq > 1e-12 {
			invV := fastInvSqrt32(vLenSq)
			vx, vy, vz = vx*invV, vy*invV, vz*invV
		} else {
			vx, vy, vz = 0, 0, 1
		}
		if fnx*vx+fny*vy+fnz*vz < 0 {
			fnx, fny, fnz = -fnx, -fny, -fnz
		}

		resolveVertNormal := func(vi uint32) (float32, float32, float32) {
			if int(vi*3+2) >= len(m.Normals) {
				return fnx, fny, fnz
			}
			vnx, vny, vnz := m.Normals[vi*3], m.Normals[vi*3+1], m.Normals[vi*3+2]
			vlSq := vnx*vnx + vny*vny + vnz*vnz
			if vlSq <= 1e-12 {
				return fnx, fny, fnz
			}
			inv := fastInvSqrt32(vlSq)
			vnx, vny, vnz = vnx*inv, vny*inv, vnz*inv
			dot := vnx*fnx + vny*fny + vnz*fnz
			if dot < 0 {
				vnx, vny, vnz = -vnx, -vny, -vnz
				dot = -dot
			}
			// cos(42 deg) ~= 0.74314: crease-split sharp edges while preserving smooth curvature
			if dot < 0.74314 {
				return fnx, fny, fnz
			}
			return vnx, vny, vnz
		}
		n0x, n0y, n0z := resolveVertNormal(vi0)
		n1x, n1y, n1z := resolveVertNormal(vi1)
		n2x, n2y, n2z := resolveVertNormal(vi2)

		var compID, panelID uint32
		if t < len(m.ComponentID) {
			compID = m.ComponentID[t]
		}
		if t < len(m.PanelID) {
			panelID = m.PanelID[t]
		}

		var baseCol color.RGBA
		rBase, gBase, bBase := float32(188), float32(198), float32(212)
		var rimR, rimG, rimB, rimStrength float32
		alpha := float32(1.0)
		wire := opts.Shading == ShadingWireframeHLR
		wireCol := color.RGBA{R: 35, G: 44, B: 56, A: 255}
		if opts.DarkTheme {
			wireCol = color.RGBA{R: 165, G: 185, B: 210, A: 255}
		}

		var s0, s1, s2 float32
		smoothScalar := false
		smoothPhong := !isGhost

		if isGhost {
			baseCol = color.RGBA{R: 168, G: 85, B: 247, A: 255} // AIGhostAccent
			wireCol = color.RGBA{R: 56, G: 189, B: 248, A: 255}
			alpha = 0.28
			wire = true
		} else if opts.Shading == ShadingColormap && aero != nil && len(aero.Values) > 0 {
			smoothScalar = true
			if aero.PerPanel && smoothVertScalar != nil {
				v0 := smoothVertScalar[quantPos(p0x, p0y, p0z)]
				v1 := smoothVertScalar[quantPos(p1x, p1y, p1z)]
				v2 := smoothVertScalar[quantPos(p2x, p2y, p2z)]
				s0 = (v0 - aero.MinVal) / valSpan
				s1 = (v1 - aero.MinVal) / valSpan
				s2 = (v2 - aero.MinVal) / valSpan
			} else {
				var v0, v1, v2 float32
				if int(vi0) < len(aero.Values) {
					v0 = aero.Values[vi0]
				}
				if int(vi1) < len(aero.Values) {
					v1 = aero.Values[vi1]
				}
				if int(vi2) < len(aero.Values) {
					v2 = aero.Values[vi2]
				}
				s0 = (v0 - aero.MinVal) / valSpan
				s1 = (v1 - aero.MinVal) / valSpan
				s2 = (v2 - aero.MinVal) / valSpan
			}
		}
		isSelected := !isGhost && sc.IsComponentSelected(compID)
		isFailing := !isGhost && len(failingComps) > 0 && failingComps[compID]
		isColormap := !isGhost && opts.Shading == ShadingColormap && aero != nil && len(aero.Values) > 0
		if !isGhost && !isColormap {
			if opts.Shading == ShadingXRay {
				// Crisp translucent ghost cutaway: cool neutral steel-gray + subtle silhouette rim
				rBase, gBase, bBase = 168, 178, 192
				rimR, rimG, rimB, rimStrength = 195, 212, 232, 0.85
				alpha = 0.24
				wire = false
			} else if opts.Shading == ShadingMatte {
				if (panelID & scene.PanelFlagHingeGroove) != 0 {
					rBase, gBase, bBase = 38, 43, 51 // #262B33 recessed groove
				} else if (panelID & scene.PanelFlagControlSurface) != 0 {
					subCode := (panelID & scene.PanelSubSurfaceMask) >> scene.PanelSubSurfaceShift
					switch subCode {
					case 1:
						rBase, gBase, bBase = rBase*0.40+214*0.60, gBase*0.40+152*0.60, bBase*0.40+68*0.60
					case 2:
						rBase, gBase, bBase = rBase*0.40+62*0.60, gBase*0.40+155*0.60, bBase*0.40+176*0.60
					case 3:
						rBase, gBase, bBase = rBase*0.40+200*0.60, gBase*0.40+109*0.60, bBase*0.40+74*0.60
					case 4:
						rBase, gBase, bBase = rBase*0.40+138*0.60, gBase*0.40+162*0.60, bBase*0.40+184*0.60
					default:
						rBase, gBase, bBase = rBase*0.78, gBase*0.80, bBase*0.84
					}
					if (panelID & scene.PanelFlagSubSelected) != 0 {
						rBase = rBase*0.38 + 232*0.62
						gBase = gBase*0.38 + 111*0.62
						bBase = bBase*0.38 + 58*0.62
						rimR, rimG, rimB, rimStrength = 232, 111, 58, 0.85
					}
				}
			}
			if isSelected && rimStrength <= 0 {
				// Tight warm amber-gold silhouette rim (#FACC15 / #F59E0B)
				rimR, rimG, rimB, rimStrength = 250, 204, 21, 1.05
			}
			if isFailing {
				// Strong 72% crimson buildability warning tint (#DC2626) + crimson rim
				rBase = rBase*0.28 + 220.0*0.72
				gBase = gBase*0.28 + 38.0*0.72
				bBase = bBase*0.28 + 38.0*0.72
				rimR, rimG, rimB, rimStrength = 220, 38, 38, 0.92
			}
		} else if isFailing {
			rimR, rimG, rimB, rimStrength = 220, 38, 38, 0.92
		} else if isSelected {
			rimR, rimG, rimB, rimStrength = 250, 204, 21, 1.05
		}

		pid := uint32(0)
		if !isGhost {
			pid = pick.EncodePickID(compID, panelID)
		}

		useLiv := !isGhost && liv != nil && (opts.Shading == ShadingMatte || opts.Shading == ShadingPathTrace)
		var compName string
		if useLiv && compNames != nil {
			compName = compNames[compID]
		}

		const (
			lx0, ly0, lz0 float32 = -0.3482, 0.4477, 0.8238
		)
		hx, hy, hz := lx0+vx, ly0+vy, lz0+vz
		hLenSq := hx*hx + hy*hy + hz*hz
		if hLenSq > 1e-12 {
			invH := fastInvSqrt32(hLenSq)
			hx, hy, hz = hx*invH, hy*invH, hz*invH
		}
		e1Sq := e1x*e1x + e1y*e1y + e1z*e1z
		e2Sq := e2x*e2x + e2y*e2y + e2z*e2z
		fastView := vLenSq > 8.0*max(e1Sq, e2Sq) || ((maxX-minX) <= 128 && (maxY-minY) <= 128)

		out = append(out, projTri{
			sx0: sx0, sy0: sy0, sz0: sz0,
			sx1: sx1, sy1: sy1, sz1: sz1,
			sx2: sx2, sy2: sy2, sz2: sz2,
			c0: baseCol, c1: baseCol, c2: baseCol,
			pickID: pid,
			minX:   minX, minY: minY,
			maxX: maxX, maxY: maxY,
			wireframe: wire,
			alpha:     alpha,
			wireColor: wireCol,
			p0x:       p0x, p0y: p0y, p0z: p0z,
			p1x: p1x, p1y: p1y, p1z: p1z,
			p2x: p2x, p2y: p2y, p2z: p2z,
			n0x: n0x, n0y: n0y, n0z: n0z,
			n1x: n1x, n1y: n1y, n1z: n1z,
			n2x: n2x, n2y: n2y, n2z: n2z,
			invW0: 1.0 / c0w, invW1: 1.0 / c1w, invW2: 1.0 / c2w,
			s0: s0, s1: s1, s2: s2,
			baseR: rBase, baseG: gBase, baseB: bBase,
			rimR:         rimR,
			rimG:         rimG,
			rimB:         rimB,
			rimStrength:  rimStrength,
			compName:     compName,
			useLivery:    useLiv,
			selected:     isSelected,
			failing:      isFailing,
			smoothScalar: smoothScalar,
			smoothPhong:  smoothPhong,
			hasClip:      hasClip,
			clip0:        clip0,
			clip1:        clip1,
			clip2:        clip2,
			vx:           vx, vy: vy, vz: vz,
			hx:           hx, hy: hy, hz: hz,
			fastView:     fastView,
		})
	}
	return out
}

func projectVortexSheet(out []projTri, vs *scene.VortexSheet, vp camera.Mat4, w, h int, lut *colormap.LUT) []projTri {
	nQuads := len(vs.Quads) / 4
	halfW, halfH := float32(w)*0.5, float32(h)*0.5
	for q := 0; q < nQuads; q++ {
		idx := [4]uint32{vs.Quads[q*4], vs.Quads[q*4+1], vs.Quads[q*4+2], vs.Quads[q*4+3]}
		var sx, sy, sz [4]float32
		ok := true
		for k := 0; k < 4; k++ {
			vi := idx[k] * 3
			cx, cy, cz, cw := vp.TransformPoint(vs.Positions[vi], vs.Positions[vi+1], vs.Positions[vi+2])
			if cw <= 1e-4 {
				ok = false
				break
			}
			sx[k] = (cx/cw + 1.0) * halfW
			sy[k] = (1.0 - cy/cw) * halfH
			sz[k] = cz / cw
		}
		if !ok {
			continue
		}
		col := color.RGBA{R: 56, G: 189, B: 248, A: 255}
		if int(idx[0]) < len(vs.Gamma) {
			col = lut.Sample(clamp01(0.5 + vs.Gamma[idx[0]]*0.25))
		}
		for _, tri := range [2][3]int{{0, 1, 2}, {0, 2, 3}} {
			a, b, c := tri[0], tri[1], tri[2]
			minX := max(0, int(math.Floor(float64(min3(sx[a], sx[b], sx[c])))))
			minY := max(0, int(math.Floor(float64(min3(sy[a], sy[b], sy[c])))))
			maxX := min(w-1, int(math.Ceil(float64(max3(sx[a], sx[b], sx[c])))))
			maxY := min(h-1, int(math.Ceil(float64(max3(sy[a], sy[b], sy[c])))))
			if minX <= maxX && minY <= maxY {
				out = append(out, projTri{
					sx0: sx[a], sy0: sy[a], sz0: sz[a],
					sx1: sx[b], sy1: sy[b], sz1: sz[b],
					sx2: sx[c], sy2: sy[c], sz2: sz[c],
					c0: col, c1: col, c2: col,
					minX: minX, minY: minY, maxX: maxX, maxY: maxY,
					alpha: 0.28,
				})
			}
		}
	}
	return out
}

func machConeBasis(mc scene.MachCone, maxLen float32) (coneLen, radius float32, ax, ay, az, ux, uy, uz, vx, vy, vz float32, ok bool) {
	if mc.HalfAngle <= 0.01 || mc.Length <= 0.01 {
		return
	}
	coneLen = mc.Length
	if maxLen > 0.1 && coneLen > maxLen {
		coneLen = maxLen
	}
	radius = coneLen * float32(math.Tan(float64(mc.HalfAngle)))
	ax, ay, az = mc.Axis[0], mc.Axis[1], mc.Axis[2]
	aLen := float32(math.Sqrt(float64(ax*ax + ay*ay + az*az)))
	if aLen < 1e-6 {
		ax, ay, az = 1, 0, 0
	} else {
		ax, ay, az = ax/aLen, ay/aLen, az/aLen
	}
	// Construct orthonormal basis (u, v) perpendicular to cone axis
	ux, uy, uz = 0, 1, 0
	if abs32(ay) > 0.9 {
		ux, uy, uz = 0, 0, 1
	}
	vx = ay*uz - az*uy
	vy = az*ux - ax*uz
	vz = ax*uy - ay*ux
	vLen := float32(math.Sqrt(float64(vx*vx + vy*vy + vz*vz)))
	if vLen < 1e-6 {
		return
	}
	vx, vy, vz = vx/vLen, vy/vLen, vz/vLen
	ux = vy*az - vz*ay
	uy = vz*ax - vx*az
	uz = vx*ay - vy*ax
	ok = true
	return
}

func projectMachCone(out []projTri, mc scene.MachCone, maxLen float32, vp camera.Mat4, w, h int) []projTri {
	const segs = 32
	coneLen, radius, ax, ay, az, ux, uy, uz, vx, vy, vz, ok := machConeBasis(mc, maxLen)
	if !ok {
		return out
	}

	halfW, halfH := float32(w)*0.5, float32(h)*0.5
	cAx, cAy, cAz, cAw := vp.TransformPoint(mc.Apex[0], mc.Apex[1], mc.Apex[2])
	if cAw <= 1e-4 {
		return out
	}
	aSX, aSY, aSZ := (cAx/cAw+1)*halfW, (1-cAy/cAw)*halfH, cAz/cAw

	// Clean subtle translucent cyan cone shell (no blobby barycentric triangle edges)
	col := color.RGBA{R: 34, G: 211, B: 238, A: 255}
	for k := 0; k < segs; k++ {
		t0 := 2.0 * math.Pi * float64(k) / float64(segs)
		t1 := 2.0 * math.Pi * float64(k+1) / float64(segs)
		c0, s0 := float32(math.Cos(t0)), float32(math.Sin(t0))
		c1, s1 := float32(math.Cos(t1)), float32(math.Sin(t1))

		b0x := mc.Apex[0] + ax*coneLen + radius*(c0*ux+s0*vx)
		b0y := mc.Apex[1] + ay*coneLen + radius*(c0*uy+s0*vy)
		b0z := mc.Apex[2] + az*coneLen + radius*(c0*uz+s0*vz)
		b1x := mc.Apex[0] + ax*coneLen + radius*(c1*ux+s1*vx)
		b1y := mc.Apex[1] + ay*coneLen + radius*(c1*uy+s1*vy)
		b1z := mc.Apex[2] + az*coneLen + radius*(c1*uz+s1*vz)

		p0x, p0y, p0z, p0w := vp.TransformPoint(b0x, b0y, b0z)
		p1x, p1y, p1z, p1w := vp.TransformPoint(b1x, b1y, b1z)
		if p0w <= 1e-4 || p1w <= 1e-4 {
			continue
		}
		sx1, sy1, sz1 := (p0x/p0w+1)*halfW, (1-p0y/p0w)*halfH, p0z/p0w
		sx2, sy2, sz2 := (p1x/p1w+1)*halfW, (1-p1y/p1w)*halfH, p1z/p1w
		minX := max(0, int(math.Floor(float64(min3(aSX, sx1, sx2)))))
		minY := max(0, int(math.Floor(float64(min3(aSY, sy1, sy2)))))
		maxX := min(w-1, int(math.Ceil(float64(max3(aSX, sx1, sx2)))))
		maxY := min(h-1, int(math.Ceil(float64(max3(aSY, sy1, sy2)))))
		if minX <= maxX && minY <= maxY {
			out = append(out, projTri{
				sx0: aSX, sy0: aSY, sz0: aSZ,
				sx1: sx1, sy1: sy1, sz1: sz1,
				sx2: sx2, sy2: sy2, sz2: sz2,
				c0: col, c1: col, c2: col,
				minX: minX, minY: minY, maxX: maxX, maxY: maxY,
				alpha: 0.12, wireframe: false,
			})
		}
	}
	return out
}

func drawMachConeWireframe(fb *Framebuffer, mc scene.MachCone, maxLen float32, vp camera.Mat4) {
	coneLen, radius, ax, ay, az, ux, uy, uz, vx, vy, vz, ok := machConeBasis(mc, maxLen)
	if !ok {
		return
	}
	halfW, halfH := float32(fb.Width)*0.5, float32(fb.Height)*0.5
	wireCol := color.RGBA{R: 56, G: 224, B: 248, A: 255}

	projectPt := func(x, y, z float32) (float32, float32, float32, bool) {
		cx, cy, cz, cw := vp.TransformPoint(x, y, z)
		if cw <= 1e-4 {
			return 0, 0, 0, false
		}
		return (cx/cw + 1) * halfW, (1 - cy/cw) * halfH, cz / cw, true
	}

	// 1. Crisp thin cyan generator lines (8 evenly spaced rays from apex to base)
	ax0, ay0, az0, okA := projectPt(mc.Apex[0], mc.Apex[1], mc.Apex[2])
	if okA {
		const nGen = 8
		for k := 0; k < nGen; k++ {
			th := 2.0 * math.Pi * float64(k) / float64(nGen)
			ct, st := float32(math.Cos(th)), float32(math.Sin(th))
			bx := mc.Apex[0] + ax*coneLen + radius*(ct*ux+st*vx)
			by := mc.Apex[1] + ay*coneLen + radius*(ct*uy+st*vy)
			bz := mc.Apex[2] + az*coneLen + radius*(ct*uz+st*vz)
			if bx0, by0, bz0, okB := projectPt(bx, by, bz); okB {
				drawLineAA(fb, ax0, ay0, az0, bx0, by0, bz0, wireCol, 0.45, true)
			}
		}
	}

	// 2. Crisp thin cyan circular rings at 33%, 66%, and 100% of cone length
	const ringSegs = 36
	for _, frac := range [3]float32{0.33, 0.66, 1.0} {
		l := coneLen * frac
		r := radius * frac
		alpha := float32(0.42)
		if frac > 0.99 {
			alpha = 0.60
		}
		for k := 0; k < ringSegs; k++ {
			t0 := 2.0 * math.Pi * float64(k) / float64(ringSegs)
			t1 := 2.0 * math.Pi * float64(k+1) / float64(ringSegs)
			c0, s0 := float32(math.Cos(t0)), float32(math.Sin(t0))
			c1, s1 := float32(math.Cos(t1)), float32(math.Sin(t1))
			p0x := mc.Apex[0] + ax*l + r*(c0*ux+s0*vx)
			p0y := mc.Apex[1] + ay*l + r*(c0*uy+s0*vy)
			p0z := mc.Apex[2] + az*l + r*(c0*uz+s0*vz)
			p1x := mc.Apex[0] + ax*l + r*(c1*ux+s1*vx)
			p1y := mc.Apex[1] + ay*l + r*(c1*uy+s1*vy)
			p1z := mc.Apex[2] + az*l + r*(c1*uz+s1*vz)
			x0, y0, z0, ok0 := projectPt(p0x, p0y, p0z)
			x1, y1, z1, ok1 := projectPt(p1x, p1y, p1z)
			if ok0 && ok1 {
				drawLineAA(fb, x0, y0, z0, x1, y1, z1, wireCol, alpha, true)
			}
		}
	}
}

func rasterizeTiles(fb *Framebuffer, tris []projTri, sctx shadeRenderCtx) {
	if len(tris) == 0 {
		return
	}
	// Horizontal scanline-strip parallelism: each 16-row strip owns disjoint
	// pixel/depth/pick rows (100% race-free, zero locks) and processes triangles
	// in deterministic index order. Dynamic atomic work-stealing balances load
	// when the aircraft is concentrated in the middle rows of the viewport.
	const stripH = 16
	numStrips := (fb.Height + stripH - 1) / stripH

	if cap(fb.tileBins) < numStrips {
		fb.tileBins = make([][]int, numStrips)
	} else {
		fb.tileBins = fb.tileBins[:numStrips]
	}
	bins := fb.tileBins
	for i := range bins {
		bins[i] = bins[i][:0]
	}

	for ti := range tris {
		tr := &tris[ti]
		s0 := tr.minY >> 4
		s1 := tr.maxY >> 4
		if s1 >= numStrips {
			s1 = numStrips - 1
		}
		for s := s0; s <= s1; s++ {
			bins[s] = append(bins[s], ti)
		}
	}

	xEnd := fb.Width - 1
	if numStrips > 1 {
		pool := getRowPool()
		if pool.workers > 1 && pool.mu.TryLock() {
			pool.rastFB = fb
			pool.rastTris = tris
			pool.rastBins = bins
			pool.rastSctx = sctx
			pool.rastXEnd = xEnd
			hits := pool.dispatchRasterTiles(numStrips, numStrips-1)
			pool.rastFB = nil
			pool.rastTris = nil
			pool.rastBins = nil
			pool.mu.Unlock()
			fb.DecalHitPixels = int(hits)
			return
		}
	}
	var localHits int64
	for s := 0; s < numStrips; s++ {
		list := bins[s]
		if len(list) == 0 {
			continue
		}
		yStart := s * stripH
		yEnd := min(fb.Height-1, yStart+stripH-1)
		for _, ti := range list {
			localHits += rasterTriInTile(fb, &tris[ti], 0, yStart, xEnd, yEnd, sctx)
		}
	}
	fb.DecalHitPixels = int(localHits)
}

func edgeFn(ax, ay, bx, by, px, py float32) float32 {
	return (px-ax)*(by-ay) - (py-ay)*(bx-ax)
}

func rasterTriInTile(fb *Framebuffer, tr *projTri, x0, y0, x1, y1 int, sctx shadeRenderCtx) int64 {
	area := edgeFn(tr.sx0, tr.sy0, tr.sx1, tr.sy1, tr.sx2, tr.sy2)
	if abs32(area) < 1e-4 {
		return 0
	}
	invArea := 1.0 / area
	minX := max(x0, tr.minX)
	minY := max(y0, tr.minY)
	maxX := min(x1, tr.maxX)
	maxY := min(y1, tr.maxY)
	if minX > maxX || minY > maxY {
		return 0
	}

	pix := fb.Image.Pix
	stride := fb.Image.Stride
	depth := fb.Depth
	pickIDs := fb.PickIDs
	w := fb.Width
	var decalHits int64

	// Incremental barycentric edge gradients eliminate per-pixel edgeFn calls.
	dw0dx := (tr.sy2 - tr.sy1) * invArea
	dw0dy := (tr.sx1 - tr.sx2) * invArea
	dw1dx := (tr.sy0 - tr.sy2) * invArea
	dw1dy := (tr.sx2 - tr.sx0) * invArea

	startPX := float32(minX) + 0.5
	startPY := float32(minY) + 0.5
	w0Row := edgeFn(tr.sx1, tr.sy1, tr.sx2, tr.sy2, startPX, startPY) * invArea
	w1Row := edgeFn(tr.sx2, tr.sy2, tr.sx0, tr.sy0, startPX, startPY) * invArea

	span := maxX - minX
	opaque := tr.alpha >= 0.999
	alpha := tr.alpha
	invAlpha := 1.0 - alpha
	smooth := tr.smoothPhong
	wire := tr.wireframe
	pickID := tr.pickID
	sz0, sz1, sz2 := tr.sz0, tr.sz1, tr.sz2
	hasClip := tr.hasClip
	cw0, cw1, cw2 := tr.clip0*tr.invW0, tr.clip1*tr.invW1, tr.clip2*tr.invW2

	// Specialized fast path for opaque CAD matte / wireframe-HLR triangles without clip/livery/colormap.
	if opaque && !hasClip && smooth && !tr.useLivery && !tr.smoothScalar && tr.fastView {
		dzdx := dw0dx*(sz0-sz2) + dw1dx*(sz1-sz2)
		dzdy := dw0dy*(sz0-sz2) + dw1dy*(sz1-sz2)
		zRow := w0Row*sz0 + w1Row*sz1 + (1.0-w0Row-w1Row)*sz2

		flatN := tr.n0x == tr.n1x && tr.n0y == tr.n1y && tr.n0z == tr.n1z &&
			tr.n0x == tr.n2x && tr.n0y == tr.n2y && tr.n0z == tr.n2z
		if flatN {
			rFlat, gFlat, bFlat, flatPx := shadeMatteFlatBase(tr)
			wireR := float32(tr.wireColor.R)
			wireG := float32(tr.wireColor.G)
			wireB := float32(tr.wireColor.B)
			for y := minY; y <= maxY; y++ {
				dStart := y*w + minX
				pStart := y*stride + minX*4
				depthRow := depth[dStart : dStart+span+1]
				pickRow := pickIDs[dStart : dStart+span+1]
				pixBase := unsafe.Pointer(&pix[pStart])

				w0 := w0Row
				w1 := w1Row
				z := zRow
				entered := false
				for i := 0; i <= span; i++ {
					w2 := 1.0 - w0 - w1
					if w0 >= 0 && w1 >= 0 && w2 >= 0 {
						entered = true
						if z >= 0 && z < depthRow[i] {
							depthRow[i] = z
							if pickID != 0 {
								pickRow[i] = pickID
							}
							px := flatPx
							if wire {
								edgeMin := w0
								if w1 < edgeMin {
									edgeMin = w1
								}
								if w2 < edgeMin {
									edgeMin = w2
								}
								if edgeMin < 0.042 {
									wt := (0.042 - edgeMin) * (1.0 / 0.022)
									if wt > 1 {
										wt = 1
									}
									invW := 1.0 - wt
									r := wireR*wt + rFlat*invW
									g := wireG*wt + gFlat*invW
									b := wireB*wt + bFlat*invW
									ri := uint32(int32(min(max(r, 0), 255) + 0.5))
									gi := uint32(int32(min(max(g, 0), 255) + 0.5))
									bi := uint32(int32(min(max(b, 0), 255) + 0.5))
									px = ri | (gi << 8) | (bi << 16) | 0xFF000000
								}
							}
							*(*uint32)(unsafe.Add(pixBase, uintptr(i)*4)) = px
						}
					} else if entered {
						break
					}
					w0 += dw0dx
					w1 += dw1dx
					z += dzdx
				}
				w0Row += dw0dy
				w1Row += dw1dy
				zRow += dzdy
			}
			return 0
		}

		for y := minY; y <= maxY; y++ {
			dStart := y*w + minX
			pStart := y*stride + minX*4
			depthRow := depth[dStart : dStart+span+1]
			pickRow := pickIDs[dStart : dStart+span+1]
			pixBase := unsafe.Pointer(&pix[pStart])

			w0 := w0Row
			w1 := w1Row
			z := zRow
			entered := false
			for i := 0; i <= span; i++ {
				w2 := 1.0 - w0 - w1
				if w0 >= 0 && w1 >= 0 && w2 >= 0 {
					entered = true
					if z >= 0 && z < depthRow[i] {
						depthRow[i] = z
						if pickID != 0 {
							pickRow[i] = pickID
						}
						*(*uint32)(unsafe.Add(pixBase, uintptr(i)*4)) = shadeMatteFastPacked(tr, w0, w1, w2)
					}
				} else if entered {
					break
				}
				w0 += dw0dx
				w1 += dw1dx
				z += dzdx
			}
			w0Row += dw0dy
			w1Row += dw1dy
			zRow += dzdy
		}
		return 0
	}

	for y := minY; y <= maxY; y++ {
		dStart := y*w + minX
		pStart := y*stride + minX*4
		depthRow := depth[dStart : dStart+span+1]
		pickRow := pickIDs[dStart : dStart+span+1]
		pixRow := pix[pStart : pStart+(span+1)*4]

		w0 := w0Row
		w1 := w1Row
		entered := false
		for i := 0; i <= span; i++ {
			w2 := 1.0 - w0 - w1
			if w0 >= 0 && w1 >= 0 && w2 >= 0 {
				entered = true
				if hasClip && w0*cw0+w1*cw1+w2*cw2 < 0 {
					w0 += dw0dx
					w1 += dw1dx
					continue
				}
				z := w0*sz0 + w1*sz1 + w2*sz2
				if z >= 0 && z < depthRow[i] {
					col := tr.c0
					if smooth {
						var hit bool
						col, hit = shadeSmoothPixel(tr, w0, w1, w2, sctx)
						if hit {
							decalHits++
						}
					}
					if wire {
						edgeMin := min3(w0, w1, w2)
						if edgeMin < 0.042 {
							wt := clamp01((0.042 - edgeMin) * (1.0 / 0.022))
							invW := 1.0 - wt
							col = color.RGBA{
								R: clampU8f(float32(tr.wireColor.R)*wt + float32(col.R)*invW),
								G: clampU8f(float32(tr.wireColor.G)*wt + float32(col.G)*invW),
								B: clampU8f(float32(tr.wireColor.B)*wt + float32(col.B)*invW),
								A: 255,
							}
						}
					}
					off := i * 4
					if opaque {
						depthRow[i] = z
						if pickID != 0 {
							pickRow[i] = pickID
						}
						pixRow[off] = col.R
						pixRow[off+1] = col.G
						pixRow[off+2] = col.B
						pixRow[off+3] = 255
					} else {
						pixRow[off] = clampU8f(float32(col.R)*alpha + float32(pixRow[off])*invAlpha)
						pixRow[off+1] = clampU8f(float32(col.G)*alpha + float32(pixRow[off+1])*invAlpha)
						pixRow[off+2] = clampU8f(float32(col.B)*alpha + float32(pixRow[off+2])*invAlpha)
					}
				}
			} else if entered {
				break
			}
			w0 += dw0dx
			w1 += dw1dx
		}
		w0Row += dw0dy
		w1Row += dw1dy
	}
	return decalHits
}
