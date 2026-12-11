package powernet

import (
	"fmt"
	"math"
	"sort"
)

// PowerNetwork holds all electrical buses, sources, switching elements, cables,
// and loads for a vehicle or industrial system, and advances them deterministically.
type PowerNetwork struct {
	Buses      map[string]*Bus
	Batteries  map[string]*Battery
	Generators map[string]*Generator
	Contactors map[string]*Contactor
	Breakers   map[string]*Breaker
	Cables     map[string]*Cable
	Loads      map[string]*Load
	SimTimeSec float64
}

// NewPowerNetwork initializes an empty PowerNetwork with non-nil maps.
func NewPowerNetwork() *PowerNetwork {
	return &PowerNetwork{
		Buses:      map[string]*Bus{},
		Batteries:  map[string]*Battery{},
		Generators: map[string]*Generator{},
		Contactors: map[string]*Contactor{},
		Breakers:   map[string]*Breaker{},
		Cables:     map[string]*Cable{},
		Loads:      map[string]*Load{},
	}
}

// AddBus registers a bus in the network.
func (n *PowerNetwork) AddBus(b *Bus) error {
	if b == nil || b.ID == "" {
		return fmt.Errorf("%w: bus requires non-empty id", ErrInvalidParam)
	}
	if _, exists := n.Buses[b.ID]; exists {
		return fmt.Errorf("%w: bus %q", ErrDuplicateID, b.ID)
	}
	if b.NominalV == 0 {
		b.NominalV = b.Kind.DefaultNominalV()
	}
	if b.UnderVoltageV == 0 {
		b.UnderVoltageV = 0.80 * b.NominalV
	}
	n.Buses[b.ID] = b
	return nil
}

// AddBattery registers a battery in the network.
func (n *PowerNetwork) AddBattery(b *Battery) error {
	if b == nil || b.ID == "" {
		return fmt.Errorf("%w: battery requires non-empty id", ErrInvalidParam)
	}
	if _, exists := n.Batteries[b.ID]; exists {
		return fmt.Errorf("%w: battery %q", ErrDuplicateID, b.ID)
	}
	if b.Health == "" {
		b.Health = FaultNone
	}
	if b.AmbientTempC == 0 {
		b.AmbientTempC = 20.0
	}
	if b.TempC == 0 {
		b.TempC = b.AmbientTempC
	}
	if b.ThermalMassJPerK == 0 {
		b.ThermalMassJPerK = 4000.0
	}
	if b.ThermalCoolingWPerK == 0 {
		b.ThermalCoolingWPerK = 15.0
	}
	n.Batteries[b.ID] = b
	return nil
}

// AddGenerator registers a generator in the network.
func (n *PowerNetwork) AddGenerator(g *Generator) error {
	if g == nil || g.ID == "" {
		return fmt.Errorf("%w: generator requires non-empty id", ErrInvalidParam)
	}
	if _, exists := n.Generators[g.ID]; exists {
		return fmt.Errorf("%w: generator %q", ErrDuplicateID, g.ID)
	}
	n.Generators[g.ID] = g
	return nil
}

// AddContactor registers a contactor in the network.
func (n *PowerNetwork) AddContactor(c *Contactor) error {
	if c == nil || c.ID == "" {
		return fmt.Errorf("%w: contactor requires non-empty id", ErrInvalidParam)
	}
	if _, exists := n.Contactors[c.ID]; exists {
		return fmt.Errorf("%w: contactor %q", ErrDuplicateID, c.ID)
	}
	n.Contactors[c.ID] = c
	return nil
}

// AddBreaker registers a circuit breaker in the network.
func (n *PowerNetwork) AddBreaker(b *Breaker) error {
	if b == nil || b.ID == "" {
		return fmt.Errorf("%w: breaker requires non-empty id", ErrInvalidParam)
	}
	if _, exists := n.Breakers[b.ID]; exists {
		return fmt.Errorf("%w: breaker %q", ErrDuplicateID, b.ID)
	}
	n.Breakers[b.ID] = b
	return nil
}

// AddCable registers a cable in the network.
func (n *PowerNetwork) AddCable(c *Cable) error {
	if c == nil || c.ID == "" {
		return fmt.Errorf("%w: cable requires non-empty id", ErrInvalidParam)
	}
	if _, exists := n.Cables[c.ID]; exists {
		return fmt.Errorf("%w: cable %q", ErrDuplicateID, c.ID)
	}
	if c.Conductor == "" {
		c.Conductor = Copper
	}
	if c.Insulation == "" {
		c.Insulation = ETFE
	}
	if c.AmbientTempC == 0 {
		c.AmbientTempC = 20.0
	}
	if c.TempC == 0 {
		c.TempC = c.AmbientTempC
	}
	n.Cables[c.ID] = c
	return nil
}

// AddLoad registers an electrical load in the network.
func (n *PowerNetwork) AddLoad(l *Load) error {
	if l == nil || l.ID == "" {
		return fmt.Errorf("%w: load requires non-empty id", ErrInvalidParam)
	}
	if _, exists := n.Loads[l.ID]; exists {
		return fmt.Errorf("%w: load %q", ErrDuplicateID, l.ID)
	}
	if l.Priority == "" {
		l.Priority = PriorityEssential
	}
	n.Loads[l.ID] = l
	return nil
}

// Validate checks that all parameters are finite/bounded and all references exist.
func (n *PowerNetwork) Validate() error {
	for id, b := range n.Buses {
		if !isFinitePositive(b.NominalV) || !isFiniteNonNeg(b.UnderVoltageV) {
			return fmt.Errorf("%w: bus %q voltage bounds", ErrInvalidParam, id)
		}
	}
	for id, bat := range n.Batteries {
		if _, ok := n.Buses[bat.BusID]; !ok {
			return fmt.Errorf("%w: battery %q references bus %q", ErrUnknownRef, id, bat.BusID)
		}
		if bat.ContactorID != "" {
			if _, ok := n.Contactors[bat.ContactorID]; !ok {
				return fmt.Errorf("%w: battery %q references contactor %q", ErrUnknownRef, id, bat.ContactorID)
			}
		}
		if !isFinitePositive(bat.NominalV) || !isFinitePositive(bat.CapacityAh) ||
			!isFinite(bat.SoC) || bat.SoC < 0 || bat.SoC > 1 ||
			!isFiniteNonNeg(bat.RintOhm) || !isFiniteNonNeg(bat.PeukertExponent) ||
			!isFiniteNonNeg(bat.MaxContinuousC) || !isFiniteNonNeg(bat.MaxBurstC) ||
			!isFiniteNonNeg(bat.ThermalMassJPerK) || !isFinite(bat.TempC) ||
			!isFinite(bat.AmbientTempC) || !isFiniteNonNeg(bat.ThermalCoolingWPerK) {
			return fmt.Errorf("%w: battery %q parameters", ErrInvalidParam, id)
		}
	}
	for id, g := range n.Generators {
		if _, ok := n.Buses[g.BusID]; !ok {
			return fmt.Errorf("%w: generator %q references bus %q", ErrUnknownRef, id, g.BusID)
		}
		if g.ContactorID != "" {
			if _, ok := n.Contactors[g.ContactorID]; !ok {
				return fmt.Errorf("%w: generator %q references contactor %q", ErrUnknownRef, id, g.ContactorID)
			}
		}
		if !isFinitePositive(g.RatedV) || !isFiniteNonNeg(g.MaxCurrentA) ||
			!isFiniteNonNeg(g.MinRPM) || !isFiniteNonNeg(g.CurrentRPM) ||
			!isFiniteNonNeg(g.DroopOhm) {
			return fmt.Errorf("%w: generator %q parameters", ErrInvalidParam, id)
		}
	}
	for id, c := range n.Contactors {
		if !isFiniteNonNeg(c.ResistanceOhm) {
			return fmt.Errorf("%w: contactor %q resistance", ErrInvalidParam, id)
		}
		if c.FromBusID != "" {
			if _, ok := n.Buses[c.FromBusID]; !ok {
				return fmt.Errorf("%w: contactor %q references from bus %q", ErrUnknownRef, id, c.FromBusID)
			}
		}
		if c.ToBusID != "" {
			if _, ok := n.Buses[c.ToBusID]; !ok {
				return fmt.Errorf("%w: contactor %q references to bus %q", ErrUnknownRef, id, c.ToBusID)
			}
		}
	}
	for id, brk := range n.Breakers {
		if !isFinitePositive(brk.RatedAmps) || !isFiniteNonNeg(brk.TripHeat) ||
			!isFiniteNonNeg(brk.TripThresholdA2s) || !isFiniteNonNeg(brk.InstantTripMult) {
			return fmt.Errorf("%w: breaker %q parameters", ErrInvalidParam, id)
		}
	}
	for id, cab := range n.Cables {
		if _, err := cab.EffectiveCrossSectionMM2(); err != nil {
			return err
		}
		if !isFiniteNonNeg(cab.LengthM) || !isFinite(cab.TempC) || !isFinite(cab.AmbientTempC) {
			return fmt.Errorf("%w: cable %q parameters", ErrInvalidParam, id)
		}
		for _, wp := range cab.Waypoints {
			if !isFinite(wp[0]) || !isFinite(wp[1]) || !isFinite(wp[2]) {
				return fmt.Errorf("%w: cable %q non-finite waypoint", ErrInvalidParam, id)
			}
		}
	}
	for id, ld := range n.Loads {
		if _, ok := n.Buses[ld.BusID]; !ok {
			return fmt.Errorf("%w: load %q references bus %q", ErrUnknownRef, id, ld.BusID)
		}
		if ld.CableID != "" {
			if _, ok := n.Cables[ld.CableID]; !ok {
				return fmt.Errorf("%w: load %q references cable %q", ErrUnknownRef, id, ld.CableID)
			}
		}
		if ld.BreakerID != "" {
			if _, ok := n.Breakers[ld.BreakerID]; !ok {
				return fmt.Errorf("%w: load %q references breaker %q", ErrUnknownRef, id, ld.BreakerID)
			}
		}
		if !isFiniteNonNeg(ld.NominalWatts) || !isFiniteNonNeg(ld.DemandAmps) || !isFiniteNonNeg(ld.MinOperatingV) {
			return fmt.Errorf("%w: load %q parameters", ErrInvalidParam, id)
		}
	}
	return nil
}

// Step advances the electrical network by dtSec seconds using an iterative DC
// nodal solver, updating cable drops/temperatures, breaker I^2*t accumulators,
// and battery Coulomb/Peukert/thermal state.
func (n *PowerNetwork) Step(dtSec float64) (*PowerSnapshot, error) {
	if !isFinitePositive(dtSec) {
		return nil, fmt.Errorf("%w: dtSec=%v", ErrInvalidTimeStep, dtSec)
	}
	if err := n.Validate(); err != nil {
		return nil, err
	}

	busIDs := sortedKeys(n.Buses)
	batIDs := sortedKeys(n.Batteries)
	genIDs := sortedKeys(n.Generators)
	conIDs := sortedKeys(n.Contactors)
	brkIDs := sortedKeys(n.Breakers)
	cabIDs := sortedKeys(n.Cables)
	loadIDs := sortedKeys(n.Loads)

	// Update contactor closed states.
	for _, id := range conIDs {
		c := n.Contactors[id]
		c.Closed = c.CommandedClosed
		c.CurrentA = 0
		c.PowerLossW = 0
	}

	// Precompute cable resistances and ampacities at current cable temperatures.
	cableR := make(map[string]float64, len(cabIDs))
	for _, id := range cabIDs {
		cab := n.Cables[id]
		r, err := cab.ComputeResistanceOhm(cab.TempC)
		if err != nil {
			return nil, err
		}
		amp, err := cab.ComputeAmpacityA()
		if err != nil {
			return nil, err
		}
		cab.ResistanceOhm = r
		cab.AmpacityA = amp
		cableR[id] = r
	}

	// Solve steady-state DC nodal voltages and currents.
	if err := n.solveNodal(busIDs, batIDs, genIDs, conIDs, cabIDs, loadIDs, cableR); err != nil {
		return nil, err
	}

	// Evaluate circuit breaker I^2*t thermal-magnetic trip logic.
	anyNewTrip := n.updateBreakers(brkIDs, loadIDs, dtSec)
	if anyNewTrip {
		// Re-solve immediately so the returned snapshot reflects power cutoff.
		if err := n.solveNodal(busIDs, batIDs, genIDs, conIDs, cabIDs, loadIDs, cableR); err != nil {
			return nil, err
		}
	}

	// Integrate cable thermal rise and telemetry.
	n.updateCables(cabIDs, dtSec)

	// Integrate battery Coulomb/Peukert SoC and thermal mass.
	n.updateBatteries(batIDs, dtSec)

	n.SimTimeSec += dtSec
	return n.buildSnapshot(busIDs, batIDs, genIDs, conIDs, brkIDs, cabIDs, loadIDs), nil
}

func (n *PowerNetwork) contactorClosed(contactorID string) bool {
	if contactorID == "" {
		return true
	}
	c, ok := n.Contactors[contactorID]
	if !ok {
		return false
	}
	return c.Closed
}

func (n *PowerNetwork) solveNodal(
	busIDs []string,
	batIDs []string,
	genIDs []string,
	conIDs []string,
	cabIDs []string,
	loadIDs []string,
	cableR map[string]float64,
) error {
	m := len(busIDs)
	busIndex := make(map[string]int, m)
	for i, id := range busIDs {
		busIndex[id] = i
	}

	// Prepare battery Thevenin equivalents.
	batActive := make([]bool, len(batIDs))
	batOCV := make([]float64, len(batIDs))
	batR := make([]float64, len(batIDs))
	for i, id := range batIDs {
		bat := n.Batteries[id]
		bat.OpenCircuitV = bat.ComputeOpenCircuitV()
		bat.EffectiveRintOhm = bat.ComputeEffectiveRint()
		connected := n.contactorClosed(bat.ContactorID) && bat.Health != FaultDisconnected
		batActive[i] = connected
		batOCV[i] = bat.OpenCircuitV
		batR[i] = bat.EffectiveRintOhm
		if bat.ContactorID != "" {
			if c := n.Contactors[bat.ContactorID]; c != nil {
				batR[i] += c.ResistanceOhm
			}
		}
	}

	// Prepare generator availability.
	genOnline := make([]bool, len(genIDs))
	genR := make([]float64, len(genIDs))
	for i, id := range genIDs {
		g := n.Generators[id]
		active := g.Online && g.CurrentRPM >= g.MinRPM && n.contactorClosed(g.ContactorID) && g.MaxCurrentA > 0
		genOnline[i] = active
		g.Active = active
		r := g.DroopOhm
		if r <= 0 {
			r = 1e-3 // stiff voltage regulator default
		}
		if g.ContactorID != "" {
			if c := n.Contactors[g.ContactorID]; c != nil {
				r += c.ResistanceOhm
			}
		}
		genR[i] = r
	}

	// Track per-generator operating mode: 0 = voltage regulated, 1 = clamped at MaxCurrentA, -1 = diode blocked (I=0).
	genMode := make([]int, len(genIDs))
	// Track per-battery operating mode: 0 = Thevenin active, 1 = discharge clamped, 2 = charge clamped, -1 = empty/full blocked.
	batMode := make([]int, len(batIDs))

	// Initial bus voltage guess: nominal voltage if any source exists on the connected component, else 0.
	vBus := make([]float64, m)
	for i, id := range busIDs {
		vBus[i] = n.Buses[id].NominalV
	}

	loadCurrent := make([]float64, len(loadIDs))
	loadVoltage := make([]float64, len(loadIDs))
	loadPowered := make([]bool, len(loadIDs))

	const maxIter = 32
	for iter := 0; iter < maxIter; iter++ {
		// Step 1: Assemble nodal conductance matrix G * V = I_rhs.
		mat := make([][]float64, m)
		rhs := make([]float64, m)
		for i := range mat {
			mat[i] = make([]float64, m)
			// Tiny leakage conductance keeps disconnected buses cleanly grounded at 0V.
			mat[i][i] = 1e-9
		}

		// Stamp batteries.
		for i, id := range batIDs {
			if !batActive[i] {
				continue
			}
			bat := n.Batteries[id]
			idx := busIndex[bat.BusID]
			switch batMode[i] {
			case 0:
				g := 1.0 / batR[i]
				mat[idx][idx] += g
				rhs[idx] += batOCV[i] * g
			case 1:
				// Max discharge current limit.
				iMax := batteryMaxDischargeA(bat)
				rhs[idx] += iMax
			case 2:
				// Max charge current limit (negative current into bus = sinking from bus).
				iMaxChg := batteryMaxChargeA(bat)
				rhs[idx] -= iMaxChg
			case -1:
				// Blocked (e.g., full SoC preventing further charge or empty SoC preventing discharge).
			}
		}

		// Stamp generators.
		for i, id := range genIDs {
			if !genOnline[i] {
				continue
			}
			g := n.Generators[id]
			idx := busIndex[g.BusID]
			switch genMode[i] {
			case 0:
				cond := 1.0 / genR[i]
				mat[idx][idx] += cond
				rhs[idx] += g.RatedV * cond
			case 1:
				rhs[idx] += g.MaxCurrentA
			case -1:
				// Reverse-current diode blocking.
			}
		}

		// Stamp bus-to-bus tie contactors.
		for _, id := range conIDs {
			c := n.Contactors[id]
			if !c.Closed || c.FromBusID == "" || c.ToBusID == "" || c.FromBusID == c.ToBusID {
				continue
			}
			r := c.ResistanceOhm
			if r <= 0 {
				r = 1e-3
			}
			cond := 1.0 / r
			iFrom := busIndex[c.FromBusID]
			iTo := busIndex[c.ToBusID]
			mat[iFrom][iFrom] += cond
			mat[iTo][iTo] += cond
			mat[iFrom][iTo] -= cond
			mat[iTo][iFrom] -= cond
		}

		// Stamp load currents from previous iteration (on iter==0, evaluate at initial guess after first open-circuit solve).
		if iter > 0 {
			for i, id := range loadIDs {
				if loadCurrent[i] <= 0 {
					continue
				}
				ld := n.Loads[id]
				idx := busIndex[ld.BusID]
				rhs[idx] -= loadCurrent[i]
			}
		}

		// Solve linear system.
		vNew, err := solveLinearSystem(mat, rhs)
		if err != nil {
			return err
		}
		for i := range vNew {
			if vNew[i] < 0 {
				vNew[i] = 0
			}
		}

		// Check generator diode-blocking and current-limit transitions.
		modeChanged := false
		for i, id := range genIDs {
			if !genOnline[i] {
				continue
			}
			g := n.Generators[id]
			vb := vNew[busIndex[g.BusID]]
			iUnclamped := (g.RatedV - vb) / genR[i]
			var nextMode int
			switch {
			case iUnclamped < 0:
				nextMode = -1
			case iUnclamped > g.MaxCurrentA:
				nextMode = 1
			default:
				nextMode = 0
			}
			if nextMode != genMode[i] {
				genMode[i] = nextMode
				modeChanged = true
			}
		}

		// Check battery SoC / C-rate limit transitions.
		for i, id := range batIDs {
			if !batActive[i] {
				continue
			}
			bat := n.Batteries[id]
			vb := vNew[busIndex[bat.BusID]]
			iUnclamped := (batOCV[i] - vb) / batR[i]
			iMaxDis := batteryMaxDischargeA(bat)
			iMaxChg := batteryMaxChargeA(bat)
			var nextMode int
			switch {
			case iUnclamped > 0 && bat.SoC <= 0:
				nextMode = -1
			case iUnclamped < 0 && bat.SoC >= 1.0:
				nextMode = -1
			case iMaxDis > 0 && iUnclamped > iMaxDis:
				nextMode = 1
			case iMaxChg > 0 && -iUnclamped > iMaxChg:
				nextMode = 2
			default:
				nextMode = 0
			}
			if nextMode != batMode[i] {
				batMode[i] = nextMode
				modeChanged = true
			}
		}

		// Evaluate load currents at vNew.
		maxLoadDelta := 0.0
		for i, id := range loadIDs {
			ld := n.Loads[id]
			vb := vNew[busIndex[ld.BusID]]
			newI, newV, powered := n.evaluateLoad(ld, vb, cableR)
			if d := math.Abs(newI - loadCurrent[i]); d > maxLoadDelta {
				maxLoadDelta = d
			}
			loadCurrent[i] = newI
			loadVoltage[i] = newV
			loadPowered[i] = powered
		}

		maxVDelta := 0.0
		for i := range vNew {
			if d := math.Abs(vNew[i] - vBus[i]); d > maxVDelta {
				maxVDelta = d
			}
			vBus[i] = vNew[i]
		}

		if iter > 0 && !modeChanged && maxVDelta < 1e-6 && maxLoadDelta < 1e-6 {
			break
		}
	}

	// Reset telemetry accumulators on buses, cables, breakers, contactors.
	for _, id := range busIDs {
		b := n.Buses[id]
		b.VoltageV = vBus[busIndex[id]]
		b.CurrentA = 0
		b.PowerW = 0
		b.Energized = b.VoltageV > 0.5
		b.UnderVoltage = b.Energized && b.VoltageV < b.UnderVoltageV
	}
	for _, id := range cabIDs {
		cab := n.Cables[id]
		cab.CurrentA = 0
		cab.VoltageDropV = 0
		cab.PowerLossW = 0
	}

	// Commit loads and accumulate cable/bus currents.
	for i, id := range loadIDs {
		ld := n.Loads[id]
		vb := vBus[busIndex[ld.BusID]]
		ld.Powered = loadPowered[i]
		ld.CurrentA = loadCurrent[i]
		ld.VoltageV = loadVoltage[i]
		ld.PowerW = ld.VoltageV * ld.CurrentA
		if ld.Powered {
			ld.VoltageDropV = math.Max(0, vb-ld.VoltageV)
		} else {
			ld.VoltageDropV = 0
		}

		if ld.CableID != "" {
			cab := n.Cables[ld.CableID]
			cab.CurrentA += ld.CurrentA
		}
		if ld.CurrentA > 0 {
			bus := n.Buses[ld.BusID]
			bus.CurrentA += ld.CurrentA
			bus.PowerW += vb * ld.CurrentA
		}
	}

	// Commit battery currents and terminal voltages.
	for i, id := range batIDs {
		bat := n.Batteries[id]
		if !batActive[i] {
			bat.CurrentA = 0
			bat.TerminalV = bat.OpenCircuitV
			bat.PowerW = 0
			continue
		}
		vb := vBus[busIndex[bat.BusID]]
		var curr float64
		switch batMode[i] {
		case 0:
			curr = (batOCV[i] - vb) / batR[i]
		case 1:
			curr = batteryMaxDischargeA(bat)
		case 2:
			curr = -batteryMaxChargeA(bat)
		case -1:
			curr = 0
		}
		bat.CurrentA = curr
		bat.TerminalV = bat.OpenCircuitV - curr*bat.EffectiveRintOhm
		bat.PowerW = bat.TerminalV * curr
		if bat.ContactorID != "" {
			if c := n.Contactors[bat.ContactorID]; c != nil {
				c.CurrentA += curr
				c.PowerLossW += curr * curr * c.ResistanceOhm
			}
		}
	}

	// Commit generator currents and output voltages.
	for i, id := range genIDs {
		g := n.Generators[id]
		if !genOnline[i] {
			g.CurrentA = 0
			g.OutputV = 0
			g.PowerW = 0
			continue
		}
		vb := vBus[busIndex[g.BusID]]
		var curr float64
		switch genMode[i] {
		case 0:
			curr = (g.RatedV - vb) / genR[i]
		case 1:
			curr = g.MaxCurrentA
		case -1:
			curr = 0
		}
		if curr < 0 {
			curr = 0
		}
		g.CurrentA = curr
		g.OutputV = g.RatedV - curr*g.DroopOhm
		g.PowerW = g.OutputV * curr
		if g.ContactorID != "" {
			if c := n.Contactors[g.ContactorID]; c != nil {
				c.CurrentA += curr
				c.PowerLossW += curr * curr * c.ResistanceOhm
			}
		}
	}

	// Commit bus-tie contactor currents.
	for _, id := range conIDs {
		c := n.Contactors[id]
		if !c.Closed || c.FromBusID == "" || c.ToBusID == "" || c.FromBusID == c.ToBusID {
			continue
		}
		r := c.ResistanceOhm
		if r <= 0 {
			r = 1e-3
		}
		vFrom := vBus[busIndex[c.FromBusID]]
		vTo := vBus[busIndex[c.ToBusID]]
		curr := (vFrom - vTo) / r
		c.CurrentA = curr
		c.PowerLossW = curr * curr * r
	}

	return nil
}

func (n *PowerNetwork) evaluateLoad(ld *Load, vBus float64, cableR map[string]float64) (currentA, loadV float64, powered bool) {
	if ld.Disabled || vBus <= 0.1 {
		return 0, 0, false
	}
	if ld.BreakerID != "" {
		if brk := n.Breakers[ld.BreakerID]; brk != nil && brk.Tripped {
			return 0, 0, false
		}
	}
	var rCable float64
	if ld.CableID != "" {
		cab := n.Cables[ld.CableID]
		if cab != nil && cab.Severed {
			return 0, 0, false
		}
		rCable = cableR[ld.CableID]
	}

	if ld.DemandAmps > 0 {
		curr := ld.DemandAmps
		vLoad := vBus - curr*rCable
		if vLoad <= 0 || vLoad < ld.MinOperatingV {
			return 0, 0, false
		}
		return curr, vLoad, true
	}

	if ld.NominalWatts <= 0 {
		if vBus < ld.MinOperatingV {
			return 0, 0, false
		}
		return 0, vBus, true
	}

	// Constant-power load through series cable resistance:
	// V_load * (V_bus - V_load) / R_cable = P  =>  V_load^2 - V_bus*V_load + P*R_cable = 0
	if rCable <= 1e-12 {
		if vBus < ld.MinOperatingV {
			return 0, 0, false
		}
		return ld.NominalWatts / vBus, vBus, true
	}
	disc := vBus*vBus - 4.0*rCable*ld.NominalWatts
	if disc < 0 {
		// Cable resistance too high to deliver requested power (voltage collapse).
		return 0, 0, false
	}
	vLoad := 0.5 * (vBus + math.Sqrt(disc))
	if vLoad <= 0 || vLoad < ld.MinOperatingV {
		return 0, 0, false
	}
	curr := ld.NominalWatts / vLoad
	return curr, vLoad, true
}

func (n *PowerNetwork) updateBreakers(brkIDs, loadIDs []string, dtSec float64) bool {
	brkCurrent := make(map[string]float64, len(brkIDs))
	for _, id := range loadIDs {
		ld := n.Loads[id]
		if ld.BreakerID != "" {
			brkCurrent[ld.BreakerID] += ld.CurrentA
		}
	}

	anyNewTrip := false
	for _, id := range brkIDs {
		brk := n.Breakers[id]
		curr := math.Abs(brkCurrent[id])
		brk.CurrentA = curr
		if brk.Tripped {
			continue
		}
		if curr >= brk.effectiveInstantMult()*brk.RatedAmps {
			brk.Tripped = true
			anyNewTrip = true
			continue
		}
		if curr > brk.RatedAmps {
			brk.TripHeat += (curr*curr - brk.RatedAmps*brk.RatedAmps) * dtSec
			if brk.TripHeat >= brk.effectiveThreshold() {
				brk.Tripped = true
				anyNewTrip = true
			}
		} else if brk.TripHeat > 0 {
			// Thermal cooldown when operating within rating (tau ~ 15 s).
			brk.TripHeat *= math.Exp(-dtSec / 15.0)
			if brk.TripHeat < 1e-6 {
				brk.TripHeat = 0
			}
		}
	}
	return anyNewTrip
}

func (n *PowerNetwork) updateCables(cabIDs []string, dtSec float64) {
	for _, id := range cabIDs {
		cab := n.Cables[id]
		curr := math.Abs(cab.CurrentA)
		cab.VoltageDropV = curr * cab.ResistanceOhm
		cab.PowerLossW = curr * curr * cab.ResistanceOhm
		if cab.AmpacityA > 0 {
			cab.AmpacityRatio = curr / cab.AmpacityA
		} else {
			cab.AmpacityRatio = 0
		}

		// First-order cable thermal model: heat = I^2*R, convective cooling proportional to surface area.
		areaMM2, err := cab.EffectiveCrossSectionMM2()
		if err != nil {
			continue
		}
		lengthM := math.Max(cab.EffectiveLengthM(), 0.1)
		// Thermal capacitance ~ mass_copper * c_p (~385 J/(kg*K), rho ~ 8960 kg/m^3 -> 3.45 J/(K*m*mm^2)).
		thermalCap := math.Max(5.0, 3.45*areaMM2*lengthM)
		// Convective cooling coefficient scaled so cable stabilizes ~50C above ambient at 100% ampacity.
		coolingWPerK := math.Max(0.2, 0.08*math.Sqrt(areaMM2)*lengthM)
		qNet := cab.PowerLossW - coolingWPerK*(cab.TempC-cab.AmbientTempC)
		cab.TempC += (qNet / thermalCap) * dtSec
		cab.CableTempC = cab.TempC
	}
}

func (n *PowerNetwork) updateBatteries(batIDs []string, dtSec float64) {
	for _, id := range batIDs {
		bat := n.Batteries[id]
		curr := bat.CurrentA

		// Peukert discharge / Coulomb charge integration.
		if curr > 0 && bat.CapacityAh > 0 {
			k := bat.EffectivePeukert()
			iRef := math.Max(bat.CapacityAh, 1e-3) // 1C reference current
			effectiveA := curr * math.Pow(curr/iRef, k-1.0)
			dAh := effectiveA * (dtSec / 3600.0)
			bat.SoC = clamp(bat.SoC-dAh/bat.CapacityAh, 0, 1)
		} else if curr < 0 && bat.CapacityAh > 0 {
			const chargeEfficiency = 0.98
			dAh := (-curr) * chargeEfficiency * (dtSec / 3600.0)
			bat.SoC = clamp(bat.SoC+dAh/bat.CapacityAh, 0, 1)
		}

		// Thermal integration: I^2*R_eff Joule heating + fault runaway heating - ambient cooling.
		qGen := curr * curr * bat.EffectiveRintOhm
		if bat.Health == FaultCellShort {
			qGen += 0.05 * bat.NominalV * bat.CapacityAh
		}
		if bat.Health == FaultThermalRunaway {
			qGen += 800.0 + 15.0*math.Max(0, bat.TempC-60.0)
		}
		qCool := bat.ThermalCoolingWPerK * (bat.TempC - bat.AmbientTempC)
		thermalMass := bat.ThermalMassJPerK
		if thermalMass <= 0 {
			thermalMass = 4000.0
		}
		bat.TempC += ((qGen - qCool) / thermalMass) * dtSec
	}
}

func (n *PowerNetwork) buildSnapshot(
	busIDs, batIDs, genIDs, conIDs, brkIDs, cabIDs, loadIDs []string,
) *PowerSnapshot {
	snap := &PowerSnapshot{
		SimTimeSec: n.SimTimeSec,
		Buses:      make(map[string]Bus, len(busIDs)),
		Batteries:  make(map[string]Battery, len(batIDs)),
		Generators: make(map[string]Generator, len(genIDs)),
		Contactors: make(map[string]Contactor, len(conIDs)),
		Breakers:   make(map[string]Breaker, len(brkIDs)),
		Cables:     make(map[string]Cable, len(cabIDs)),
		Loads:      make(map[string]Load, len(loadIDs)),
	}

	for _, id := range busIDs {
		b := *n.Buses[id]
		snap.Buses[id] = b
		if b.UnderVoltage {
			snap.AnyUnderVoltage = true
		}
	}
	for _, id := range batIDs {
		bat := *n.Batteries[id]
		snap.Batteries[id] = bat
		if bat.PowerW > 0 {
			snap.TotalGenerationW += bat.PowerW
		}
	}
	for _, id := range genIDs {
		g := *n.Generators[id]
		snap.Generators[id] = g
		snap.TotalGenerationW += g.PowerW
	}
	for _, id := range conIDs {
		snap.Contactors[id] = *n.Contactors[id]
	}
	for _, id := range brkIDs {
		brk := *n.Breakers[id]
		snap.Breakers[id] = brk
		if brk.Tripped {
			snap.AnyBreakerTripped = true
		}
	}
	for _, id := range cabIDs {
		cab := *n.Cables[id]
		snap.Cables[id] = cab
		snap.TotalCableLossW += cab.PowerLossW
		if cab.AmpacityRatio > 1.0 {
			snap.AnyCableOverAmpacity = true
		}
	}
	for _, id := range loadIDs {
		ld := *n.Loads[id]
		snap.Loads[id] = ld
		snap.TotalLoadW += ld.PowerW
	}
	return snap
}

func batteryMaxDischargeA(bat *Battery) float64 {
	cRate := bat.MaxBurstC
	if cRate <= 0 {
		cRate = bat.MaxContinuousC
	}
	if cRate <= 0 {
		return 0
	}
	return cRate * bat.CapacityAh
}

func batteryMaxChargeA(bat *Battery) float64 {
	cRate := bat.MaxContinuousC
	if cRate <= 0 {
		return 0
	}
	return cRate * bat.CapacityAh
}

// solveLinearSystem solves A*x = b via Gaussian elimination with partial pivoting.
func solveLinearSystem(a [][]float64, b []float64) ([]float64, error) {
	n := len(b)
	if n == 0 {
		return []float64{}, nil
	}
	m := make([][]float64, n)
	rhs := make([]float64, n)
	for i := range n {
		m[i] = make([]float64, n)
		copy(m[i], a[i])
		rhs[i] = b[i]
	}

	for col := range n {
		pivot := col
		maxVal := math.Abs(m[col][col])
		for row := col + 1; row < n; row++ {
			if v := math.Abs(m[row][col]); v > maxVal {
				maxVal = v
				pivot = row
			}
		}
		if maxVal < 1e-18 {
			return nil, fmt.Errorf("%w: singular nodal matrix", ErrInvalidParam)
		}
		if pivot != col {
			m[col], m[pivot] = m[pivot], m[col]
			rhs[col], rhs[pivot] = rhs[pivot], rhs[col]
		}
		diag := m[col][col]
		for row := col + 1; row < n; row++ {
			factor := m[row][col] / diag
			if factor == 0 {
				continue
			}
			for k := col + 1; k < n; k++ {
				m[row][k] -= factor * m[col][k]
			}
			rhs[row] -= factor * rhs[col]
		}
	}

	x := make([]float64, n)
	for row := n - 1; row >= 0; row-- {
		sum := rhs[row]
		for k := row + 1; k < n; k++ {
			sum -= m[row][k] * x[k]
		}
		x[row] = sum / m[row][row]
	}
	return x, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
