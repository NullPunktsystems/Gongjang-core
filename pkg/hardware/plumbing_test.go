package hardware_test

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/hardware"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestPropulsionPlumbingCatalogEntries(t *testing.T) {
	t.Parallel()

	checks := []struct {
		id          string
		cat         hardware.Category
		captureArea float64
		bendDeg     float64
		ductLen     float64
		dryMass     float64
		pipeOD      float64
	}{
		{id: "intake_duct_cheek", cat: hardware.CategoryInletNozzle, captureArea: 0.34, bendDeg: 18.0, ductLen: 3.2},
		{id: "intake_duct_pitot", cat: hardware.CategoryInletNozzle, captureArea: 0.42, bendDeg: 6.0, ductLen: 3.8},
		{id: "exhaust_tailpipe_shroud", cat: hardware.CategoryInletNozzle, captureArea: 0.38, ductLen: 1.4},
		{id: "fuel_pipe_manifold", cat: hardware.CategoryFuel, dryMass: 14.0, pipeOD: 38.0},
	}

	for _, tc := range checks {
		t.Run(tc.id, func(t *testing.T) {
			t.Parallel()
			e, ok := hardware.Lookup(tc.id)
			if !ok {
				t.Fatalf("missing catalog entry %q", tc.id)
			}
			if e.Category != tc.cat {
				t.Errorf("category = %q, want %q", e.Category, tc.cat)
			}
			if tc.captureArea > 0 && math.Abs(e.CaptureAreaM2-tc.captureArea) > 1e-6 {
				t.Errorf("CaptureAreaM2 = %.3f, want %.3f", e.CaptureAreaM2, tc.captureArea)
			}
			if tc.bendDeg > 0 && math.Abs(e.DuctBendDeg-tc.bendDeg) > 1e-6 {
				t.Errorf("DuctBendDeg = %.2f, want %.2f", e.DuctBendDeg, tc.bendDeg)
			}
			if tc.ductLen > 0 && math.Abs(e.DuctLengthM-tc.ductLen) > 1e-6 {
				t.Errorf("DuctLengthM = %.2f, want %.2f", e.DuctLengthM, tc.ductLen)
			}
			if tc.dryMass > 0 && math.Abs(e.DryMassKg-tc.dryMass) > 1e-6 {
				t.Errorf("DryMassKg = %.2f, want %.2f", e.DryMassKg, tc.dryMass)
			}
			if tc.pipeOD > 0 && math.Abs(e.PipeODmm-tc.pipeOD) > 1e-6 {
				t.Errorf("PipeODmm = %.2f, want %.2f", e.PipeODmm, tc.pipeOD)
			}
		})
	}
}

func TestCoupledInletBreathingEfficiencyPhysics(t *testing.T) {
	t.Parallel()

	env := testFighterEnvelope()
	base := hardware.DefaultLayoutForEnvelope(env)
	baseDeltas := hardware.ComputeCoupledDeltas(env, base, 0.85)
	if baseDeltas.InletRecoveryEta <= 0.90 || baseDeltas.InstalledThrustScale <= 0.90 {
		t.Fatalf("expected healthy inlet recovery, got %+v", baseDeltas)
	}
	if len(baseDeltas.PlumbingSummary) == 0 {
		t.Error("expected non-empty PlumbingSummary")
	}

	noInlet := base.Clone()
	if !noInlet.Remove("chin_intake_duct") {
		t.Fatal("failed to remove chin_intake_duct")
	}
	starved := hardware.ComputeCoupledDeltas(env, noInlet, 0.85)
	if starved.InstalledThrustScale >= baseDeltas.InstalledThrustScale-0.25 {
		t.Errorf("expected large thrust scale drop without intake: base=%.3f starved=%.3f",
			baseDeltas.InstalledThrustScale, starved.InstalledThrustScale)
	}
	if starved.TSFCFactor <= baseDeltas.TSFCFactor+0.20 {
		t.Errorf("expected TSFC increase without intake: base=%.3f starved=%.3f",
			baseDeltas.TSFCFactor, starved.TSFCFactor)
	}

	supersonic := hardware.ComputePropulsionPlumbing(env, base, 2.2)
	subsonic := hardware.ComputePropulsionPlumbing(env, base, 0.85)
	if supersonic.InletRecoveryEta >= subsonic.InletRecoveryEta {
		t.Errorf("expected Mach 2.2 eta_R (%.3f) < Mach 0.85 eta_R (%.3f)",
			supersonic.InletRecoveryEta, subsonic.InletRecoveryEta)
	}

	elecLayout := &hardware.HardwareLayout{FuelFraction: 1.0}
	if _, err := elecLayout.AddFromCatalog("emrax_348_hv", "elec_motor", math3d.Vec3{X: 3.0}, false); err != nil {
		t.Fatalf("AddFromCatalog: %v", err)
	}
	elecRep := hardware.ComputePropulsionPlumbing(env, elecLayout, 0.4)
	if elecRep.EngineCount != 1 || elecRep.AirBreathingCount != 0 || len(elecRep.AirTunnels) != 0 {
		t.Errorf("electric engine should be excluded from air-breathing plumbing: %+v", elecRep)
	}
}

func TestExhaustPlumeThermalImpingementAndShroudGap(t *testing.T) {
	t.Parallel()

	t.Run("direct metal-melting tail impingement caught", func(t *testing.T) {
		t.Parallel()
		env := testFighterEnvelope()
		env.MaterialSpec = "AMS-4045 (7075-T6)"
		env.Wings = append(env.Wings, hardware.SurfaceEnvelope{
			ID: "aft_melting_tail", Role: "hstab", Symmetric: true,
			OriginCAD: math3d.Vec3{X: 15.0, Y: 0.0, Z: 0.0},
			Sections: []hardware.SurfaceSection{
				{SpanY: 0.0, Chord: 1.4, AirfoilCode: "0010", SweepFrac: 0.25},
				{SpanY: 1.8, Chord: 0.8, AirfoilCode: "0010", SweepFrac: 0.25},
			},
		})
		layout := &hardware.HardwareLayout{FuelFraction: 1.0}
		if _, err := layout.AddFromCatalog("f110_ge_129", "main_engine", math3d.Vec3{X: 11.8}, false); err != nil {
			t.Fatalf("AddFromCatalog: %v", err)
		}

		rep := hardware.ComputePropulsionPlumbing(env, layout, 0.85)
		found := false
		for _, h := range rep.PlumeHazards {
			if h.Kind == "airframe_wing" && h.TargetID == "aft_melting_tail" && h.MeltsMetal {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected melting airframe_wing hazard, got %+v", rep.PlumeHazards)
		}
	})

	t.Run("shroud gap > 120mm caught", func(t *testing.T) {
		t.Parallel()
		env := testFighterEnvelope()
		layout := &hardware.HardwareLayout{FuelFraction: 1.0}
		eng, err := layout.AddFromCatalog("f110_ge_129", "main_engine", math3d.Vec3{X: 10.5}, false)
		if err != nil {
			t.Fatalf("AddFromCatalog: %v", err)
		}
		shroudX := eng.PositionCAD.X + 0.5*eng.LengthM + 0.25 + 0.70
		if _, err := layout.AddFromCatalog("exhaust_tailpipe_shroud", "tail_shroud", math3d.Vec3{X: shroudX}, false); err != nil {
			t.Fatalf("AddFromCatalog shroud: %v", err)
		}
		rep := hardware.ComputePropulsionPlumbing(env, layout, 0.85)
		foundGap := false
		for _, h := range rep.PlumeHazards {
			if h.Kind == "shroud_gap" && h.GapM >= 0.20 {
				foundGap = true
			}
		}
		if !foundGap {
			t.Fatalf("expected shroud_gap hazard, got %+v", rep.PlumeHazards)
		}
	})

	t.Run("downstream hardware item in heatbeam caught", func(t *testing.T) {
		t.Parallel()
		layout := &hardware.HardwareLayout{FuelFraction: 1.0}
		eng, _ := layout.AddFromCatalog("f110_ge_129", "main_engine", math3d.Vec3{X: 10.0}, false)
		xExit := eng.PositionCAD.X + 0.5*eng.LengthM
		layout.Items = append(layout.Items, hardware.HardwareItem{
			ID: "aft_side_pod", Name: "Aft Side Sensor Pod", Category: hardware.CategoryAvionics,
			PositionCAD: math3d.Vec3{X: xExit + 1.7, Y: 0.72, Z: 0.0},
			LengthM: 3.0, WidthM: 0.24, HeightM: 0.24, DryMassKg: 18.0,
		})
		rep := hardware.ComputePropulsionPlumbing(nil, layout, 0.85)
		found := false
		for _, h := range rep.PlumeHazards {
			if h.Kind == "hardware_item" && h.TargetID == "aft_side_pod" {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected hardware_item plume hazard, got %+v", rep.PlumeHazards)
		}
	})
}
