package thermal_test

import (
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/thermal"
)

func makeBenchFCH7Spec() *thermal.GridSpec {
	// 110 x 72 mm at 2.0 mm grid step yields an exact 55 x 36 cell grid,
	// matching Trace's FC-H7 benchmark discretization.
	spec := makeBarePlate(110.0, 72.0, 1.6, 2.0, 1.0, 4)
	spec.ID = "FC-H7-BENCH"
	spec.Name = "FC-H7 Avionics Benchmark"
	spec.HeatSources = []thermal.HeatSource{
		{ID: "U1", PartNumber: "STM32H743", Footprint: "LQFP-144", RailName: "3V3_MCU", XMM: 0, YMM: 2, WidthMM: 14, HeightMM: 14, PowerW: 1.8, ThermalRjbCW: 14, MaxJunctionC: 125},
		{ID: "U2", PartNumber: "BUCK-28V", Footprint: "VQFN-20", RailName: "5V_BEC", XMM: -28, YMM: -14, WidthMM: 6, HeightMM: 6, PowerW: 2.6, ThermalRjbCW: 10, MaxJunctionC: 125},
		{ID: "Q1", PartNumber: "FET-60A", Footprint: "TDSON-8", RailName: "28V_MAIN", XMM: 26, YMM: 12, WidthMM: 6, HeightMM: 5, PowerW: 3.2, ThermalRjbCW: 6, MaxJunctionC: 150},
	}
	spec.ConductiveRegions = []thermal.ConductiveRegion{
		{ID: "GND_POUR", Layer: "B.Cu", XMM: 0, YMM: 0, WidthMM: 104, HeightMM: 66},
	}
	spec.ThermalVias = []thermal.ThermalVia{
		{XMM: 26, YMM: 12, DrillMM: 0.3},
		{XMM: -28, YMM: -14, DrillMM: 0.3},
	}
	spec.MountingClamps = []thermal.MountingClamp{
		{XMM: -49, YMM: -30, DiameterMM: 3.2},
		{XMM: 49, YMM: -30, DiameterMM: 3.2},
		{XMM: -49, YMM: 30, DiameterMM: 3.2},
		{XMM: 49, YMM: 30, DiameterMM: 3.2},
	}
	return spec
}

var benchThermalSink *thermal.ThermalField

// BenchmarkThermalSolve2D measures steady-state 2D finite-volume PDE solve
// latency and allocations on a 55x36 PCB grid matching Trace's FC-H7 benchmark.
func BenchmarkThermalSolve2D(b *testing.B) {
	spec := makeBenchFCH7Spec()
	opts := thermal.DefaultSolveOptions()
	opts.AmbientC = 25.0
	opts.Cooling = thermal.CoolingStillAir
	opts.GridStepMM = 2.0

	warmup, err := thermal.Solve(spec, opts)
	if err != nil {
		b.Fatalf("warmup Solve: %v", err)
	}
	if warmup.NX != 55 || warmup.NY != 36 {
		b.Fatalf("grid dims = %dx%d, want 55x36", warmup.NX, warmup.NY)
	}
	if !warmup.Converged {
		b.Fatalf("warmup Solve did not converge (iters=%d)", warmup.Iterations)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		field, err := thermal.Solve(spec, opts)
		if err != nil {
			b.Fatalf("Solve: %v", err)
		}
		if !field.Converged {
			b.Fatalf("Solve did not converge (iters=%d)", field.Iterations)
		}
		benchThermalSink = field
	}
}
