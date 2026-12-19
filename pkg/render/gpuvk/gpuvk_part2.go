package gpuvk

import (
	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/colormap"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
	"image/color"
	"math"
	"runtime"
	"strings"
	"sync"
)

func appendPrimaryVerts(
	dstOpaque []gpuVertex,
	dstTranslucent []gpuVertex,
	m *scene.MeshBuffer,
	aero *scene.AeroOverlay,
	selectedComp uint32,
	failingComps map[uint32]bool,
	liv *livery.LiverySpec,
	compNames map[uint32]string,
	opts swrast.Options,
	isGhost bool,
	sc *scene.Scene,
	focusOn bool,
	viewMode ViewportShadingMode, normScratch *smoothNormalsScratch,
) ([]gpuVertex, []gpuVertex) {
	nTris := m.TriangleCount()
	if nTris == 0 {
		return dstOpaque, dstTranslucent
	}

	valSpan := float32(1.0)
	if aero != nil && aero.MaxVal > aero.MinVal {
		valSpan = aero.MaxVal - aero.MinVal
	}

	type posKey [3]int32
	quantPos := func(x, y, z float32) posKey {
		return posKey{
			int32(math.Round(float64(x) * 1000.0)),
			int32(math.Round(float64(y) * 1000.0)),
			int32(math.Round(float64(z) * 1000.0)),
		}
	}

	nVerts := len(m.Positions) / 3
	var smoothVertScalar map[posKey]float32
	if !isGhost && opts.Shading == swrast.ShadingColormap && aero != nil && aero.PerPanel && len(aero.Values) > 0 {
		sums := make(map[posKey]float64, nTris)
		cnts := make(map[posKey]int32, nTris)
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

	usePrecomputedN := len(m.SmoothNormals) == nTris*3
	var smoothN [][3][3]float32
	if !usePrecomputedN {
		smoothN = computeAutoSplitSmoothNormalsScratch(m, defaultCreaseAngleDeg, normScratch)
	}
	cadMode := isCADViewportMode(viewMode)
	usePBR := !isGhost && opts.Shading == swrast.ShadingMatte

	// Fast parallel direct-write path for opaque CAD solid meshes (zero append overhead).
	if usePBR && cadMode && !isGhost && !focusOn {
		hasCanopy := false
		for _, name := range compNames {
			if isCanopyComponent(name) {
				hasCanopy = true
				break
			}
		}
		if !hasCanopy {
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

			fillRange := func(t0, t1 int) {
				var lastCID uint32
				var lastCR, lastCG, lastCB, lastRC float32
				var lastSel, lastFail bool
				hasLast := false
				for t := t0; t < t1; t++ {
					t3 := t * 3
					vi0 := indices[t3]
					vi1 := indices[t3+1]
					vi2 := indices[t3+2]
					if int(vi0) >= nVerts || int(vi1) >= nVerts || int(vi2) >= nVerts {
						continue
					}
					var compID, panelID uint32
					if t < len(compIDs) {
						compID = compIDs[t]
					}
					if t < len(panelIDs) {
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
					}
					cr, cg, cb := lastCR, lastCG, lastCB
					vMet, vRough, vSp, vScl := float32(0.0), float32(0.50), lastRC, float32(0.0)
					rimR, rimG, rimB, rimStr := float32(42.0/255.0), float32(46.0/255.0), float32(54.0/255.0), float32(0.0)
					if lastSel {
						rimR, rimG, rimB, rimStr = 249.0/255.0, 115.0/255.0, 22.0/255.0, 1.05
					}
					if lastFail {
						rimR, rimG, rimB, rimStr = 220.0/255.0, 38.0/255.0, 38.0/255.0, 0.92
					}
					if panelID != 0 {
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
					pid := pick.EncodePickID(compID, panelID)

					p0b, p1b, p2b := vi0*3, vi1*3, vi2*3
					var n0, n1, n2 [3]float32
					if usePrecomputedN {
						n0, n1, n2 = smoothNormals[t3], smoothNormals[t3+1], smoothNormals[t3+2]
					} else {
						n0, n1, n2 = smoothN[t][0], smoothN[t][1], smoothN[t][2]
					}
					outSlice[t3] = gpuVertex{
						px: positions[p0b], py: positions[p0b+1], pz: positions[p0b+2],
						nx: n0[0], ny: n0[1], nz: n0[2],
						r: cr, g: cg, b: cb, a: 1.0,
						met: vMet, rough: vRough, sp: vSp, scl: vScl,
						rr: rimR, rg: rimG, rb: rimB, rStr: rimStr,
						pickID: pid,
					}
					outSlice[t3+1] = gpuVertex{
						px: positions[p1b], py: positions[p1b+1], pz: positions[p1b+2],
						nx: n1[0], ny: n1[1], nz: n1[2],
						r: cr, g: cg, b: cb, a: 1.0,
						met: vMet, rough: vRough, sp: vSp, scl: vScl,
						rr: rimR, rg: rimG, rb: rimB, rStr: rimStr,
						pickID: pid,
					}
					outSlice[t3+2] = gpuVertex{
						px: positions[p2b], py: positions[p2b+1], pz: positions[p2b+2],
						nx: n2[0], ny: n2[1], nz: n2[2],
						r: cr, g: cg, b: cb, a: 1.0,
						met: vMet, rough: vRough, sp: vSp, scl: vScl,
						rr: rimR, rg: rimG, rb: rimB, rStr: rimStr,
						pickID: pid,
					}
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
			return dstOpaque, dstTranslucent
		}
	}

	// Pre-grow destination vertex buffer once to avoid repeated multi-MB doubling reallocations.
	if isGhost || opts.Shading == swrast.ShadingXRay {
		if need := len(dstTranslucent) + nTris*3; cap(dstTranslucent) < need {
			grown := make([]gpuVertex, len(dstTranslucent), need)
			copy(grown, dstTranslucent)
			dstTranslucent = grown
		}
	} else if !focusOn {
		if need := len(dstOpaque) + nTris*3; cap(dstOpaque) < need {
			grown := make([]gpuVertex, len(dstOpaque), need)
			copy(grown, dstOpaque)
			dstOpaque = grown
		}
	}

	// Cache per-component style metadata once per unique compID instead of recomputing
	// string normalization and palette lookups on every triangle/vertex.
	type compRenderStyle struct {
		name          string
		isSelected    bool
		isFailing     bool
		dimNonFocused bool
		isCanopyGlass bool
		roleClass     float32
		cadR          float32
		cadG          float32
		cadB          float32
	}
	compStyles := make(map[uint32]compRenderStyle, max(len(compNames), 8))
	var lastCompID uint32
	var lastStyle compRenderStyle
	hasLastComp := false
	lookupCompStyle := func(compID uint32) compRenderStyle {
		if hasLastComp && compID == lastCompID {
			return lastStyle
		}
		if st, ok := compStyles[compID]; ok {
			lastCompID = compID
			lastStyle = st
			hasLastComp = true
			return st
		}
		var name string
		if !isGhost && compNames != nil {
			name = compNames[compID]
		}
		isSel := !isGhost && (sc.IsComponentSelected(compID) || (selectedComp != 0 && compID == selectedComp))
		isFail := !isGhost && len(failingComps) > 0 && failingComps[compID]
		dimNF := !isGhost && focusOn && !isFocusedComp(sc, compID)
		isCanopy := usePBR && !dimNF && isCanopyComponent(name)
		rc := decalRoleClass(name)
		var cr, cg, cb float32
		if usePBR && cadMode && !isCanopy {
			cr, cg, cb = cadSolidPartColor(compID, name)
		}
		st := compRenderStyle{
			name:          name,
			isSelected:    isSel,
			isFailing:     isFail,
			dimNonFocused: dimNF,
			isCanopyGlass: isCanopy,
			roleClass:     rc,
			cadR:          cr,
			cadG:          cg,
			cadB:          cb,
		}
		compStyles[compID] = st
		lastCompID = compID
		lastStyle = st
		hasLastComp = true
		return st
	}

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

		var n0x, n0y, n0z, n1x, n1y, n1z, n2x, n2y, n2z float32
		if usePrecomputedN {
			base := t * 3
			n0x, n0y, n0z = m.SmoothNormals[base][0], m.SmoothNormals[base][1], m.SmoothNormals[base][2]
			n1x, n1y, n1z = m.SmoothNormals[base+1][0], m.SmoothNormals[base+1][1], m.SmoothNormals[base+1][2]
			n2x, n2y, n2z = m.SmoothNormals[base+2][0], m.SmoothNormals[base+2][1], m.SmoothNormals[base+2][2]
		} else {
			n0x, n0y, n0z = smoothN[t][0][0], smoothN[t][0][1], smoothN[t][0][2]
			n1x, n1y, n1z = smoothN[t][1][0], smoothN[t][1][1], smoothN[t][1][2]
			n2x, n2y, n2z = smoothN[t][2][0], smoothN[t][2][1], smoothN[t][2][2]
		}

		var compID, panelID uint32
		if t < len(m.ComponentID) {
			compID = m.ComponentID[t]
		}
		if t < len(m.PanelID) {
			panelID = m.PanelID[t]
		}
		var pid uint32
		if !isGhost {
			pid = pick.EncodePickID(compID, panelID)
		}

		rBase, gBase, bBase := float32(188.0/255.0), float32(198.0/255.0), float32(212.0/255.0)
		alpha := float32(1.0)
		rimR, rimG, rimB, rimStr := float32(42.0/255.0), float32(46.0/255.0), float32(54.0/255.0), float32(1.0)
		met, rough, sp := float32(-1.0), float32(0.42), float32(1.0)

		var s0, s1, s2 float32
		if isGhost {
			rBase, gBase, bBase = 168.0/255.0, 85.0/255.0, 247.0/255.0
			rimR, rimG, rimB, rimStr = 56.0/255.0, 189.0/255.0, 248.0/255.0, 0.90
			alpha = 0.28
		} else if opts.Shading == swrast.ShadingColormap && aero != nil && len(aero.Values) > 0 {
			if aero.PerPanel && smoothVertScalar != nil {
				s0 = (smoothVertScalar[quantPos(p0x, p0y, p0z)] - aero.MinVal) / valSpan
				s1 = (smoothVertScalar[quantPos(p1x, p1y, p1z)] - aero.MinVal) / valSpan
				s2 = (smoothVertScalar[quantPos(p2x, p2y, p2z)] - aero.MinVal) / valSpan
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
		} else if opts.Shading == swrast.ShadingXRay {
			rBase, gBase, bBase = 168.0/255.0, 178.0/255.0, 192.0/255.0
			rimR, rimG, rimB, rimStr = 195.0/255.0, 212.0/255.0, 232.0/255.0, 0.85
			alpha = 0.22
		}

		cst := lookupCompStyle(compID)
		isSelected := cst.isSelected
		isFailing := cst.isFailing
		dimNonFocused := cst.dimNonFocused
		if (usePBR || opts.Shading == swrast.ShadingColormap) && !isSelected && !isFailing {
			rimStr = 0.0
		}
		if dimNonFocused {
			alpha = sc.FocusDimAlpha
			rimStr = 0.0
		} else if isSelected {
			// Crisp theme accent orange Fresnel silhouette rim (#F97316)
			// while keeping interior material detail cleanly visible.
			rimR, rimG, rimB, rimStr = 249.0/255.0, 115.0/255.0, 22.0/255.0, 1.05
		}
		if isFailing && !dimNonFocused {
			// Unmistakable crimson warning rim (#DC2626) for detached or unbuildable parts
			rimR, rimG, rimB, rimStr = 220.0/255.0, 38.0/255.0, 38.0/255.0, 0.92
		}
		compName := cst.name
		isCanopyGlass := cst.isCanopyGlass
		isCockpitInterior := usePBR && !isCanopyGlass && (panelID&scene.PanelFlagCockpitInterior) != 0
		isHingeGroove := usePBR && !isCanopyGlass && (panelID&scene.PanelFlagHingeGroove) != 0
		isControlSurf := usePBR && !isCanopyGlass && (panelID&scene.PanelFlagControlSurface) != 0
		subCode := (panelID & scene.PanelSubSurfaceMask) >> scene.PanelSubSurfaceShift
		subSel := isControlSurf && (panelID&scene.PanelFlagSubSelected) != 0
		if subSel && !dimNonFocused && !isFailing {
			// Signal Orange (#E86F3A) rim for the actively selected sub-surface.
			rimR, rimG, rimB, rimStr = 232.0/255.0, 111.0/255.0, 58.0/255.0, 0.85
		}
		coarseTri := usePBR && !cadMode && !isCanopyGlass && liv != nil && len(liv.Decals) > 0 && isCoarseTriangle(p0x, p0y, p0z, p1x, p1y, p1z, p2x, p2y, p2z)

		verts := [3]struct {
			px, py, pz float32
			nx, ny, nz float32
			sc         float32
		}{
			{p0x, p0y, p0z, n0x, n0y, n0z, s0},
			{p1x, p1y, p1z, n1x, n1y, n1z, s1},
			{p2x, p2y, p2z, n2x, n2y, n2z, s2},
		}

		toTranslucent := isGhost || opts.Shading == swrast.ShadingXRay || dimNonFocused || isCanopyGlass
		roleClass := cst.roleClass
		for _, v := range verts {
			cr, cg, cb := rBase, gBase, bBase
			vAlpha := alpha
			vMet, vRough := met, rough
			vSp := sp
			vScl := v.sc
			if isCanopyGlass {
				if cadMode {
					// Crisp translucent tinted CAD cyan-blue glass with clean rim readability.
					cr, cg, cb = 112.0/255.0, 178.0/255.0, 224.0/255.0
					vAlpha = 0.42
				} else {
					// Smooth optical Fresnel gold-ITO canopy glass: routed to translucent pass,
					// bypassing Case 2 PBR so zero panel seams, zero rivets, and zero decals appear.
					cr, cg, cb = 190.0/255.0, 150.0/255.0, 88.0/255.0
					vAlpha = 0.30
				}
				vMet, vRough = -1.0, 0.04
				vSp = 1.90
				vScl = 0.0
			} else if usePBR {
				if isCockpitInterior {
					// Matte anti-glare cockpit tub charcoal (explicit PanelFlagCockpitInterior only).
					cr, cg, cb = 52.0/255.0, 58.0/255.0, 68.0/255.0
					vMet, vRough = 0.08, 0.80
					vSp = 4.0
				} else if isHingeGroove && cadMode {
					// Recessed hinge cutouts and slots form crisp dark lines in CAD mode (#262B33).
					cr, cg, cb = 38.0/255.0, 43.0/255.0, 51.0/255.0
					vMet, vRough = 0.0, 0.78
					vSp = roleClass
				} else if cadMode {
					cr, cg, cb = cst.cadR, cst.cadG, cst.cadB
					vMet, vRough = 0.0, 0.50
					vSp = roleClass
				} else {
					posV := math3d.Vec3{X: float64(v.px), Y: float64(v.py), Z: float64(v.pz)}
					nrmV := math3d.Vec3{X: float64(v.nx), Y: float64(v.ny), Z: float64(v.nz)}
					cr, cg, cb, vMet, vRough = sampleCrispSurfaceMaterial(
						liv,
						compName,
						posV,
						nrmV,
						m.BBox,
						coarseTri,
					)
					vSp = roleClass
				}
				if isControlSurf && !isHingeGroove {
					vScl = 1.0
					if cadMode {
						if tr, tg, tb, ok := subSurfaceCADTone(subCode); ok {
							cr = cr*0.40 + tr*0.60
							cg = cg*0.40 + tg*0.60
							cb = cb*0.40 + tb*0.60
						} else {
							cr *= 0.78
							cg *= 0.80
							cb *= 0.84
						}
					} else if tr, tg, tb, ok := subSurfaceCADTone(subCode); ok {
						// Studio PBR: subtle 12% material tint so liveries stay authentic.
						cr = cr*0.88 + tr*0.12
						cg = cg*0.88 + tg*0.12
						cb = cb*0.88 + tb*0.12
					}
					if subSel {
						// Signal Orange (#E86F3A) 62% highlight for edited sub-surface.
						const selR, selG, selB = float32(232.0 / 255.0), float32(111.0 / 255.0), float32(58.0 / 255.0)
						cr = cr*0.38 + selR*0.62
						cg = cg*0.38 + selG*0.62
						cb = cb*0.38 + selB*0.62
					}
				}
			}
			if isSelected && !dimNonFocused {
				// Keep interior material readable; only apply a whisper of warm highlight
				// so the amber-gold silhouette rim carries the selection cue.
				cr = min32(1.0, cr*1.03)
				cg = min32(1.0, cg*1.02)
			}
			if isFailing && !dimNonFocused {
				// Strong 72% crimson buildability warning tint (#DC2626)
				const failR, failG, failB = float32(220.0 / 255.0), float32(38.0 / 255.0), float32(38.0 / 255.0)
				cr = cr*0.28 + failR*0.72
				cg = cg*0.28 + failG*0.72
				cb = cb*0.28 + failB*0.72
			}
			gv := gpuVertex{
				px: v.px, py: v.py, pz: v.pz,
				nx: v.nx, ny: v.ny, nz: v.nz,
				r: cr, g: cg, b: cb, a: vAlpha,
				met: vMet, rough: vRough, sp: vSp, scl: vScl,
				rr: rimR, rg: rimG, rb: rimB, rStr: rimStr,
				pickID: pid,
			}
			if toTranslucent {
				dstTranslucent = append(dstTranslucent, gv)
			} else {
				dstOpaque = append(dstOpaque, gv)
			}
		}
	}
	return dstOpaque, dstTranslucent
}

// subSurfaceCADTone returns the domain-agnostic industrial CAD tint for a
// PanelSubSurfaceMask variant code (1..4). Code 0 uses darkened parent contrast.
func subSurfaceCADTone(subCode uint32) (r, g, b float32, ok bool) {
	switch subCode {
	case 1:
		return 214.0 / 255.0, 152.0 / 255.0, 68.0 / 255.0, true // warm amber-ochre (#D69844)
	case 2:
		return 62.0 / 255.0, 155.0 / 255.0, 176.0 / 255.0, true // steel-teal (#3E9BB0)
	case 3:
		return 200.0 / 255.0, 109.0 / 255.0, 74.0 / 255.0, true // muted terracotta (#C86D4A)
	case 4:
		return 138.0 / 255.0, 162.0 / 255.0, 184.0 / 255.0, true // cool pewter-slate (#8AA2B8)
	default:
		return 0, 0, 0, false
	}
}

func isLiveryControlSurfaceRole(role string) bool {
	r := strings.ToLower(role)
	return strings.Contains(r, "control_surface") || strings.Contains(r, "flap") ||
		strings.Contains(r, "aileron") || strings.Contains(r, "elevator") ||
		strings.Contains(r, "elevon") || strings.Contains(r, "rudder") ||
		strings.Contains(r, "canard") || strings.Contains(r, "slat") ||
		strings.Contains(r, "speedbrake") || strings.Contains(r, "spoiler") ||
		strings.Contains(r, "bay") || strings.Contains(r, "door")
}

func appendMovingPartVerts(
	dst []gpuVertex,
	mp scene.MovingPartMesh,
	sc *scene.Scene,
	liv *livery.LiverySpec,
	aircraftBBox math3d.BBox3,
	opts swrast.Options,
	forceOpaque bool,
	focusAlphaOverride float32, normScratch *smoothNormalsScratch,
) []gpuVertex {
	m := mp.Mesh
	if m == nil || m.TriangleCount() == 0 {
		return dst
	}
	rStyle, gStyle, bStyle, alpha, specBoost, rimR, rimG, rimB, rimStr := movingPartStyle(mp.Role, mp.Color, mp.Deflected)
	if opts.Shading == swrast.ShadingMatte {
		if strings.EqualFold(mp.Role, "hw_cockpit") && mp.Color.A == 0 {
			// Realistic matte tactical charcoal-slate for ACES II ejection seat & cockpit console
			// when viewed through translucent canopy glass (keep X-Ray green for ShadingXRay).
			rStyle, gStyle, bStyle = 62, 68, 76
			specBoost = 0.75
			rimStr = 0.0
		} else if mp.Color.A > 0 && !mp.Deflected && !strings.EqualFold(mp.Role, "hw_clash") {
			// Preserve authentic per-submesh PBR albedo from Blender embedded assets without X-Ray neon rims.
			rStyle, gStyle, bStyle = float32(mp.Color.R), float32(mp.Color.G), float32(mp.Color.B)
			if mp.Color.A == 255 {
				alpha = 1.0
			} else {
				alpha = float32(mp.Color.A) / 255.0
			}
			if rimStr > 0.20 {
				rimStr = 0.0
			}
		}
	}
	if focusAlphaOverride > 0 && focusAlphaOverride < 0.99 {
		alpha = focusAlphaOverride
		rimStr = 0.0
	} else if forceOpaque {
		alpha = 1.0
	} else if opts.Shading == swrast.ShadingXRay && !strings.EqualFold(mp.Role, "hw_exhaust_plume") {
		if alpha > 0.22 {
			alpha = 0.22
		}
	}
	if rimStr <= 0 && !(focusAlphaOverride > 0 && focusAlphaOverride < 0.99) {
		rimR, rimG, rimB, rimStr = 42, 46, 54, 1.0
	}
	useLiveryMat := !forceOpaque && !(focusAlphaOverride > 0 && focusAlphaOverride < 0.99) && liv != nil && mp.Color.A == 0 && opts.Shading == swrast.ShadingMatte && isLiveryControlSurfaceRole(mp.Role)

	nTris := m.TriangleCount()
	nVerts := len(m.Positions) / 3
	if need := len(dst) + nTris*3; cap(dst) < need {
		newCap := cap(dst) * 2
		if newCap < need {
			newCap = need
		}
		grown := make([]gpuVertex, len(dst), newCap)
		copy(grown, dst)
		dst = grown
	}
	usePrecomputedN := len(m.SmoothNormals) == nTris*3
	var smoothN [][3][3]float32
	if !usePrecomputedN {
		smoothN = computeAutoSplitSmoothNormalsScratch(m, defaultCreaseAngleDeg, normScratch)
	}
	roleSpec := float32(0)
	if useLiveryMat {
		roleSpec = decalRoleClass(mp.Role)
	}
	baseR, baseG, baseB := rStyle/255.0, gStyle/255.0, bStyle/255.0
	baseRimR, baseRimG, baseRimB := rimR/255.0, rimG/255.0, rimB/255.0
	dimFocused := focusAlphaOverride > 0 && focusAlphaOverride < 0.99
	var lastCompID uint32
	var lastCompSel bool
	hasLastComp := false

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

		var n0x, n0y, n0z, n1x, n1y, n1z, n2x, n2y, n2z float32
		if usePrecomputedN {
			base := t * 3
			n0x, n0y, n0z = m.SmoothNormals[base][0], m.SmoothNormals[base][1], m.SmoothNormals[base][2]
			n1x, n1y, n1z = m.SmoothNormals[base+1][0], m.SmoothNormals[base+1][1], m.SmoothNormals[base+1][2]
			n2x, n2y, n2z = m.SmoothNormals[base+2][0], m.SmoothNormals[base+2][1], m.SmoothNormals[base+2][2]
		} else {
			n0x, n0y, n0z = smoothN[t][0][0], smoothN[t][0][1], smoothN[t][0][2]
			n1x, n1y, n1z = smoothN[t][1][0], smoothN[t][1][1], smoothN[t][1][2]
			n2x, n2y, n2z = smoothN[t][2][0], smoothN[t][2][1], smoothN[t][2][2]
		}

		var compID, panelID uint32
		if t < len(m.ComponentID) {
			compID = m.ComponentID[t]
		}
		if t < len(m.PanelID) {
			panelID = m.PanelID[t]
		}
		rB, gB, bB := baseR, baseG, baseB
		rr, rg, rb, rs := baseRimR, baseRimG, baseRimB, rimStr
		metVal, roughVal := float32(-1.0), float32(0.42)
		vSpec := specBoost
		if useLiveryMat {
			fnx := n0x + n1x + n2x
			fny := n0y + n1y + n2y
			fnz := n0z + n1z + n2z
			if fl := float32(math.Sqrt(float64(fnx*fnx + fny*fny + fnz*fnz))); fl > 1e-6 {
				fnx, fny, fnz = fnx/fl, fny/fl, fnz/fl
			} else {
				fnx, fny, fnz = 0, 0, 1
			}
			cx := (p0x + p1x + p2x) * (1.0 / 3.0)
			cy := (p0y + p1y + p2y) * (1.0 / 3.0)
			cz := (p0z + p1z + p2z) * (1.0 / 3.0)
			sr, sg, sb, mVal, rVal := sampleCrispSurfaceMaterial(
				liv,
				mp.Role,
				math3d.Vec3{X: float64(cx), Y: float64(cy), Z: float64(cz)},
				math3d.Vec3{X: float64(fnx), Y: float64(fny), Z: float64(fnz)},
				aircraftBBox,
				isCoarseTriangle(p0x, p0y, p0z, p1x, p1y, p1z, p2x, p2y, p2z),
			)
			// Slightly darker tone (-6%) so hinged control surfaces read distinctly against the wing
			rB = sr * 0.94
			gB = sg * 0.94
			bB = sb * 0.94
			metVal = mVal
			roughVal = rVal
			vSpec = roleSpec
			if !mp.Deflected {
				rs = 0.0
			}
		}
		if dimFocused {
			rs = 0.0
		} else {
			var isSel bool
			if hasLastComp && compID == lastCompID {
				isSel = lastCompSel
			} else {
				isSel = sc.IsComponentSelected(compID)
				lastCompID = compID
				lastCompSel = isSel
				hasLastComp = true
			}
			if isSel {
				rr, rg, rb, rs = 249.0/255.0, 115.0/255.0, 22.0/255.0, 1.05
			}
		}
		var pid uint32
		if compID != 0 || panelID != 0 {
			pid = pick.EncodePickID(compID, panelID)
		}

		dst = append(dst,
			gpuVertex{p0x, p0y, p0z, n0x, n0y, n0z, rB, gB, bB, alpha, metVal, roughVal, vSpec, 0, rr, rg, rb, rs, pid},
			gpuVertex{p1x, p1y, p1z, n1x, n1y, n1z, rB, gB, bB, alpha, metVal, roughVal, vSpec, 0, rr, rg, rb, rs, pid},
			gpuVertex{p2x, p2y, p2z, n2x, n2y, n2z, rB, gB, bB, alpha, metVal, roughVal, vSpec, 0, rr, rg, rb, rs, pid},
		)
	}
	return dst
}

func appendVortexSheetVerts(dst []gpuVertex, vs *scene.VortexSheet, lut *colormap.LUT) []gpuVertex {
	nQuads := len(vs.Quads) / 4
	for q := 0; q < nQuads; q++ {
		idx := [4]uint32{vs.Quads[q*4], vs.Quads[q*4+1], vs.Quads[q*4+2], vs.Quads[q*4+3]}
		col := color.RGBA{R: 56, G: 189, B: 248, A: 255}
		if int(idx[0]) < len(vs.Gamma) {
			col = lut.Sample(clamp01(0.5 + vs.Gamma[idx[0]]*0.25))
		}
		r, g, b := float32(col.R)/255.0, float32(col.G)/255.0, float32(col.B)/255.0
		for _, tri := range [2][3]int{{0, 1, 2}, {0, 2, 3}} {
			for _, k := range tri {
				vi := idx[k] * 3
				dst = append(dst, gpuVertex{
					px: vs.Positions[vi], py: vs.Positions[vi+1], pz: vs.Positions[vi+2],
					nx: 0, ny: 0, nz: 1,
					r: r, g: g, b: b, a: 0.35,
					met: -2.0,
				})
			}
		}
	}
	return dst
}

func machConeBasis(mc scene.MachCone, maxLen float32) (ax, ay, az, ux, uy, uz, vx, vy, vz, length, tanH float32, ok bool) {
	length = mc.Length
	if maxLen > 0 && length > maxLen {
		length = maxLen
	}
	if length <= 1e-4 || mc.HalfAngle <= 1e-4 || mc.HalfAngle >= math.Pi*0.49 {
		return
	}
	ax, ay, az = mc.Axis[0], mc.Axis[1], mc.Axis[2]
	aLen := float32(math.Sqrt(float64(ax*ax + ay*ay + az*az)))
	if aLen < 1e-6 {
		ax, ay, az = 1, 0, 0
	} else {
		ax, ay, az = ax/aLen, ay/aLen, az/aLen
	}
	rx, ry, rz := float32(0), float32(0), float32(1)
	if math.Abs(float64(az)) > 0.9 {
		rx, ry, rz = 0, 1, 0
	}
	ux = ry*az - rz*ay
	uy = rz*ax - rx*az
	uz = rx*ay - ry*ax
	uLen := float32(math.Sqrt(float64(ux*ux + uy*uy + uz*uz)))
	ux, uy, uz = ux/uLen, uy/uLen, uz/uLen
	vx = ay*uz - az*uy
	vy = az*ux - ax*uz
	vz = ax*uy - ay*ux
	tanH = float32(math.Tan(float64(mc.HalfAngle)))
	ok = true
	return
}

func appendMachConeVerts(dst []gpuVertex, mc scene.MachCone, maxLen float32) []gpuVertex {
	ax, ay, az, ux, uy, uz, vx, vy, vz, length, tanH, ok := machConeBasis(mc, maxLen)
	if !ok {
		return dst
	}
	const segs = 32
	baseR := length * tanH
	for i := 0; i < segs; i++ {
		th0 := 2.0 * math.Pi * float64(i) / float64(segs)
		th1 := 2.0 * math.Pi * float64(i+1) / float64(segs)
		c0, s0 := float32(math.Cos(th0)), float32(math.Sin(th0))
		c1, s1 := float32(math.Cos(th1)), float32(math.Sin(th1))
		p0x, p0y, p0z := mc.Apex[0], mc.Apex[1], mc.Apex[2]
		p1x := mc.Apex[0] + ax*length + baseR*(c0*ux+s0*vx)
		p1y := mc.Apex[1] + ay*length + baseR*(c0*uy+s0*vy)
		p1z := mc.Apex[2] + az*length + baseR*(c0*uz+s0*vz)
		p2x := mc.Apex[0] + ax*length + baseR*(c1*ux+s1*vx)
		p2y := mc.Apex[1] + ay*length + baseR*(c1*uy+s1*vy)
		p2z := mc.Apex[2] + az*length + baseR*(c1*uz+s1*vz)
		const r, g, b, a = float32(56.0 / 255.0), float32(189.0 / 255.0), float32(248.0 / 255.0), float32(0.11)
		dst = append(dst,
			gpuVertex{px: p0x, py: p0y, pz: p0z, nx: 0, ny: 0, nz: 1, r: r, g: g, b: b, a: a, met: -2.0},
			gpuVertex{px: p1x, py: p1y, pz: p1z, nx: 0, ny: 0, nz: 1, r: r, g: g, b: b, a: a, met: -2.0},
			gpuVertex{px: p2x, py: p2y, pz: p2z, nx: 0, ny: 0, nz: 1, r: r, g: g, b: b, a: a, met: -2.0},
		)
	}
	return dst
}

func appendMachConeLines(dst []lineVertex, mc scene.MachCone, maxLen float32) []lineVertex {
	ax, ay, az, ux, uy, uz, vx, vy, vz, length, tanH, ok := machConeBasis(mc, maxLen)
	if !ok {
		return dst
	}
	const r, g, b, a = float32(56.0 / 255.0), float32(189.0 / 255.0), float32(248.0 / 255.0), float32(0.50)
	baseR := length * tanH
	for i := 0; i < 8; i++ {
		th := 2.0 * math.Pi * float64(i) / 8.0
		c, s := float32(math.Cos(th)), float32(math.Sin(th))
		bx := mc.Apex[0] + ax*length + baseR*(c*ux+s*vx)
		by := mc.Apex[1] + ay*length + baseR*(c*uy+s*vy)
		bz := mc.Apex[2] + az*length + baseR*(c*uz+s*vz)
		dst = append(dst,
			lineVertex{mc.Apex[0], mc.Apex[1], mc.Apex[2], r, g, b, a, 0},
			lineVertex{bx, by, bz, r, g, b, a, 0},
		)
	}
	for _, frac := range [2]float32{0.55, 1.0} {
		l := length * frac
		rad := l * tanH
		const ringSegs = 32
		for i := 0; i < ringSegs; i++ {
			th0 := 2.0 * math.Pi * float64(i) / float64(ringSegs)
			th1 := 2.0 * math.Pi * float64(i+1) / float64(ringSegs)
			c0, s0 := float32(math.Cos(th0)), float32(math.Sin(th0))
			c1, s1 := float32(math.Cos(th1)), float32(math.Sin(th1))
			p0x := mc.Apex[0] + ax*l + rad*(c0*ux+s0*vx)
			p0y := mc.Apex[1] + ay*l + rad*(c0*uy+s0*vy)
			p0z := mc.Apex[2] + az*l + rad*(c0*uz+s0*vz)
			p1x := mc.Apex[0] + ax*l + rad*(c1*ux+s1*vx)
			p1y := mc.Apex[1] + ay*l + rad*(c1*uy+s1*vy)
			p1z := mc.Apex[2] + az*l + rad*(c1*uz+s1*vz)
			dst = append(dst,
				lineVertex{p0x, p0y, p0z, r, g, b, a, 0},
				lineVertex{p1x, p1y, p1z, r, g, b, a, 0},
			)
		}
	}
	return dst
}

func buildGroundGridLines(bb math3d.BBox3, dark bool) ([]lineVertex, [3]float32) {
	z := float32(bb.Min.Z - 0.15)
	cx := 0.5 * (bb.Min.X + bb.Max.X)
	cy := 0.5 * (bb.Min.Y + bb.Max.Y)
	span := math.Max(bb.Max.X-bb.Min.X, bb.Max.Y-bb.Min.Y)
	if span < 2.0 {
		span = 2.0
	}

	// Major (5 m) + minor (1 m) CAD grid lines for standard aerospace & empty studio
	// scenes; scale proportionally for huge spans to cap line count.
	minorStep := 1.0
	majorEvery := 5
	switch {
	case span > 250.0:
		minorStep = 5.0
	case span > 120.0:
		minorStep = 2.0
	}
	majorStep := minorStep * float64(majorEvery)

	// Keep at least a 40m half-extent (80m x 80m floor) so tilting near the
	// horizon renders a grounded CAD studio floor instead of a small oval.
	halfExt := math.Ceil(math.Max(40.0, span*0.55)/majorStep) * majorStep
	ixMin := int(math.Floor((cx - halfExt) / minorStep))
	ixMax := int(math.Ceil((cx + halfExt) / minorStep))
	iyMin := int(math.Floor((cy - halfExt) / minorStep))
	iyMax := int(math.Ceil((cy + halfExt) / minorStep))

	xMin := float32(float64(ixMin) * minorStep)
	xMax := float32(float64(ixMax) * minorStep)
	yMin := float32(float64(iyMin) * minorStep)
	yMax := float32(float64(iyMax) * minorStep)

	minorR, minorG, minorB, minorA := float32(110.0/255.0), float32(122.0/255.0), float32(138.0/255.0), float32(0.16)
	majorR, majorG, majorB, majorA := float32(136.0/255.0), float32(148.0/255.0), float32(166.0/255.0), float32(0.34)
	axisXR, axisXG, axisXB := float32(217.0/255.0), float32(83.0/255.0), float32(88.0/255.0)
	axisYR, axisYG, axisYB := float32(74.0/255.0), float32(143.0/255.0), float32(226.0/255.0)
	axisA := float32(0.62)
	if !dark {
		minorR, minorG, minorB, minorA = 92.0/255.0, 104.0/255.0, 118.0/255.0, 0.13
		majorR, majorG, majorB, majorA = 68.0/255.0, 80.0/255.0, 96.0/255.0, 0.28
		axisA = 0.52
	}
	fadeRadius := float32(halfExt * 1.05)

	lines := make([]lineVertex, 0, 2*((ixMax-ixMin+1)+(iyMax-iyMin+1)))
	for ix := ixMin; ix <= ixMax; ix++ {
		x := float32(float64(ix) * minorStep)
		r, g, b, a := minorR, minorG, minorB, minorA
		switch {
		case ix == 0:
			r, g, b, a = axisYR, axisYG, axisYB, axisA
		case ix%majorEvery == 0:
			r, g, b, a = majorR, majorG, majorB, majorA
		}
		lines = append(lines,
			lineVertex{x, yMin, z, r, g, b, a, fadeRadius},
			lineVertex{x, yMax, z, r, g, b, a, fadeRadius},
		)
	}
	for iy := iyMin; iy <= iyMax; iy++ {
		y := float32(float64(iy) * minorStep)
		r, g, b, a := minorR, minorG, minorB, minorA
		switch {
		case iy == 0:
			r, g, b, a = axisXR, axisXG, axisXB, axisA
		case iy%majorEvery == 0:
			r, g, b, a = majorR, majorG, majorB, majorA
		}
		lines = append(lines,
			lineVertex{xMin, y, z, r, g, b, a, fadeRadius},
			lineVertex{xMax, y, z, r, g, b, a, fadeRadius},
		)
	}
	return lines, [3]float32{float32(cx), float32(cy), z}
}

func appendGroundShadowQuad(dst []gpuVertex, bb math3d.BBox3, dark bool) []gpuVertex {
	z := float32(bb.Min.Z - 0.148)
	cx := float32(0.5 * (bb.Min.X + bb.Max.X))
	cy := float32(0.5 * (bb.Min.Y + bb.Max.Y))
	rx := float32(0.68 * (bb.Max.X - bb.Min.X))
	ry := float32(0.68 * (bb.Max.Y - bb.Min.Y))
	if rx < 1.2 {
		rx = 1.2
	}
	if ry < 1.2 {
		ry = 1.2
	}
	opacity := float32(0.36)
	if !dark {
		opacity = 0.26
	}
	v := func(x, y, u, w float32) gpuVertex {
		return gpuVertex{
			px: x, py: y, pz: z,
			nx: 0, ny: 0, nz: 1,
			r: u, g: w, b: 0, a: opacity,
			met: -3.0,
		}
	}
	p00 := v(cx-rx, cy-ry, -1, -1)
	p10 := v(cx+rx, cy-ry, 1, -1)
	p11 := v(cx+rx, cy+ry, 1, 1)
	p01 := v(cx-rx, cy+ry, -1, 1)
	return append(dst, p00, p10, p11, p00, p11, p01)
}

func appendStreamlineLines(dst []lineVertex, sl *scene.StreamlineSet, lut *colormap.LUT) []lineVertex {
	for li := 0; li < len(sl.Offsets)-1; li++ {
		start := int(sl.Offsets[li])
		end := int(sl.Offsets[li+1])
		for i := start; i < end-1; i++ {
			p0 := i * 3
			p1 := (i + 1) * 3
			col := color.RGBA{R: 56, G: 189, B: 248, A: 255}
			if i < len(sl.Scalars) {
				col = lut.Sample(clamp01(sl.Scalars[i]))
			}
			r, g, b := float32(col.R)/255.0, float32(col.G)/255.0, float32(col.B)/255.0
			dst = append(dst,
				lineVertex{sl.Points[p0], sl.Points[p0+1], sl.Points[p0+2], r, g, b, 0.95, 0},
				lineVertex{sl.Points[p1], sl.Points[p1+1], sl.Points[p1+2], r, g, b, 0.95, 0},
			)
		}
	}
	return dst
}
