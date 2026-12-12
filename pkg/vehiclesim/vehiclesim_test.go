package vehiclesim_test

import (
	"errors"
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/controls"
	"github.com/NullPunktsystems/Gongjang-core/pkg/kinematics"
	"github.com/NullPunktsystems/Gongjang-core/pkg/vehiclesim"
)

func stepN(
	t *testing.T,
	plant *vehiclesim.VehiclePlant,
	n int,
	dt float64,
	env vehiclesim.AmbientEnv,
	hil *vehiclesim.ExternalHILOverride,
) *vehiclesim.VehicleSnapshot {
	t.Helper()
	var snap *vehiclesim.VehicleSnapshot
	var err error
	for i := 0; i < n; i++ {
		snap, err = plant.Step(dt, env, hil)
		if err != nil {
			t.Fatalf("step %d failed: %v", i, err)
		}
	}
	return snap
}

func findAnnunciator(anns []controls.Annunciator, id string) (controls.Annunciator, bool) {
	for _, a := range anns {
		if a.ID == id {
			return a, true
		}
	}
	return controls.Annunciator{}, false
}

func TestJetColdAndDarkToFlightStartup(t *testing.T) {
	t.Parallel()

	plant := vehiclesim.DefaultJetSystemsPlant()
	env := vehiclesim.StandardAmbientEnv()

	// 1. Cold-and-dark baseline: 0 V, 0 RPM, 0 thrust, computer offline, flaps frozen.
	if err := plant.Deck.SetDetent("flaps", 1); err != nil {
		t.Fatalf("set flaps detent: %v", err)
	}
	snap := stepN(t, plant, 5, 0.2, env, nil)
	if v := snap.Power.Buses["bus_main"].VoltageV; v > 0.1 {
		t.Fatalf("cold-and-dark bus_main = %.2f V, want ~0 V", v)
	}
	if snap.ComputerOnline {
		t.Fatal("expected ComputerOnline=false when cold-and-dark")
	}
	if snap.TotalThrustN != 0 {
		t.Fatalf("cold-and-dark thrust = %.1f N, want 0", snap.TotalThrustN)
	}
	if deg := snap.ControlSurfaces["flap_l"]; deg != 0 {
		t.Fatalf("cold-and-dark flap_l = %.2f deg, want 0 (frozen)", deg)
	}

	// Reset flaps to UP before electrical/hydraulic startup.
	if err := plant.Deck.SetDetent("flaps", 0); err != nil {
		t.Fatalf("reset flaps: %v", err)
	}

	// 2. Flip MASTER_BATT -> AVIONICS -> FUEL_PUMP_L/R -> HYD_PUMP.
	for _, sw := range []string{"master_batt", "avionics", "fuel_pump_l", "fuel_pump_r", "hyd_pump"} {
		if err := plant.Deck.SetToggle(sw, true); err != nil {
			t.Fatalf("toggle %s: %v", sw, err)
		}
	}
	snap = stepN(t, plant, 5, 0.2, env, nil)
	if !snap.ComputerOnline {
		t.Fatal("expected ComputerOnline=true after MASTER_BATT + AVIONICS")
	}
	if v := snap.Power.Buses["bus_main"].VoltageV; v < 26.0 {
		t.Fatalf("bus_main = %.2f V, want >= 26 V", v)
	}
	hydBar := snap.Fluid.NodePressuresBar["hyd_manifold"]
	if hydBar < 190.0 || hydBar > 220.0 {
		t.Fatalf("hyd_manifold = %.1f bar, want ~207 bar", hydBar)
	}

	socBeforeGen := snap.Power.Batteries["batt_main"].SoC

	// 3. Lift guards and start both engines.
	for _, sw := range []string{"eng_start_l", "eng_start_r"} {
		if err := plant.Deck.LiftGuard(sw, true); err != nil {
			t.Fatalf("lift guard %s: %v", sw, err)
		}
		if err := plant.Deck.SetToggle(sw, true); err != nil {
			t.Fatalf("start %s: %v", sw, err)
		}
	}
	snap = stepN(t, plant, 40, 0.2, env, nil)

	for _, eng := range plant.Engines {
		if !eng.Running {
			t.Fatalf("engine %s failed to start (RPM=%.0f, flameout=%v)", eng.ID, eng.CurrentRPM, eng.Flameout)
		}
		if eng.CurrentRPM < eng.IdleRPM*0.95 {
			t.Fatalf("engine %s RPM = %.0f, want >= %.0f", eng.ID, eng.CurrentRPM, eng.IdleRPM*0.95)
		}
	}
	if !snap.Power.Generators["gen_l"].Active || !snap.Power.Generators["gen_r"].Active {
		t.Fatal("expected both IDG generators active once engines reached idle")
	}
	// Verify generators take over and charge the battery (negative current = charging).
	if cur := snap.Power.Batteries["batt_main"].CurrentA; cur >= 0 {
		t.Fatalf("batt_main current = %.2f A, want < 0 (charging from IDGs)", cur)
	}
	snap = stepN(t, plant, 20, 0.2, env, nil)
	if socAfter := snap.Power.Batteries["batt_main"].SoC; socAfter <= socBeforeGen {
		t.Fatalf("expected batt_main SoC to charge: before=%.6f after=%.6f", socBeforeGen, socAfter)
	}

	// 4. Deflect flaps to 15 deg and verify kinematic transform + spinning fan rotors.
	if err := plant.Deck.SetDetent("flaps", 1); err != nil {
		t.Fatalf("set flaps 15 deg: %v", err)
	}
	phaseBefore, _ := plant.Rig.Joint("fan_rotor_l")
	snap = stepN(t, plant, 30, 0.07, env, nil)
	phaseAfter, _ := plant.Rig.Joint("fan_rotor_l")

	if deg := snap.ControlSurfaces["flap_l"]; math.Abs(deg-15.0) > 0.5 {
		t.Fatalf("flap_l = %.2f deg, want 15.0 deg", deg)
	}
	if snap.Kinematics.PartTransforms["wing_flap_l"] == kinematics.IdentityMat4() {
		t.Fatal("expected non-identity 4x4 transform for deflected wing_flap_l")
	}
	if phaseBefore.SpinPhaseDeg == phaseAfter.SpinPhaseDeg {
		t.Fatal("expected fan_rotor_l SpinPhaseDeg to advance continuously")
	}

	// 5. Advance throttles to 100% -> verify full rated thrust (~156 kN).
	if err := plant.Deck.SetAnalog("throttle_l", 1.0); err != nil {
		t.Fatalf("throttle_l: %v", err)
	}
	if err := plant.Deck.SetAnalog("throttle_r", 1.0); err != nil {
		t.Fatalf("throttle_r: %v", err)
	}
	snap = stepN(t, plant, 30, 0.2, env, nil)
	if snap.TotalThrustN < 150000.0 {
		t.Fatalf("full-throttle TotalThrustN = %.1f N, want >= 150000 N", snap.TotalThrustN)
	}
}

func TestJetRealFailurePhysics(t *testing.T) {
	t.Parallel()
	env := vehiclesim.StandardAmbientEnv()

	t.Run("fuel pump off triggers immediate flameout", func(t *testing.T) {
		t.Parallel()
		plant := vehiclesim.DefaultJetSystemsPlant()
		if _, err := plant.QuickStartReadyForTakeoff(); err != nil {
			t.Fatalf("quick start: %v", err)
		}
		if err := plant.Deck.SetToggle("fuel_pump_l", false); err != nil {
			t.Fatalf("disable fuel_pump_l: %v", err)
		}
		snap := stepN(t, plant, 2, 0.1, env, nil)
		if !plant.Engines[0].Flameout || plant.Engines[0].Running {
			t.Fatalf("expected eng_l flameout, got running=%v flameout=%v", plant.Engines[0].Running, plant.Engines[0].Flameout)
		}
		if !plant.Engines[1].Running {
			t.Fatal("expected eng_r to remain running")
		}
		if ann, ok := findAnnunciator(snap.Annunciators, "ENG_FLAMEOUT"); !ok || !ann.Lit {
			t.Fatal("expected ENG_FLAMEOUT annunciator lit")
		}
	})

	t.Run("fuel shutoff valve closed triggers flameout", func(t *testing.T) {
		t.Parallel()
		plant := vehiclesim.DefaultJetSystemsPlant()
		if _, err := plant.QuickStartReadyForTakeoff(); err != nil {
			t.Fatalf("quick start: %v", err)
		}
		plant.Fluid.Valves["valve_fuel_shutoff_r"].OpenFraction = 0
		stepN(t, plant, 2, 0.1, env, nil)
		if !plant.Engines[1].Flameout || plant.Engines[1].Running {
			t.Fatalf("expected eng_r flameout after shutoff valve closed")
		}
	})

	t.Run("fuel pump breaker pop triggers flameout", func(t *testing.T) {
		t.Parallel()
		plant := vehiclesim.DefaultJetSystemsPlant()
		if _, err := plant.QuickStartReadyForTakeoff(); err != nil {
			t.Fatalf("quick start: %v", err)
		}
		plant.Power.Breakers["FUEL_PUMP_L"].Pop()
		stepN(t, plant, 2, 0.1, env, nil)
		if !plant.Engines[0].Flameout || plant.Engines[0].Running {
			t.Fatalf("expected eng_l flameout after FUEL_PUMP_L breaker popped")
		}
	})

	t.Run("fuel pipe rupture triggers flameout", func(t *testing.T) {
		t.Parallel()
		plant := vehiclesim.DefaultJetSystemsPlant()
		if _, err := plant.QuickStartReadyForTakeoff(); err != nil {
			t.Fatalf("quick start: %v", err)
		}
		plant.Fluid.Pipes["pipe_fuel_l"].Ruptured = true
		stepN(t, plant, 2, 0.1, env, nil)
		if !plant.Engines[0].Flameout || plant.Engines[0].Running {
			t.Fatalf("expected eng_l flameout after fuel pipe ruptured")
		}
	})

	t.Run("avionics breaker pop kills computer and freezes FBW", func(t *testing.T) {
		t.Parallel()
		plant := vehiclesim.DefaultJetSystemsPlant()
		if _, err := plant.QuickStartReadyForTakeoff(); err != nil {
			t.Fatalf("quick start: %v", err)
		}
		plant.Power.Breakers["AVIONICS_FC"].Pop()
		if err := plant.Deck.SetAxis2D("stick", 1.0, 1.0); err != nil {
			t.Fatalf("set stick: %v", err)
		}
		if err := plant.Deck.SetDetent("flaps", 2); err != nil {
			t.Fatalf("set flaps: %v", err)
		}
		snap := stepN(t, plant, 10, 0.1, env, nil)
		if snap.ComputerOnline {
			t.Fatal("expected ComputerOnline=false after AVIONICS_FC breaker popped")
		}
		if deg := snap.ControlSurfaces["aileron_l"]; math.Abs(deg) > 1e-6 {
			t.Fatalf("expected aileron_l frozen at 0 deg, got %.2f deg", deg)
		}
		if deg := snap.ControlSurfaces["flap_l"]; math.Abs(deg) > 1e-6 {
			t.Fatalf("expected flap_l frozen at 0 deg, got %.2f deg", deg)
		}
	})

	t.Run("hydraulic pipe rupture freezes flaps while electric canopy works", func(t *testing.T) {
		t.Parallel()
		plant := vehiclesim.DefaultJetSystemsPlant()
		if _, err := plant.QuickStartReadyForTakeoff(); err != nil {
			t.Fatalf("quick start: %v", err)
		}
		plant.Fluid.Pipes["pipe_hyd_main"].Ruptured = true
		if err := plant.Deck.SetDetent("flaps", 2); err != nil {
			t.Fatalf("set flaps: %v", err)
		}
		if err := plant.Deck.SetToggle("canopy", true); err != nil {
			t.Fatalf("open canopy: %v", err)
		}
		snap := stepN(t, plant, 25, 0.2, env, nil)
		if p := snap.Fluid.NodePressuresBar["hyd_manifold"]; p > 5.0 {
			t.Fatalf("expected collapsed hyd_manifold pressure, got %.2f bar", p)
		}
		if deg := snap.ControlSurfaces["flap_l"]; math.Abs(deg) > 0.1 {
			t.Fatalf("expected hydraulic flap_l frozen, got %.2f deg", deg)
		}
		if deg := snap.ControlSurfaces["canopy"]; deg < 40.0 {
			t.Fatalf("expected electric canopy open (~42 deg), got %.2f deg", deg)
		}
	})

	t.Run("severing battery cable collapses bus voltage", func(t *testing.T) {
		t.Parallel()
		plant := vehiclesim.DefaultJetSystemsPlant()
		if err := plant.Deck.SetToggle("master_batt", true); err != nil {
			t.Fatalf("master_batt on: %v", err)
		}
		snap := stepN(t, plant, 2, 0.1, env, nil)
		if v := snap.Power.Buses["bus_main"].VoltageV; v < 26.0 {
			t.Fatalf("expected energized bus_main, got %.2f V", v)
		}
		plant.Power.Cables["cable_batt_main"].Severed = true
		snap = stepN(t, plant, 2, 0.1, env, nil)
		if v := snap.Power.Buses["bus_main"].VoltageV; v > 0.1 {
			t.Fatalf("expected collapsed bus_main voltage after cable sever, got %.2f V", v)
		}
	})
}

func TestExternalHILOverride(t *testing.T) {
	t.Parallel()

	plant := vehiclesim.DefaultJetSystemsPlant()
	env := vehiclesim.StandardAmbientEnv()
	if _, err := plant.QuickStartReadyForTakeoff(); err != nil {
		t.Fatalf("quick start: %v", err)
	}

	hil := &vehiclesim.ExternalHILOverride{
		Active:           true,
		Source:           "nullpunkt-trace-vsim",
		ThrottleOverride: 0.85,
		PitchOverride:    0.5,
		RollOverride:     -0.6,
		YawOverride:      0.4,
		FlapOverride:     20.0,
		FaultActive:      true,
		FaultReason:      "SPI_IMU_CRC_MISMATCH",
	}

	snap := stepN(t, plant, 25, 0.2, env, hil)
	if deg := snap.ControlSurfaces["flap_l"]; math.Abs(deg-20.0) > 0.5 {
		t.Fatalf("HIL flap_l = %.2f deg, want 20.0 deg", deg)
	}
	if deg := snap.ControlSurfaces["aileron_l"]; math.Abs(deg-(-15.0)) > 0.5 {
		t.Fatalf("HIL aileron_l = %.2f deg, want -15.0 deg", deg)
	}
	if snap.TotalThrustN < 100000.0 {
		t.Fatalf("HIL throttle thrust = %.1f N, want >= 100000 N", snap.TotalThrustN)
	}
	foundFaultEvent := false
	for _, ev := range snap.Events {
		if strings.Contains(ev, "SPI_IMU_CRC_MISMATCH") {
			foundFaultEvent = true
			break
		}
	}
	if !foundFaultEvent {
		t.Fatalf("expected HIL fault event in %v", snap.Events)
	}

	// Pop AVIONICS_FC breaker -> HIL override must cease immediately.
	plant.Power.Breakers["AVIONICS_FC"].Pop()
	hil.FlapOverride = 0.0
	hil.RollOverride = 1.0
	snap = stepN(t, plant, 10, 0.2, env, hil)
	if snap.ComputerOnline {
		t.Fatal("expected ComputerOnline=false after AVIONICS_FC pop")
	}
	if deg := snap.ControlSurfaces["flap_l"]; math.Abs(deg-20.0) > 0.5 {
		t.Fatalf("expected flap_l held at 20.0 deg when computer offline, got %.2f deg", deg)
	}
}

func TestMarineVesselEndToEnd(t *testing.T) {
	t.Parallel()

	plant := vehiclesim.DefaultMarineVesselPlant()
	env := vehiclesim.StandardAmbientEnv()

	// 1. Cold-and-dark baseline.
	snap := stepN(t, plant, 2, 0.2, env, nil)
	if v := snap.Power.Buses["bus_48v_main"].VoltageV; v > 0.1 {
		t.Fatalf("cold marine 48V bus = %.2f V, want ~0 V", v)
	}

	// 2. Energize 48V main bus, nav bus, fuel pump, and start twin marine diesels.
	for _, sw := range []string{"master_48v", "nav_bus", "fuel_pump"} {
		if err := plant.Deck.SetToggle(sw, true); err != nil {
			t.Fatalf("toggle %s: %v", sw, err)
		}
	}
	if err := plant.Deck.LiftGuard("eng_start", true); err != nil {
		t.Fatalf("lift guard eng_start: %v", err)
	}
	if err := plant.Deck.SetToggle("eng_start", true); err != nil {
		t.Fatalf("toggle eng_start: %v", err)
	}
	if err := plant.Deck.SetAnalog("throttle", 0.6); err != nil {
		t.Fatalf("set throttle: %v", err)
	}

	snap = stepN(t, plant, 30, 0.2, env, nil)
	if !snap.ComputerOnline {
		t.Fatal("expected marine nav computer online")
	}
	if v := snap.Power.Buses["bus_48v_main"].VoltageV; v < 48.0 {
		t.Fatalf("marine 48V bus = %.2f V, want >= 48 V", v)
	}
	for _, eng := range plant.Engines {
		if !eng.Running {
			t.Fatalf("marine diesel %s not running (RPM=%.0f)", eng.ID, eng.CurrentRPM)
		}
	}
	if snap.TotalThrustN <= 0 {
		t.Fatalf("expected positive marine thrust, got %.1f N", snap.TotalThrustN)
	}

	// 3. Transfer ballast port -> starboard and verify lateral 3D CG shift (+Y).
	cgYBefore := snap.FluidCG_M[1]
	if err := plant.Deck.SetAnalog("ballast_trim", 1.0); err != nil {
		t.Fatalf("set ballast_trim: %v", err)
	}
	snap = stepN(t, plant, 25, 0.2, env, nil)
	cgYAfter := snap.FluidCG_M[1]
	if cgYAfter <= cgYBefore+0.01 {
		t.Fatalf("expected starboard lateral CG shift: before=%.4f m after=%.4f m", cgYBefore, cgYAfter)
	}

	// 4. Turn helm wheel -> verify rudder and azimuth pod yaw deflect with 4x4 transforms.
	if err := plant.Deck.SetAnalog("helm_wheel", 0.8); err != nil {
		t.Fatalf("set helm_wheel: %v", err)
	}
	snap = stepN(t, plant, 20, 0.2, env, nil)
	if deg := snap.ControlSurfaces["rudder_main"]; math.Abs(deg-28.0) > 1.0 {
		t.Fatalf("rudder_main = %.2f deg, want ~28.0 deg", deg)
	}
	if deg := snap.ControlSurfaces["azimuth_pod_yaw"]; math.Abs(deg-72.0) > 1.5 {
		t.Fatalf("azimuth_pod_yaw = %.2f deg, want ~72.0 deg", deg)
	}
	if snap.Kinematics.PartTransforms["hull_rudder"] == kinematics.IdentityMat4() {
		t.Fatal("expected non-identity 4x4 transform for hull_rudder")
	}
	if snap.Kinematics.PartTransforms["azimuth_pod"] == kinematics.IdentityMat4() {
		t.Fatal("expected non-identity 4x4 transform for azimuth_pod")
	}
}

func TestQuickStartAndValidation(t *testing.T) {
	t.Parallel()

	plant := vehiclesim.DefaultJetSystemsPlant()
	for _, dt := range []float64{0, -0.1, math.NaN(), math.Inf(1)} {
		if _, err := plant.Step(dt, vehiclesim.StandardAmbientEnv(), nil); !errors.Is(err, vehiclesim.ErrInvalidTimeStep) {
			t.Fatalf("Step(%v) error = %v, want ErrInvalidTimeStep", dt, err)
		}
	}

	marine := vehiclesim.DefaultMarineVesselPlant()
	snap, err := marine.QuickStartReadyForTakeoff()
	if err != nil {
		t.Fatalf("marine QuickStartReadyForTakeoff: %v", err)
	}
	if !snap.ComputerOnline {
		t.Fatal("expected marine computer online after QuickStartReadyForTakeoff")
	}
	for _, eng := range marine.Engines {
		if !eng.Running {
			t.Fatalf("expected marine engine %s running after QuickStartReadyForTakeoff", eng.ID)
		}
	}
}

func TestConcurrentQuickStartAndStepRaceSafe(t *testing.T) {
	t.Parallel()

	plant := vehiclesim.DefaultJetSystemsPlant()
	env := vehiclesim.StandardAmbientEnv()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if _, err := plant.QuickStartReadyForTakeoff(); err != nil {
			t.Errorf("QuickStartReadyForTakeoff: %v", err)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 15; i++ {
			if _, err := plant.Step(0.05, env, nil); err != nil {
				t.Errorf("concurrent Step: %v", err)
				return
			}
		}
	}()
	wg.Wait()
}
