package gpuvk

import (
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"image"
	"image/color"
	"math"
	"runtime"
	"strings"
	"sync"
)

type selCreaseVKey [3]int32

type selCreaseEdgeKey struct {
	comp uint32
	a, b selCreaseVKey
}

type selCreaseEdgeInfo struct {
	p0, p1 [3]float32
	n0, n1 [3]float32
	count  int32
	sharp  bool
}

type selectedCreaseScratch struct {
	edges map[selCreaseEdgeKey]int32
	pool  []selCreaseEdgeInfo
}

// appendSelectedCreaseLines extracts boundary and CAD crease edges (>= 28 deg dihedral)
// of every selected component in sc and emits a crisp theme-accent orange (#F97316) outline.
func appendSelectedCreaseLines(dst []lineVertex, m *scene.MeshBuffer, sc *scene.Scene) []lineVertex {
	return appendSelectedCreaseLinesScratch(dst, m, sc, nil)
}

func appendSelectedCreaseLinesScratch(dst []lineVertex, m *scene.MeshBuffer, sc *scene.Scene, scratch *selectedCreaseScratch) []lineVertex {
	if m == nil || sc == nil || sc.SelectedCompsFingerprint() == 0 || m.TriangleCount() == 0 {
		return dst
	}
	quant := func(x, y, z float32) selCreaseVKey {
		return selCreaseVKey{
			int32(math.Round(float64(x) * cadEdgeWeldScale)),
			int32(math.Round(float64(y) * cadEdgeWeldScale)),
			int32(math.Round(float64(z) * cadEdgeWeldScale)),
		}
	}
	lessKey := func(a, b selCreaseVKey) bool {
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		if a[1] != b[1] {
			return a[1] < b[1]
		}
		return a[2] < b[2]
	}

	var edges map[selCreaseEdgeKey]int32
	var pool []selCreaseEdgeInfo
	if scratch != nil {
		if scratch.edges == nil {
			scratch.edges = make(map[selCreaseEdgeKey]int32, 256)
		} else {
			clear(scratch.edges)
		}
		edges = scratch.edges
		pool = scratch.pool[:0]
	} else {
		edges = make(map[selCreaseEdgeKey]int32, 256)
		pool = make([]selCreaseEdgeInfo, 0, 256)
	}

	cosCrease := float32(math.Cos(DefaultCADCreaseAngleDeg * math.Pi / 180.0))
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
		k := [3]selCreaseVKey{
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
			ek := selCreaseEdgeKey{comp: compID, a: ka, b: kb}
			idx, ok := edges[ek]
			if !ok {
				edges[ek] = int32(len(pool))
				pool = append(pool, selCreaseEdgeInfo{
					p0: pa, p1: pb,
					n0: [3]float32{nx, ny, nz}, n1: [3]float32{nx, ny, nz},
					count: 1,
				})
			} else {
				info := &pool[idx]
				info.count++
				info.n1 = [3]float32{nx, ny, nz}
				dot := info.n0[0]*nx + info.n0[1]*ny + info.n0[2]*nz
				if dot <= cosCrease {
					info.sharp = true
				}
			}
		}
	}

	const r, g, b, a = float32(249.0 / 255.0), float32(115.0 / 255.0), float32(22.0 / 255.0), float32(1.0)
	for i := range pool {
		info := &pool[i]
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
			ox, oy, oz := bx*0.0055, by*0.0055, bz*0.0055
			dst = append(dst,
				lineVertex{info.p0[0] + ox, info.p0[1] + oy, info.p0[2] + oz, r, g, b, a, 0},
				lineVertex{info.p1[0] + ox, info.p1[1] + oy, info.p1[2] + oz, r, g, b, a, 0},
			)
		}
	}
	if scratch != nil {
		scratch.pool = pool[:0]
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

func appendPrimaryVertsFastCAD(
	dstOpaque []gpuVertex,
	m *scene.MeshBuffer,
	selectedComp uint32,
	failingComps map[uint32]bool,
	compNames map[uint32]string,
	sc *scene.Scene,
	usePrecomputedN bool,
	smoothN [][3][3]float32,
) []gpuVertex {
	nTris := m.TriangleCount()
	nVerts := len(m.Positions) / 3
	base := len(dstOpaque)
	need := base + nTris*3
	if cap(dstOpaque) < need {
		grown := make([]gpuVertex, need)
		copy(grown, dstOpaque)
		dstOpaque = grown
	} else {
		dstOpaque = dstOpaque[:need]
	}
	outSlice := dstOpaque[base:need]
	positions := m.Positions
	indices := m.Indices
	compIDs := m.ComponentID
	panelIDs := m.PanelID
	smoothNormals := m.SmoothNormals

	uVerts := uint32(nVerts)
	hasPanels := len(panelIDs) > 0
	hasComps := len(compIDs) > 0

	fillRange := func(t0, t1 int) {
		var lastCID uint32
		var lastCR, lastCG, lastCB, lastRC float32
		var lastSel, lastFail bool
		var baseVert gpuVertex
		hasLast := false
		for t := t0; t < t1; t++ {
			t3 := t * 3
			vi0 := indices[t3]
			vi1 := indices[t3+1]
			vi2 := indices[t3+2]
			if vi0 >= uVerts || vi1 >= uVerts || vi2 >= uVerts {
				continue
			}
			var compID, panelID uint32
			if hasComps && t < len(compIDs) {
				compID = compIDs[t]
			}
			if hasPanels && t < len(panelIDs) {
				panelID = panelIDs[t]
			}
			if !hasLast || compID != lastCID {
				var name string
				if compNames != nil {
					name = compNames[compID]
				}
				lastSel = sc.IsComponentSelected(compID) || (selectedComp != 0 && compID == selectedComp)
				lastFail = len(failingComps) > 0 && failingComps[compID]
				lastRC = decalRoleClass(name)
				lastCR, lastCG, lastCB = cadSolidPartColor(compID, name)
				lastCID = compID
				hasLast = true

				cr, cg, cb := lastCR, lastCG, lastCB
				rimR, rimG, rimB, rimStr := float32(42.0/255.0), float32(46.0/255.0), float32(54.0/255.0), float32(0.0)
				if lastSel {
					rimR, rimG, rimB, rimStr = 249.0/255.0, 115.0/255.0, 22.0/255.0, 1.05
					cr = min32(1.0, cr*1.03)
					cg = min32(1.0, cg*1.02)
				}
				if lastFail {
					rimR, rimG, rimB, rimStr = 220.0/255.0, 38.0/255.0, 38.0/255.0, 0.92
					const failR, failG, failB = float32(220.0 / 255.0), float32(38.0 / 255.0), float32(38.0 / 255.0)
					cr = cr*0.28 + failR*0.72
					cg = cg*0.28 + failG*0.72
					cb = cb*0.28 + failB*0.72
				}
				baseVert = gpuVertex{
					r: cr, g: cg, b: cb, a: 1.0,
					met: 0.0, rough: 0.50, sp: lastRC, scl: 0.0,
					rr: rimR, rg: rimG, rb: rimB, rStr: rimStr,
					pickID: pick.EncodePickID(compID, 0),
				}
			}

			v := baseVert
			if panelID != 0 {
				cr, cg, cb := lastCR, lastCG, lastCB
				vMet, vRough, vSp, vScl := float32(0.0), float32(0.50), lastRC, float32(0.0)
				rimR, rimG, rimB, rimStr := float32(42.0/255.0), float32(46.0/255.0), float32(54.0/255.0), float32(0.0)
				if lastSel {
					rimR, rimG, rimB, rimStr = 249.0/255.0, 115.0/255.0, 22.0/255.0, 1.05
				}
				if lastFail {
					rimR, rimG, rimB, rimStr = 220.0/255.0, 38.0/255.0, 38.0/255.0, 0.92
				}
				if (panelID & scene.PanelFlagCockpitInterior) != 0 {
					cr, cg, cb = 52.0/255.0, 58.0/255.0, 68.0/255.0
					vMet, vRough, vSp = 0.08, 0.80, 4.0
				} else if (panelID & scene.PanelFlagHingeGroove) != 0 {
					cr, cg, cb = 38.0/255.0, 43.0/255.0, 51.0/255.0
					vMet, vRough = 0.0, 0.78
				} else if (panelID & scene.PanelFlagControlSurface) != 0 {
					vScl = 1.0
					subCode := (panelID & scene.PanelSubSurfaceMask) >> scene.PanelSubSurfaceShift
					if tr, tg, tb, ok := subSurfaceCADTone(subCode); ok {
						cr = cr*0.40 + tr*0.60
						cg = cg*0.40 + tg*0.60
						cb = cb*0.40 + tb*0.60
					} else {
						cr *= 0.78
						cg *= 0.80
						cb *= 0.84
					}
					if (panelID & scene.PanelFlagSubSelected) != 0 {
						if !lastFail {
							rimR, rimG, rimB, rimStr = 232.0/255.0, 111.0/255.0, 58.0/255.0, 0.85
						}
						const selR, selG, selB = float32(232.0 / 255.0), float32(111.0 / 255.0), float32(58.0 / 255.0)
						cr = cr*0.38 + selR*0.62
						cg = cg*0.38 + selG*0.62
						cb = cb*0.38 + selB*0.62
					}
				}
				if lastSel {
					cr = min32(1.0, cr*1.03)
					cg = min32(1.0, cg*1.02)
				}
				if lastFail {
					const failR, failG, failB = float32(220.0 / 255.0), float32(38.0 / 255.0), float32(38.0 / 255.0)
					cr = cr*0.28 + failR*0.72
					cg = cg*0.28 + failG*0.72
					cb = cb*0.28 + failB*0.72
				}
				v = gpuVertex{
					r: cr, g: cg, b: cb, a: 1.0,
					met: vMet, rough: vRough, sp: vSp, scl: vScl,
					rr: rimR, rg: rimG, rb: rimB, rStr: rimStr,
					pickID: pick.EncodePickID(compID, panelID),
				}
			}

			p0b, p1b, p2b := vi0*3, vi1*3, vi2*3
			var n0, n1, n2 [3]float32
			if usePrecomputedN {
				n0, n1, n2 = smoothNormals[t3], smoothNormals[t3+1], smoothNormals[t3+2]
			} else {
				n0, n1, n2 = smoothN[t][0], smoothN[t][1], smoothN[t][2]
			}
			v0 := v
			v0.px, v0.py, v0.pz = positions[p0b], positions[p0b+1], positions[p0b+2]
			v0.nx, v0.ny, v0.nz = n0[0], n0[1], n0[2]
			outSlice[t3] = v0

			v1 := v
			v1.px, v1.py, v1.pz = positions[p1b], positions[p1b+1], positions[p1b+2]
			v1.nx, v1.ny, v1.nz = n1[0], n1[1], n1[2]
			outSlice[t3+1] = v1

			v2 := v
			v2.px, v2.py, v2.pz = positions[p2b], positions[p2b+1], positions[p2b+2]
			v2.nx, v2.ny, v2.nz = n2[0], n2[1], n2[2]
			outSlice[t3+2] = v2
		}
	}

	workers := min(max(runtime.GOMAXPROCS(0), 1), 6)
	if nTris >= 2048 && workers > 1 {
		chunk := (nTris + workers - 1) / workers
		var wg sync.WaitGroup
		for w := 1; w < workers; w++ {
			s0 := w * chunk
			if s0 >= nTris {
				break
			}
			s1 := min(s0+chunk, nTris)
			wg.Add(1)
			go func(a, b int) {
				defer wg.Done()
				fillRange(a, b)
			}(s0, s1)
		}
		fillRange(0, min(chunk, nTris))
		wg.Wait()
	} else {
		fillRange(0, nTris)
	}
	return dstOpaque
}
