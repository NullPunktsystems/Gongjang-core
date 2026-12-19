package thermal

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

func mergeRailLoads(specLoads, optLoads map[string]float64) map[string]float64 {
	out := make(map[string]float64, len(specLoads)+len(optLoads))
	for k, v := range specLoads {
		out[k] = v
	}
	for k, v := range optLoads {
		out[k] = v
	}
	return out
}

func resolveSourceSpecs(spec *GridSpec, railLoads map[string]float64) []resolvedSource {
	specs := make([]resolvedSource, len(spec.HeatSources))
	for i, c := range spec.HeatSources {
		rjb := c.ThermalRjbCW
		if rjb <= 0 {
			rjb = estimateRjbCW(c.Footprint, c.WidthMM, c.HeightMM)
		}
		tjMax := c.MaxJunctionC
		if tjMax <= 0 {
			tjMax = defaultMaxJunctionC
		}
		specs[i] = resolvedSource{
			src:          c,
			powerW:       c.PowerW,
			rjbCW:        rjb,
			maxJunctionC: tjMax,
		}
	}

	for _, tn := range spec.ThermalNodes {
		railI := railLoads[tn.RailName]
		dynW := railI * railI * tn.RdsOnOhm
		tnIDUpper := strings.ToUpper(strings.TrimSpace(tn.ID))

		matchedIdx := -1
		for i := range specs {
			refUpper := strings.ToUpper(strings.TrimSpace(specs[i].src.ID))
			if refUpper == "" {
				continue
			}
			if tnIDUpper == refUpper || strings.HasPrefix(tnIDUpper, refUpper+"_") {
				matchedIdx = i
				break
			}
		}

		if matchedIdx >= 0 {
			applyThermalNode(&specs[matchedIdx], tn.QuiescentW, dynW, tn.ThermalRJaCW, tn.MaxJunctionC)
			continue
		}

		if tn.RailName == "" {
			continue
		}
		var railMembers []int
		for i := range specs {
			if strings.EqualFold(specs[i].src.RailName, tn.RailName) {
				railMembers = append(railMembers, i)
			}
		}
		if len(railMembers) == 0 {
			continue
		}
		shareQ := tn.QuiescentW / float64(len(railMembers))
		shareDyn := dynW / float64(len(railMembers))
		for _, idx := range railMembers {
			applyThermalNode(&specs[idx], shareQ, shareDyn, tn.ThermalRJaCW, tn.MaxJunctionC)
		}
	}

	return specs
}

func applyThermalNode(rc *resolvedSource, quiescentW, dynW, rjaCW, maxJunctionC float64) {
	baseW := math.Max(rc.powerW, quiescentW)
	rc.powerW = baseW + dynW
	if rc.src.ThermalRjbCW <= 0 && rjaCW > 0 {
		rc.rjbCW = math.Max(2.0, 0.45*rjaCW)
	}
	if rc.src.MaxJunctionC <= 0 && maxJunctionC > 0 {
		rc.maxJunctionC = maxJunctionC
	}
}

func estimateRjbCW(footprint string, widthMM, heightMM float64) float64 {
	fp := strings.ToUpper(footprint)
	switch {
	case strings.Contains(fp, "HSOF"), strings.Contains(fp, "TO263"), strings.Contains(fp, "D2PAK"), strings.Contains(fp, "TDSON"):
		return 6.0
	case strings.Contains(fp, "QFN"), strings.Contains(fp, "DFN"), strings.Contains(fp, "BGA"):
		return 10.0
	case strings.Contains(fp, "LQFP"), strings.Contains(fp, "QFP"), strings.Contains(fp, "SOIC"):
		return 18.0
	case strings.Contains(fp, "IND"), strings.Contains(fp, "CONN"):
		return 8.0
	default:
		area := widthMM * heightMM
		if area >= 64 {
			return 12.0
		}
		return 24.0
	}
}

func sourceAABB(c HeatSource) (xMin, xMax, yMin, yMax float64) {
	w := c.WidthMM
	h := c.HeightMM
	if c.RotationDeg != 0 {
		rad := c.RotationDeg * math.Pi / 180.0
		cosA := math.Abs(math.Cos(rad))
		sinA := math.Abs(math.Sin(rad))
		w, h = w*cosA+h*sinA, w*sinA+h*cosA
	}
	return c.XMM - 0.5*w, c.XMM + 0.5*w, c.YMM - 0.5*h, c.YMM + 0.5*h
}

func injectRectPower(
	qW []float64,
	nx, ny int,
	originX, originY, dxMM, dyMM float64,
	c HeatSource,
	powerW float64,
) {
	xMin, xMax, yMin, yMax := sourceAABB(c)
	ix0 := max(int(math.Floor((xMin-originX)/dxMM)), 0)
	ix1 := min(int(math.Floor((xMax-originX)/dxMM)), nx-1)
	iy0 := max(int(math.Floor((yMin-originY)/dyMM)), 0)
	iy1 := min(int(math.Floor((yMax-originY)/dyMM)), ny-1)

	totalOverlap := 0.0
	for iy := iy0; iy <= iy1; iy++ {
		cy0 := originY + float64(iy)*dyMM
		cy1 := cy0 + dyMM
		oy := math.Min(yMax, cy1) - math.Max(yMin, cy0)
		if oy <= 0 {
			continue
		}
		for ix := ix0; ix <= ix1; ix++ {
			cx0 := originX + float64(ix)*dxMM
			cx1 := cx0 + dxMM
			ox := math.Min(xMax, cx1) - math.Max(xMin, cx0)
			if ox > 0 {
				totalOverlap += ox * oy
			}
		}
	}

	if totalOverlap <= 0 {
		ix := clampInt(int(math.Floor((c.XMM-originX)/dxMM)), 0, nx-1)
		iy := clampInt(int(math.Floor((c.YMM-originY)/dyMM)), 0, ny-1)
		qW[iy*nx+ix] += powerW
		return
	}

	invArea := powerW / totalOverlap
	for iy := iy0; iy <= iy1; iy++ {
		cy0 := originY + float64(iy)*dyMM
		cy1 := cy0 + dyMM
		oy := math.Min(yMax, cy1) - math.Max(yMin, cy0)
		if oy <= 0 {
			continue
		}
		row := iy * nx
		for ix := ix0; ix <= ix1; ix++ {
			cx0 := originX + float64(ix)*dxMM
			cx1 := cx0 + dxMM
			ox := math.Min(xMax, cx1) - math.Max(xMin, cx0)
			if ox > 0 {
				qW[row+ix] += (ox * oy) * invArea
			}
		}
	}
}

func injectTraceJoule20(
	qTrace20W []float64,
	spec *GridSpec,
	nx, ny int,
	originX, originY, dxMM, dyMM float64,
) {
	stepMM := math.Min(dxMM, dyMM)
	for _, tr := range spec.Traces {
		if tr.CurrentA <= 0 || tr.WidthMM <= 0 {
			continue
		}
		segLenMM := math.Hypot(tr.X2MM-tr.X1MM, tr.Y2MM-tr.Y1MM)
		if segLenMM <= 1e-6 {
			continue
		}
		cuThickMM := tr.ThicknessMM
		if cuThickMM <= 0 {
			if tr.CopperOz > 0 {
				cuThickMM = tr.CopperOz * copperMMPerOz
			} else {
				cuThickMM = layerCopperThicknessMM(tr.Layer, spec)
			}
		}
		if cuThickMM <= 0 {
			continue
		}
		rho20 := tr.Resistivity20OhmM
		if rho20 <= 0 {
			rho20 = copperRho20OhmM
		}
		areaM2 := (tr.WidthMM * 1e-3) * (cuThickMM * 1e-3)
		r20Ohm := rho20 * (segLenMM * 1e-3) / areaM2
		p20W := tr.CurrentA * tr.CurrentA * r20Ohm

		samples := max(int(math.Ceil(segLenMM/(0.45*stepMM))), 1)
		wPerSample := p20W / float64(samples)
		for s := range samples {
			t := (float64(s) + 0.5) / float64(samples)
			x := tr.X1MM + t*(tr.X2MM-tr.X1MM)
			y := tr.Y1MM + t*(tr.Y2MM-tr.Y1MM)
			ix := clampInt(int(math.Floor((x-originX)/dxMM)), 0, nx-1)
			iy := clampInt(int(math.Floor((y-originY)/dyMM)), 0, ny-1)
			qTrace20W[iy*nx+ix] += wPerSample
		}
	}
}

func markColdplateCells(
	clamped []bool,
	spec *GridSpec,
	nx, ny int,
	originX, originY, dxMM, dyMM float64,
) bool {
	anyClamped := false
	if spec.LengthMM >= spec.WidthMM {
		railCols := clampInt(int(math.Ceil(wedgeLockWidthMM/dxMM)), 1, max(nx/4, 1))
		for iy := range ny {
			row := iy * nx
			for c := range railCols {
				clamped[row+c] = true
				clamped[row+nx-1-c] = true
			}
			anyClamped = true
		}
	} else {
		railRows := clampInt(int(math.Ceil(wedgeLockWidthMM/dyMM)), 1, max(ny/4, 1))
		for r := range railRows {
			rowBot := r * nx
			rowTop := (ny - 1 - r) * nx
			for ix := range nx {
				clamped[rowBot+ix] = true
				clamped[rowTop+ix] = true
			}
			anyClamped = true
		}
	}

	for _, h := range spec.MountingClamps {
		rPad := math.Max(h.DiameterMM, 3.0)
		r2 := rPad * rPad
		ix0 := max(int(math.Floor((h.XMM-rPad-originX)/dxMM)), 0)
		ix1 := min(int(math.Floor((h.XMM+rPad-originX)/dxMM)), nx-1)
		iy0 := max(int(math.Floor((h.YMM-rPad-originY)/dyMM)), 0)
		iy1 := min(int(math.Floor((h.YMM+rPad-originY)/dyMM)), ny-1)
		for iy := iy0; iy <= iy1; iy++ {
			cy := originY + (float64(iy)+0.5)*dyMM
			dy := cy - h.YMM
			row := iy * nx
			for ix := ix0; ix <= ix1; ix++ {
				cx := originX + (float64(ix)+0.5)*dxMM
				dx := cx - h.XMM
				if dx*dx+dy*dy <= r2 {
					clamped[row+ix] = true
					anyClamped = true
				}
			}
		}
	}
	return anyClamped
}

func estimateEquilibriumTempC(
	totalPowerW, areaM2, ambC, hEff, eps float64,
	disableRad bool,
) float64 {
	if totalPowerW <= 0 || areaM2 <= 0 {
		return ambC
	}
	qFlux := totalPowerW / areaM2
	if disableRad || eps <= 0 {
		if hEff <= 0 {
			return ambC
		}
		return clamp(ambC+qFlux/(2.0*hEff), minTempBoundC, maxTempBoundC)
	}

	taK := ambC + kelvinOffset
	taK4 := taK * taK * taK * taK
	lo := ambC
	hi := math.Min(maxTempBoundC, ambC+qFlux/math.Max(2.0*hEff, 1.0)+50.0)
	for range 32 {
		mid := 0.5 * (lo + hi)
		tK := mid + kelvinOffset
		tK4 := tK * tK * tK * tK
		loss := 2.0*hEff*(mid-ambC) + 2.0*eps*stefanBoltzmann*(tK4-taK4)
		if loss < qFlux {
			lo = mid
		} else {
			hi = mid
		}
	}
	return 0.5 * (lo + hi)
}

type pdeSystem struct {
	nx, ny     int
	cells      []cellStencil
	hasClamped bool
	hasTrace   bool
	chassisC   float64
	ambientC   float64
	gConv      float64
	gChassis   float64
	radCoeff   float64
	maxIter    int
	tolC       float64
}

func (s *pdeSystem) solveSteady(t []float64) (int, bool) {
	nMax := float64(max(s.nx, s.ny))
	omega := clamp(2.0/(1.0+math.Sin(math.Pi/nMax)), 1.4, 1.88)
	return s.runSOR(t, nil, nil, omega, s.maxIter, s.tolC)
}

func (s *pdeSystem) solveTransient(
	t []float64,
	rhoCp []float64,
	cellVolM3 float64,
	totalSec float64,
) ([]TransientPoint, int, bool) {
	n := s.nx * s.ny
	dt := totalSec / float64(transientSteps)
	invDtCap := make([]float64, n)
	for i := range n {
		invDtCap[i] = rhoCp[i] * cellVolM3 / dt
	}
	tPrev := make([]float64, n)
	curve := make([]TransientPoint, 0, transientSteps+1)
	curve = append(curve, summarizeFieldPoint(0, t))

	totalIters := 0
	allConverged := true
	stepMaxIter := max(s.maxIter/4, 80)

	for step := 1; step <= transientSteps; step++ {
		copy(tPrev, t)
		iters, ok := s.runSOR(t, invDtCap, tPrev, 1.45, stepMaxIter, s.tolC)
		totalIters += iters
		if !ok {
			allConverged = false
		}
		curve = append(curve, summarizeFieldPoint(float64(step)*dt, t))
	}
	return curve, totalIters, allConverged
}

func (s *pdeSystem) runSOR(
	t []float64,
	invDtCap []float64,
	tPrev []float64,
	omega float64,
	maxIter int,
	tolC float64,
) (int, bool) {
	nx, ny := s.nx, s.ny
	cells := s.cells
	hasClamped := s.hasClamped
	hasTrace := s.hasTrace
	chassisC := s.chassisC
	ambC := s.ambientC
	ambK := ambC + kelvinOffset
	ambK2 := ambK * ambK
	gConv := s.gConv
	gChassis := s.gChassis
	gBase := gConv + gChassis
	baseSinkRHS := gConv*ambC + gChassis*chassisC
	radCoeff := s.radCoeff
	isTransient := invDtCap != nil

	// Precompute reciprocal diagonal when diag is constant across iterations.
	var invDiag []float64
	if radCoeff == 0 {
		invDiag = make([]float64, nx*ny)
		for i := range cells {
			d := cells[i].gNeighbors + gBase
			if isTransient {
				d += invDtCap[i]
			}
			invDiag[i] = 1.0 / d
		}
	}

	// Fast path for steady-state, unclamped, trace-free radiation solves.
	if !isTransient && !hasClamped && !hasTrace && radCoeff > 0 && nx > 2 && ny > 2 {
		return s.runSORSteadyNoClampRad(t, omega, maxIter, tolC, gBase, baseSinkRHS, ambC, ambK, ambK2, radCoeff)
	}

	// Fast path for linear (no-radiation) steady-state/transient unclamped trace-free solves.
	if !hasClamped && !hasTrace && radCoeff == 0 && nx > 2 && ny > 2 {
		return s.runSORNoClampLinear(t, invDiag, invDtCap, tPrev, omega, maxIter, tolC, baseSinkRHS, isTransient)
	}

	for iter := 1; iter <= maxIter; iter++ {
		maxDiff := 0.0

		for parity := range 2 {
			for iy := range ny {
				row := iy * nx
				ixStart := (iy + parity) & 1
				for ix := ixStart; ix < nx; ix += 2 {
					idx := row + ix
					c := &cells[idx]
					if hasClamped && c.clamped {
						t[idx] = chassisC
						continue
					}

					tc := t[idx]
					rhs := c.qCompW + baseSinkRHS

					if c.gW > 0 {
						rhs += c.gW * t[idx-1]
					}
					if c.gE > 0 {
						rhs += c.gE * t[idx+1]
					}
					if c.gS > 0 {
						rhs += c.gS * t[idx-nx]
					}
					if c.gN > 0 {
						rhs += c.gN * t[idx+nx]
					}

					if hasTrace && c.qTrace20W > 0 {
						factor := 1.0 + copperAlphaC*(tc-20.0)
						if factor < 0.2 {
							factor = 0.2
						} else if factor > 4.0 {
							factor = 4.0
						}
						rhs += c.qTrace20W * factor
					}

					var target float64
					if radCoeff > 0 {
						diag := c.gNeighbors + gBase
						tk := tc + kelvinOffset
						if tk < 50.0 {
							tk = 50.0
						} else if tk > 2000.0 {
							tk = 2000.0
						}
						gRad := radCoeff * (tk*tk + ambK2) * (tk + ambK)
						diag += gRad
						rhs += gRad * ambC
						if isTransient {
							cTerm := invDtCap[idx]
							diag += cTerm
							rhs += cTerm * tPrev[idx]
						}
						target = rhs / diag
					} else {
						if isTransient {
							rhs += invDtCap[idx] * tPrev[idx]
						}
						target = rhs * invDiag[idx]
					}

					tNew := tc + omega*(target-tc)
					if tNew < minTempBoundC {
						tNew = minTempBoundC
					} else if tNew > maxTempBoundC {
						tNew = maxTempBoundC
					}
					diff := tNew - tc
					if diff < 0 {
						diff = -diff
					}
					if diff > maxDiff {
						maxDiff = diff
					}
					t[idx] = tNew
				}
			}
		}

		if !isTransient && !hasClamped && iter%16 == 0 {
			dcShift := s.applyDCBalanceShift(t)
			if dcShift < 0 {
				dcShift = -dcShift
			}
			if dcShift > maxDiff {
				maxDiff = dcShift
			}
		}

		if maxDiff < tolC {
			return iter, true
		}
	}
	return maxIter, false
}

func (s *pdeSystem) applyDCBalanceShift(t []float64) float64 {
	ambC := s.ambientC
	ambK := ambC + kelvinOffset
	ambK4 := ambK * ambK * ambK * ambK
	gConv := s.gConv
	radCoeff := s.radCoeff
	hasTrace := s.hasTrace
	cells := s.cells

	netPower := 0.0
	dLossDT := 0.0
	if !hasTrace && radCoeff > 0 {
		for i, tc := range t {
			tk := clamp(tc+kelvinOffset, 50.0, 2000.0)
			tk3 := tk * tk * tk
			netPower += cells[i].qCompW - (gConv*(tc-ambC) + radCoeff*(tk3*tk-ambK4))
			dLossDT += gConv + 4.0*radCoeff*tk3
		}
	} else {
		for i, tc := range t {
			c := &cells[i]
			pIn := c.qCompW
			if hasTrace && c.qTrace20W > 0 {
				factor := clamp(1.0+copperAlphaC*(tc-20.0), 0.2, 4.0)
				pIn += c.qTrace20W * factor
			}
			pOut := gConv * (tc - ambC)
			dOut := gConv
			if radCoeff > 0 {
				tk := clamp(tc+kelvinOffset, 50.0, 2000.0)
				tk3 := tk * tk * tk
				pOut += radCoeff * (tk3*tk - ambK4)
				dOut += 4.0 * radCoeff * tk3
			}
			netPower += pIn - pOut
			dLossDT += dOut
		}
	}
	if dLossDT <= 0 {
		return 0
	}
	shift := clamp(netPower/dLossDT, -25.0, 25.0)
	if math.Abs(shift) < 1e-9 {
		return 0
	}
	for i, tc := range t {
		t[i] = clamp(tc+shift, minTempBoundC, maxTempBoundC)
	}
	return shift
}

func summarizeFieldPoint(timeSec float64, t []float64) TransientPoint {
	minC := math.Inf(1)
	maxC := math.Inf(-1)
	sum := 0.0
	for _, v := range t {
		if v < minC {
			minC = v
		}
		if v > maxC {
			maxC = v
		}
		sum += v
	}
	return TransientPoint{
		TimeSec: timeSec,
		MinC:    minC,
		MeanC:   sum / float64(len(t)),
		MaxC:    maxC,
	}
}

func evaluateSources(field *ThermalField, specs []resolvedSource) []SourceThermalResult {
	results := make([]SourceThermalResult, 0, len(specs))
	dx := field.stepX()
	dy := field.stepY()

	for _, rc := range specs {
		boardC := sampleFootprintTemp(field, rc.src, dx, dy)
		tjC := boardC + rc.powerW*rc.rjbCW
		marginC := rc.maxJunctionC - tjC

		status := "NOMINAL"
		switch {
		case marginC < 0:
			status = "OVER_TEMP"
		case marginC < cautionMarginC:
			status = "CAUTION"
		}

		results = append(results, SourceThermalResult{
			ID:            rc.src.ID,
			PartNumber:    rc.src.PartNumber,
			PowerW:        rc.powerW,
			BoardTempC:    boardC,
			JunctionTempC: tjC,
			MaxJunctionC:  rc.maxJunctionC,
			MarginC:       marginC,
			Status:        status,
		})
	}
	return results
}

func sampleFootprintTemp(field *ThermalField, c HeatSource, dx, dy float64) float64 {
	xMin, xMax, yMin, yMax := sourceAABB(c)
	ix0 := max(int(math.Floor((xMin-field.OriginXMM)/dx)), 0)
	ix1 := min(int(math.Floor((xMax-field.OriginXMM)/dx)), field.NX-1)
	iy0 := max(int(math.Floor((yMin-field.OriginYMM)/dy)), 0)
	iy1 := min(int(math.Floor((yMax-field.OriginYMM)/dy)), field.NY-1)

	sumW := 0.0
	sumT := 0.0
	for iy := iy0; iy <= iy1; iy++ {
		cy0 := field.OriginYMM + float64(iy)*dy
		oy := math.Min(yMax, cy0+dy) - math.Max(yMin, cy0)
		if oy <= 0 {
			continue
		}
		row := iy * field.NX
		for ix := ix0; ix <= ix1; ix++ {
			cx0 := field.OriginXMM + float64(ix)*dx
			ox := math.Min(xMax, cx0+dx) - math.Max(xMin, cx0)
			if ox > 0 {
				w := ox * oy
				sumW += w
				sumT += w * field.GridC[row+ix]
			}
		}
	}
	if sumW > 0 {
		return sumT / sumW
	}
	if t, ok := field.ProbeTempC(c.XMM, c.YMM); ok {
		return t
	}
	return field.MeanC
}

func buildRecommendations(field *ThermalField, cfg SolveOptions) []string {
	recs := []string{}
	var overTemp, caution []SourceThermalResult
	for _, c := range field.Sources {
		switch c.Status {
		case "OVER_TEMP":
			overTemp = append(overTemp, c)
		case "CAUTION":
			caution = append(caution, c)
		}
	}
	sort.Slice(overTemp, func(i, j int) bool { return overTemp[i].MarginC < overTemp[j].MarginC })
	sort.Slice(caution, func(i, j int) bool { return caution[i].MarginC < caution[j].MarginC })

	for _, c := range overTemp {
		recs = append(recs, fmt.Sprintf(
			"CRITICAL %s (%s): Tj=%.1f C exceeds TjMax=%.1f C by %.1f C — add thermal vias/spreader, increase conductive thickness, or switch to forced air / coldplate",
			c.ID, c.PartNumber, c.JunctionTempC, c.MaxJunctionC, -c.MarginC,
		))
	}
	for _, c := range caution {
		recs = append(recs, fmt.Sprintf(
			"CAUTION %s (%s): Tj=%.1f C leaves only %.1f C margin to TjMax=%.1f C — expand local heat spreader or add airflow",
			c.ID, c.PartNumber, c.JunctionTempC, c.MarginC, c.MaxJunctionC,
		))
	}
	if field.TraceJouleW > 0.5 {
		recs = append(recs, fmt.Sprintf(
			"TRACE JOULE LOSS: %.2f W dissipated in conductors — widen high-current bus/traces or increase conductor thickness",
			field.TraceJouleW,
		))
	}
	if cfg.Cooling == CoolingHighAltitude && field.MaxC > 75.0 {
		recs = append(recs, fmt.Sprintf(
			"HIGH-ALTITUDE DERATING (%.1f km, h=%.2f W/m^2K): convection severely reduced — consider conduction coldplate clamping or high-emissivity coating",
			cfg.AltitudeKM, field.ConvectionHWM2K,
		))
	}
	if len(recs) == 0 {
		recs = append(recs, fmt.Sprintf(
			"NOMINAL: peak %.1f C (mean %.1f C, k_eff=%.1f W/mK) with healthy margins across all %d heat sources",
			field.MaxC, field.MeanC, field.EffectiveKWMK, len(field.Sources),
		))
	}
	return recs
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

//syubil:no_nan
func clamp(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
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

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
