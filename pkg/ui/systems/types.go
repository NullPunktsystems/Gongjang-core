// Package systems implements generic, vehicle-agnostic Gio inspector panels
// for electrical power grids (pkg/powernet), fluid/fuel/coolant piping
// (pkg/fluidnet), interactive cockpit/console control decks (pkg/controls),
// AppMesh co-simulation telemetry (pkg/appmesh), and Iron-Bird controller
// bench testing (pkg/controller, pkg/hwproto, pkg/mechatronics).
package systems

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/appmesh"
	"github.com/NullPunktsystems/Gongjang-core/pkg/controls"
	"github.com/NullPunktsystems/Gongjang-core/pkg/fluidnet"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mechatronics"
	"github.com/NullPunktsystems/Gongjang-core/pkg/powernet"
)

// PropulsionUnit describes a live engine, electric motor, or thruster readout.
type PropulsionUnit struct {
	ID       string
	Name     string
	Status   string // e.g. "OFF", "START", "RUN", "FAULT"
	RPM      float64
	TempC    float64
	OutputKN float64
	Running  bool
	Starting bool
	Fault    bool
}

// MechanismReadout describes a live articulated joint, rudder, flap, or valve readout.
type MechanismReadout struct {
	Name   string
	Value  string
	Active bool
}

// FaultControl describes an interactive fault-injection toggle in the UI.
type FaultControl struct {
	ID     string
	Label  string
	Active bool
}

// MeshTelemetry captures live AppMesh & mounted .np-board HIL co-sim status.
type MeshTelemetry struct {
	Connected       bool
	AppID           string
	IsHost          bool
	PeerCount       int
	PeerApps        []string
	Source          string
	Board           mechatronics.BoardPackage
	BoardSeq        uint64
	StandoffCount   int
	TotalBoardMassG float64
	HarnessSeq      uint64
	HarnessMassG    float64
	HarnessBundles  int
	HILActive       bool
	HILArch         string
	HILBusVoltV     float64
	HILAuthority    float64
	HILFaultActive  bool
	HILFaultKind    string
	LastStatus      string
	LastErr         bool
}

// Snapshot is an immutable point-in-time view rendered by SystemsPanel.
type Snapshot struct {
	SimTimeSec       float64
	AutoSim          bool
	ControllerOnline bool
	LastActionMsg    string
	Power            *powernet.PowerSnapshot
	Fluid            *fluidnet.FluidSnapshot
	Deck             controls.DeckSnapshot
	Annunciators     []controls.Annunciator
	Propulsion       []PropulsionUnit
	Mechanisms       []MechanismReadout
	Faults           []FaultControl
	Events           []string
	Mesh             MeshTelemetry
}

// PlantCallbacks handles user actions from SystemsPanel.
type PlantCallbacks struct {
	OnColdDark      func()
	OnQuickStart    func()
	OnStep          func(dtSec float64)
	OnSetAutoSim    func(on bool)
	OnToggleSwitch  func(id string, on bool)
	OnLiftGuard     func(id string, open bool)
	OnSetDetent     func(id string, idx int)
	OnSetAnalog     func(id string, val float64)
	OnSetAxis2D     func(id string, x, y float64)
	OnToggleBreaker func(id string)
	OnInjectFault   func(id string)
	OnRepairFaults  func()
}

// LivePlant is a thread-safe reference plant wiring PowerNetwork, FluidNetwork,
// ControlDeck, and an optional AppMesh Node directly to SystemsPanel.
type LivePlant struct {
	mu            sync.RWMutex
	Power         *powernet.PowerNetwork
	Fluid         *fluidnet.FluidNetwork
	Deck          *controls.ControlDeck
	Mesh          *appmesh.Node
	Board         mechatronics.BoardPackage
	autoSim       bool
	lastActionMsg string
	lastPower     *powernet.PowerSnapshot
	lastFluid     *fluidnet.FluidSnapshot
	events        []string
}

// NewLivePlant creates a synchronized LivePlant wrapping the given Gongjang-core
// subsystems. Nil networks are tolerated and initialized to empty defaults.
func NewLivePlant(
	pn *powernet.PowerNetwork,
	fn *fluidnet.FluidNetwork,
	deck *controls.ControlDeck,
	mesh *appmesh.Node,
) *LivePlant {
	if pn == nil {
		pn = powernet.NewPowerNetwork()
	}
	if fn == nil {
		fn = fluidnet.NewFluidNetwork(fluidnet.JetA1)
	}
	if deck == nil {
		deck = controls.DefaultJetCockpitDeck()
	}
	p := &LivePlant{
		Power:         pn,
		Fluid:         fn,
		Deck:          deck,
		Mesh:          mesh,
		Board:         mechatronics.DefaultFlightControllerBoard(),
		lastActionMsg: "Ready",
	}
	_, _ = p.Step(0.05)
	return p
}

// DefaultDemoPlant constructs a realistic, vehicle-agnostic 28V electrical grid,
// dual-tank fluid piping system, and interactive control deck ready for live
// inspection and fault-injection testing.
func DefaultDemoPlant() *LivePlant {
	pn := powernet.NewPowerNetwork()
	_ = pn.AddBus(&powernet.Bus{ID: "bus_main", Kind: powernet.Main28V, NominalV: 28.0, UnderVoltageV: 22.0})
	_ = pn.AddBus(&powernet.Bus{ID: "bus_essential", Kind: powernet.Essential28V, NominalV: 28.0, UnderVoltageV: 22.0})
	_ = pn.AddBus(&powernet.Bus{ID: "bus_avionics", Kind: powernet.Main28V, NominalV: 28.0, UnderVoltageV: 22.0})

	_ = pn.AddContactor(&powernet.Contactor{ID: "cont_batt", CommandedClosed: true, ResistanceOhm: 0.004})
	_ = pn.AddContactor(&powernet.Contactor{ID: "cont_tie_ess", FromBusID: "bus_main", ToBusID: "bus_essential", CommandedClosed: true, ResistanceOhm: 0.005})
	_ = pn.AddContactor(&powernet.Contactor{ID: "cont_tie_av", FromBusID: "bus_essential", ToBusID: "bus_avionics", CommandedClosed: true, ResistanceOhm: 0.005})

	_ = pn.AddBattery(&powernet.Battery{
		ID: "batt_main", BusID: "bus_main", ContactorID: "cont_batt",
		Chemistry: powernet.ChemLiFePO4, NominalV: 28.0, CapacityAh: 45.0,
		SoC: 0.92, RintOhm: 0.015, MaxContinuousC: 3.0, MaxBurstC: 6.0,
	})
	_ = pn.AddGenerator(&powernet.Generator{
		ID: "gen_l", BusID: "bus_main", Kind: powernet.GenIDG,
		RatedV: 28.5, MaxCurrentA: 120.0, MinRPM: 1200, CurrentRPM: 3600, Online: true, DroopOhm: 0.008,
	})

	for _, brk := range []struct {
		id   string
		amps float64
	}{
		{"MASTER_BATT", 80}, {"AVIONICS_FC", 15}, {"FUEL_PUMP_L", 20}, {"FUEL_PUMP_R", 20},
		{"HYD_PUMP", 35}, {"COOLANT_PUMP", 15},
	} {
		_ = pn.AddBreaker(&powernet.Breaker{ID: brk.id, RatedAmps: brk.amps})
	}

	_ = pn.AddCable(&powernet.Cable{ID: "cable_batt_main", AWG: "6", LengthM: 3.2, Conductor: powernet.Copper, Insulation: powernet.ETFE})
	_ = pn.AddCable(&powernet.Cable{ID: "cable_av_fc", AWG: "14", LengthM: 4.5, Conductor: powernet.Copper, Insulation: powernet.ETFE})

	_ = pn.AddLoad(&powernet.Load{ID: "load_fc", BusID: "bus_avionics", CableID: "cable_av_fc", BreakerID: "AVIONICS_FC", NominalWatts: 180, MinOperatingV: 18.0})
	_ = pn.AddLoad(&powernet.Load{ID: "load_fuel_l", BusID: "bus_main", CableID: "cable_batt_main", BreakerID: "FUEL_PUMP_L", NominalWatts: 220, MinOperatingV: 18.0})
	_ = pn.AddLoad(&powernet.Load{ID: "load_hyd", BusID: "bus_main", CableID: "cable_batt_main", BreakerID: "HYD_PUMP", NominalWatts: 480, MinOperatingV: 20.0})

	fn := fluidnet.NewFluidNetwork(fluidnet.JetA1)
	_ = fn.AddTank(&fluidnet.Tank{ID: "tank_fuel_l", Fluid: fluidnet.JetA1, CapacityLiters: 420, LevelLiters: 360, PositionM: [3]float64{3.2, -1.1, 0.1}, Vented: true})
	_ = fn.AddTank(&fluidnet.Tank{ID: "tank_fuel_r", Fluid: fluidnet.JetA1, CapacityLiters: 420, LevelLiters: 360, PositionM: [3]float64{3.2, 1.1, 0.1}, Vented: true})
	_ = fn.AddPump(&fluidnet.Pump{ID: "pump_fuel_l", SourceTankID: "tank_fuel_l", OutletNode: "manifold_fuel", MaxHeadBar: 3.2, MaxFlowLPM: 65, NominalPowerW: 220, NominalVoltageV: 28, Powered: true, Enabled: true})
	_ = fn.AddValve(&fluidnet.Valve{ID: "valve_shutoff_l", Kind: fluidnet.ValveShutoff, FromNode: "manifold_fuel", ToNode: "feed_line", OpenFraction: 1.0, Cv: 14.0})
	_ = fn.AddPipe(&fluidnet.Pipe{ID: "pipe_main_feed", FromNode: "feed_line", ToNode: "engine_inlet", InnerDiamMM: 18.0, LengthM: 4.0, RoughnessMM: 0.02, MaxPressureBar: 12.0})
	_ = fn.AddConsumer(&fluidnet.Consumer{ID: "consumer_main", InletNode: "engine_inlet", DemandFlowLPM: 14.0, MinPressureBar: 1.2})

	deck := controls.DefaultJetCockpitDeck()
	_ = deck.SetToggle("master_batt", true)
	_ = deck.SetToggle("avionics", true)
	_ = deck.SetToggle("fuel_pump_l", true)
	_ = deck.SetToggle("hyd_pump", true)

	return NewLivePlant(pn, fn, deck, nil)
}

// Step advances both electrical and fluid networks by dtSec and syncs deck feedback.
func (p *LivePlant) Step(dtSec float64) (Snapshot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if dtSec <= 0 {
		dtSec = 0.1
	}
	p.syncDeckToNetworksLocked()

	pSnap, err := p.Power.Step(dtSec)
	if err != nil {
		return p.snapshotLocked(), err
	}
	p.lastPower = pSnap

	fSnap, err := p.Fluid.Step(dtSec)
	if err != nil {
		return p.snapshotLocked(), err
	}
	p.lastFluid = fSnap

	p.syncNetworksToDeckLocked(pSnap, fSnap)
	return p.snapshotLocked(), nil
}

// Snapshot returns a thread-safe point-in-time snapshot for UI rendering.
func (p *LivePlant) Snapshot() Snapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.snapshotLocked()
}

// Callbacks returns a PlantCallbacks struct bound directly to this LivePlant.
func (p *LivePlant) Callbacks() PlantCallbacks {
	return PlantCallbacks{
		OnColdDark:      p.ColdAndDark,
		OnQuickStart:    p.QuickStart,
		OnStep:          func(dt float64) { _, _ = p.Step(dt) },
		OnSetAutoSim:    p.SetAutoSim,
		OnToggleSwitch:  p.SetToggle,
		OnLiftGuard:     p.LiftGuard,
		OnSetDetent:     p.SetDetent,
		OnSetAnalog:     p.SetAnalog,
		OnSetAxis2D:     p.SetAxis2D,
		OnToggleBreaker: p.ToggleBreaker,
		OnInjectFault:   p.InjectFault,
		OnRepairFaults:  p.RepairFaults,
	}
}

// ColdAndDark powers down contactors, pumps, and non-essential switches.
func (p *LivePlant) ColdAndDark() {
	p.mu.Lock()
	for _, c := range p.Power.Contactors {
		c.CommandedClosed = false
	}
	for _, g := range p.Power.Generators {
		g.Online = false
	}
	for _, pm := range p.Fluid.Pumps {
		pm.Enabled = false
	}
	p.Deck.SetBusPower(false)
	for _, w := range p.Deck.Snapshot().Widgets {
		if w.Kind == controls.ToggleSwitch {
			_ = p.Deck.SetToggle(w.ID, false)
		}
	}
	p.lastActionMsg = "Cold & Dark"
	p.mu.Unlock()
	_, _ = p.Step(0.05)
}

// QuickStart energizes main buses, clears faults, and enables primary pumps.
func (p *LivePlant) QuickStart() {
	p.mu.Lock()
	for _, c := range p.Power.Contactors {
		c.CommandedClosed = true
	}
	for _, g := range p.Power.Generators {
		g.Online = true
		if g.CurrentRPM < g.MinRPM {
			g.CurrentRPM = g.MinRPM * 2.0
		}
	}
	for _, b := range p.Power.Breakers {
		b.Reset()
	}
	for _, cab := range p.Power.Cables {
		cab.Severed = false
	}
	for _, pipe := range p.Fluid.Pipes {
		pipe.Ruptured = false
	}
	for _, v := range p.Fluid.Valves {
		v.OpenFraction = 1.0
	}
	for _, pm := range p.Fluid.Pumps {
		pm.Powered = true
		pm.Enabled = true
	}
	p.Deck.SetBusPower(true)
	for _, id := range []string{"master_batt", "avionics", "fuel_pump_l", "hyd_pump"} {
		_ = p.Deck.SetToggle(id, true)
	}
	p.lastActionMsg = "Quick-Start Ready"
	p.mu.Unlock()
	_, _ = p.Step(0.05)
}

// SetAutoSim toggles continuous automatic stepping.
func (p *LivePlant) SetAutoSim(on bool) {
	p.mu.Lock()
	p.autoSim = on
	p.mu.Unlock()
}

// SetToggle updates a control deck toggle switch and steps the plant.
func (p *LivePlant) SetToggle(id string, on bool) {
	p.mu.Lock()
	if err := p.Deck.SetToggle(id, on); err == nil {
		p.lastActionMsg = fmt.Sprintf("%s -> %v", id, on)
	}
	p.mu.Unlock()
	_, _ = p.Step(0.05)
}

// LiftGuard opens or closes a guarded switch safety cover.
func (p *LivePlant) LiftGuard(id string, open bool) {
	p.mu.Lock()
	_ = p.Deck.LiftGuard(id, open)
	p.mu.Unlock()
}

// SetDetent selects a rotary knob detent position.
func (p *LivePlant) SetDetent(id string, idx int) {
	p.mu.Lock()
	if err := p.Deck.SetDetent(id, idx); err == nil {
		p.lastActionMsg = fmt.Sprintf("%s -> detent %d", id, idx)
	}
	p.mu.Unlock()
}

// SetAnalog sets a scalar analog lever value.
func (p *LivePlant) SetAnalog(id string, val float64) {
	p.mu.Lock()
	_ = p.Deck.SetAnalog(id, val)
	p.mu.Unlock()
}

// SetAxis2D sets a 2D stick/helm axis value.
func (p *LivePlant) SetAxis2D(id string, x, y float64) {
	p.mu.Lock()
	_ = p.Deck.SetAxis2D(id, x, y)
	p.mu.Unlock()
}

// ToggleBreaker pops or resets the named circuit breaker.
func (p *LivePlant) ToggleBreaker(id string) {
	p.mu.Lock()
	if brk, ok := p.Power.Breakers[id]; ok {
		if brk.Tripped {
			brk.Reset()
			p.lastActionMsg = "Reset breaker " + id
		} else {
			brk.Pop()
			p.lastActionMsg = "Popped breaker " + id
		}
	}
	p.mu.Unlock()
	_, _ = p.Step(0.05)
}

// InjectFault triggers a named physical fault in powernet or fluidnet.
func (p *LivePlant) InjectFault(id string) {
	p.mu.Lock()
	switch id {
	case "rupture_pipe":
		for _, pipe := range p.Fluid.Pipes {
			pipe.Ruptured = true
			p.lastActionMsg = "Ruptured " + pipe.ID
			break
		}
	case "sever_cable":
		for _, cab := range p.Power.Cables {
			cab.Severed = true
			p.lastActionMsg = "Severed " + cab.ID
			break
		}
	case "close_valve":
		for _, v := range p.Fluid.Valves {
			v.OpenFraction = 0
			p.lastActionMsg = "Closed " + v.ID
			break
		}
	}
	p.mu.Unlock()
	_, _ = p.Step(0.05)
}

// RepairFaults clears all cable severs, pipe ruptures, breaker trips, and shutoffs.
func (p *LivePlant) RepairFaults() {
	p.mu.Lock()
	for _, b := range p.Power.Breakers {
		b.Reset()
	}
	for _, cab := range p.Power.Cables {
		cab.Severed = false
	}
	for _, pipe := range p.Fluid.Pipes {
		pipe.Ruptured = false
	}
	for _, v := range p.Fluid.Valves {
		v.OpenFraction = 1.0
	}
	p.lastActionMsg = "All faults repaired"
	p.mu.Unlock()
	_, _ = p.Step(0.05)
}

func (p *LivePlant) syncDeckToNetworksLocked() {
	snap := p.Deck.Snapshot()
	byID := make(map[string]controls.ControlWidget, len(snap.Widgets))
	for _, w := range snap.Widgets {
		byID[w.ID] = w
	}
	if w, ok := byID["master_batt"]; ok {
		if c, ok := p.Power.Contactors["cont_batt"]; ok {
			c.CommandedClosed = w.BoolState
		}
	}
	if w, ok := byID["fuel_pump_l"]; ok {
		if pm, ok := p.Fluid.Pumps["pump_fuel_l"]; ok {
			pm.Enabled = w.BoolState
		}
	}
}

func (p *LivePlant) syncNetworksToDeckLocked(pSnap *powernet.PowerSnapshot, fSnap *fluidnet.FluidSnapshot) {
	mainOnline := false
	for _, b := range pSnap.Buses {
		if b.Energized && !b.UnderVoltage {
			mainOnline = true
			break
		}
	}
	p.Deck.SetBusPower(mainOnline)

	anns := []controls.Annunciator{
		{ID: "MASTER_WARN", Label: "MASTER WARN", Severity: controls.SeverityWarning, Lit: pSnap.AnyUnderVoltage || pSnap.AnyBreakerTripped || fSnap.AnyStarved || fSnap.AnyBurstWarning},
		{ID: "LOW_BATT", Label: "LOW BATT", Severity: controls.SeverityCaution, Lit: pSnap.AnyUnderVoltage},
		{ID: "BREAKER", Label: "BREAKER TRIP", Severity: controls.SeverityWarning, Lit: pSnap.AnyBreakerTripped},
		{ID: "FLUID_STARV", Label: "FLUID STARV", Severity: controls.SeverityWarning, Lit: fSnap.AnyStarved},
		{ID: "CAVITATION", Label: "PUMP CAV", Severity: controls.SeverityCaution, Lit: fSnap.AnyCavitating},
		{ID: "BUS_ONLINE", Label: "BUS ONLINE", Severity: controls.SeverityNominal, Lit: mainOnline},
	}
	p.Deck.UpdateFeedback(anns, nil)

	p.events = p.events[:0]
	if pSnap.AnyUnderVoltage {
		p.events = append(p.events, "POWER: Bus under-voltage")
	}
	if pSnap.AnyBreakerTripped {
		p.events = append(p.events, "POWER: Circuit breaker tripped")
	}
	if fSnap.AnyStarved {
		p.events = append(p.events, "FLUID: Consumer pressure starvation")
	}
	if fSnap.AnyCavitating {
		p.events = append(p.events, "FLUID: Pump cavitation detected")
	}
}

func (p *LivePlant) snapshotLocked() Snapshot {
	deckSnap := p.Deck.Snapshot()
	pipeRuptured := false
	for _, pipe := range p.Fluid.Pipes {
		if pipe.Ruptured {
			pipeRuptured = true
			break
		}
	}
	cableSevered := false
	for _, cab := range p.Power.Cables {
		if cab.Severed {
			cableSevered = true
			break
		}
	}
	valveClosed := false
	for _, v := range p.Fluid.Valves {
		if v.OpenFraction < 0.05 {
			valveClosed = true
			break
		}
	}

	online := false
	if p.lastPower != nil {
		for _, b := range p.lastPower.Buses {
			if b.Energized {
				online = true
				break
			}
		}
	}

	meshTel := SnapshotMeshTelemetry(p.Mesh, p.Board)

	return Snapshot{
		SimTimeSec:       p.Power.SimTimeSec,
		AutoSim:          p.autoSim,
		ControllerOnline: online,
		LastActionMsg:    p.lastActionMsg,
		Power:            p.lastPower,
		Fluid:            p.lastFluid,
		Deck:             deckSnap,
		Annunciators:     deckSnap.Annunciators,
		Faults: []FaultControl{
			{ID: "rupture_pipe", Label: "Rupture Pipe", Active: pipeRuptured},
			{ID: "sever_cable", Label: "Sever Cable", Active: cableSevered},
			{ID: "close_valve", Label: "Shutoff Valve", Active: valveClosed},
		},
		Events: append([]string(nil), p.events...),
		Mesh:   meshTel,
	}
}

// SnapshotMeshTelemetry queries an optional *appmesh.Node for live peer
// connectivity and combines it with the mounted BoardPackage metadata.
func SnapshotMeshTelemetry(node *appmesh.Node, board mechatronics.BoardPackage) MeshTelemetry {
	if strings.TrimSpace(board.ID) == "" {
		board = mechatronics.DefaultFlightControllerBoard()
	}
	mb := mechatronics.MountedBoard{InstanceID: board.ID, StandoffMM: 6.0, Board: board}
	standoffs := mb.GenerateStandoffFasteners()
	tel := MeshTelemetry{
		Source:          "local",
		Board:           board,
		StandoffCount:   len(standoffs),
		TotalBoardMassG: board.MassG,
	}
	if node == nil {
		return tel
	}
	tel.Connected = true
	tel.AppID = node.AppID()
	tel.IsHost = node.IsHost()
	tel.Source = "appmesh"

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	menus := node.ForeignMenus(ctx, "")
	seen := make(map[string]bool)
	for _, m := range menus {
		if m.Running && m.TargetAppID != "" && !seen[m.TargetAppID] {
			seen[m.TargetAppID] = true
			tel.PeerApps = append(tel.PeerApps, m.TargetAppID)
		}
	}
	sort.Strings(tel.PeerApps)
	tel.PeerCount = len(tel.PeerApps)
	return tel
}
