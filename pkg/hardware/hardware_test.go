package hardware_test

import (
	"encoding/json"
	"math"
	"regexp"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/hardware"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func testFighterEnvelope() *hardware.Envelope {
	return &hardware.Envelope{
		ID:             "ref_fighter",
		Name:           "Reference Supersonic Fighter",
		Classification: "fighter",
		MaterialSpec:   "AMS-4045 (7075-T6)",
		SRef:           27.87,
		CRef:           3.45,
		BRef:           9.45,
		MRCCAD:         math3d.Vec3{X: 7.4, Y: 0, Z: 0},
		NLimitPos:      9.0,
		Bodies: []hardware.BodyEnvelope{
			{
				ID:   "fuselage",
				Name: "Main Fuselage",
				Sections: []hardware.BodySection{
					{StationX: 0.0, Width: 0.08, Height: 0.08},
					{StationX: 1.5, Width: 1.25, Height: 1.15},
					{StationX: 4.0, Width: 1.65, Height: 1.50},
					{StationX: 11.5, Width: 1.75, Height: 1.55},
					{StationX: 14.8, Width: 1.30, Height: 1.25},
				},
			},
		},
	}
}

func test5thGenEnvelope() *hardware.Envelope {
	return &hardware.Envelope{
		ID:             "ref5_stealth",
		Name:           "5th-Gen Stealth Fighter",
		Classification: "5th_gen_fighter",
		Tags:           []string{"stealth", "5th"},
		SRef:           62.0,
		CRef:           5.2,
		BRef:           13.6,
		MRCCAD:         math3d.Vec3{X: 10.5, Y: 0, Z: 0},
		NLimitPos:      9.0,
		Bodies: []hardware.BodyEnvelope{
			{
				ID:   "fuselage",
				Name: "Twin-Engine Stealth Fuselage",
				Sections: []hardware.BodySection{
					{StationX: 0.0, Width: 0.12, Height: 0.10},
					{StationX: 1.6, Width: 1.6, Height: 1.1},
					{StationX: 4.5, Width: 2.6, Height: 1.7},
					{StationX: 14.0, Width: 3.1, Height: 1.8},
					{StationX: 18.8, Width: 2.5, Height: 1.4},
				},
			},
		},
	}
}

func TestCatalogLoadingAndOEMSpecs(t *testing.T) {
	t.Parallel()

	all := hardware.Catalog()
	if len(all) < 100 {
		t.Fatalf("expected >= 100 commercial catalog entries, got %d", len(all))
	}

	requiredIDs := []string{
		"f119_pw_100", "f135_pw_100", "f110_ge_129", "ej200", "cfm56_7b", "pt6a_67", "emrax_348_hv",
		"dsi_s_duct", "caret_inlet", "pitot_inlet", "axisym_ab_nozzle",
		"fuselage_conformal_tank", "wingbox_integral_tank", "drop_tank_370gal", "solid_state_battery_pack",
		"aces_ii_cockpit", "avionics_ecs_rack",
		"retractable_nose_gear_bay", "retractable_main_gear_bay",
		"payload_pod_standard", "sensor_fairing_eo", "camera_gimbal_stabilized", "aux_fuel_battery_pod",
		"gear_uav_civil", "sensor_imu_civil_6dof",
	}
	for _, id := range requiredIDs {
		e, ok := hardware.Lookup(id)
		if !ok {
			t.Errorf("missing required catalog entry %q", id)
			continue
		}
		if e.LengthM <= 0 || e.WidthM <= 0 || e.HeightM <= 0 || e.DryMassKg <= 0 {
			t.Errorf("catalog entry %q has invalid dimensions/mass: %+v", id, e)
		}
	}

	if engines := hardware.ByCategory(hardware.CategoryEngine); len(engines) < 20 {
		t.Errorf("expected >= 20 engines, got %d", len(engines))
	}
	if inlets := hardware.ByCategory(hardware.CategoryInletNozzle); len(inlets) < 8 {
		t.Errorf("expected >= 8 inlets/nozzles, got %d", len(inlets))
	}
}

func TestCommercialCatalogZeroMilitaryStrings(t *testing.T) {
	t.Parallel()

	forbidden := regexp.MustCompile(`(?i)missile|ordnance|weapon|bomb|pylon|tactical|ram_absorber|stealth|jdam|aim120|aim9|amraam|gun_m61|vulcan|iwb_|aesa|an_apg|an_aaq|eots_irst`)
	all := hardware.Catalog()
	if len(all) == 0 {
		t.Fatal("commercial hardware catalog must not be empty")
	}
	for _, e := range all {
		raw, err := json.Marshal(e)
		if err != nil {
			t.Fatalf("marshal %q: %v", e.ID, err)
		}
		if m := forbidden.FindString(string(raw)); m != "" {
			t.Errorf("commercial catalog entry %q contains restricted term %q", e.ID, m)
		}
	}
	for _, id := range []string{"payload_pod_standard", "sensor_fairing_eo", "camera_gimbal_stabilized", "aux_fuel_battery_pod", "gear_uav_civil", "sensor_imu_civil_6dof"} {
		if _, ok := hardware.Lookup(id); !ok {
			t.Errorf("missing required civilian catalog entry %q", id)
		}
	}
}

func TestEstimateCycleFromTurbineParams(t *testing.T) {
	t.Parallel()

	base := hardware.TurbineCycleParams{
		DiameterM: 1.17, BPR: 0.57, LPCStages: 3, HPCStages: 6,
		CombustorTempK: 1950.0, Afterburner: true, ABTempK: 2150.0,
	}
	est := hardware.EstimateCycleFromTurbineParams(base)
	if est.DryThrustKN < 80 || est.DryThrustKN > 170 {
		t.Errorf("DryThrustKN = %.1f, want [80, 170]", est.DryThrustKN)
	}
	if est.ABThrustKN <= est.DryThrustKN*1.2 || est.TSFCAB <= est.TSFCDry {
		t.Errorf("afterburner physics mismatch: %+v", est)
	}

	// Smooth negative clamping vs zero defaults.
	zeroEst := hardware.EstimateCycleFromTurbineParams(hardware.TurbineCycleParams{Afterburner: true})
	negEst := hardware.EstimateCycleFromTurbineParams(hardware.TurbineCycleParams{
		DiameterM: -0.5, BPR: -2.0, LPCStages: -3, HPCStages: -4, CombustorTempK: -100, Afterburner: true, ABTempK: -50,
	})
	if negEst.DryThrustKN >= zeroEst.DryThrustKN {
		t.Errorf("negative-clamped DryThrustKN (%.2f) should be < default (%.2f)", negEst.DryThrustKN, zeroEst.DryThrustKN)
	}
}

func TestDefaultLayoutsAuditMassAndCoupledDeltas(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		env  *hardware.Envelope
	}{
		{"fighter", testFighterEnvelope()},
		{"5thgen", test5thGenEnvelope()},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			layout := hardware.DefaultLayoutForEnvelope(tc.env)
			if len(layout.Items) < 5 {
				t.Fatalf("%s: expected >= 5 items, got %d", tc.name, len(layout.Items))
			}

			rep := hardware.AuditPackaging(tc.env, layout)
			if !rep.Pass {
				t.Fatalf("%s default layout failed audit: %+v", tc.name, rep.Issues)
			}

			massRep := hardware.ComputeBuiltUpMass(tc.env, layout, "")
			if massRep.AirframeStructKg <= 0 || massRep.HardwareDryKg <= 0 || massRep.TotalMassKg <= massRep.OEWKg {
				t.Errorf("%s invalid mass breakdown: %+v", tc.name, massRep)
			}
			if massRep.Ixx <= 0 || massRep.Iyy <= 0 || massRep.Izz <= 0 {
				t.Errorf("%s non-positive principal inertias", tc.name)
			}
			if detXZ := massRep.Ixx*massRep.Izz - massRep.Ixz*massRep.Ixz; detXZ <= 0 {
				t.Errorf("%s inertia tensor not positive definite: %f", tc.name, detXZ)
			}
			if len(massRep.PotatoEnvelope) != 5 {
				t.Errorf("%s expected 5-point potato envelope, got %d", tc.name, len(massRep.PotatoEnvelope))
			}

			deltas := hardware.ComputeCoupledDeltas(tc.env, layout, 0.90)
			if deltas.TotalThrustSLkN <= 0 || deltas.InstalledTWR <= 0 || len(deltas.Summary) == 0 {
				t.Errorf("%s invalid coupled deltas: %+v", tc.name, deltas)
			}
		})
	}
}

func TestProtrusionClashBayContainmentAndHostileInputs(t *testing.T) {
	t.Parallel()

	env := test5thGenEnvelope()
	layout := hardware.DefaultLayoutForEnvelope(env)

	// 1. Move internal cockpit outside envelope -> PROTRUSION.
	if !layout.Move("pilot_cockpit", math3d.Vec3{Y: 4.0}) {
		t.Fatal("failed to move pilot_cockpit")
	}
	rep := hardware.AuditPackaging(env, layout)
	if rep.Pass || len(rep.Protrusions) == 0 || !rep.ClashIDs["pilot_cockpit"] {
		t.Fatalf("expected PROTRUSION for pilot_cockpit, got %+v", rep)
	}

	// 2. Pairwise AABB clash.
	layout2 := hardware.DefaultLayoutForEnvelope(env)
	ecs := layout2.Find("avionics_ecs")
	tank := layout2.Find("fwd_fuel_tank")
	ecs.PositionCAD = tank.PositionCAD
	rep2 := hardware.AuditPackaging(env, layout2)
	if rep2.Pass || len(rep2.Clashes) == 0 {
		t.Fatalf("expected CLASH between avionics_ecs and fwd_fuel_tank, got %+v", rep2)
	}

	// 3. Generic BaySpec containment (marine/automotive battery bay).
	bayEnv := &hardware.Envelope{
		ID: "camber_ev",
		Bays: []hardware.BaySpec{
			{ID: "battery_bay", MinCAD: math3d.Vec3{X: 0, Y: -0.8, Z: 0}, MaxCAD: math3d.Vec3{X: 2.5, Y: 0.8, Z: 0.6}},
		},
	}
	bayLayout := &hardware.HardwareLayout{
		Items: []hardware.HardwareItem{
			{
				ID: "bat_1", Name: "HV Battery", Mount: hardware.MountInternal,
				PositionCAD: math3d.Vec3{X: 1.2, Y: 0, Z: 0.3},
				LengthM: 1.0, WidthM: 0.6, HeightM: 0.3, DryMassKg: 240, PowerGenKW: 50, CoolingCapKW: 10, HeatRejectKW: 4,
			},
		},
	}
	if r := hardware.AuditPackaging(bayEnv, bayLayout); !r.Pass {
		t.Fatalf("expected bay item to pass containment, got %+v", r.Issues)
	}

	// 4. Hostile NaN/negative inputs must not pass audit or poison CG/inertia.
	badLayout := &hardware.HardwareLayout{
		FuelFraction: math.NaN(),
		Items: []hardware.HardwareItem{
			{ID: "bad", Mount: hardware.MountExternal, PositionCAD: math3d.Vec3{X: 1}, LengthM: -1, WidthM: 1, HeightM: 1, DryMassKg: -100, PowerDrawKW: math.NaN()},
		},
	}
	if r := hardware.AuditPackaging(nil, badLayout); r.Pass {
		t.Error("expected hostile layout to fail AuditPackaging")
	}
	mRep := hardware.ComputeBuiltUpMass(nil, badLayout, "")
	if math.IsNaN(mRep.TotalMassKg) || math.IsNaN(mRep.CG.X) {
		t.Errorf("hostile layout poisoned BuiltUpMass: %+v", mRep)
	}
}
