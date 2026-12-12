package thermal_test

import (
	"errors"
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/thermal"
)

func makeBarePlate(lengthMM, widthMM, thickMM, outerOz, innerOz float64, layers int) *thermal.GridSpec {
	return &thermal.GridSpec{
		ID:            "TEST-PLATE",
		Name:          "Test Plate",
		LengthMM:      lengthMM,
		WidthMM:       widthMM,
		ThicknessMM:   thickMM,
		AmbientC:      25.0,
		Layers:        layers,
		OuterCopperOz: outerOz,
		InnerCopperOz: innerOz,
		RailLoadsA:    map[string]float64{},
	}
}

func makeSampleAvionicsSpec() *thermal.GridSpec {
	spec := makeBarePlate(90, 65, 1.6, 2.0, 1.0, 4)
	spec.ID = "AVIONICS-CTRL-01"
	spec.HeatSources = []thermal.HeatSource{
		{ID: "U1", PartNumber: "MCU-H7", Footprint: "LQFP-144", RailName: "3V3_MCU", XMM: 0, YMM: 2, WidthMM: 14, HeightMM: 14, PowerW: 1.8, ThermalRjbCW: 14, MaxJunctionC: 125},
		{ID: "U2", PartNumber: "BUCK-28V", Footprint: "VQFN-20", RailName: "5V_BEC", XMM: -24, YMM: -12, WidthMM: 6, HeightMM: 6, PowerW: 2.6, ThermalRjbCW: 10, MaxJunctionC: 125},
		{ID: "Q1", PartNumber: "FET-60A", Footprint: "TDSON-8", RailName: "28V_MAIN", XMM: 22, YMM: 10, WidthMM: 6, HeightMM: 5, PowerW: 3.2, ThermalRjbCW: 6, MaxJunctionC: 150},
	}
	spec.ConductiveRegions = []thermal.ConductiveRegion{
		{ID: "GND_POUR", Layer: "B.Cu", XMM: 0, YMM: 0, WidthMM: 84, HeightMM: 58},
	}
	spec.ThermalVias = []thermal.ThermalVia{
		{XMM: 22, YMM: 10, DrillMM: 0.3},
		{XMM: -24, YMM: -12, DrillMM: 0.3},
	}
	spec.MountingClamps = []thermal.MountingClamp{
		{XMM: -40, YMM: -28, DiameterMM: 3.2},
		{XMM: 40, YMM: -28, DiameterMM: 3.2},
		{XMM: -40, YMM: 28, DiameterMM: 3.2},
		{XMM: 40, YMM: 28, DiameterMM: 3.2},
	}
	return spec
}

func TestUniformHeatFluxPlate(t *testing.T) {
	t.Parallel()

	const (
		lengthMM = 100.0
		widthMM  = 100.0
		powerW   = 10.0
		ambC     = 25.0
		areaM2   = (lengthMM * 1e-3) * (widthMM * 1e-3)
	)

	spec := makeBarePlate(lengthMM, widthMM, 1.6, 1.0, 0.5, 2)
	spec.HeatSources = []thermal.HeatSource{
		{
			ID:         "H1",
			PartNumber: "UNIFORM_HEATER",
			XMM:        0,
			YMM:        0,
			WidthMM:    lengthMM,
			HeightMM:   widthMM,
			PowerW:     powerW,
		},
	}

	t.Run("pure_newton_convection", func(t *testing.T) {
		t.Parallel()
		opts := thermal.DefaultSolveOptions()
		opts.AmbientC = ambC
		opts.Cooling = thermal.CoolingStillAir
		opts.DisableRadiation = true
		opts.GridStepMM = 5.0
		opts.TolC = 1e-5

		field, err := thermal.Solve(spec, opts)
		if err != nil {
			t.Fatalf("Solve failed: %v", err)
		}
		if !field.Converged {
			t.Fatalf("expected convergence, iterations=%d", field.Iterations)
		}

		expectedC := ambC + powerW/(2.0*field.ConvectionHWM2K*areaM2)
		if math.Abs(field.MeanC-expectedC) > 0.5 {
			t.Errorf("MeanC = %.4f C, want %.4f C (diff %.4f > 0.5 C)", field.MeanC, expectedC, math.Abs(field.MeanC-expectedC))
		}
		if math.Abs(field.MaxC-field.MinC) > 0.05 {
			t.Errorf("uniform plate should be isothermal: min=%.4f max=%.4f", field.MinC, field.MaxC)
		}
	})

	t.Run("convection_plus_radiation", func(t *testing.T) {
		t.Parallel()
		opts := thermal.DefaultSolveOptions()
		opts.AmbientC = ambC
		opts.Cooling = thermal.CoolingStillAir
		opts.Emissivity = 0.85
		opts.GridStepMM = 5.0
		opts.TolC = 1e-5

		field, err := thermal.Solve(spec, opts)
		if err != nil {
			t.Fatalf("Solve failed: %v", err)
		}

		const sigma = 5.670374419e-8
		qFlux := powerW / areaM2
		taK := ambC + 273.15
		lo, hi := ambC, 300.0
		for range 80 {
			mid := 0.5 * (lo + hi)
			tK := mid + 273.15
			lhs := 2.0*field.ConvectionHWM2K*(mid-ambC) + 2.0*opts.Emissivity*sigma*(math.Pow(tK, 4)-math.Pow(taK, 4))
			if lhs < qFlux {
				lo = mid
			} else {
				hi = mid
			}
		}
		exactC := 0.5 * (lo + hi)
		if math.Abs(field.MeanC-exactC) > 0.5 {
			t.Errorf("MeanC = %.4f C, want %.4f C (diff %.4f > 0.5 C)", field.MeanC, exactC, math.Abs(field.MeanC-exactC))
		}
	})
}

func Test1DConductionGradient(t *testing.T) {
	t.Parallel()

	spec := makeBarePlate(100, 40, 2.0, 2.0, 2.0, 4)
	spec.HeatSources = []thermal.HeatSource{
		{
			ID:         "STRIP",
			PartNumber: "LINE_HEATER",
			XMM:        0,
			YMM:        0,
			WidthMM:    4,
			HeightMM:   40,
			PowerW:     12.0,
		},
	}

	opts := thermal.DefaultSolveOptions()
	opts.AmbientC = 25.0
	opts.ChassisTempC = 25.0
	opts.Cooling = thermal.CoolingColdplate
	opts.DisableRadiation = true
	opts.GridStepMM = 2.0
	opts.TolC = 1e-4

	field, err := thermal.Solve(spec, opts)
	if err != nil {
		t.Fatalf("Solve failed: %v", err)
	}
	if !field.Converged {
		t.Fatalf("expected convergence, iters=%d", field.Iterations)
	}

	prevT, ok := field.ProbeTempC(0, 0)
	if !ok {
		t.Fatal("center probe failed")
	}
	for _, x := range []float64{10, 20, 30, 40, 48} {
		tPos, ok1 := field.ProbeTempC(x, 0)
		tNeg, ok2 := field.ProbeTempC(-x, 0)
		if !ok1 || !ok2 {
			t.Fatalf("probe at +/-%.0f mm failed", x)
		}
		if math.Abs(tPos-tNeg) > 0.05 {
			t.Errorf("asymmetric 1D profile at x=%.0f: +x=%.3f C, -x=%.3f C", x, tPos, tNeg)
		}
		if tPos > prevT+1e-4 {
			t.Errorf("non-monotonic 1D gradient at x=%.0f: %.3f C > prev %.3f C", x, tPos, prevT)
		}
		prevT = tPos
	}
	if math.Abs(prevT-25.0) > 0.1 {
		t.Errorf("clamped edge temperature = %.3f C, want 25.0 C", prevT)
	}
}

func TestSpreadingAndMaterialLayers(t *testing.T) {
	t.Parallel()

	hotspot := thermal.HeatSource{
		ID:         "Q1",
		PartNumber: "HOT_FET",
		XMM:        0,
		YMM:        0,
		WidthMM:    6,
		HeightMM:   6,
		PowerW:     4.0,
	}

	opts := thermal.DefaultSolveOptions()
	opts.GridStepMM = 2.0

	pThin := makeBarePlate(100, 60, 1.6, 0.5, 0.5, 2)
	pThin.HeatSources = []thermal.HeatSource{hotspot}
	fThin, err := thermal.Solve(pThin, opts)
	if err != nil {
		t.Fatalf("Solve 0.5oz failed: %v", err)
	}

	pHeavy := makeBarePlate(100, 60, 1.6, 3.0, 2.0, 2)
	pHeavy.HeatSources = []thermal.HeatSource{hotspot}
	fHeavy, err := thermal.Solve(pHeavy, opts)
	if err != nil {
		t.Fatalf("Solve 3.0oz failed: %v", err)
	}

	if !(fHeavy.MaxC < fThin.MaxC) {
		t.Errorf("expected 3.0oz (%.2f C) < 0.5oz (%.2f C)", fHeavy.MaxC, fThin.MaxC)
	}

	// Explicit aluminum backing plate via MaterialLayers (e.g. EV battery coldplate).
	pAlum := makeBarePlate(100, 60, 2.5, 0, 0, 1)
	pAlum.MaterialLayers = []thermal.MaterialLayer{
		{Name: "Al6061", ThicknessMM: 2.0, ConductivityWMK: 167.0, VolumetricHeatCapJm3K: 2700 * 896, FillFraction: 1.0},
		{Name: "TIM", ThicknessMM: 0.5, ConductivityWMK: 3.0, VolumetricHeatCapJm3K: 2000 * 1000, FillFraction: 1.0},
	}
	pAlum.HeatSources = []thermal.HeatSource{hotspot}
	fAlum, err := thermal.Solve(pAlum, opts)
	if err != nil {
		t.Fatalf("Solve aluminum plate failed: %v", err)
	}
	if !(fAlum.MaxC < fThin.MaxC) {
		t.Errorf("expected aluminum plate (%.2f C) cooler than thin FR4 (%.2f C)", fAlum.MaxC, fThin.MaxC)
	}
}

func TestCoolingModeOrdering(t *testing.T) {
	t.Parallel()

	spec := makeSampleAvionicsSpec()
	solveMode := func(name string, mutate func(*thermal.SolveOptions)) *thermal.ThermalField {
		t.Helper()
		opts := thermal.DefaultSolveOptions()
		opts.AmbientC = 25.0
		opts.ChassisTempC = 25.0
		mutate(&opts)
		f, err := thermal.Solve(spec, opts)
		if err != nil {
			t.Fatalf("%s solve failed: %v", name, err)
		}
		if !f.Converged {
			t.Fatalf("%s did not converge (iters=%d)", name, f.Iterations)
		}
		return f
	}

	fColdplate := solveMode("coldplate", func(o *thermal.SolveOptions) {
		o.Cooling = thermal.CoolingColdplate
	})
	fForced := solveMode("forced_air_5mps", func(o *thermal.SolveOptions) {
		o.Cooling = thermal.CoolingForcedAir
		o.AirflowMPS = 5.0
	})
	fStill := solveMode("still_air", func(o *thermal.SolveOptions) {
		o.Cooling = thermal.CoolingStillAir
	})
	fHighAlt := solveMode("high_altitude_20km", func(o *thermal.SolveOptions) {
		o.Cooling = thermal.CoolingHighAltitude
		o.AltitudeKM = 20.0
	})

	if !(fColdplate.MaxC < fForced.MaxC && fForced.MaxC < fStill.MaxC && fStill.MaxC < fHighAlt.MaxC) {
		t.Errorf("cooling ordering violated: coldplate=%.2f forced=%.2f still=%.2f highAlt=%.2f",
			fColdplate.MaxC, fForced.MaxC, fStill.MaxC, fHighAlt.MaxC)
	}
}

func TestJouleTraceHeatingAndOverTemp(t *testing.T) {
	t.Parallel()

	spec := makeBarePlate(100, 60, 1.6, 1.0, 0.5, 2)
	spec.HeatSources = []thermal.HeatSource{
		{
			ID:           "U_HOT",
			PartNumber:   "OVERLOAD_REG",
			Footprint:    "VQFN-20",
			XMM:          -25,
			YMM:          15,
			WidthMM:      6,
			HeightMM:     6,
			PowerW:       8.0,
			ThermalRjbCW: 12.0,
			MaxJunctionC: 105.0,
		},
	}
	spec.Traces = []thermal.ConductiveTrace{
		{
			ID:       "T_HIGH_I",
			Net:      "PWR_28V",
			Layer:    "F.Cu",
			X1MM:     -30,
			Y1MM:     -15,
			X2MM:     30,
			Y2MM:     -15,
			WidthMM:  0.4,
			CurrentA: 6.0,
			CopperOz: 1.0,
		},
	}

	opts := thermal.DefaultSolveOptions()
	opts.AmbientC = 25.0
	opts.GridStepMM = 2.0

	field, err := thermal.Solve(spec, opts)
	if err != nil {
		t.Fatalf("Solve failed: %v", err)
	}
	if field.TraceJouleW <= 0.5 {
		t.Errorf("expected TraceJouleW > 0.5 W, got %.4f W", field.TraceJouleW)
	}

	traceMidC, ok := field.ProbeTempC(0, -15)
	if !ok {
		t.Fatal("ProbeTempC(0, -15) failed")
	}
	coolCornerC, ok := field.ProbeTempC(45, 25)
	if !ok {
		t.Fatal("ProbeTempC(45, 25) failed")
	}
	if traceMidC <= coolCornerC+10.0 {
		t.Errorf("expected heated trace (%.2f C) >10 C hotter than far corner (%.2f C)", traceMidC, coolCornerC)
	}
	if len(field.Sources) != 1 || field.Sources[0].Status != "OVER_TEMP" {
		t.Fatalf("expected OVER_TEMP on U_HOT, got %+v", field.Sources)
	}
}

func TestTransientAndVisualization(t *testing.T) {
	t.Parallel()

	spec := makeSampleAvionicsSpec()
	steady, err := thermal.Solve(spec, thermal.DefaultSolveOptions())
	if err != nil {
		t.Fatalf("steady Solve: %v", err)
	}

	transOpts := thermal.DefaultSolveOptions()
	transOpts.TransientSec = 120.0
	trans, err := thermal.Solve(spec, transOpts)
	if err != nil {
		t.Fatalf("transient Solve: %v", err)
	}
	if len(trans.Transient) < 10 {
		t.Fatalf("expected transient curve points, got %d", len(trans.Transient))
	}
	for i := 1; i < len(trans.Transient); i++ {
		if trans.Transient[i].MaxC < trans.Transient[i-1].MaxC-1e-6 {
			t.Errorf("transient MaxC decreased at step %d", i)
		}
	}
	if trans.MaxC > steady.MaxC+0.5 {
		t.Errorf("transient MaxC (%.2f C) overshot steady (%.2f C)", trans.MaxC, steady.MaxC)
	}

	for _, pal := range []thermal.PaletteKind{thermal.PaletteInferno, thermal.PaletteTurbo, thermal.PaletteIronbow} {
		img := thermal.RenderHeatmapRGBA(steady, 256, 170, pal)
		if img == nil || img.Bounds().Dx() != 256 || img.Bounds().Dy() != 170 {
			t.Fatalf("invalid heatmap for %s", pal)
		}
		if img.RGBAAt(128, 85).A != 255 {
			t.Errorf("expected opaque alpha for %s", pal)
		}
	}

	midLevel := 0.5 * (steady.MinC + steady.MaxC)
	contours := thermal.ExtractIsotherms(steady, []float64{midLevel, 40, 60})
	if len(contours) != 3 || len(contours[0].Segments) == 0 {
		t.Fatalf("expected non-empty mid-level isotherm segments, got %d", len(contours[0].Segments))
	}
}

func TestValidationAndErrors(t *testing.T) {
	t.Parallel()

	if _, err := thermal.Solve(nil, thermal.DefaultSolveOptions()); !errors.Is(err, thermal.ErrNilSpec) {
		t.Errorf("nil spec error = %v, want ErrNilSpec", err)
	}

	spec := makeSampleAvionicsSpec()
	badOpts := []thermal.SolveOptions{
		{AmbientC: math.NaN()},
		{AirflowMPS: -1},
		{Emissivity: 1.5},
		{Cooling: thermal.CoolingMode("liquid_helium")},
	}
	for _, opts := range badOpts {
		if _, err := thermal.Solve(spec, opts); !errors.Is(err, thermal.ErrInvalidOption) {
			t.Errorf("Solve(%+v) error = %v, want ErrInvalidOption", opts, err)
		}
	}
}
