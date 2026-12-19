package systems

import (
	"image"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/controls"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mechatronics"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestLivePlantStepFaultsAndConcurrency(t *testing.T) {
	plant := DefaultDemoPlant()
	snap := plant.Snapshot()
	if snap.Power == nil || snap.Fluid == nil {
		t.Fatalf("expected non-nil power and fluid snapshots")
	}
	if !snap.ControllerOnline {
		t.Fatalf("expected demo plant controller online after init")
	}
	if snap.Power.Buses["bus_main"].VoltageV < 24.0 {
		t.Fatalf("expected main bus >= 24V, got %.2fV", snap.Power.Buses["bus_main"].VoltageV)
	}

	// Inject pipe rupture and verify starvation / fault reporting.
	plant.InjectFault("rupture_pipe")
	snap = plant.Snapshot()
	if snap.Fluid == nil || !snap.Fluid.AnyStarved {
		t.Fatalf("expected fluid starvation after pipe rupture")
	}

	// Pop breaker and verify tripped state.
	plant.ToggleBreaker("AVIONICS_FC")
	snap = plant.Snapshot()
	if !snap.Power.Breakers["AVIONICS_FC"].Tripped {
		t.Fatalf("expected AVIONICS_FC breaker tripped after toggle")
	}

	// Repair faults and verify recovery.
	plant.RepairFaults()
	snap = plant.Snapshot()
	if snap.Fluid.AnyStarved || snap.Power.AnyBreakerTripped {
		t.Fatalf("expected clean state after RepairFaults, got starved=%v tripped=%v",
			snap.Fluid.AnyStarved, snap.Power.AnyBreakerTripped)
	}

	// Cold & Dark -> Quick-Start cycle.
	plant.ColdAndDark()
	if plant.Snapshot().ControllerOnline {
		t.Fatalf("expected offline after ColdAndDark")
	}
	plant.QuickStart()
	if !plant.Snapshot().ControllerOnline {
		t.Fatalf("expected online after QuickStart")
	}

	// Concurrent snapshot reads & plant steps under -race.
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				if id%2 == 0 {
					_, _ = plant.Step(0.05)
				} else {
					_ = plant.Snapshot()
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestSystemsPanelHeadlessLayout(t *testing.T) {
	plant := DefaultDemoPlant()
	panel := NewSystemsPanelFromPlant("Vehicle Systems", plant)
	if panel.ID() != "vehicle_systems" || panel.Title() != "Vehicle Systems" {
		t.Fatalf("unexpected panel metadata: id=%q title=%q", panel.ID(), panel.Title())
	}

	th := theme.New()
	var ops op.Ops
	var router input.Router

	sizes := []image.Point{
		image.Pt(1120, 840), // wide 2-column
		image.Pt(620, 840),  // narrow 1-column
	}
	for _, sz := range sizes {
		for _, dark := range []bool{true, false} {
			if th.Dark != dark {
				th.ToggleTheme()
			}
			ops.Reset()
			gtx := layout.Context{
				Ops:         &ops,
				Source:      router.Source(),
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(sz),
			}
			dims := panel.Layout(gtx, th)
			if dims.Size != sz {
				t.Fatalf("sz=%v dark=%v: got dims %v", sz, dark, dims.Size)
			}
		}
	}
}

func TestSystemsPanelCustomPropulsionAndMechanisms(t *testing.T) {
	deck := controls.DefaultMarineHelmDeck()
	snap := Snapshot{
		SimTimeSec:       12.5,
		ControllerOnline: true,
		LastActionMsg:    "Helm Online",
		Deck:             deck.Snapshot(),
		Propulsion: []PropulsionUnit{
			{ID: "port_drive", Name: "Port Pod Drive", Status: "RUN", RPM: 1850, TempC: 68, OutputKN: 42.5, Running: true},
			{ID: "stbd_drive", Name: "Stbd Pod Drive", Status: "RUN", RPM: 1840, TempC: 69, OutputKN: 42.0, Running: true},
		},
		Mechanisms: []MechanismReadout{
			{Name: "Rudder Angle", Value: "+4.5 deg", Active: true},
			{Name: "Trim Tabs", Value: "12%", Active: false},
		},
		Events: []string{"BRIDGE: Marine 48V bus nominal"},
		Mesh:   SnapshotMeshTelemetry(nil, mechatronics.DefaultFlightControllerBoard()),
	}
	panel := NewSystemsPanel("Marine Helm Systems", func() Snapshot { return snap }, PlantCallbacks{})
	th := theme.New()
	var ops op.Ops
	var router input.Router
	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(960, 760)),
	}
	dims := panel.Layout(gtx, th)
	if dims.Size.X != 960 || dims.Size.Y != 760 {
		t.Fatalf("unexpected dims: %v", dims.Size)
	}
}

func TestIronBirdPanelBenchExportAndLayout(t *testing.T) {
	panel := NewIronBirdPanel(IronBirdSource{
		Title: "Iron-Bird Studio",
	})
	if panel.ID() != "ironbird_bus" || panel.Title() != "Iron-Bird Studio" {
		t.Fatalf("unexpected panel metadata: id=%q title=%q", panel.ID(), panel.Title())
	}

	rep, err := panel.RunIronBird()
	if err != nil {
		t.Fatalf("RunIronBird failed: %v", err)
	}
	if rep == nil || len(rep.Trace) < 2 {
		t.Fatalf("expected non-empty bench trace")
	}

	outDir := t.TempDir()
	exported, err := panel.ExportFirmwareToDir(outDir)
	if err != nil {
		t.Fatalf("ExportFirmwareToDir failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(exported, "np_hw_hal.h")); err != nil {
		t.Fatalf("missing np_hw_hal.h: %v", err)
	}
	if _, err := os.Stat(filepath.Join(exported, "np_vehicle_firmware.c")); err != nil {
		t.Fatalf("missing np_vehicle_firmware.c: %v", err)
	}

	th := theme.New()
	var ops op.Ops
	var router input.Router
	for tab := 0; tab < 3; tab++ {
		panel.SetActiveSubTab(tab)
		for _, dark := range []bool{true, false} {
			if th.Dark != dark {
				th.ToggleTheme()
			}
			ops.Reset()
			gtx := layout.Context{
				Ops:         &ops,
				Source:      router.Source(),
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(image.Pt(900, 760)),
			}
			dims := panel.Layout(gtx, th)
			if dims.Size.X != 900 || dims.Size.Y != 760 {
				t.Fatalf("tab=%d dark=%v: unexpected dims %v", tab, dark, dims.Size)
			}
		}
	}
}
