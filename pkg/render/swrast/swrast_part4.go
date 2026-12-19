package swrast

import (
	"fmt"
	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/colormap"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"image/color"
	"math"
)

func projectMeshRange(
	out []projTri,
	m *scene.MeshBuffer,
	sc *scene.Scene,
	failingComps map[uint32]bool,
	liv *livery.LiverySpec,
	compNames map[uint32]string,
	vp camera.Mat4,
	w, h int,
	opts Options,
	tStart, tEnd int,
) []projTri {
	eye := opts.Camera.Eye()
	eyeX, eyeY, eyeZ := float32(eye.X), float32(eye.Y), float32(eye.Z)
	halfW := float32(w) * 0.5
	halfH := float32(h) * 0.5
	nVerts := len(m.Positions) / 3
	wire := opts.Shading == ShadingWireframeHLR
	wireCol := color.RGBA{R: 35, G: 44, B: 56, A: 255}
	if opts.DarkTheme {
		wireCol = color.RGBA{R: 165, G: 185, B: 210, A: 255}
	}
	useLivBase := liv != nil && (opts.Shading == ShadingMatte || opts.Shading == ShadingPathTrace)
	const lx0, ly0, lz0 float32 = -0.3482, 0.4477, 0.8238
	normals := m.Normals
	hasNormals := len(normals) > 0
	positions := m.Positions
	indices := m.Indices
	uVerts := uint32(nVerts)

	for t := tStart; t < tEnd; t++ {
		t3 := t * 3
		vi0 := indices[t3]
		vi1 := indices[t3+1]
		vi2 := indices[t3+2]
		if vi0 >= uVerts || vi1 >= uVerts || vi2 >= uVerts {
			continue
		}
		p0b, p1b, p2b := vi0*3, vi1*3, vi2*3
		p0x, p0y, p0z := positions[p0b], positions[p0b+1], positions[p0b+2]
		p1x, p1y, p1z := positions[p1b], positions[p1b+1], positions[p1b+2]
		p2x, p2y, p2z := positions[p2b], positions[p2b+1], positions[p2b+2]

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
		invW0, invW1, invW2 := 1.0/c0w, 1.0/c1w, 1.0/c2w
		sx0, sy0, sz0 := (c0x*invW0+1.0)*halfW, (1.0-c0y*invW0)*halfH, c0z*invW0
		sx1, sy1, sz1 := (c1x*invW1+1.0)*halfW, (1.0-c1y*invW1)*halfH, c1z*invW1
		sx2, sy2, sz2 := (c2x*invW2+1.0)*halfW, (1.0-c2y*invW2)*halfH, c2z*invW2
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

		e1x, e1y, e1z := p1x-p0x, p1y-p0y, p1z-p0z
		e2x, e2y, e2z := p2x-p0x, p2y-p0y, p2z-p0z
		fnx := e1y*e2z - e1z*e2y
		fny := e1z*e2x - e1x*e2z
		fnz := e1x*e2y - e1y*e2x
		if fnLenSq := fnx*fnx + fny*fny + fnz*fnz; fnLenSq > 1e-12 {
			invFN := fastInvSqrt32(fnLenSq)
			fnx, fny, fnz = fnx*invFN, fny*invFN, fnz*invFN
		} else {
			fnx, fny, fnz = 0, 0, 1
		}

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

		n0x, n0y, n0z := fnx, fny, fnz
		n1x, n1y, n1z := fnx, fny, fnz
		n2x, n2y, n2z := fnx, fny, fnz
		if hasNormals {
			resolveVertNormal := func(vi uint32) (float32, float32, float32) {
				if int(vi*3+2) >= len(normals) {
					return fnx, fny, fnz
				}
				vnx, vny, vnz := normals[vi*3], normals[vi*3+1], normals[vi*3+2]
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
				if dot < 0.74314 {
					return fnx, fny, fnz
				}
				return vnx, vny, vnz
			}
			n0x, n0y, n0z = resolveVertNormal(vi0)
			n1x, n1y, n1z = resolveVertNormal(vi1)
			n2x, n2y, n2z = resolveVertNormal(vi2)
		}

		var compID, panelID uint32
		if t < len(m.ComponentID) {
			compID = m.ComponentID[t]
		}
		if t < len(m.PanelID) {
			panelID = m.PanelID[t]
		}

		rBase, gBase, bBase := float32(188), float32(198), float32(212)
		var rimR, rimG, rimB, rimStrength float32
		alpha := float32(1.0)
		triWire := wire

		isSelected := sc.IsComponentSelected(compID)
		isFailing := len(failingComps) > 0 && failingComps[compID]
		if opts.Shading == ShadingXRay {
			rBase, gBase, bBase = 168, 178, 192
			rimR, rimG, rimB, rimStrength = 195, 212, 232, 0.85
			alpha = 0.24
			triWire = false
		} else if opts.Shading == ShadingMatte {
			if (panelID & scene.PanelFlagHingeGroove) != 0 {
				rBase, gBase, bBase = 38, 43, 51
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
			rimR, rimG, rimB, rimStrength = 250, 204, 21, 1.05
		}
		if isFailing {
			rBase = rBase*0.28 + 220.0*0.72
			gBase = gBase*0.28 + 38.0*0.72
			bBase = bBase*0.28 + 38.0*0.72
			rimR, rimG, rimB, rimStrength = 220, 38, 38, 0.92
		}

		var compName string
		if useLivBase && compNames != nil {
			compName = compNames[compID]
		}
		hx, hy, hz := lx0+vx, ly0+vy, lz0+vz
		if hLenSq := hx*hx + hy*hy + hz*hz; hLenSq > 1e-12 {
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
			pickID:      pick.EncodePickID(compID, panelID),
			minX:        minX, minY: minY,
			maxX:        maxX, maxY: maxY,
			wireframe:   triWire,
			alpha:       alpha,
			wireColor:   wireCol,
			p0x:         p0x, p0y: p0y, p0z: p0z,
			p1x:         p1x, p1y: p1y, p1z: p1z,
			p2x:         p2x, p2y: p2y, p2z: p2z,
			n0x:         n0x, n0y: n0y, n0z: n0z,
			n1x:         n1x, n1y: n1y, n1z: n1z,
			n2x:         n2x, n2y: n2y, n2z: n2z,
			invW0:       invW0, invW1: invW1, invW2: invW2,
			baseR:       rBase, baseG: gBase, baseB: bBase,
			rimR:        rimR, rimG: rimG, rimB: rimB, rimStrength: rimStrength,
			compName:    compName,
			useLivery:   useLivBase,
			selected:    isSelected,
			failing:     isFailing,
			smoothPhong: true,
			hasClip:     hasClip,
			clip0:       clip0, clip1: clip1, clip2: clip2,
			vx:          vx, vy: vy, vz: vz,
			hx:          hx, hy: hy, hz: hz,
			fastView:    fastView,
		})
	}
	return out
}

func stampGizmoHitTolerance(fb *Framebuffer, ox, oy, oz, scale float32, vp camera.Mat4, hitScale float32) {
	w, h := fb.Width, fb.Height
	halfW, halfH := float32(w)*0.5, float32(h)*0.5
	cOx, cOy, cOz, cOw := vp.TransformPoint(ox, oy, oz)
	if cOw <= 1e-4 {
		return
	}
	oSX, oSY := (cOx/cOw+1.0)*halfW, (1.0-cOy/cOw)*halfH
	_ = cOz

	type seg2D struct {
		x0, y0, x1, y1 float32
		pickID         uint32
		valid          bool
	}
	dirs := [3][3]float32{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}
	comps := [3]uint32{pick.CompGizmoX, pick.CompGizmoY, pick.CompGizmoZ}
	var segs [3]seg2D
	bMinX, bMinY := w-1, h-1
	bMaxX, bMaxY := 0, 0
	if hitScale < 1.0 {
		hitScale = 1.0
	}
	hitTol := float32(10.0) * hitScale
	hitTolSq := hitTol * hitTol

	for i := 0; i < 3; i++ {
		tx, ty, tz := ox+dirs[i][0]*scale, oy+dirs[i][1]*scale, oz+dirs[i][2]*scale
		cTx, cTy, _, cTw := vp.TransformPoint(tx, ty, tz)
		if cTw <= 1e-4 {
			continue
		}
		tSX, tSY := (cTx/cTw+1.0)*halfW, (1.0-cTy/cTw)*halfH
		// Start hit segment slightly outside the center sphere (12% along shaft)
		s0x := oSX + (tSX-oSX)*0.12
		s0y := oSY + (tSY-oSY)*0.12
		segs[i] = seg2D{
			x0:     s0x,
			y0:     s0y,
			x1:     tSX,
			y1:     tSY,
			pickID: pick.EncodePickID(comps[i], 0),
			valid:  true,
		}
		minX := max(0, int(math.Floor(float64(min32(s0x, tSX)-hitTol))))
		minY := max(0, int(math.Floor(float64(min32(s0y, tSY)-hitTol))))
		maxX := min(w-1, int(math.Ceil(float64(max32(s0x, tSX)+hitTol))))
		maxY := min(h-1, int(math.Ceil(float64(max32(s0y, tSY)+hitTol))))
		if minX < bMinX {
			bMinX = minX
		}
		if minY < bMinY {
			bMinY = minY
		}
		if maxX > bMaxX {
			bMaxX = maxX
		}
		if maxY > bMaxY {
			bMaxY = maxY
		}
	}
	if bMinX > bMaxX || bMinY > bMaxY {
		return
	}

	pickIDs := fb.PickIDs
	for y := bMinY; y <= bMaxY; y++ {
		py := float32(y) + 0.5
		row := pickIDs[y*w : (y+1)*w]
		for x := bMinX; x <= bMaxX; x++ {
			// Preserve exact 3D-rasterized gizmo pixels
			if existing := row[x]; existing != 0 {
				comp, _ := pick.DecodePickID(existing)
				if _, isGizmo := pick.IsGizmoComp(comp); isGizmo {
					continue
				}
			}
			px := float32(x) + 0.5
			bestDistSq := hitTolSq + 1.0
			var bestPID uint32
			for i := 0; i < 3; i++ {
				if !segs[i].valid {
					continue
				}
				d2 := distPointSegSq(px, py, segs[i].x0, segs[i].y0, segs[i].x1, segs[i].y1)
				if d2 <= hitTolSq && d2 < bestDistSq {
					bestDistSq = d2
					bestPID = segs[i].pickID
				}
			}
			if bestPID != 0 {
				row[x] = bestPID
			}
		}
	}
}

func distPointSegSq(px, py, ax, ay, bx, by float32) float32 {
	abx, aby := bx-ax, by-ay
	abLenSq := abx*abx + aby*aby
	if abLenSq < 1e-6 {
		dx, dy := px-ax, py-ay
		return dx*dx + dy*dy
	}
	t := ((px-ax)*abx + (py-ay)*aby) / abLenSq
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	cx, cy := ax+t*abx, ay+t*aby
	dx, dy := px-cx, py-cy
	return dx*dx + dy*dy
}

func drawStreamlines(fb *Framebuffer, sl *scene.StreamlineSet, vp camera.Mat4, lut *colormap.LUT) {
	halfW, halfH := float32(fb.Width)*0.5, float32(fb.Height)*0.5
	for li := 0; li < len(sl.Offsets)-1; li++ {
		start := int(sl.Offsets[li])
		end := int(sl.Offsets[li+1])
		for i := start; i < end-1; i++ {
			p0 := i * 3
			p1 := (i + 1) * 3
			c0x, c0y, c0z, c0w := vp.TransformPoint(sl.Points[p0], sl.Points[p0+1], sl.Points[p0+2])
			c1x, c1y, c1z, c1w := vp.TransformPoint(sl.Points[p1], sl.Points[p1+1], sl.Points[p1+2])
			if c0w <= 1e-4 || c1w <= 1e-4 {
				continue
			}
			col := color.RGBA{R: 56, G: 189, B: 248, A: 255}
			if i < len(sl.Scalars) {
				col = lut.Sample(clamp01(sl.Scalars[i]))
			}
			drawLineAA(fb,
				(c0x/c0w+1)*halfW, (1-c0y/c0w)*halfH, c0z/c0w,
				(c1x/c1w+1)*halfW, (1-c1y/c1w)*halfH, c1z/c1w,
				col, 1.0, true)
		}
	}
}

func drawStationLoop(fb *Framebuffer, loop []math3d.Vec3, vp camera.Mat4) {
	n := len(loop)
	if n < 2 {
		return
	}
	halfW, halfH := float32(fb.Width)*0.5, float32(fb.Height)*0.5
	loopCol := color.RGBA{R: 168, G: 85, B: 247, A: 255}
	projectPt := func(p math3d.Vec3) (float32, float32, float32, bool) {
		cx, cy, cz, cw := vp.TransformPoint(float32(p.X), float32(p.Y), float32(p.Z))
		if cw <= 1e-4 {
			return 0, 0, 0, false
		}
		return (cx/cw + 1) * halfW, (1 - cy/cw) * halfH, cz / cw, true
	}
	segCount := n - 1
	if n >= 3 {
		segCount = n
	}
	for i := 0; i < segCount; i++ {
		x0, y0, z0, ok0 := projectPt(loop[i])
		x1, y1, z1, ok1 := projectPt(loop[(i+1)%n])
		if !ok0 || !ok1 {
			continue
		}
		drawLineAA(fb, x0, y0, z0, x1, y1, z1, loopCol, 0.35, true)
	}
}

func drawActiveLoop(fb *Framebuffer, loop []math3d.Vec3, vp camera.Mat4) {
	n := len(loop)
	if n < 2 {
		return
	}
	halfW, halfH := float32(fb.Width)*0.5, float32(fb.Height)*0.5
	loopCol := color.RGBA{R: 232, G: 121, B: 249, A: 255} // Crisp magenta/accent cross-section highlight
	projectPt := func(p math3d.Vec3) (float32, float32, float32, bool) {
		cx, cy, cz, cw := vp.TransformPoint(float32(p.X), float32(p.Y), float32(p.Z))
		if cw <= 1e-4 {
			return 0, 0, 0, false
		}
		return (cx/cw + 1) * halfW, (1 - cy/cw) * halfH, cz / cw, true
	}
	segCount := n - 1
	if n >= 3 {
		segCount = n // Close cross-section loop
	}
	for i := 0; i < segCount; i++ {
		x0, y0, z0, ok0 := projectPt(loop[i])
		x1, y1, z1, ok1 := projectPt(loop[(i+1)%n])
		if !ok0 || !ok1 {
			continue
		}
		// 2px crisp anti-aliased polyline
		drawLineAA(fb, x0, y0, z0, x1, y1, z1, loopCol, 1.0, false)
		drawLineAA(fb, x0+0.8, y0, z0, x1+0.8, y1, z1, loopCol, 0.75, false)
		drawLineAA(fb, x0, y0+0.8, z0, x1, y1+0.8, z1, loopCol, 0.75, false)
	}
}

func drawControlPoints(fb *Framebuffer, pts []math3d.Vec3, vp camera.Mat4) {
	halfW, halfH := float32(fb.Width)*0.5, float32(fb.Height)*0.5
	pix := fb.Image.Pix
	stride := fb.Image.Stride
	fillCol := color.RGBA{R: 226, G: 238, B: 252, A: 255}
	ringCol := color.RGBA{R: 59, G: 130, B: 246, A: 255}
	const r = float32(1.5)
	const ir = 2
	for _, pt := range pts {
		cx, cy, _, cw := vp.TransformPoint(float32(pt.X), float32(pt.Y), float32(pt.Z))
		if cw <= 1e-4 {
			continue
		}
		fpx := (cx/cw + 1) * halfW
		fpy := (1 - cy/cw) * halfH
		px := int(math.Round(float64(fpx)))
		py := int(math.Round(float64(fpy)))
		for dy := -ir; dy <= ir; dy++ {
			y := py + dy
			if y < 0 || y >= fb.Height {
				continue
			}
			for dx := -ir; dx <= ir; dx++ {
				x := px + dx
				if x < 0 || x >= fb.Width {
					continue
				}
				ddx := float32(x) - fpx
				ddy := float32(y) - fpy
				dist := float32(math.Sqrt(float64(ddx*ddx + ddy*ddy)))
				if dist > r+0.6 {
					continue
				}
				col := fillCol
				if dist > r-0.55 {
					col = ringCol
				}
				cov := clamp01(r + 0.5 - dist)
				off := y*stride + x*4
				inv := 1.0 - cov
				pix[off] = clampU8f(float32(col.R)*cov + float32(pix[off])*inv)
				pix[off+1] = clampU8f(float32(col.G)*cov + float32(pix[off+1])*inv)
				pix[off+2] = clampU8f(float32(col.B)*cov + float32(pix[off+2])*inv)
				pix[off+3] = 255
			}
		}
	}
}

func drawMarkers(fb *Framebuffer, markers []scene.Marker, vp camera.Mat4) {
	halfW, halfH := float32(fb.Width)*0.5, float32(fb.Height)*0.5
	pix := fb.Image.Pix
	stride := fb.Image.Stride
	for _, mk := range markers {
		cx, cy, _, cw := vp.TransformPoint(float32(mk.Position.X), float32(mk.Position.Y), float32(mk.Position.Z))
		if cw <= 1e-4 {
			continue
		}
		px := int((cx/cw + 1) * halfW)
		py := int((1 - cy/cw) * halfH)
		col := mk.Color
		if col.A == 0 {
			col = color.RGBA{R: 234, G: 179, B: 8, A: 255}
		}
		if mk.Kind == scene.MarkerCG {
			// Classic aerospace black-and-yellow quartered CG sphere (9px radius, AA edge + 1px outline)
			const r = float32(9.0)
			const ir = 10
			blackQ := color.RGBA{R: 24, G: 27, B: 32, A: 255}   // #181B20
			yellowQ := color.RGBA{R: 234, G: 179, B: 8, A: 255} // #EAB308
			outline := color.RGBA{R: 17, G: 20, B: 24, A: 255}
			for dy := -ir; dy <= ir; dy++ {
				y := py + dy
				if y < 0 || y >= fb.Height {
					continue
				}
				for dx := -ir; dx <= ir; dx++ {
					x := px + dx
					if x < 0 || x >= fb.Width {
						continue
					}
					dist := float32(math.Sqrt(float64(dx*dx + dy*dy)))
					if dist > r+0.75 {
						continue
					}
					var c color.RGBA
					if dist >= r-1.05 {
						c = outline
					} else if (dx >= 0 && dy < 0) || (dx < 0 && dy >= 0) {
						c = blackQ
					} else {
						c = yellowQ
					}
					cov := clamp01(r + 0.5 - dist)
					off := y*stride + x*4
					if cov >= 0.999 {
						pix[off] = c.R
						pix[off+1] = c.G
						pix[off+2] = c.B
						pix[off+3] = 255
					} else if cov > 0.001 {
						inv := 1.0 - cov
						pix[off] = clampU8f(float32(c.R)*cov + float32(pix[off])*inv)
						pix[off+1] = clampU8f(float32(c.G)*cov + float32(pix[off+1])*inv)
						pix[off+2] = clampU8f(float32(c.B)*cov + float32(pix[off+2])*inv)
					}
				}
			}
			continue
		}
		const r = 5
		for dy := -r; dy <= r; dy++ {
			for dx := -r; dx <= r; dx++ {
				if dx*dx+dy*dy > r*r {
					continue
				}
				x, y := px+dx, py+dy
				if x < 0 || y < 0 || x >= fb.Width || y >= fb.Height {
					continue
				}
				fb.Image.SetRGBA(x, y, col)
			}
		}
	}
}

func drawTriad(fb *Framebuffer, cam camera.State) {
	if fb.Width < 80 || fb.Height < 80 {
		return
	}
	r, u, _ := cam.Basis()
	ox, oy := 36, fb.Height-36
	const L = 24.0
	axes := [3]struct {
		v   [3]float64
		col color.RGBA
	}{
		{[3]float64{1, 0, 0}, color.RGBA{R: 224, G: 82, B: 82, A: 255}},  // +X aft
		{[3]float64{0, 1, 0}, color.RGBA{R: 76, G: 185, B: 99, A: 255}},  // +Y right
		{[3]float64{0, 0, 1}, color.RGBA{R: 74, G: 144, B: 226, A: 255}}, // +Z up
	}
	for _, ax := range axes {
		dx := r.X*ax.v[0] + r.Y*ax.v[1] + r.Z*ax.v[2]
		dy := u.X*ax.v[0] + u.Y*ax.v[1] + u.Z*ax.v[2]
		drawLineAA(fb, float32(ox), float32(oy), 0, float32(ox)+float32(dx*L), float32(oy)-float32(dy*L), 0, ax.col, 1.0, false)
	}
}

func drawGroundGrid(fb *Framebuffer, bb math3d.BBox3, vp camera.Mat4, dark bool) {
	if fb.Width < 64 || fb.Height < 64 || bb.IsEmpty() {
		return
	}
	z := float32(bb.Min.Z - 0.15)
	cx := 0.5 * (bb.Min.X + bb.Max.X)
	cy := 0.5 * (bb.Min.Y + bb.Max.Y)
	span := math.Max(bb.Max.X-bb.Min.X, bb.Max.Y-bb.Min.Y)
	if span < 2.0 {
		span = 2.0
	}
	// Choose clean engineering datum grid spacing (1m, 2m, 5m, 10m, ...)
	rawStep := span / 8.0
	step := 1.0
	switch {
	case rawStep <= 0.75:
		step = 0.5
	case rawStep <= 1.5:
		step = 1.0
	case rawStep <= 3.5:
		step = 2.0
	case rawStep <= 7.5:
		step = 5.0
	default:
		step = 10.0
	}

	halfExt := math.Ceil((span*0.85)/step) * step
	xMin := math.Floor((cx-halfExt)/step) * step
	xMax := math.Ceil((cx+halfExt)/step) * step
	yMin := math.Floor((cy-halfExt)/step) * step
	yMax := math.Ceil((cy+halfExt)/step) * step

	minorCol := color.RGBA{R: 118, G: 125, B: 136, A: 255} // Crisp subtle #767D88 studio grid
	minorAlpha := float32(0.42)
	axisXCol := color.RGBA{R: 217, G: 83, B: 88, A: 255}  // Thin red +X datum center axis
	axisYCol := color.RGBA{R: 74, G: 143, B: 226, A: 255} // Thin blue +Y datum center axis
	axisAlpha := float32(0.62)
	if !dark {
		minorCol = color.RGBA{R: 115, G: 130, B: 150, A: 255}
		minorAlpha = 0.28
		axisAlpha = 0.48
	}

	halfW, halfH := float32(fb.Width)*0.5, float32(fb.Height)*0.5
	drawSeg3D := func(ax, ay, az, bx, by, bz float32, col color.RGBA, alpha float32) {
		const subs = 8
		for s := 0; s < subs; s++ {
			t0 := float32(s) / float32(subs)
			t1 := float32(s+1) / float32(subs)
			p0x, p0y, p0z := ax+(bx-ax)*t0, ay+(by-ay)*t0, az+(bz-az)*t0
			p1x, p1y, p1z := ax+(bx-ax)*t1, ay+(by-ay)*t1, az+(bz-az)*t1
			c0x, c0y, c0z, c0w := vp.TransformPoint(p0x, p0y, p0z)
			c1x, c1y, c1z, c1w := vp.TransformPoint(p1x, p1y, p1z)
			if c0w <= 1e-4 || c1w <= 1e-4 {
				continue
			}
			drawLineAA(fb,
				(c0x/c0w+1)*halfW, (1-c0y/c0w)*halfH, c0z/c0w,
				(c1x/c1w+1)*halfW, (1-c1y/c1w)*halfH, c1z/c1w,
				col, alpha, true)
		}
	}

	for x := xMin; x <= xMax+1e-6; x += step {
		col, a := minorCol, minorAlpha
		if math.Abs(x) < 1e-4 {
			col, a = axisYCol, axisAlpha
		}
		drawSeg3D(float32(x), float32(yMin), z, float32(x), float32(yMax), z, col, a)
	}
	for y := yMin; y <= yMax+1e-6; y += step {
		col, a := minorCol, minorAlpha
		if math.Abs(y) < 1e-4 {
			col, a = axisXCol, axisAlpha
		}
		drawSeg3D(float32(xMin), float32(y), z, float32(xMax), float32(y), z, col, a)
	}
}

func drawColorbar(fb *Framebuffer, lut *colormap.LUT, minVal, maxVal float32, dark bool) {
	if fb.Width < 100 || fb.Height < 140 {
		return
	}
	barW := 14
	barH := min(220, fb.Height-60)
	x0 := fb.Width - barW - 18
	y0 := (fb.Height - barH) / 2
	border := color.RGBA{R: 60, G: 72, B: 88, A: 255}
	textCol := color.RGBA{R: 214, G: 224, B: 236, A: 255}
	if !dark {
		border = color.RGBA{R: 120, G: 132, B: 148, A: 255}
		textCol = color.RGBA{R: 32, G: 42, B: 56, A: 255}
	}
	for y := 0; y < barH; y++ {
		t := 1.0 - float32(y)/float32(max(barH-1, 1))
		c := lut.Sample(t)
		for x := 0; x < barW; x++ {
			col := c
			if x == 0 || x == barW-1 || y == 0 || y == barH-1 {
				col = border
			}
			fb.Image.SetRGBA(x0+x, y0+y, col)
		}
	}

	// Crisp 2x scaled 3x5 bitmap numeric labels (6x10 px glyphs) with subtle backdrop
	// right-aligned to the left of the bar so numbers are legible at workstation & tiled sizes.
	midVal := 0.5 * (minVal + maxVal)
	bgCol := color.RGBA{R: 18, G: 22, B: 28, A: 210}
	if !dark {
		bgCol = color.RGBA{R: 244, G: 246, B: 250, A: 225}
	}
	labels := [3]struct {
		text string
		y    int
	}{
		{formatScaleVal(maxVal), y0},
		{formatScaleVal(midVal), y0 + barH/2 - 5},
		{formatScaleVal(minVal), y0 + barH - 10},
	}
	for _, lb := range labels {
		drawBitmapTextRightScaled(fb, x0-6, lb.y, lb.text, textCol, bgCol, 2)
	}
}

func formatScaleVal(v float32) string {
	av := abs32(v)
	switch {
	case av >= 100:
		return fmt.Sprintf("%.0f", v)
	case av >= 10:
		return fmt.Sprintf("%.1f", v)
	default:
		return fmt.Sprintf("%.2f", v)
	}
}

// 3x5 bitmap glyphs (each row is 3 bits MSB-first) for crisp numeric legend labels.
var miniFont3x5 = map[byte][5]uint8{
	'0': {0b111, 0b101, 0b101, 0b101, 0b111},
	'1': {0b010, 0b110, 0b010, 0b010, 0b111},
	'2': {0b111, 0b001, 0b111, 0b100, 0b111},
	'3': {0b111, 0b001, 0b111, 0b001, 0b111},
	'4': {0b101, 0b101, 0b111, 0b001, 0b001},
	'5': {0b111, 0b100, 0b111, 0b001, 0b111},
	'6': {0b111, 0b100, 0b111, 0b101, 0b111},
	'7': {0b111, 0b001, 0b010, 0b010, 0b010},
	'8': {0b111, 0b101, 0b111, 0b101, 0b111},
	'9': {0b111, 0b101, 0b111, 0b001, 0b111},
	'-': {0b000, 0b000, 0b111, 0b000, 0b000},
	'+': {0b000, 0b010, 0b111, 0b010, 0b000},
	'.': {0b000, 0b000, 0b000, 0b000, 0b010},
}

func drawBitmapTextRightScaled(fb *Framebuffer, rightX, topY int, text string, col, bg color.RGBA, scale int) {
	if len(text) == 0 || scale < 1 {
		return
	}
	charAdv := 4 * scale
	totalW := len(text)*charAdv - scale
	totalH := 5 * scale
	startX := rightX - totalW

	// Draw subtle padded backdrop behind the label for guaranteed contrast over any 3D mesh/grid
	padX, padY := 3, 2
	alpha := float32(bg.A) / 255.0
	inv := 1.0 - alpha
	pix := fb.Image.Pix
	stride := fb.Image.Stride
	for py := topY - padY; py < topY+totalH+padY; py++ {
		if py < 0 || py >= fb.Height {
			continue
		}
		for px := startX - padX; px < startX+totalW+padX; px++ {
			if px < 0 || px >= fb.Width {
				continue
			}
			off := py*stride + px*4
			pix[off] = clampU8f(float32(bg.R)*alpha + float32(pix[off])*inv)
			pix[off+1] = clampU8f(float32(bg.G)*alpha + float32(pix[off+1])*inv)
			pix[off+2] = clampU8f(float32(bg.B)*alpha + float32(pix[off+2])*inv)
		}
	}

	for i := 0; i < len(text); i++ {
		glyph, ok := miniFont3x5[text[i]]
		if !ok {
			continue
		}
		gx := startX + i*charAdv
		for row := 0; row < 5; row++ {
			bits := glyph[row]
			for colIdx := 0; colIdx < 3; colIdx++ {
				if (bits>>(2-colIdx))&1 == 0 {
					continue
				}
				for dy := 0; dy < scale; dy++ {
					py := topY + row*scale + dy
					if py < 0 || py >= fb.Height {
						continue
					}
					for dx := 0; dx < scale; dx++ {
						px := gx + colIdx*scale + dx
						if px >= 0 && px < fb.Width {
							fb.Image.SetRGBA(px, py, col)
						}
					}
				}
			}
		}
	}
}

func drawLineDepthAlpha(fb *Framebuffer, x0, y0 int, z0 float32, x1, y1 int, z1 float32, col color.RGBA, alpha float32, depthTest bool) {
	dx := absInt(x1 - x0)
	dy := absInt(y1 - y0)
	steps := max(dx, dy)
	if steps == 0 {
		return
	}
	inv := 1.0 - alpha
	pix := fb.Image.Pix
	stride := fb.Image.Stride
	for i := 0; i <= steps; i++ {
		t := float32(i) / float32(steps)
		x := x0 + int(float32(x1-x0)*t+0.5)
		y := y0 + int(float32(y1-y0)*t+0.5)
		if x < 0 || y < 0 || x >= fb.Width || y >= fb.Height {
			continue
		}
		z := z0 + (z1-z0)*t
		if depthTest && z > fb.Depth[y*fb.Width+x]+0.002 {
			continue
		}
		off := y*stride + x*4
		pix[off] = clampU8f(float32(col.R)*alpha + float32(pix[off])*inv)
		pix[off+1] = clampU8f(float32(col.G)*alpha + float32(pix[off+1])*inv)
		pix[off+2] = clampU8f(float32(col.B)*alpha + float32(pix[off+2])*inv)
	}
}

func drawLineDepth(fb *Framebuffer, x0, y0 int, z0 float32, x1, y1 int, z1 float32, col color.RGBA, depthTest bool) {
	dx := absInt(x1 - x0)
	dy := absInt(y1 - y0)
	steps := max(dx, dy)
	if steps == 0 {
		return
	}
	for i := 0; i <= steps; i++ {
		t := float32(i) / float32(steps)
		x := x0 + int(float32(x1-x0)*t+0.5)
		y := y0 + int(float32(y1-y0)*t+0.5)
		if x < 0 || y < 0 || x >= fb.Width || y >= fb.Height {
			continue
		}
		z := z0 + (z1-z0)*t
		if depthTest && z > fb.Depth[y*fb.Width+x]+0.002 {
			continue
		}
		fb.Image.SetRGBA(x, y, col)
	}
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func min32(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

func max32(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

func min3(a, b, c float32) float32 {
	m := a
	if b < m {
		m = b
	}
	if c < m {
		m = c
	}
	return m
}

func max3(a, b, c float32) float32 {
	m := a
	if b > m {
		m = b
	}
	if c > m {
		m = c
	}
	return m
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

func smoothstep32(edge0, edge1, x float32) float32 {
	t := clamp01((x - edge0) / (edge1 - edge0))
	return t * t * (3.0 - 2.0*t)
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
