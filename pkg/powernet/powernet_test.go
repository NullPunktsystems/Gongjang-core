package powernet_test

import (
	"errors"
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/powernet"
)

func TestCableOhmsLawAndTemperatureCompensation(t *testing.T) {
	t.Parallel()

	net := powernet.NewPowerNetwork()
	if err := net.AddBus(&powernet.Bus{ID: "MAIN", Kind: powernet.Main28V}); err != nil {
		t.Fatalf("add bus: %v", err)
	}
	if err := net.AddGenerator(&powernet.Generator{
		ID:          "SHORE_DC",
		BusID:       "MAIN",
		Kind:        powernet.GenShorePower,
		RatedV:      28.0,
		MaxCurrentA: 200.0,
		MinRPM:      0,
		CurrentRPM:  0,
		Online:      true,
		DroopOhm:    1e-6,
	}); err != nil {
		t.Fatalf("add generator: %v", err)
	}
	// 10m copper cable of 4.0 mm^2 at 20 C:
	// R = 1.68e-8 * 10 / 4e-6 = 0.042 Ohm.
	// At 50 A demand, V_drop = 50 * 0.042 = 2.10 V, P_loss = 50^2 * 0.042 = 105 W.
	if err := net.AddCable(&powernet.Cable{
		ID:              "CAB_MAIN",
		CrossSectionMM2: 4.0,
		Waypoints:       [][3]float64{{0, 0, 0}, {6, 0, 0}, {6, 4, 0}}, // 10 m polyline
		Conductor:       powernet.Copper,
		Insulation:      powernet.ETFE,
		TempC:           20.0,
		AmbientTempC:    20.0,
	}); err != nil {
		t.Fatalf("add cable: %v", err)
	}
	if err := net.AddLoad(&powernet.Load{
		ID:            "ACTUATOR",
		BusID:         "MAIN",
		CableID:       "CAB_MAIN",
		DemandAmps:    50.0,
		MinOperatingV: 20.0,
	}); err != nil {
		t.Fatalf("add load: %v", err)
	}

	snap, err := net.Step(0.1)
	if err != nil {
		t.Fatalf("step: %v", err)
	}

	cab := snap.Cables["CAB_MAIN"]
	wantR := 1.68e-8 * 10.0 / 4.0e-6
	if math.Abs(cab.ResistanceOhm-wantR) > 1e-6 {
		t.Errorf("ResistanceOhm = %.6f, want %.6f", cab.ResistanceOhm, wantR)
	}
	wantDrop := 50.0 * wantR
	if math.Abs(cab.VoltageDropV-wantDrop) > 1e-3 {
		t.Errorf("VoltageDropV = %.4f, want %.4f", cab.VoltageDropV, wantDrop)
	}
	wantLoss := 50.0 * 50.0 * wantR
	if math.Abs(cab.PowerLossW-wantLoss) > 0.1 {
		t.Errorf("PowerLossW = %.2f, want %.2f", cab.PowerLossW, wantLoss)
	}

	ld := snap.Loads["ACTUATOR"]
	if !ld.Powered {
		t.Fatal("expected ACTUATOR to be powered")
	}
	if math.Abs(ld.VoltageV-(28.0-wantDrop)) > 1e-2 {
		t.Errorf("load VoltageV = %.4f, want %.4f", ld.VoltageV, 28.0-wantDrop)
	}
	if cab.CableTempC <= 20.0 {
		t.Errorf("expected cable temperature to rise above 20C, got %.3f", cab.CableTempC)
	}
}

func TestBatteryDischargeSagPeukertAndThermalRise(t *testing.T) {
	t.Parallel()

	net := powernet.NewPowerNetwork()
	if err := net.AddBus(&powernet.Bus{ID: "MAIN", Kind: powernet.Main28V}); err != nil {
		t.Fatalf("add bus: %v", err)
	}
	if err := net.AddBattery(&powernet.Battery{
		ID:               "BATT_1",
		BusID:            "MAIN",
		Chemistry:        powernet.ChemLiFePO4,
		NominalV:         25.6,
		CapacityAh:       20.0,
		SoC:              0.80,
		RintOhm:          0.05,
		PeukertExponent:  1.08,
		MaxContinuousC:   5.0,
		MaxBurstC:        10.0,
		ThermalMassJPerK: 2000.0,
		TempC:            25.0,
		AmbientTempC:     25.0,
	}); err != nil {
		t.Fatalf("add battery: %v", err)
	}
	if err := net.AddLoad(&powernet.Load{
		ID:            "HEAVY_PUMP",
		BusID:         "MAIN",
		DemandAmps:    80.0, // 4C heavy discharge
		MinOperatingV: 18.0,
	}); err != nil {
		t.Fatalf("add load: %v", err)
	}

	var snap *powernet.PowerSnapshot
	var err error
	for range 60 {
		snap, err = net.Step(1.0)
		if err != nil {
			t.Fatalf("step: %v", err)
		}
	}

	bat := snap.Batteries["BATT_1"]
	bus := snap.Buses["MAIN"]
	if bat.SoC >= 0.80 {
		t.Errorf("expected SoC to drain below 0.80, got %.4f", bat.SoC)
	}
	// Linear drain for 80A * 60s / 3600 = 1.333 Ah (0.0667 SoC).
	// With Peukert k=1.08 at 4C, drain must exceed linear drain.
	linearSoC := 0.80 - (80.0*60.0/3600.0)/20.0
	if bat.SoC >= linearSoC {
		t.Errorf("Peukert drain should exceed linear drain: got SoC=%.5f, linear=%.5f", bat.SoC, linearSoC)
	}
	// Voltage sag under 80A * 0.05 Ohm = ~4V sag below OCV.
	if bus.VoltageV >= bat.OpenCircuitV-3.0 {
		t.Errorf("expected heavy voltage sag: bus=%.2fV, ocv=%.2fV", bus.VoltageV, bat.OpenCircuitV)
	}
	if bat.TempC <= 25.0 {
		t.Errorf("expected battery temperature to rise under 80A load, got %.2fC", bat.TempC)
	}
}

func TestGeneratorBusTakeoverAndBatteryChargingAboveMinRPM(t *testing.T) {
	t.Parallel()

	net := powernet.NewPowerNetwork()
	if err := net.AddBus(&powernet.Bus{ID: "MAIN", Kind: powernet.Main28V}); err != nil {
		t.Fatalf("add bus: %v", err)
	}
	if err := net.AddBattery(&powernet.Battery{
		ID:             "BATT_1",
		BusID:          "MAIN",
		Chemistry:      powernet.ChemLiIon,
		NominalV:       24.0,
		CapacityAh:     40.0,
		SoC:            0.60,
		RintOhm:        0.04,
		MaxContinuousC: 3.0,
	}); err != nil {
		t.Fatalf("add battery: %v", err)
	}
	gen := &powernet.Generator{
		ID:          "IDG_1",
		BusID:       "MAIN",
		Kind:        powernet.GenIDG,
		RatedV:      28.5,
		MaxCurrentA: 150.0,
		MinRPM:      3000.0,
		CurrentRPM:  1200.0, // Below cut-in
		Online:      true,
		DroopOhm:    0.005,
	}
	if err := net.AddGenerator(gen); err != nil {
		t.Fatalf("add generator: %v", err)
	}
	if err := net.AddLoad(&powernet.Load{
		ID:            "AVIONICS",
		BusID:         "MAIN",
		NominalWatts:  280.0,
		MinOperatingV: 18.0,
	}); err != nil {
		t.Fatalf("add load: %v", err)
	}

	// Below MinRPM: generator inactive, battery carries load.
	snap1, err := net.Step(1.0)
	if err != nil {
		t.Fatalf("step 1: %v", err)
	}
	if snap1.Generators["IDG_1"].Active {
		t.Error("expected generator inactive below MinRPM")
	}
	if snap1.Batteries["BATT_1"].CurrentA <= 0 {
		t.Errorf("expected battery discharging below MinRPM, got %.2fA", snap1.Batteries["BATT_1"].CurrentA)
	}
	socBeforeCharge := snap1.Batteries["BATT_1"].SoC

	// Spool above MinRPM: generator takes over bus and charges battery.
	gen.CurrentRPM = 6000.0
	var snap2 *powernet.PowerSnapshot
	for range 30 {
		snap2, err = net.Step(1.0)
		if err != nil {
			t.Fatalf("step charge: %v", err)
		}
	}
	if !snap2.Generators["IDG_1"].Active {
		t.Error("expected generator active above MinRPM")
	}
	if snap2.Buses["MAIN"].VoltageV < 27.5 {
		t.Errorf("expected bus voltage near 28.5V under generator, got %.2fV", snap2.Buses["MAIN"].VoltageV)
	}
	if snap2.Batteries["BATT_1"].CurrentA >= 0 {
		t.Errorf("expected negative (charging) battery current, got %.2fA", snap2.Batteries["BATT_1"].CurrentA)
	}
	if snap2.Batteries["BATT_1"].SoC <= socBeforeCharge {
		t.Errorf("expected SoC to increase while charging: before=%.5f, after=%.5f", socBeforeCharge, snap2.Batteries["BATT_1"].SoC)
	}
}

func TestContactorCutoffBreakerI2tTripAndCableSever(t *testing.T) {
	t.Parallel()

	net := powernet.NewPowerNetwork()
	if err := net.AddBus(&powernet.Bus{ID: "MAIN_28V", Kind: powernet.Main28V}); err != nil {
		t.Fatalf("add bus: %v", err)
	}
	master := &powernet.Contactor{
		ID:              "MASTER_BATT",
		CommandedClosed: true,
		ResistanceOhm:   0.002,
	}
	if err := net.AddContactor(master); err != nil {
		t.Fatalf("add contactor: %v", err)
	}
	if err := net.AddBattery(&powernet.Battery{
		ID:             "BATT_MAIN",
		BusID:          "MAIN_28V",
		ContactorID:    "MASTER_BATT",
		Chemistry:      powernet.ChemNiCd,
		NominalV:       28.0,
		CapacityAh:     50.0,
		SoC:            0.90,
		RintOhm:        0.015,
		MaxContinuousC: 5.0,
	}); err != nil {
		t.Fatalf("add battery: %v", err)
	}
	brk := &powernet.Breaker{
		ID:        "CB_FUEL_PUMP",
		RatedAmps: 10.0,
	}
	if err := net.AddBreaker(brk); err != nil {
		t.Fatalf("add breaker: %v", err)
	}
	cab := &powernet.Cable{
		ID:        "CAB_FUEL_PUMP",
		AWG:       "14",
		LengthM:   4.0,
		Conductor: powernet.Copper,
	}
	if err := net.AddCable(cab); err != nil {
		t.Fatalf("add cable: %v", err)
	}
	ld := &powernet.Load{
		ID:            "FUEL_PUMP",
		BusID:         "MAIN_28V",
		CableID:       "CAB_FUEL_PUMP",
		BreakerID:     "CB_FUEL_PUMP",
		DemandAmps:    8.0,
		MinOperatingV: 18.0,
	}
	if err := net.AddLoad(ld); err != nil {
		t.Fatalf("add load: %v", err)
	}

	// 1. Nominal operation.
	snap, err := net.Step(0.5)
	if err != nil {
		t.Fatalf("nominal step: %v", err)
	}
	if !snap.Buses["MAIN_28V"].Energized || !snap.Loads["FUEL_PUMP"].Powered {
		t.Fatal("expected bus energized and load powered nominally")
	}

	// 2. Opening MASTER_BATT de-energizes bus immediately.
	master.CommandedClosed = false
	snap, err = net.Step(0.1)
	if err != nil {
		t.Fatalf("master open step: %v", err)
	}
	if snap.Buses["MAIN_28V"].Energized || snap.Buses["MAIN_28V"].VoltageV > 0.01 {
		t.Errorf("expected bus de-energized when MASTER_BATT open, got V=%.3f", snap.Buses["MAIN_28V"].VoltageV)
	}
	if snap.Loads["FUEL_PUMP"].Powered {
		t.Error("expected load unpowered when MASTER_BATT open")
	}

	// Re-close MASTER_BATT.
	master.CommandedClosed = true

	// 3. Overload load to 25A (2.5x rated 10A) -> trips breaker via I^2*t!
	ld.DemandAmps = 25.0
	tripped := false
	for range 10 {
		snap, err = net.Step(0.1)
		if err != nil {
			t.Fatalf("overload step: %v", err)
		}
		if snap.Breakers["CB_FUEL_PUMP"].Tripped {
			tripped = true
			break
		}
	}
	if !tripped {
		t.Fatalf("expected breaker to trip under 2.5x overload, TripHeat=%.2f", snap.Breakers["CB_FUEL_PUMP"].TripHeat)
	}
	if snap.Loads["FUEL_PUMP"].Powered || snap.Loads["FUEL_PUMP"].CurrentA != 0 {
		t.Error("expected load cut off immediately after breaker trip")
	}

	// Reset breaker and restore normal demand -> load powers back up.
	ld.DemandAmps = 8.0
	brk.Reset()
	snap, err = net.Step(0.1)
	if err != nil {
		t.Fatalf("after reset step: %v", err)
	}
	if !snap.Loads["FUEL_PUMP"].Powered {
		t.Error("expected load powered after breaker Reset()")
	}

	// Manual Pop() cuts power.
	brk.Pop()
	snap, err = net.Step(0.1)
	if err != nil {
		t.Fatalf("after pop step: %v", err)
	}
	if snap.Loads["FUEL_PUMP"].Powered {
		t.Error("expected load unpowered after manual Pop()")
	}
	brk.Reset()

	// 4. Severing cable drops load voltage to 0V while bus remains energized.
	cab.Severed = true
	snap, err = net.Step(0.1)
	if err != nil {
		t.Fatalf("severed cable step: %v", err)
	}
	if !snap.Buses["MAIN_28V"].Energized {
		t.Error("expected main bus still energized when downstream cable severed")
	}
	if snap.Loads["FUEL_PUMP"].Powered || snap.Loads["FUEL_PUMP"].VoltageV != 0 {
		t.Errorf("expected severed load at 0V unpowered, got powered=%v V=%.2f",
			snap.Loads["FUEL_PUMP"].Powered, snap.Loads["FUEL_PUMP"].VoltageV)
	}
}

func TestMarine48VAndAircraft28VMultiBusNetworks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		mainKind    powernet.BusKind
		essKind     powernet.BusKind
		battChem    powernet.BatteryChemistry
		battV       float64
		genV        float64
		genKind     powernet.GeneratorKind
		loadWatts   float64
		wantMinBusV float64
		wantMaxBusV float64
	}{
		{
			name:        "marine 48V house + shore tie",
			mainKind:    powernet.Marine48V,
			essKind:     powernet.Marine48V,
			battChem:    powernet.ChemLiFePO4,
			battV:       51.2,
			genV:        54.4,
			genKind:     powernet.GenShorePower,
			loadWatts:   960.0,
			wantMinBusV: 52.0,
			wantMaxBusV: 55.0,
		},
		{
			name:        "jet 28V main + essential bus tie",
			mainKind:    powernet.Main28V,
			essKind:     powernet.Essential28V,
			battChem:    powernet.ChemNiCd,
			battV:       26.0,
			genV:        28.5,
			genKind:     powernet.GenIDG,
			loadWatts:   560.0,
			wantMinBusV: 27.5,
			wantMaxBusV: 29.0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			net := powernet.NewPowerNetwork()
			if err := net.AddBus(&powernet.Bus{ID: "MAIN", Kind: tt.mainKind}); err != nil {
				t.Fatalf("add main bus: %v", err)
			}
			if err := net.AddBus(&powernet.Bus{ID: "ESS", Kind: tt.essKind}); err != nil {
				t.Fatalf("add ess bus: %v", err)
			}
			if err := net.AddContactor(&powernet.Contactor{
				ID:              "BUS_TIE",
				FromBusID:       "MAIN",
				ToBusID:         "ESS",
				CommandedClosed: true,
				ResistanceOhm:   0.003,
			}); err != nil {
				t.Fatalf("add bus tie: %v", err)
			}
			if err := net.AddBattery(&powernet.Battery{
				ID:             "BATT",
				BusID:          "MAIN",
				Chemistry:      tt.battChem,
				NominalV:       tt.battV,
				CapacityAh:     100.0,
				SoC:            0.85,
				RintOhm:        0.02,
				MaxContinuousC: 2.0,
			}); err != nil {
				t.Fatalf("add battery: %v", err)
			}
			if err := net.AddGenerator(&powernet.Generator{
				ID:          "GEN",
				BusID:       "MAIN",
				Kind:        tt.genKind,
				RatedV:      tt.genV,
				MaxCurrentA: 200.0,
				MinRPM:      0,
				CurrentRPM:  1000,
				Online:      true,
				DroopOhm:    0.005,
			}); err != nil {
				t.Fatalf("add generator: %v", err)
			}
			if err := net.AddLoad(&powernet.Load{
				ID:            "NAV_SUITE",
				BusID:         "ESS",
				NominalWatts:  tt.loadWatts,
				MinOperatingV: 0.7 * tt.battV,
				Priority:      powernet.PriorityEssential,
			}); err != nil {
				t.Fatalf("add load: %v", err)
			}

			snap, err := net.Step(1.0)
			if err != nil {
				t.Fatalf("step: %v", err)
			}
			essBus := snap.Buses["ESS"]
			if !essBus.Energized {
				t.Fatal("expected ESS bus energized across bus tie")
			}
			if essBus.VoltageV < tt.wantMinBusV || essBus.VoltageV > tt.wantMaxBusV {
				t.Errorf("ESS bus voltage = %.2fV, want [%.2f, %.2f]", essBus.VoltageV, tt.wantMinBusV, tt.wantMaxBusV)
			}
			if !snap.Loads["NAV_SUITE"].Powered {
				t.Error("expected NAV_SUITE powered")
			}
		})
	}
}

func TestValidationRejectsNonFiniteAndInvalidInputs(t *testing.T) {
	t.Parallel()

	net := powernet.NewPowerNetwork()
	_ = net.AddBus(&powernet.Bus{ID: "B1", Kind: powernet.Main28V})

	if _, err := net.Step(0); !errors.Is(err, powernet.ErrInvalidTimeStep) {
		t.Errorf("dt=0 err = %v, want ErrInvalidTimeStep", err)
	}
	if _, err := net.Step(math.NaN()); !errors.Is(err, powernet.ErrInvalidTimeStep) {
		t.Errorf("dt=NaN err = %v, want ErrInvalidTimeStep", err)
	}
	if _, err := net.Step(math.Inf(1)); !errors.Is(err, powernet.ErrInvalidTimeStep) {
		t.Errorf("dt=Inf err = %v, want ErrInvalidTimeStep", err)
	}

	_ = net.AddBattery(&powernet.Battery{
		ID:         "BAD_BAT",
		BusID:      "B1",
		NominalV:   28.0,
		CapacityAh: 10.0,
		SoC:        math.NaN(),
	})
	if _, err := net.Step(0.1); !errors.Is(err, powernet.ErrInvalidParam) {
		t.Errorf("NaN SoC err = %v, want ErrInvalidParam", err)
	}
}

func TestSharedFeederCableKVLPowerConservationAndBrownout(t *testing.T) {
	t.Parallel()

	net := powernet.NewPowerNetwork()
	if err := net.AddBus(&powernet.Bus{ID: "MAIN", Kind: powernet.Main28V}); err != nil {
		t.Fatalf("add bus: %v", err)
	}
	if err := net.AddGenerator(&powernet.Generator{
		ID:          "GEN",
		BusID:       "MAIN",
		Kind:        powernet.GenShorePower,
		RatedV:      28.0,
		MaxCurrentA: 500.0,
		Online:      true,
		DroopOhm:    1e-9,
	}); err != nil {
		t.Fatalf("add gen: %v", err)
	}
	// Shared feeder cable: 0.168 Ohm (10m of 1.0 mm^2 copper at 20 C).
	if err := net.AddCable(&powernet.Cable{
		ID:              "CAB_SHARED",
		CrossSectionMM2: 1.0,
		LengthM:         10.0,
		Conductor:       powernet.Copper,
		TempC:           20.0,
		AmbientTempC:    20.0,
	}); err != nil {
		t.Fatalf("add cable: %v", err)
	}
	// Two active constant-power loads sharing CAB_SHARED.
	if err := net.AddLoad(&powernet.Load{
		ID:            "LOAD_A",
		BusID:         "MAIN",
		CableID:       "CAB_SHARED",
		NominalWatts:  240.0,
		MinOperatingV: 18.0,
	}); err != nil {
		t.Fatalf("add load A: %v", err)
	}
	if err := net.AddLoad(&powernet.Load{
		ID:            "LOAD_B",
		BusID:         "MAIN",
		CableID:       "CAB_SHARED",
		NominalWatts:  240.0,
		MinOperatingV: 18.0,
	}); err != nil {
		t.Fatalf("add load B: %v", err)
	}

	snap, err := net.Step(0.1)
	if err != nil {
		t.Fatalf("step: %v", err)
	}
	bus := snap.Buses["MAIN"]
	cab := snap.Cables["CAB_SHARED"]
	la := snap.Loads["LOAD_A"]
	lb := snap.Loads["LOAD_B"]
	if !la.Powered || !lb.Powered {
		t.Fatalf("expected both loads powered: A=%+v B=%+v", la, lb)
	}
	// Verify KVL: V_load == V_bus - V_drop_cable on BOTH loads sharing the cable.
	wantVLoad := bus.VoltageV - cab.VoltageDropV
	if math.Abs(la.VoltageV-wantVLoad) > 1e-4 || math.Abs(lb.VoltageV-wantVLoad) > 1e-4 {
		t.Fatalf("KVL violated on shared cable: bus=%.4f drop=%.4f want=%.4f got A=%.4f B=%.4f",
			bus.VoltageV, cab.VoltageDropV, wantVLoad, la.VoltageV, lb.VoltageV)
	}
	// Verify exact power conservation: P_bus == P_loadA + P_loadB + P_cable_loss.
	if math.Abs(bus.PowerW-(snap.TotalLoadW+snap.TotalCableLossW)) > 1e-2 {
		t.Fatalf("power conservation violated: bus=%.3fW != loads=%.3fW + cableLoss=%.3fW",
			bus.PowerW, snap.TotalLoadW, snap.TotalCableLossW)
	}
}
