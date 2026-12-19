package hardware

import (
	"fmt"
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func checkSurfacePlumeImpingement(
	ws SurfaceEnvelope,
	engLabel string,
	xExit, y0, z0, diam, r0, tanHalf, plumeLen, exitTempK, serviceK, meltK float64,
	matLabel string,
) (ExhaustPlumeHazard, bool) {
	strips := plumeSurfaceStrips(ws)
	if len(strips) == 0 {
		return ExhaustPlumeHazard{}, false
	}

	bestTemp := 0.0
	var bestPt math3d.Vec3
	bestRCone, bestR := 0.0, 0.0

	const nSpan, nChord = 12, 6
	for _, st := range strips {
		xMin := math.Min(st.le0.X, st.le1.X)
		xMax := math.Max(st.le0.X+st.c0, st.le1.X+st.c1)
		if xMax <= xExit+0.05 || xMin >= xExit+plumeLen {
			continue
		}
		for si := 0; si <= nSpan; si++ {
			uS := float64(si) / float64(nSpan)
			leX := st.le0.X + uS*(st.le1.X-st.le0.X)
			leY := st.le0.Y + uS*(st.le1.Y-st.le0.Y)
			leZ := st.le0.Z + uS*(st.le1.Z-st.le0.Z)
			chord := st.c0 + uS*(st.c1-st.c0)
			ht := st.ht0 + uS*(st.ht1-st.ht0)
			for ci := 0; ci <= nChord; ci++ {
				px := leX + (float64(ci)/float64(nChord))*chord
				dx := px - xExit
				if dx < 0.05 || dx > plumeLen {
					continue
				}
				rCone := r0 + dx*tanHalf
				for _, sign := range [3]float64{0, -1, 1} {
					py := leY + sign*ht*st.ny
					pz := leZ + sign*ht*st.nz
					r := math.Hypot(py-y0, pz-z0)
					if r > rCone {
						continue
					}
					temp := plumeTempAt(exitTempK, diam, r0, tanHalf, dx, r)
					if temp > bestTemp {
						bestTemp = temp
						bestPt = math3d.Vec3{X: px, Y: py, Z: pz}
						bestRCone, bestR = rCone, r
					}
				}
			}
		}
	}

	if bestTemp <= serviceK {
		return ExhaustPlumeHazard{}, false
	}

	targetID := strings.TrimSpace(ws.ID)
	if targetID == "" {
		targetID = "wing"
	}
	targetKind := strings.TrimSpace(ws.Role)
	if targetKind == "" {
		targetKind = "wing"
	}
	melts := bestTemp >= meltK || bestTemp > 1.35*serviceK
	clearCm := math.Max(10.0, (bestRCone-bestR+0.15)*100.0)
	return ExhaustPlumeHazard{
		EngineID: engLabel, Kind: "airframe_wing", TargetID: targetID, TargetKind: targetKind,
		ImpingementX: bestPt.X, ImpingementCAD: bestPt,
		PlumeTempK: bestTemp, MaterialLimitK: serviceK, MaterialMeltK: meltK, MeltsMetal: melts,
		FixHint: fmt.Sprintf(
			"Exhaust heatbeam from %s hits %s (%s) at X=%.2f m with %.0f K (> %.0f K %s limit); offset %s or engine laterally/vertically by %.0f cm or move nozzle aft of X=%.2f m",
			engLabel, targetID, targetKind, bestPt.X, bestTemp, serviceK, matLabel, targetID, clearCm, bestPt.X+0.15,
		),
	}, true
}

func checkBodyPlumeImpingement(
	b BodyEnvelope,
	engLabel string,
	engCenter math3d.Vec3,
	xExit, y0, z0, diam, r0, tanHalf, plumeLen, exitTempK, serviceK, meltK float64,
	matLabel string,
) (ExhaustPlumeHazard, bool) {
	if len(b.Sections) < 2 {
		return ExhaustPlumeHazard{}, false
	}
	fMinX := b.OriginCAD.X + b.Sections[0].StationX
	fMaxX := b.OriginCAD.X + b.Sections[len(b.Sections)-1].StationX
	if fMaxX < fMinX {
		fMinX, fMaxX = fMaxX, fMinX
	}

	if pointInsideBody(b, engCenter, -0.05) && (b.OpenAft || fMaxX-xExit <= 1.5) {
		return ExhaustPlumeHazard{}, false
	}

	xStart := math.Max(fMinX, xExit+0.15)
	xEnd := math.Min(fMaxX, xExit+plumeLen)
	if xEnd <= xStart {
		return ExhaustPlumeHazard{}, false
	}

	nSteps := int(math.Ceil((xEnd - xStart) / 0.15))
	if nSteps < 8 {
		nSteps = 8
	}

	bestTemp := 0.0
	var bestPt math3d.Vec3
	bestRCone, bestR := 0.0, 0.0

	for i := 0; i <= nSteps; i++ {
		x := xStart + (xEnd-xStart)*float64(i)/float64(nSteps)
		ev := evalBodyAt(b, x)
		if !ev.valid || (ev.halfW <= 1e-4 && ev.halfH <= 1e-4) {
			continue
		}
		dx := x - xExit
		rCone := r0 + dx*tanHalf

		dy, dz := y0-ev.originY, z0-ev.centerZ
		ry, rz := math.Max(ev.halfW, 1e-4), math.Max(ev.halfH, 1e-4)
		norm := math.Hypot(dy/ry, dz/rz)
		var r, hitY, hitZ float64
		if norm <= 1.0 {
			r, hitY, hitZ = 0, y0, z0
		} else {
			r = math.Hypot(dy, dz) * (1.0 - 1.0/norm)
			hitY = ev.originY + dy/norm
			hitZ = ev.centerZ + dz/norm
		}
		if r > rCone {
			continue
		}
		temp := plumeTempAt(exitTempK, diam, r0, tanHalf, dx, r)
		if temp > bestTemp {
			bestTemp = temp
			bestPt = math3d.Vec3{X: x, Y: hitY, Z: hitZ}
			bestRCone, bestR = rCone, r
		}
	}

	if bestTemp <= serviceK {
		return ExhaustPlumeHazard{}, false
	}

	targetID := strings.TrimSpace(b.ID)
	if targetID == "" {
		targetID = "body"
	}
	targetKind := strings.TrimSpace(b.Role)
	if targetKind == "" {
		targetKind = "body"
	}
	melts := bestTemp >= meltK || bestTemp > 1.35*serviceK
	clearCm := math.Max(10.0, (bestRCone-bestR+0.15)*100.0)
	return ExhaustPlumeHazard{
		EngineID: engLabel, Kind: "airframe_body", TargetID: targetID, TargetKind: targetKind,
		ImpingementX: bestPt.X, ImpingementCAD: bestPt,
		PlumeTempK: bestTemp, MaterialLimitK: serviceK, MaterialMeltK: meltK, MeltsMetal: melts,
		FixHint: fmt.Sprintf(
			"Exhaust heatbeam from %s impinges on %s (%s) at X=%.2f m with %.0f K (> %.0f K %s limit); offset engine/nozzle by %.0f cm or extend tailpipe aft of X=%.2f m",
			engLabel, targetID, targetKind, bestPt.X, bestTemp, serviceK, matLabel, clearCm, fMaxX,
		),
	}, true
}

func checkHardwarePlumeImpingement(
	other HardwareItem,
	targetID string,
	otherBB math3d.BBox3,
	engLabel string,
	xExit, y0, z0, diam, r0, tanHalf, plumeLen, exitTempK float64,
) (ExhaustPlumeHazard, bool) {
	if otherBB.Max.X <= xExit+0.05 || otherBB.Min.X >= xExit+plumeLen {
		return ExhaustPlumeHazard{}, false
	}
	xStart := math.Max(otherBB.Min.X, xExit+0.05)
	xEnd := math.Min(otherBB.Max.X, xExit+plumeLen)
	if xEnd < xStart {
		return ExhaustPlumeHazard{}, false
	}

	clampedY := clampFloat(y0, otherBB.Min.Y, otherBB.Max.Y)
	clampedZ := clampFloat(z0, otherBB.Min.Z, otherBB.Max.Z)
	r := math.Hypot(clampedY-y0, clampedZ-z0)

	rConeEnd := r0 + (xEnd-xExit)*tanHalf
	if r > rConeEnd {
		return ExhaustPlumeHazard{}, false
	}
	xEnter := xStart
	if r > r0+(xStart-xExit)*tanHalf && tanHalf > 1e-9 {
		xEnter = math.Min(xEnd, math.Max(xStart, xExit+(r-r0)/tanHalf))
	}

	const nSamples = 6
	bestTemp := 0.0
	bestX := xEnter
	bestRCone := r0 + (xEnter-xExit)*tanHalf
	for i := 0; i <= nSamples; i++ {
		x := xEnter
		if xEnd > xEnter {
			x = xEnter + (xEnd-xEnter)*float64(i)/float64(nSamples)
		}
		dx := x - xExit
		rc := r0 + dx*tanHalf
		if r > rc+1e-9 {
			continue
		}
		t := plumeTempAt(exitTempK, diam, r0, tanHalf, dx, r)
		if t > bestTemp {
			bestTemp = t
			bestX = x
			bestRCone = rc
		}
	}
	if bestTemp <= plumeHardwareTempLimK {
		return ExhaustPlumeHazard{}, false
	}
	melts := bestTemp >= plumeHardwareMeltTempK || bestTemp > 1.35*plumeHardwareTempLimK
	clearCm := math.Max(10.0, (bestRCone-r+0.15)*100.0)
	return ExhaustPlumeHazard{
		EngineID: engLabel, Kind: "hardware_item", TargetID: targetID, TargetKind: string(other.Category),
		ImpingementX: bestX, ImpingementCAD: math3d.Vec3{X: bestX, Y: clampedY, Z: clampedZ},
		PlumeTempK: bestTemp, MaterialLimitK: plumeHardwareTempLimK, MaterialMeltK: plumeHardwareMeltTempK, MeltsMetal: melts,
		FixHint: fmt.Sprintf(
			"Exhaust heatbeam from %s hits hardware %s at X=%.2f m with %.0f K (> %.0f K limit); move %s clear of plume by %.0f cm or forward of X=%.2f m",
			engLabel, targetID, bestX, bestTemp, plumeHardwareTempLimK, targetID, clearCm, xExit,
		),
	}, true
}

func instanceLabel(id string, idx, count int) string {
	if count <= 1 {
		return id
	}
	if idx == 0 {
		return id + "_R"
	}
	return id + "_L"
}

func buildFuelPipeRoute(fromID, toID string, p0, p3 math3d.Vec3, pipeODmm, maxFlowLMin float64) FuelPipeRoute {
	dx := p3.X - p0.X
	p1 := math3d.Vec3{X: p0.X + 0.25*dx, Y: p0.Y, Z: p0.Z}
	p2 := math3d.Vec3{X: p0.X + 0.75*dx, Y: p3.Y, Z: p3.Z}
	wps := []math3d.Vec3{p0, p1, p2, p3}

	var length float64
	for i := 0; i < len(wps)-1; i++ {
		length += wps[i].Dist(wps[i+1])
	}
	return FuelPipeRoute{
		FromID: fromID, ToID: toID, Waypoints: wps,
		LengthM: sanitizeNonNeg(length), PipeODmm: pipeODmm, MaxFlowLMin: maxFlowLMin,
	}
}

func milE5008BRecovery(mach float64) float64 {
	if mach <= 1.0 {
		return 1.0
	}
	if mach <= 5.0 {
		return clampFloat(1.0-0.075*math.Pow(mach-1.0, 1.35), 0.15, 1.0)
	}
	return clampFloat(800.0/(math.Pow(mach, 4)+935.0), 0.05, 1.0)
}

func isElectricEngine(it HardwareItem) bool {
	id := strings.ToLower(it.CatalogID + " " + it.ID)
	if strings.Contains(id, "emrax") || strings.Contains(id, "electric") {
		return true
	}
	name := strings.ToLower(it.Name)
	return strings.Contains(name, "electric motor") || strings.Contains(name, "brushless") || strings.Contains(name, "evtol")
}

func isJetEngine(it HardwareItem) bool {
	if isElectricEngine(it) {
		return false
	}
	if e, ok := Lookup(it.CatalogID); ok {
		if e.NozzleStyle == NozzleTurboprop || e.NozzleStyle == NozzlePistonProp {
			return false
		}
	}
	s := strings.ToLower(it.CatalogID + " " + it.ID + " " + it.Name)
	if strings.Contains(s, "piston") || strings.Contains(s, "turboprop") || strings.Contains(s, "rotax") || strings.Contains(s, "pt6") {
		return false
	}
	return true
}

func isExhaustItem(it HardwareItem) bool {
	s := strings.ToLower(it.CatalogID + " " + it.ID + " " + it.Name)
	return strings.Contains(s, "nozzle") || strings.Contains(s, "exhaust") || strings.Contains(s, "tailpipe") || strings.Contains(s, "shroud")
}

func intakeDuctSpecs(it HardwareItem) (captureAreaM2, bendDeg, lengthM float64) {
	if isFinite(it.CaptureAreaM2) && it.CaptureAreaM2 > 0 {
		captureAreaM2 = it.CaptureAreaM2
	}
	if isFinite(it.DuctBendDeg) && it.DuctBendDeg > 0 {
		bendDeg = it.DuctBendDeg
	}
	lengthM = sanitizeNonNeg(it.LengthM)

	if e, ok := Lookup(it.CatalogID); ok {
		if captureAreaM2 <= 0 && e.CaptureAreaM2 > 0 {
			captureAreaM2 = e.CaptureAreaM2
		}
		if bendDeg <= 0 && e.DuctBendDeg > 0 {
			bendDeg = e.DuctBendDeg
		}
		if e.DuctLengthM > 0 {
			lengthM = e.DuctLengthM
		}
		if e.CaptureAreaM2 == 0 && e.DuctBendDeg == 0 {
			if captureAreaM2 <= 0 && e.WidthM > 0 && e.HeightM > 0 {
				captureAreaM2 = 0.75 * e.WidthM * e.HeightM
			}
			if bendDeg == 0 {
				switch strings.ToLower(e.ID) {
				case "dsi_s_duct":
					bendDeg = 22.0
				case "caret_inlet":
					bendDeg = 16.0
				case "pitot_inlet":
					bendDeg = 6.0
				default:
					bendDeg = 12.0
				}
			}
		}
	}
	if captureAreaM2 <= 0 {
		w, h := sanitizeNonNeg(it.WidthM), sanitizeNonNeg(it.HeightM)
		if w > 0 && h > 0 {
			captureAreaM2 = 0.75 * w * h
		} else {
			captureAreaM2 = 0.30
		}
	}
	if lengthM <= 0 {
		lengthM = 2.0
	}
	return captureAreaM2, bendDeg, lengthM
}

func requiredEngineCaptureArea(eng HardwareItem) float64 {
	if e, ok := Lookup(eng.CatalogID); ok && e.MassFlowKgS > 0 {
		return clampFloat(e.MassFlowKgS/inletMassFluxKgSM2, 0.05, 4.0)
	}
	if thrust := sanitizeNonNeg(eng.ThrustSLkN); thrust > 0 {
		return clampFloat(0.0028*thrust, 0.05, 4.0)
	}
	return 0.25
}

func nearestItem(target math3d.Vec3, items []HardwareItem) HardwareItem {
	best := items[0]
	bestDist := target.Dist(best.PositionCAD)
	for _, cand := range items[1:] {
		if d := target.Dist(cand.PositionCAD); d < bestDist {
			bestDist = d
			best = cand
		}
	}
	return best
}

func resolveFuelPipeODmm(manifoldODmm, totalThrustKN float64) float64 {
	if isFinite(manifoldODmm) && manifoldODmm > 0 {
		return manifoldODmm
	}
	switch {
	case totalThrustKN > 300.0:
		return 50.0
	case totalThrustKN < 25.0:
		return 25.0
	default:
		return 38.0
	}
}

func fuelPipeMaxFlowLMin(pipeODmm float64) float64 {
	idM := (0.88 * pipeODmm) / 1000.0
	areaM2 := math.Pi * 0.25 * idM * idM
	return areaM2 * fuelLineFlowVelMS * 1000.0 * 60.0
}

//syubil:no_nan
func clampFloat(v, lo, hi float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
