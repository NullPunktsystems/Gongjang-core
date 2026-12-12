package thermal

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Solve builds the 2D finite-volume thermal model for spec and solves for the
// steady-state (or transient when opts.TransientSec > 0) temperature field.
func Solve(spec *GridSpec, opts SolveOptions) (*ThermalField, error) {
	start := time.Now()
	if spec == nil {
		return nil, ErrNilSpec
	}
	if err := spec.Validate(); err != nil {
		return nil, fmt.Errorf("validate grid spec: %w", err)
	}

	cfg, err := normalizeOptions(spec, opts)
	if err != nil {
		return nil, err
	}

	boardL := spec.LengthMM
	boardW := spec.WidthMM
	thickM := spec.ThicknessMM * 1e-3

	nx, ny, dxMM, dyMM := computeGridDims(boardL, boardW, cfg.GridStepMM)
	nCells := nx * ny
	originX := -0.5 * boardL
	originY := -0.5 * boardW
	dxM := dxMM * 1e-3
	dyM := dyMM * 1e-3
	cellAreaM2 := dxM * dyM

	kField, rhoCpField, meanK := buildMaterialField(
		spec,
		nx,
		ny,
		originX,
		originY,
		dxMM,
		dyMM,
	)

	cells := buildCellStencils(kField, nx, ny, thickM, dxM, dyM)
	railLoads := mergeRailLoads(spec.RailLoadsA, cfg.RailLoadsA)

	sourceSpecs := resolveSourceSpecs(spec, railLoads)
	qCompW := make([]float64, nCells)
	totalCompW := 0.0
	for i := range sourceSpecs {
		if sourceSpecs[i].powerW > 0 {
			injectRectPower(
				qCompW,
				nx,
				ny,
				originX,
				originY,
				dxMM,
				dyMM,
				sourceSpecs[i].src,
				sourceSpecs[i].powerW,
			)
			totalCompW += sourceSpecs[i].powerW
		}
	}

	var qTrace20W []float64
	if len(spec.Traces) > 0 {
		qTrace20W = make([]float64, nCells)
		injectTraceJoule20(
			qTrace20W,
			spec,
			nx,
			ny,
			originX,
			originY,
			dxMM,
			dyMM,
		)
	}

	var clamped []bool
	hasClamped := false
	if cfg.Cooling == CoolingColdplate {
		clamped = make([]bool, nCells)
		hasClamped = markColdplateCells(clamped, spec, nx, ny, originX, originY, dxMM, dyMM)
	}

	totalTrace20W := 0.0
	hasTrace := false
	for i := range cells {
		cells[i].qCompW = qCompW[i]
		if len(qTrace20W) > 0 {
			q := qTrace20W[i]
			cells[i].qTrace20W = q
			if q > 0 {
				totalTrace20W += q
				hasTrace = true
			}
		}
		if hasClamped {
			cells[i].clamped = clamped[i]
		}
	}

	hEff := effectiveConvectionH(cfg)
	gConv := 2.0 * hEff * cellAreaM2
	gChassis := 0.0
	if cfg.Cooling == CoolingColdplate {
		gConv = coldplateTopH * cellAreaM2
		gChassis = coldplateGapH * cellAreaM2
	}
	radCoeff := 0.0
	if !cfg.DisableRadiation && cfg.Emissivity > 0 {
		radCoeff = 2.0 * cfg.Emissivity * stefanBoltzmann * cellAreaM2
	}

	initT := cfg.AmbientC
	if cfg.TransientSec == 0 && !hasClamped {
		initT = estimateEquilibriumTempC(
			totalCompW+totalTrace20W,
			float64(nCells)*cellAreaM2,
			cfg.AmbientC,
			hEff,
			cfg.Emissivity,
			cfg.DisableRadiation,
		)
	}

	gridT := make([]float64, nCells)
	if hasClamped {
		for i := range gridT {
			if clamped[i] {
				gridT[i] = cfg.ChassisTempC
			} else {
				gridT[i] = initT
			}
		}
	} else {
		for i := range gridT {
			gridT[i] = initT
		}
	}

	solverCtx := &pdeSystem{
		nx:         nx,
		ny:         ny,
		cells:      cells,
		hasClamped: hasClamped,
		hasTrace:   hasTrace,
		chassisC:   cfg.ChassisTempC,
		ambientC:   cfg.AmbientC,
		gConv:      gConv,
		gChassis:   gChassis,
		radCoeff:   radCoeff,
		maxIter:    cfg.MaxIter,
		tolC:       cfg.TolC,
	}

	transientCurve := []TransientPoint{}
	var iters int
	var converged bool

	if cfg.TransientSec > 0 {
		transientCurve, iters, converged = solverCtx.solveTransient(
			gridT,
			rhoCpField,
			thickM*cellAreaM2,
			cfg.TransientSec,
		)
	} else {
		iters, converged = solverCtx.solveSteady(gridT)
	}

	minC := math.Inf(1)
	maxC := math.Inf(-1)
	sumC := 0.0
	hotIdx := 0
	traceJouleW := 0.0

	for idx, temp := range gridT {
		if !isFinite(temp) || temp < minTempBoundC || temp > maxTempBoundC {
			return nil, fmt.Errorf("%w: cell %d temperature %.4f C out of bounds", ErrNonFinite, idx, temp)
		}
		if temp < minC {
			minC = temp
		}
		if temp > maxC {
			maxC = temp
			hotIdx = idx
		}
		sumC += temp
		if hasTrace && qTrace20W[idx] > 0 {
			factor := clamp(1.0+copperAlphaC*(temp-20.0), 0.2, 4.0)
			traceJouleW += qTrace20W[idx] * factor
		}
	}

	meanC := sumC / float64(nCells)
	hotIX := hotIdx % nx
	hotIY := hotIdx / nx
	hotXMM := originX + (float64(hotIX)+0.5)*dxMM
	hotYMM := originY + (float64(hotIY)+0.5)*dyMM

	field := &ThermalField{
		NX:              nx,
		NY:              ny,
		OriginXMM:       originX,
		OriginYMM:       originY,
		StepMM:          0.5 * (dxMM + dyMM),
		StepXMM:         dxMM,
		StepYMM:         dyMM,
		GridC:           gridT,
		MinC:            minC,
		MaxC:            maxC,
		MeanC:           meanC,
		HotspotXMM:      hotXMM,
		HotspotYMM:      hotYMM,
		TotalPowerW:     totalCompW + traceJouleW,
		TraceJouleW:     traceJouleW,
		EffectiveKWMK:   meanK,
		ConvectionHWM2K: hEff,
		Iterations:      iters,
		Converged:       converged,
		SolveTimeMS:     float64(time.Since(start).Microseconds()) / 1000.0,
		Sources:         evaluateSources(fieldStub(nx, ny, originX, originY, dxMM, dyMM, gridT), sourceSpecs),
		Transient:       transientCurve,
		Recommendations: []string{},
	}
	field.Recommendations = buildRecommendations(field, cfg)
	return field, nil
}

func fieldStub(
	nx, ny int,
	originX, originY, dxMM, dyMM float64,
	gridT []float64,
) *ThermalField {
	return &ThermalField{
		NX:        nx,
		NY:        ny,
		OriginXMM: originX,
		OriginYMM: originY,
		StepMM:    0.5 * (dxMM + dyMM),
		StepXMM:   dxMM,
		StepYMM:   dyMM,
		GridC:     gridT,
	}
}

func normalizeOptions(spec *GridSpec, opts SolveOptions) (SolveOptions, error) {
	cfg := opts

	if !isFinite(cfg.AmbientC) || cfg.AmbientC < -100 || cfg.AmbientC > 200 {
		return SolveOptions{}, fmt.Errorf("%w: ambient_c %.4f out of [-100, 200]", ErrInvalidOption, cfg.AmbientC)
	}
	if !isFinite(cfg.ChassisTempC) || cfg.ChassisTempC < -100 || cfg.ChassisTempC > 200 {
		return SolveOptions{}, fmt.Errorf("%w: chassis_temp_c %.4f out of [-100, 200]", ErrInvalidOption, cfg.ChassisTempC)
	}
	if !isFinite(cfg.AirflowMPS) || cfg.AirflowMPS < 0 || cfg.AirflowMPS > 200 {
		return SolveOptions{}, fmt.Errorf("%w: airflow_mps %.4f out of [0, 200]", ErrInvalidOption, cfg.AirflowMPS)
	}
	if !isFinite(cfg.AltitudeKM) || cfg.AltitudeKM < 0 || cfg.AltitudeKM > 100 {
		return SolveOptions{}, fmt.Errorf("%w: altitude_km %.4f out of [0, 100]", ErrInvalidOption, cfg.AltitudeKM)
	}
	if !isFinite(cfg.Emissivity) || cfg.Emissivity < 0 || cfg.Emissivity > 1 {
		return SolveOptions{}, fmt.Errorf("%w: emissivity %.4f out of [0, 1]", ErrInvalidOption, cfg.Emissivity)
	}
	if !isFinite(cfg.GridStepMM) || cfg.GridStepMM < 0 || cfg.GridStepMM > 500 {
		return SolveOptions{}, fmt.Errorf("%w: grid_step_mm %.4f out of [0, 500]", ErrInvalidOption, cfg.GridStepMM)
	}
	if !isFinite(cfg.TolC) || cfg.TolC < 0 || cfg.TolC > 10 {
		return SolveOptions{}, fmt.Errorf("%w: tol_c %.6f out of [0, 10]", ErrInvalidOption, cfg.TolC)
	}
	if !isFinite(cfg.TransientSec) || cfg.TransientSec < 0 || cfg.TransientSec > maxTransientSec {
		return SolveOptions{}, fmt.Errorf("%w: transient_sec %.4f out of [0, %.0f]", ErrInvalidOption, cfg.TransientSec, maxTransientSec)
	}
	for rail, amps := range cfg.RailLoadsA {
		if !isFinite(amps) || amps < 0 || amps > 10000 {
			return SolveOptions{}, fmt.Errorf("%w: rail load %q current %.4f A invalid", ErrInvalidOption, rail, amps)
		}
	}

	if cfg.AmbientC == 0 {
		if spec.AmbientC != 0 {
			cfg.AmbientC = spec.AmbientC
		} else {
			cfg.AmbientC = defaultAmbientC
		}
	}
	if cfg.ChassisTempC == 0 && cfg.AmbientC != 0 {
		cfg.ChassisTempC = cfg.AmbientC
	}
	if cfg.Cooling == "" {
		cfg.Cooling = CoolingStillAir
	}
	switch cfg.Cooling {
	case CoolingStillAir, CoolingForcedAir, CoolingColdplate, CoolingHighAltitude:
	default:
		return SolveOptions{}, fmt.Errorf("%w: unknown cooling mode %q", ErrInvalidOption, cfg.Cooling)
	}
	if cfg.Cooling == CoolingForcedAir && cfg.AirflowMPS == 0 {
		cfg.AirflowMPS = defaultAirflowMPS
	}
	if cfg.Emissivity == 0 && !cfg.DisableRadiation {
		cfg.Emissivity = defaultEmissivity
	}
	if cfg.GridStepMM == 0 {
		cfg.GridStepMM = defaultGridStepMM
	}
	if cfg.MaxIter <= 0 {
		cfg.MaxIter = defaultMaxIter
	} else if cfg.MaxIter > maxIterCap {
		cfg.MaxIter = maxIterCap
	}
	if cfg.TolC == 0 {
		cfg.TolC = defaultTolC
	}
	return cfg, nil
}

func computeGridDims(lengthMM, widthMM, reqStepMM float64) (nx, ny int, dxMM, dyMM float64) {
	step := reqStepMM
	if step <= 0 {
		step = defaultGridStepMM
	}
	nx = int(math.Round(lengthMM / step))
	ny = int(math.Round(widthMM / step))
	if nx > maxGridDim || ny > maxGridDim {
		step = math.Max(lengthMM, widthMM) / float64(maxGridDim)
		nx = int(math.Round(lengthMM / step))
		ny = int(math.Round(widthMM / step))
	}
	if nx < minGridDim {
		nx = minGridDim
	}
	if ny < minGridDim {
		ny = minGridDim
	}
	if nx > maxGridDim {
		nx = maxGridDim
	}
	if ny > maxGridDim {
		ny = maxGridDim
	}
	return nx, ny, lengthMM / float64(nx), widthMM / float64(ny)
}

// isaDensityRatio returns the International Standard Atmosphere air density
// ratio rho(h)/rho(0) for altitudeKM in [0, 100].
func isaDensityRatio(altitudeKM float64) float64 {
	h := clamp(altitudeKM, 0, 80)
	switch {
	case h <= 11.0:
		t := 288.15 - 6.5*h
		return math.Pow(t/288.15, 4.25588)
	case h <= 20.0:
		return 0.297076 * math.Exp(-(h-11.0)/6.34162)
	case h <= 32.0:
		t := 216.65 + (h - 20.0)
		return 0.071865 * math.Pow(216.65/t, 35.1632)
	default:
		r := 0.0108 * math.Exp(-(h-32.0)/6.8)
		return math.Max(r, 1e-4)
	}
}

func effectiveConvectionH(cfg SolveOptions) float64 {
	switch cfg.Cooling {
	case CoolingForcedAir:
		return stillAirHWM2K + 10.45*math.Sqrt(cfg.AirflowMPS)
	case CoolingColdplate:
		return 0.5 * (coldplateTopH + coldplateGapH)
	case CoolingHighAltitude:
		baseH := stillAirHWM2K
		if cfg.AirflowMPS > 0 {
			baseH += 10.45 * math.Sqrt(cfg.AirflowMPS)
		}
		return baseH * math.Sqrt(isaDensityRatio(cfg.AltitudeKM))
	default:
		return stillAirHWM2K
	}
}

func buildMaterialField(
	spec *GridSpec,
	nx, ny int,
	originX, originY, dxMM, dyMM float64,
) (kField, rhoCpField []float64, meanK float64) {
	nCells := nx * ny
	boardThickMM := spec.ThicknessMM

	kSub := spec.SubstrateConductivityWMK
	if kSub <= 0 {
		kSub = kFR4WMK
	}
	rhoCpSub := spec.SubstrateVolumetricHeatCap
	if rhoCpSub <= 0 {
		rhoCpSub = rhoCpFR4
	}
	kCond := spec.ConductiveConductivityWMK
	if kCond <= 0 {
		kCond = kCopperWMK
	}
	rhoCpCond := spec.ConductiveVolumetricHeatCap
	if rhoCpCond <= 0 {
		rhoCpCond = rhoCpCopper
	}

	baseK := kSub
	baseRhoCp := rhoCpSub

	if len(spec.MaterialLayers) > 0 {
		kThickSum := 0.0
		rcThickSum := 0.0
		totalLayerThick := 0.0
		for _, ml := range spec.MaterialLayers {
			if ml.ThicknessMM <= 0 {
				continue
			}
			fill := ml.FillFraction
			if fill <= 0 {
				fill = 1.0
			}
			fill = clamp(fill, 0, 1)
			kL := ml.ConductivityWMK
			if kL <= 0 {
				kL = kSub
			}
			rcL := ml.VolumetricHeatCapJm3K
			if rcL <= 0 {
				rcL = rhoCpSub
			}
			effK := kL*fill + kSub*(1.0-fill)
			effRC := rcL*fill + rhoCpSub*(1.0-fill)
			kThickSum += effK * ml.ThicknessMM
			rcThickSum += effRC * ml.ThicknessMM
			totalLayerThick += ml.ThicknessMM
		}
		if totalLayerThick > 0 {
			if totalLayerThick < boardThickMM {
				rem := boardThickMM - totalLayerThick
				kThickSum += kSub * rem
				rcThickSum += rhoCpSub * rem
				totalLayerThick = boardThickMM
			}
			baseK = kThickSum / totalLayerThick
			baseRhoCp = rcThickSum / totalLayerThick
		}
	} else {
		layers := spec.Layers
		if layers < 1 {
			layers = 2
		}
		outerLayers := min(layers, 2)
		innerLayers := max(layers-2, 0)

		outerThickMM := spec.OuterCopperOz * copperMMPerOz
		innerThickMM := spec.InnerCopperOz * copperMMPerOz

		const (
			outerBaseFill = 0.35
			innerBaseFill = 0.60
		)
		baseCuMM := float64(outerLayers)*outerThickMM*outerBaseFill +
			float64(innerLayers)*innerThickMM*innerBaseFill
		if baseCuMM > 0.85*boardThickMM {
			baseCuMM = 0.85 * boardThickMM
		}
		fracCu := baseCuMM / boardThickMM
		baseK = kCond*fracCu + kSub*(1.0-fracCu)
		baseRhoCp = rhoCpCond*fracCu + rhoCpSub*(1.0-fracCu)
	}

	kField = make([]float64, nCells)
	rhoCpField = make([]float64, nCells)
	for i := range nCells {
		kField[i] = baseK
		rhoCpField[i] = baseRhoCp
	}

	// Add localized conductive regions (copper pours, aluminum spreaders).
	for _, z := range spec.ConductiveRegions {
		layerThickMM := z.ThicknessMM
		if layerThickMM <= 0 {
			layerThickMM = layerCopperThicknessMM(z.Layer, spec)
		}
		if layerThickMM <= 0 {
			continue
		}
		boost := z.FillBoost
		if boost <= 0 {
			boost = 0.50
		}
		kReg := z.ConductivityWMK
		if kReg <= 0 {
			kReg = kCond
		}
		deltaFrac := clamp((layerThickMM*boost)/boardThickMM, 0, 0.85)
		deltaK := (kReg - kSub) * deltaFrac
		deltaRC := (rhoCpCond - rhoCpSub) * deltaFrac

		xMin := z.XMM - 0.5*z.WidthMM
		xMax := z.XMM + 0.5*z.WidthMM
		yMin := z.YMM - 0.5*z.HeightMM
		yMax := z.YMM + 0.5*z.HeightMM

		ix0 := max(int(math.Floor((xMin-originX)/dxMM)), 0)
		ix1 := min(int(math.Floor((xMax-originX)/dxMM)), nx-1)
		iy0 := max(int(math.Floor((yMin-originY)/dyMM)), 0)
		iy1 := min(int(math.Floor((yMax-originY)/dyMM)), ny-1)

		for iy := iy0; iy <= iy1; iy++ {
			row := iy * nx
			for ix := ix0; ix <= ix1; ix++ {
				kField[row+ix] += deltaK
				rhoCpField[row+ix] += deltaRC
			}
		}
	}

	// Thermal via clusters locally enhance spreading and vertical coupling.
	cellAreaMM2 := dxMM * dyMM
	for _, v := range spec.ThermalVias {
		ix := int(math.Floor((v.XMM - originX) / dxMM))
		iy := int(math.Floor((v.YMM - originY) / dyMM))
		if ix < 0 || ix >= nx || iy < 0 || iy >= ny {
			continue
		}
		plating := v.PlatingMM
		if plating <= 0 {
			plating = 0.025
		}
		boost := v.BoostFactor
		if boost <= 0 {
			boost = 2.5
		}
		barrelAreaMM2 := math.Pi * v.DrillMM * plating
		deltaFrac := clamp((barrelAreaMM2/cellAreaMM2)*boost, 0, 0.5)
		kField[iy*nx+ix] += (kCond - kSub) * deltaFrac
		rhoCpField[iy*nx+ix] += (rhoCpCond - rhoCpSub) * deltaFrac
	}

	maxK := kCond*0.85 + kSub*0.15
	sumK := 0.0
	for i := range kField {
		if kField[i] > maxK {
			kField[i] = maxK
		}
		sumK += kField[i]
	}
	return kField, rhoCpField, sumK / float64(nCells)
}

func layerCopperThicknessMM(layer string, spec *GridSpec) float64 {
	upper := strings.ToUpper(strings.TrimSpace(layer))
	switch upper {
	case "", "F.CU", "B.CU", "TOP", "BOTTOM":
		return spec.OuterCopperOz * copperMMPerOz
	default:
		if spec.InnerCopperOz > 0 {
			return spec.InnerCopperOz * copperMMPerOz
		}
		return spec.OuterCopperOz * copperMMPerOz
	}
}

type cellStencil struct {
	gW, gE, gS, gN float64
	gNeighbors     float64
	qCompW         float64
	qTrace20W      float64
	clamped        bool
}

func buildCellStencils(
	kField []float64,
	nx, ny int,
	thickM, dxM, dyM float64,
) []cellStencil {
	cells := make([]cellStencil, nx*ny)
	coeffX := thickM * (dyM / dxM)
	coeffY := thickM * (dxM / dyM)

	if nx > 2 && ny > 2 {
		// Split interior [1..nx-2, 1..ny-2] to avoid per-cell boundary checks.
		for iy := 1; iy < ny-1; iy++ {
			row := iy * nx
			kRow := kField[row : row+nx]
			kS := kField[row-nx : row]
			kN := kField[row+nx : row+2*nx]
			cRow := cells[row : row+nx]
			for ix := 1; ix < nx-1; ix++ {
				kc := kRow[ix]
				kw := kRow[ix-1]
				ke := kRow[ix+1]
				ks := kS[ix]
				kn := kN[ix]
				gW := (2.0 * kc * kw / (kc + kw)) * coeffX
				gE := (2.0 * kc * ke / (kc + ke)) * coeffX
				gS := (2.0 * kc * ks / (kc + ks)) * coeffY
				gN := (2.0 * kc * kn / (kc + kn)) * coeffY
				cRow[ix] = cellStencil{
					gW:         gW,
					gE:         gE,
					gS:         gS,
					gN:         gN,
					gNeighbors: gW + gE + gS + gN,
				}
			}
		}

		setBoundaryCell := func(ix, iy int) {
			idx := iy*nx + ix
			kc := kField[idx]
			var c cellStencil
			if ix > 0 {
				kw := kField[idx-1]
				c.gW = (2.0 * kc * kw / (kc + kw)) * coeffX
			}
			if ix+1 < nx {
				ke := kField[idx+1]
				c.gE = (2.0 * kc * ke / (kc + ke)) * coeffX
			}
			if iy > 0 {
				ks := kField[idx-nx]
				c.gS = (2.0 * kc * ks / (kc + ks)) * coeffY
			}
			if iy+1 < ny {
				kn := kField[idx+nx]
				c.gN = (2.0 * kc * kn / (kc + kn)) * coeffY
			}
			c.gNeighbors = c.gW + c.gE + c.gS + c.gN
			cells[idx] = c
		}

		for ix := range nx {
			setBoundaryCell(ix, 0)
			setBoundaryCell(ix, ny-1)
		}
		for iy := 1; iy < ny-1; iy++ {
			setBoundaryCell(0, iy)
			setBoundaryCell(nx-1, iy)
		}
		return cells
	}

	for iy := range ny {
		row := iy * nx
		for ix := range nx {
			idx := row + ix
			kc := kField[idx]
			var c cellStencil
			if ix > 0 {
				kw := kField[idx-1]
				c.gW = (2.0 * kc * kw / (kc + kw)) * coeffX
			}
			if ix+1 < nx {
				ke := kField[idx+1]
				c.gE = (2.0 * kc * ke / (kc + ke)) * coeffX
			}
			if iy > 0 {
				ks := kField[idx-nx]
				c.gS = (2.0 * kc * ks / (kc + ks)) * coeffY
			}
			if iy+1 < ny {
				kn := kField[idx+nx]
				c.gN = (2.0 * kc * kn / (kc + kn)) * coeffY
			}
			c.gNeighbors = c.gW + c.gE + c.gS + c.gN
			cells[idx] = c
		}
	}
	return cells
}

type resolvedSource struct {
	src          HeatSource
	powerW       float64
	rjbCW        float64
	maxJunctionC float64
}
