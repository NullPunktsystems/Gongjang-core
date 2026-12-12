package fluidnet_test

import (
	"errors"
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/fluidnet"
)

func TestDarcyWeisbachLaminarAndTurbulentDrop(t *testing.T) {
	t.Parallel()

	t.Run("laminar hagen-poiseuille exact", func(t *testing.T) {
		t.Parallel()
		props, err := fluidnet.Properties(fluidnet.HydraulicMIL5606)
		if err != nil {
			t.Fatalf("properties: %v", err)
		}
		// Small flow in 10mm pipe with viscous hydraulic fluid -> Re < 2300.
		dropBar, vel, re, f, err := fluidnet.DarcyWeisbachDropBar(props, 10.0, 5.0, 0.0015, 2.0)
		if err != nil {
			t.Fatalf("DarcyWeisbachDropBar: %v", err)
		}
		if re >= 2300.0 || re <= 0 {
			t.Fatalf("expected laminar Re in (0, 2300), got %.2f", re)
		}
		wantF := 64.0 / re
		if math.Abs(f-wantF) > 1e-9 {
			t.Errorf("laminar f = %.8f, want %.8f", f, wantF)
		}
		// Hagen-Poiseuille analytical check: dP = 128 * mu * L * Q / (pi * D^4).
		qM3S := 2.0 / 60000.0
		d := 0.010
		wantDPBar := (128.0 * props.ViscosityPaS * 5.0 * qM3S / (math.Pi * math.Pow(d, 4))) * 1e-5
		if math.Abs(dropBar-wantDPBar) > 1e-6 {
			t.Errorf("dropBar = %.6f, want %.6f (vel=%.3f m/s)", dropBar, wantDPBar, vel)
		}
	})

	t.Run("turbulent haaland pipe drop", func(t *testing.T) {
		t.Parallel()
		props, err := fluidnet.Properties(fluidnet.JetA1)
		if err != nil {
			t.Fatalf("properties: %v", err)
		}
		// High flow 60 LPM in 16mm drawn stainless pipe -> turbulent Re > 4000.
		dropBar, vel, re, f, err := fluidnet.DarcyWeisbachDropBar(props, 16.0, 10.0, 0.0015, 60.0)
		if err != nil {
			t.Fatalf("DarcyWeisbachDropBar: %v", err)
		}
		if re < 4000.0 {
			t.Fatalf("expected turbulent Re >= 4000, got %.1f", re)
		}
		if f < 0.01 || f > 0.05 {
			t.Errorf("unexpected turbulent friction factor f=%.5f", f)
		}
		if dropBar <= 0 || vel <= 0 {
			t.Errorf("expected positive drop and velocity, got drop=%.4f bar, vel=%.3f m/s", dropBar, vel)
		}
	})
}

func TestTankDrainageAndLive3DCGShift(t *testing.T) {
	t.Parallel()

	net := fluidnet.NewFluidNetwork(fluidnet.JetA1)
	if err := net.AddTank(&fluidnet.Tank{
		ID:             "TANK_FWD",
		Fluid:          fluidnet.JetA1,
		CapacityLiters: 500.0,
		LevelLiters:    200.0,
		PositionM:      [3]float64{4.0, 0.0, 0.0},
		Vented:         true,
	}); err != nil {
		t.Fatalf("add fwd tank: %v", err)
	}
	if err := net.AddTank(&fluidnet.Tank{
		ID:             "TANK_AFT",
		Fluid:          fluidnet.JetA1,
		CapacityLiters: 500.0,
		LevelLiters:    200.0,
		PositionM:      [3]float64{-4.0, 0.0, 0.0},
		Vented:         true,
	}); err != nil {
		t.Fatalf("add aft tank: %v", err)
	}
	if err := net.AddPump(&fluidnet.Pump{
		ID:              "BOOST_FWD",
		SourceTankID:    "TANK_FWD",
		OutletNode:      "N_MANIFOLD",
		MaxHeadBar:      3.5,
		MaxFlowLPM:      120.0,
		NominalPowerW:   420.0,
		NominalVoltageV: 28.0,
		Powered:         true,
		Enabled:         true,
	}); err != nil {
		t.Fatalf("add pump: %v", err)
	}
	if err := net.AddPipe(&fluidnet.Pipe{
		ID:             "FEED_LINE",
		FromNode:       "N_MANIFOLD",
		ToNode:         "N_ENGINE",
		InnerDiamMM:    20.0,
		LengthM:        4.0,
		RoughnessMM:    0.0015,
		WallMaterial:   "316L Stainless",
		MaxPressureBar: 10.0,
	}); err != nil {
		t.Fatalf("add pipe: %v", err)
	}
	if err := net.AddConsumer(&fluidnet.Consumer{
		ID:             "TURBINE_1",
		InletNode:      "N_ENGINE",
		DemandFlowLPM:  30.0, // 0.5 L/s
		MinPressureBar: 1.5,
	}); err != nil {
		t.Fatalf("add consumer: %v", err)
	}

	// Initially equal mass at x=+4 and x=-4 -> CG_x == 0.
	var snap *fluidnet.FluidSnapshot
	var err error
	for range 60 {
		snap, err = net.Step(1.0) // 60 s at 30 LPM drains 30 L from forward tank
		if err != nil {
			t.Fatalf("step: %v", err)
		}
	}

	if snap.Consumers["TURBINE_1"].Starved {
		t.Fatal("expected TURBINE_1 fed nominally, not starved")
	}
	fwdLevel := snap.Tanks["TANK_FWD"].LevelLiters
	if math.Abs(fwdLevel-170.0) > 1.5 {
		t.Errorf("TANK_FWD LevelLiters = %.2f, want ~170.0", fwdLevel)
	}
	// Forward tank drained -> CG_x must shift aft (negative)!
	if snap.FluidCGM[0] >= -0.2 {
		t.Errorf("expected CG_x to shift aft (< -0.2m), got %.4fm", snap.FluidCGM[0])
	}
	if snap.Pumps["BOOST_FWD"].DrawAmps <= 0 {
		t.Errorf("expected positive pump electrical DrawAmps, got %.3f", snap.Pumps["BOOST_FWD"].DrawAmps)
	}
}

func TestPumpPowerOffValveCutoffEmptyTankAndPipeRuptureStarvation(t *testing.T) {
	t.Parallel()

	buildNet := func() (*fluidnet.FluidNetwork, *fluidnet.Tank, *fluidnet.Pump, *fluidnet.Valve, *fluidnet.Pipe) {
		net := fluidnet.NewFluidNetwork(fluidnet.JetA1)
		tank := &fluidnet.Tank{
			ID:             "MAIN_TANK",
			Fluid:          fluidnet.JetA1,
			CapacityLiters: 100.0,
			LevelLiters:    50.0,
			PositionM:      [3]float64{0, 0, 0},
			Vented:         true,
		}
		pump := &fluidnet.Pump{
			ID:              "BOOST_PUMP",
			SourceTankID:    "MAIN_TANK",
			OutletNode:      "N_PUMP_OUT",
			MaxHeadBar:      4.0,
			MaxFlowLPM:      80.0,
			NominalPowerW:   280.0,
			NominalVoltageV: 28.0,
			Powered:         true,
			Enabled:         true,
		}
		valve := &fluidnet.Valve{
			ID:           "FIREWALL_SHUTOFF",
			Kind:         fluidnet.ValveShutoff,
			FromNode:     "N_PUMP_OUT",
			ToNode:       "N_VALVE_OUT",
			OpenFraction: 1.0,
			Cv:           15.0,
		}
		pipe := &fluidnet.Pipe{
			ID:             "MAIN_FEED",
			FromNode:       "N_VALVE_OUT",
			ToNode:         "N_ENG",
			InnerDiamMM:    16.0,
			LengthM:        3.0,
			RoughnessMM:    0.0015,
			MaxPressureBar: 2.5, // intentionally low to verify burst warning too
		}
		cons := &fluidnet.Consumer{
			ID:             "ENGINE",
			InletNode:      "N_ENG",
			DemandFlowLPM:  20.0,
			MinPressureBar: 1.5,
		}
		_ = net.AddTank(tank)
		_ = net.AddPump(pump)
		_ = net.AddValve(valve)
		_ = net.AddPipe(pipe)
		_ = net.AddConsumer(cons)
		return net, tank, pump, valve, pipe
	}

	t.Run("nominal fed and burst warning check", func(t *testing.T) {
		t.Parallel()
		net, _, _, _, _ := buildNet()
		snap, err := net.Step(0.5)
		if err != nil {
			t.Fatalf("step: %v", err)
		}
		if snap.Consumers["ENGINE"].Starved {
			t.Fatalf("expected ENGINE fed nominally, P=%.3f bar, Q=%.2f LPM",
				snap.Consumers["ENGINE"].InletPressureBar, snap.Consumers["ENGINE"].ActualFlowLPM)
		}
		if !snap.Pipes["MAIN_FEED"].BurstWarning {
			t.Errorf("expected BurstWarning when pressure %.2f > MaxPressureBar 2.5",
				snap.Pipes["MAIN_FEED"].MaxNodePressureBar)
		}
	})

	t.Run("unpowered pump starves consumer", func(t *testing.T) {
		t.Parallel()
		net, _, pump, _, _ := buildNet()
		pump.Powered = false
		snap, err := net.Step(0.5)
		if err != nil {
			t.Fatalf("step: %v", err)
		}
		if !snap.Consumers["ENGINE"].Starved {
			t.Error("expected ENGINE starved when pump unpowered")
		}
		if snap.Pumps["BOOST_PUMP"].DrawAmps != 0 {
			t.Errorf("expected 0 DrawAmps when pump unpowered, got %.2f", snap.Pumps["BOOST_PUMP"].DrawAmps)
		}
	})

	t.Run("closed shutoff valve starves consumer", func(t *testing.T) {
		t.Parallel()
		net, _, _, valve, _ := buildNet()
		valve.OpenFraction = 0.0
		snap, err := net.Step(0.5)
		if err != nil {
			t.Fatalf("step: %v", err)
		}
		if !snap.Consumers["ENGINE"].Starved {
			t.Error("expected ENGINE starved when shutoff valve closed")
		}
		if snap.Consumers["ENGINE"].ActualFlowLPM > 1e-3 {
			t.Errorf("expected ~0 flow past closed shutoff valve, got %.4f", snap.Consumers["ENGINE"].ActualFlowLPM)
		}
	})

	t.Run("empty tank causes cavitation and starvation", func(t *testing.T) {
		t.Parallel()
		net, tank, _, _, _ := buildNet()
		tank.LevelLiters = 0.0
		snap, err := net.Step(0.5)
		if err != nil {
			t.Fatalf("step: %v", err)
		}
		if !snap.Pumps["BOOST_PUMP"].Cavitating {
			t.Error("expected pump Cavitating on empty source tank")
		}
		if !snap.Consumers["ENGINE"].Starved {
			t.Error("expected ENGINE starved on empty source tank")
		}
	})

	t.Run("ruptured pipe collapses pressure and starves consumer", func(t *testing.T) {
		t.Parallel()
		net, _, _, _, pipe := buildNet()
		pipe.Ruptured = true
		snap, err := net.Step(0.5)
		if err != nil {
			t.Fatalf("step: %v", err)
		}
		if !snap.Consumers["ENGINE"].Starved {
			t.Error("expected ENGINE starved when feed pipe ruptured")
		}
		if snap.NodePressuresBar["N_ENG"] > 0.2 {
			t.Errorf("expected pressure collapse at ruptured pipe downstream, got %.3f bar",
				snap.NodePressuresBar["N_ENG"])
		}
	})
}

func TestMarineBallastAndFuelCrossfeedTransfer(t *testing.T) {
	t.Parallel()

	// Marine vessel port-to-starboard seawater ballast trim transfer:
	// Port tank (y = -3m) pumps through crossfeed valve to Starboard tank (y = +3m).
	net := fluidnet.NewFluidNetwork(fluidnet.Seawater)
	if err := net.AddTank(&fluidnet.Tank{
		ID:             "BALLAST_PORT",
		Fluid:          fluidnet.Seawater,
		CapacityLiters: 2000.0,
		LevelLiters:    1500.0,
		PositionM:      [3]float64{0.0, -3.0, -1.0},
		Vented:         true,
	}); err != nil {
		t.Fatalf("add port tank: %v", err)
	}
	if err := net.AddTank(&fluidnet.Tank{
		ID:             "BALLAST_STBD",
		Fluid:          fluidnet.Seawater,
		CapacityLiters: 2000.0,
		LevelLiters:    500.0,
		PositionM:      [3]float64{0.0, 3.0, -1.0},
		Vented:         true,
	}); err != nil {
		t.Fatalf("add stbd tank: %v", err)
	}
	if err := net.AddPump(&fluidnet.Pump{
		ID:              "TRIM_PUMP",
		SourceTankID:    "BALLAST_PORT",
		OutletNode:      "N_XFER",
		MaxHeadBar:      2.5,
		MaxFlowLPM:      300.0,
		NominalPowerW:   1200.0,
		NominalVoltageV: 48.0,
		Powered:         true,
		Enabled:         true,
	}); err != nil {
		t.Fatalf("add trim pump: %v", err)
	}
	if err := net.AddValve(&fluidnet.Valve{
		ID:           "XFEED_VALVE",
		Kind:         fluidnet.ValveCrossfeed,
		FromNode:     "N_XFER",
		ToNode:       "BALLAST_STBD",
		OpenFraction: 1.0,
		Cv:           25.0,
	}); err != nil {
		t.Fatalf("add xfeed valve: %v", err)
	}

	// Initial CG_y = (1500*(-3) + 500*(+3)) / 2000 = -1.5m (heavy port list).
	var snap *fluidnet.FluidSnapshot
	var err error
	for range 60 {
		snap, err = net.Step(1.0)
		if err != nil {
			t.Fatalf("step: %v", err)
		}
	}

	portAfter := snap.Tanks["BALLAST_PORT"].LevelLiters
	stbdAfter := snap.Tanks["BALLAST_STBD"].LevelLiters
	if portAfter >= 1500.0 {
		t.Errorf("expected port ballast to decrease, got %.2f L", portAfter)
	}
	if stbdAfter <= 500.0 {
		t.Errorf("expected starboard ballast to increase, got %.2f L", stbdAfter)
	}
	// Total fluid volume conserved (no external consumers or leaks).
	if math.Abs((portAfter+stbdAfter)-2000.0) > 1.0 {
		t.Errorf("ballast volume not conserved: port=%.2f + stbd=%.2f = %.2f, want 2000",
			portAfter, stbdAfter, portAfter+stbdAfter)
	}
	// Lateral CG shifted toward starboard (less negative than -1.5m).
	if snap.FluidCGM[1] <= -1.4 {
		t.Errorf("expected lateral CG_y to shift toward starboard (> -1.4m), got %.4fm", snap.FluidCGM[1])
	}
}

func TestValidationRejectsNonFiniteInputs(t *testing.T) {
	t.Parallel()

	net := fluidnet.NewFluidNetwork(fluidnet.Diesel)
	if _, err := net.Step(0); !errors.Is(err, fluidnet.ErrInvalidTimeStep) {
		t.Errorf("dt=0 err = %v, want ErrInvalidTimeStep", err)
	}
	if _, err := net.Step(math.NaN()); !errors.Is(err, fluidnet.ErrInvalidTimeStep) {
		t.Errorf("dt=NaN err = %v, want ErrInvalidTimeStep", err)
	}
	if _, err := net.Step(math.Inf(-1)); !errors.Is(err, fluidnet.ErrInvalidTimeStep) {
		t.Errorf("dt=-Inf err = %v, want ErrInvalidTimeStep", err)
	}

	_ = net.AddTank(&fluidnet.Tank{
		ID:             "BAD_TANK",
		Fluid:          fluidnet.Diesel,
		CapacityLiters: 100.0,
		LevelLiters:    math.NaN(),
	})
	if _, err := net.Step(0.1); !errors.Is(err, fluidnet.ErrInvalidParam) {
		t.Errorf("NaN tank level err = %v, want ErrInvalidParam", err)
	}
}

func TestRupturedTankPipeDrainsTankAndSharedManifoldTanksConserveFlow(t *testing.T) {
	t.Parallel()

	// 1. Rupturing a pipe directly attached to a pressurized tank node must drain the tank.
	net := fluidnet.NewFluidNetwork(fluidnet.JetA1)
	if err := net.AddTank(&fluidnet.Tank{
		ID:             "PRESS_TANK",
		Fluid:          fluidnet.JetA1,
		CapacityLiters: 200.0,
		LevelLiters:    120.0,
		PressurizedBar: 1.5,
		Vented:         false,
	}); err != nil {
		t.Fatalf("add tank: %v", err)
	}
	if err := net.AddPipe(&fluidnet.Pipe{
		ID:          "DIRECT_LINE",
		FromNode:    "PRESS_TANK",
		ToNode:      "N_OUT",
		InnerDiamMM: 16.0,
		LengthM:     2.0,
		Ruptured:    true,
	}); err != nil {
		t.Fatalf("add pipe: %v", err)
	}
	snap, err := net.Step(1.0)
	if err != nil {
		t.Fatalf("step ruptured tank pipe: %v", err)
	}
	if snap.Tanks["PRESS_TANK"].LevelLiters >= 120.0 || snap.Tanks["PRESS_TANK"].NetFlowLPM >= 0 {
		t.Fatalf("expected ruptured direct tank pipe to drain PRESS_TANK, got level=%.2f netFlow=%.2f",
			snap.Tanks["PRESS_TANK"].LevelLiters, snap.Tanks["PRESS_TANK"].NetFlowLPM)
	}

	// 2. Two parallel header tanks sharing the same NodeID must both drain instead of overwriting one tank.
	net2 := fluidnet.NewFluidNetwork(fluidnet.JetA1)
	_ = net2.AddTank(&fluidnet.Tank{
		ID: "HDR_A", NodeID: "N_HDR", Fluid: fluidnet.JetA1,
		CapacityLiters: 100.0, LevelLiters: 50.0, PressurizedBar: 2.0,
	})
	_ = net2.AddTank(&fluidnet.Tank{
		ID: "HDR_B", NodeID: "N_HDR", Fluid: fluidnet.JetA1,
		CapacityLiters: 100.0, LevelLiters: 50.0, PressurizedBar: 2.0,
	})
	_ = net2.AddPipe(&fluidnet.Pipe{
		ID: "HDR_FEED", FromNode: "N_HDR", ToNode: "N_CONS", InnerDiamMM: 20.0, LengthM: 2.0,
	})
	_ = net2.AddConsumer(&fluidnet.Consumer{
		ID: "ENG", InletNode: "N_CONS", DemandFlowLPM: 24.0, MinPressureBar: 1.0,
	})
	snap2, err := net2.Step(60.0) // 60 s at 24 LPM = 24 L total (12 L from each parallel tank)
	if err != nil {
		t.Fatalf("step shared-node tanks: %v", err)
	}
	levA := snap2.Tanks["HDR_A"].LevelLiters
	levB := snap2.Tanks["HDR_B"].LevelLiters
	if math.Abs(levA-38.0) > 1.0 || math.Abs(levB-38.0) > 1.0 {
		t.Fatalf("expected equal drainage across shared-node tanks (~38L each), got A=%.2f B=%.2f", levA, levB)
	}
}
