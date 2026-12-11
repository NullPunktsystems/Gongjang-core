package fluidnet

import (
	"fmt"
	"math"
	"sort"
)

// FluidNetwork models an arbitrary interconnected piping network of tanks,
// pumps, valves, Darcy-Weisbach pipes, and consumers.
type FluidNetwork struct {
	DefaultFluid FluidKind
	Tanks        map[string]*Tank
	Pumps        map[string]*Pump
	Valves       map[string]*Valve
	Pipes        map[string]*Pipe
	Consumers    map[string]*Consumer
	SimTimeSec   float64
}

// NewFluidNetwork initializes an empty FluidNetwork with non-nil maps.
func NewFluidNetwork(defaultFluid FluidKind) *FluidNetwork {
	if defaultFluid == "" {
		defaultFluid = JetA1
	}
	return &FluidNetwork{
		DefaultFluid: defaultFluid,
		Tanks:        map[string]*Tank{},
		Pumps:        map[string]*Pump{},
		Valves:       map[string]*Valve{},
		Pipes:        map[string]*Pipe{},
		Consumers:    map[string]*Consumer{},
	}
}

// AddTank registers a tank in the network.
func (n *FluidNetwork) AddTank(t *Tank) error {
	if t == nil || t.ID == "" {
		return fmt.Errorf("%w: tank requires non-empty id", ErrInvalidParam)
	}
	if _, exists := n.Tanks[t.ID]; exists {
		return fmt.Errorf("%w: tank %q", ErrDuplicateID, t.ID)
	}
	if t.Fluid == "" {
		t.Fluid = n.DefaultFluid
	}
	n.Tanks[t.ID] = t
	return nil
}

// AddPump registers a pump in the network.
func (n *FluidNetwork) AddPump(p *Pump) error {
	if p == nil || p.ID == "" {
		return fmt.Errorf("%w: pump requires non-empty id", ErrInvalidParam)
	}
	if _, exists := n.Pumps[p.ID]; exists {
		return fmt.Errorf("%w: pump %q", ErrDuplicateID, p.ID)
	}
	if p.NominalVoltageV == 0 {
		p.NominalVoltageV = 28.0
	}
	n.Pumps[p.ID] = p
	return nil
}

// AddValve registers a valve in the network.
func (n *FluidNetwork) AddValve(v *Valve) error {
	if v == nil || v.ID == "" {
		return fmt.Errorf("%w: valve requires non-empty id", ErrInvalidParam)
	}
	if _, exists := n.Valves[v.ID]; exists {
		return fmt.Errorf("%w: valve %q", ErrDuplicateID, v.ID)
	}
	if v.Cv == 0 {
		v.Cv = 10.0
	}
	n.Valves[v.ID] = v
	return nil
}

// AddPipe registers a pipe in the network.
func (n *FluidNetwork) AddPipe(p *Pipe) error {
	if p == nil || p.ID == "" {
		return fmt.Errorf("%w: pipe requires non-empty id", ErrInvalidParam)
	}
	if _, exists := n.Pipes[p.ID]; exists {
		return fmt.Errorf("%w: pipe %q", ErrDuplicateID, p.ID)
	}
	n.Pipes[p.ID] = p
	return nil
}

// AddConsumer registers a fluid consumer in the network.
func (n *FluidNetwork) AddConsumer(c *Consumer) error {
	if c == nil || c.ID == "" {
		return fmt.Errorf("%w: consumer requires non-empty id", ErrInvalidParam)
	}
	if _, exists := n.Consumers[c.ID]; exists {
		return fmt.Errorf("%w: consumer %q", ErrDuplicateID, c.ID)
	}
	n.Consumers[c.ID] = c
	return nil
}

// Validate checks that all physical parameters are finite/bounded and references valid.
func (n *FluidNetwork) Validate() error {
	if _, err := Properties(n.DefaultFluid); err != nil {
		return err
	}
	for id, t := range n.Tanks {
		if _, err := Properties(t.Fluid); err != nil {
			return fmt.Errorf("tank %q: %w", id, err)
		}
		if !isFinitePositive(t.CapacityLiters) ||
			!isFinite(t.LevelLiters) || t.LevelLiters < 0 || t.LevelLiters > t.CapacityLiters+1e-6 ||
			!isFiniteNonNeg(t.PressurizedBar) || !isFiniteNonNeg(t.LeakRateLPM) ||
			!isFinite(t.PositionM[0]) || !isFinite(t.PositionM[1]) || !isFinite(t.PositionM[2]) {
			return fmt.Errorf("%w: tank %q parameters", ErrInvalidParam, id)
		}
	}
	for id, p := range n.Pumps {
		if p.EffectiveInletNode() == "" || p.OutletNode == "" {
			return fmt.Errorf("%w: pump %q requires inlet and outlet nodes", ErrInvalidParam, id)
		}
		if p.SourceTankID != "" {
			if _, ok := n.Tanks[p.SourceTankID]; !ok {
				return fmt.Errorf("%w: pump %q source tank %q", ErrUnknownRef, id, p.SourceTankID)
			}
		}
		if !isFiniteNonNeg(p.MaxHeadBar) || !isFiniteNonNeg(p.MaxFlowLPM) ||
			!isFiniteNonNeg(p.NominalPowerW) || !isFinitePositive(p.NominalVoltageV) {
			return fmt.Errorf("%w: pump %q parameters", ErrInvalidParam, id)
		}
	}
	for id, v := range n.Valves {
		if v.FromNode == "" || v.ToNode == "" {
			return fmt.Errorf("%w: valve %q requires from and to nodes", ErrInvalidParam, id)
		}
		if !isFinite(v.OpenFraction) || v.OpenFraction < 0 || v.OpenFraction > 1 ||
			!isFinitePositive(v.Cv) || !isFiniteNonNeg(v.CrackPressureBar) {
			return fmt.Errorf("%w: valve %q parameters", ErrInvalidParam, id)
		}
	}
	for id, p := range n.Pipes {
		if p.FromNode == "" || p.ToNode == "" {
			return fmt.Errorf("%w: pipe %q requires from and to nodes", ErrInvalidParam, id)
		}
		if !isFinitePositive(p.InnerDiamMM) || !isFiniteNonNeg(p.LengthM) ||
			!isFiniteNonNeg(p.RoughnessMM) || !isFiniteNonNeg(p.MaxPressureBar) {
			return fmt.Errorf("%w: pipe %q parameters", ErrInvalidParam, id)
		}
		for _, wp := range p.Waypoints {
			if !isFinite(wp[0]) || !isFinite(wp[1]) || !isFinite(wp[2]) {
				return fmt.Errorf("%w: pipe %q non-finite waypoint", ErrInvalidParam, id)
			}
		}
	}
	for id, c := range n.Consumers {
		if c.InletNode == "" {
			return fmt.Errorf("%w: consumer %q requires inlet node", ErrInvalidParam, id)
		}
		if !isFiniteNonNeg(c.DemandFlowLPM) || !isFiniteNonNeg(c.MinPressureBar) {
			return fmt.Errorf("%w: consumer %q parameters", ErrInvalidParam, id)
		}
	}
	return nil
}

// Step advances the fluid piping network by dtSec seconds, solving nodal
// pressures and Darcy-Weisbach pipe flows, updating tank volumes and live 3D CG,
// computing pump electrical draw, and flagging consumer starvation.
func (n *FluidNetwork) Step(dtSec float64) (*FluidSnapshot, error) {
	if !isFinitePositive(dtSec) {
		return nil, fmt.Errorf("%w: dtSec=%v", ErrInvalidTimeStep, dtSec)
	}
	if err := n.Validate(); err != nil {
		return nil, err
	}

	tankIDs := sortedKeys(n.Tanks)
	pumpIDs := sortedKeys(n.Pumps)
	valveIDs := sortedKeys(n.Valves)
	pipeIDs := sortedKeys(n.Pipes)
	consIDs := sortedKeys(n.Consumers)

	// Collect all unique nodes in deterministic sorted order.
	nodeSet := map[string]struct{}{}
	tankAtNode := map[string]*Tank{}
	for _, id := range tankIDs {
		t := n.Tanks[id]
		nid := t.EffectiveNodeID()
		nodeSet[nid] = struct{}{}
		tankAtNode[nid] = t
	}
	for _, id := range pumpIDs {
		p := n.Pumps[id]
		nodeSet[p.EffectiveInletNode()] = struct{}{}
		nodeSet[p.OutletNode] = struct{}{}
	}
	for _, id := range valveIDs {
		v := n.Valves[id]
		nodeSet[v.FromNode] = struct{}{}
		nodeSet[v.ToNode] = struct{}{}
	}
	for _, id := range pipeIDs {
		p := n.Pipes[id]
		nodeSet[p.FromNode] = struct{}{}
		nodeSet[p.ToNode] = struct{}{}
	}
	for _, id := range consIDs {
		c := n.Consumers[id]
		nodeSet[c.InletNode] = struct{}{}
	}

	nodeIDs := make([]string, 0, len(nodeSet))
	for nid := range nodeSet {
		nodeIDs = append(nodeIDs, nid)
	}
	sort.Strings(nodeIDs)

	m := len(nodeIDs)
	nodeIndex := make(map[string]int, m)
	for i, nid := range nodeIDs {
		nodeIndex[nid] = i
	}

	props, err := n.resolveFluidProps(tankIDs)
	if err != nil {
		return nil, err
	}
	sg := props.DensityKgM3 / 1000.0

	// Branch flow iterates (LPM).
	pipeFlow := make([]float64, len(pipeIDs))
	valveFlow := make([]float64, len(valveIDs))
	pumpFlow := make([]float64, len(pumpIDs))
	pumpCav := make([]bool, len(pumpIDs))
	consFlow := make([]float64, len(consIDs))
	pNode := make([]float64, m)

	// Initialize tank node pressures.
	for i, nid := range nodeIDs {
		if t, ok := tankAtNode[nid]; ok {
			pNode[i] = tankBoundaryPressure(t)
		}
	}

	const maxIter = 48
	const relax = 0.55

	for iter := 0; iter < maxIter; iter++ {
		mat := make([][]float64, m)
		rhs := make([]float64, m)
		for i := range m {
			mat[i] = make([]float64, m)
			mat[i][i] = 1e-9 // tiny ground bleed for isolated nodes
		}

		// Stamp tank boundary pressures via stiff conductance so tanks act as
		// pressure reservoirs while allowing exact net flow extraction.
		const gTank = 1e6 // LPM / bar
		for _, id := range tankIDs {
			t := n.Tanks[id]
			idx := nodeIndex[t.EffectiveNodeID()]
			pTank := tankBoundaryPressure(t)
			mat[idx][idx] += gTank
			rhs[idx] += gTank * pTank
		}

		// Stamp pipes (Darcy-Weisbach conductance, or ambient rupture vent).
		for i, id := range pipeIDs {
			p := n.Pipes[id]
			iFrom := nodeIndex[p.FromNode]
			iTo := nodeIndex[p.ToNode]
			if p.Ruptured {
				// Ruptured pipe vents both ends directly to ambient 0 bar.
				dM := p.InnerDiamMM * 1e-3
				area := 0.25 * math.Pi * dM * dM
				// High orifice discharge conductance to 0 bar gauge.
				gRupture := math.Max(500.0, 4.0e6*area)
				mat[iFrom][iFrom] += gRupture
				mat[iTo][iTo] += gRupture
				continue
			}

			// Block outflow from an empty tank.
			if isEmptyTank(tankAtNode[p.FromNode]) && pNode[iFrom] >= pNode[iTo] {
				continue
			}
			if isEmptyTank(tankAtNode[p.ToNode]) && pNode[iTo] >= pNode[iFrom] {
				continue
			}

			gPipe := pipeConductance(props, p, pipeFlow[i])
			mat[iFrom][iFrom] += gPipe
			mat[iTo][iTo] += gPipe
			mat[iFrom][iTo] -= gPipe
			mat[iTo][iFrom] -= gPipe
		}

		// Stamp valves.
		for i, id := range valveIDs {
			v := n.Valves[id]
			iFrom := nodeIndex[v.FromNode]
			iTo := nodeIndex[v.ToNode]
			dp := pNode[iFrom] - pNode[iTo]

			if isEmptyTank(tankAtNode[v.FromNode]) && dp >= 0 {
				continue
			}
			if isEmptyTank(tankAtNode[v.ToNode]) && dp <= 0 {
				continue
			}

			gValve, dpOffset := valveLinearized(v, sg, dp, valveFlow[i])
			if gValve <= 0 {
				continue
			}
			mat[iFrom][iFrom] += gValve
			mat[iTo][iTo] += gValve
			mat[iFrom][iTo] -= gValve
			mat[iTo][iFrom] -= gValve
			if dpOffset != 0 {
				// Q = G * (P_from - P_to - dpOffset)
				rhs[iFrom] += gValve * dpOffset
				rhs[iTo] -= gValve * dpOffset
			}
		}

		// Stamp pumps.
		for i, id := range pumpIDs {
			p := n.Pumps[id]
			if !p.Powered || !p.Enabled || p.MaxHeadBar <= 0 || p.MaxFlowLPM <= 0 {
				pumpCav[i] = false
				continue
			}
			inlet := p.EffectiveInletNode()
			iIn := nodeIndex[inlet]
			iOut := nodeIndex[p.OutletNode]

			// Check empty source tank or vapor-pressure cavitation.
			srcEmpty := false
			if p.SourceTankID != "" {
				if st := n.Tanks[p.SourceTankID]; st != nil && st.LevelLiters <= 0 {
					srcEmpty = true
				}
			}
			if t := tankAtNode[inlet]; t != nil && t.LevelLiters <= 0 {
				srcEmpty = true
			}
			pInAbsPa := 1.01325e5 + pNode[iIn]*1e5
			if srcEmpty || pInAbsPa <= props.VaporPressurePa {
				pumpCav[i] = true
				continue
			}
			pumpCav[i] = false

			// Centrifugal pump curve: dP = H0 * (1 - (Q/Qmax)^2).
			qEst := clamp(pumpFlow[i], 0, p.MaxFlowLPM)
			qRatio := qEst / p.MaxFlowLPM
			hAtQ := p.MaxHeadBar * (1.0 - qRatio*qRatio)
			// Tangent slope d(-dP)/dQ = 2*H0*Q/Qmax^2, floored for numerical conditioning.
			rPump := math.Max(2.0*p.MaxHeadBar*qEst/(p.MaxFlowLPM*p.MaxFlowLPM), 0.05*p.MaxHeadBar/p.MaxFlowLPM)
			gPump := 1.0 / rPump
			hEq := hAtQ + rPump*qEst

			// Prevent reverse flow through a running pump.
			if iter > 0 && pNode[iOut] > pNode[iIn]+p.MaxHeadBar {
				continue
			}
			mat[iIn][iIn] += gPump
			mat[iOut][iOut] += gPump
			mat[iIn][iOut] -= gPump
			mat[iOut][iIn] -= gPump
			rhs[iIn] -= gPump * hEq
			rhs[iOut] += gPump * hEq
		}

		// Stamp consumer flow sinks from previous iteration.
		if iter > 0 {
			for i, id := range consIDs {
				if consFlow[i] <= 0 {
					continue
				}
				c := n.Consumers[id]
				idx := nodeIndex[c.InletNode]
				rhs[idx] -= consFlow[i]
			}
		}

		pSolved, err := solveLinearSystem(mat, rhs)
		if err != nil {
			return nil, err
		}

		// Compute updated branch flows and apply under-relaxation.
		maxDP := 0.0
		for i := range m {
			if pSolved[i] < 0 {
				pSolved[i] = 0
			}
			nextP := pSolved[i]
			if iter > 0 {
				nextP = (1.0-relax)*pNode[i] + relax*pSolved[i]
			}
			if d := math.Abs(nextP - pNode[i]); d > maxDP {
				maxDP = d
			}
			pNode[i] = nextP
		}

		maxDQ := 0.0
		for i, id := range pipeIDs {
			p := n.Pipes[id]
			if p.Ruptured {
				pipeFlow[i] = 0
				continue
			}
			dp := pNode[nodeIndex[p.FromNode]] - pNode[nodeIndex[p.ToNode]]
			if (isEmptyTank(tankAtNode[p.FromNode]) && dp >= 0) ||
				(isEmptyTank(tankAtNode[p.ToNode]) && dp <= 0) {
				pipeFlow[i] = 0
				continue
			}
			gPipe := pipeConductance(props, p, pipeFlow[i])
			qNew := gPipe * dp
			nextQ := (1.0-relax)*pipeFlow[i] + relax*qNew
			if d := math.Abs(nextQ - pipeFlow[i]); d > maxDQ {
				maxDQ = d
			}
			pipeFlow[i] = nextQ
		}

		for i, id := range valveIDs {
			v := n.Valves[id]
			dp := pNode[nodeIndex[v.FromNode]] - pNode[nodeIndex[v.ToNode]]
			if (isEmptyTank(tankAtNode[v.FromNode]) && dp >= 0) ||
				(isEmptyTank(tankAtNode[v.ToNode]) && dp <= 0) {
				valveFlow[i] = 0
				continue
			}
			qNew := valveExactFlow(v, sg, dp)
			nextQ := (1.0-relax)*valveFlow[i] + relax*qNew
			if d := math.Abs(nextQ - valveFlow[i]); d > maxDQ {
				maxDQ = d
			}
			valveFlow[i] = nextQ
		}

		for i, id := range pumpIDs {
			p := n.Pumps[id]
			if !p.Powered || !p.Enabled || pumpCav[i] || p.MaxHeadBar <= 0 || p.MaxFlowLPM <= 0 {
				pumpFlow[i] = 0
				continue
			}
			iIn := nodeIndex[p.EffectiveInletNode()]
			iOut := nodeIndex[p.OutletNode]
			dpPump := pNode[iOut] - pNode[iIn]
			var qNew float64
			if dpPump >= p.MaxHeadBar {
				qNew = 0
			} else if dpPump <= 0 {
				qNew = p.MaxFlowLPM
			} else {
				qNew = p.MaxFlowLPM * math.Sqrt(clamp(1.0-dpPump/p.MaxHeadBar, 0, 1))
			}
			nextQ := (1.0-relax)*pumpFlow[i] + relax*qNew
			if d := math.Abs(nextQ - pumpFlow[i]); d > maxDQ {
				maxDQ = d
			}
			pumpFlow[i] = nextQ
		}

		for i, id := range consIDs {
			c := n.Consumers[id]
			pn := pNode[nodeIndex[c.InletNode]]
			qTarget := consumerFlowForPressure(c, pn)
			nextQ := (1.0-relax)*consFlow[i] + relax*qTarget
			if d := math.Abs(nextQ - consFlow[i]); d > maxDQ {
				maxDQ = d
			}
			consFlow[i] = nextQ
		}

		if iter > 2 && maxDP < 1e-5 && maxDQ < 1e-4 {
			break
		}
	}

	// Commit pipe telemetry with exact Darcy-Weisbach evaluation.
	tankNetFlow := make(map[string]float64, len(tankIDs))
	for i, id := range pipeIDs {
		p := n.Pipes[id]
		pFrom := pNode[nodeIndex[p.FromNode]]
		pTo := pNode[nodeIndex[p.ToNode]]
		p.MaxNodePressureBar = math.Max(pFrom, pTo)
		p.BurstWarning = p.MaxPressureBar > 0 && p.MaxNodePressureBar > p.MaxPressureBar

		if p.Ruptured {
			p.FlowLPM = 0
			p.VelocityMS = 0
			p.Reynolds = 0
			p.FrictionFactor = 0
			p.PressureDropBar = math.Abs(pFrom - pTo)
			continue
		}
		q := pipeFlow[i]
		p.FlowLPM = q
		dropBar, vel, re, f, err := DarcyWeisbachDropBar(
			props,
			p.InnerDiamMM,
			p.EffectiveLengthM(),
			p.RoughnessMM,
			q,
		)
		if err != nil {
			return nil, err
		}
		p.VelocityMS = vel
		p.Reynolds = re
		p.FrictionFactor = f
		p.PressureDropBar = dropBar

		if t, ok := tankAtNode[p.FromNode]; ok {
			tankNetFlow[t.ID] -= q
		}
		if t, ok := tankAtNode[p.ToNode]; ok {
			tankNetFlow[t.ID] += q
		}
	}

	// Commit valve telemetry.
	for i, id := range valveIDs {
		v := n.Valves[id]
		pFrom := pNode[nodeIndex[v.FromNode]]
		pTo := pNode[nodeIndex[v.ToNode]]
		v.FlowLPM = valveFlow[i]
		v.PressureDropBar = pFrom - pTo
		v.Open = math.Abs(v.FlowLPM) > 1e-6 || (v.Kind != ValveCheck && v.Kind != ValveRelief && v.OpenFraction > 0)

		if t, ok := tankAtNode[v.FromNode]; ok {
			tankNetFlow[t.ID] -= v.FlowLPM
		}
		if t, ok := tankAtNode[v.ToNode]; ok {
			tankNetFlow[t.ID] += v.FlowLPM
		}
	}

	// Commit pump telemetry and electrical power demand.
	for i, id := range pumpIDs {
		p := n.Pumps[id]
		inlet := p.EffectiveInletNode()
		p.OutletBar = pNode[nodeIndex[p.OutletNode]]
		p.Cavitating = pumpCav[i]
		if !p.Powered || !p.Enabled {
			p.CurrentFlowLPM = 0
			p.PowerW = 0
			p.DrawAmps = 0
			continue
		}
		if p.Cavitating {
			p.CurrentFlowLPM = 0
			p.PowerW = 0.25 * p.NominalPowerW
			p.DrawAmps = p.PowerW / p.NominalVoltageV
			continue
		}
		p.CurrentFlowLPM = pumpFlow[i]
		loadFrac := 0.20 + 0.80*clamp(p.CurrentFlowLPM/math.Max(p.MaxFlowLPM, 1e-6), 0, 1)
		p.PowerW = p.NominalPowerW * loadFrac
		p.DrawAmps = p.PowerW / p.NominalVoltageV

		if t, ok := tankAtNode[inlet]; ok {
			tankNetFlow[t.ID] -= p.CurrentFlowLPM
		}
		if t, ok := tankAtNode[p.OutletNode]; ok {
			tankNetFlow[t.ID] += p.CurrentFlowLPM
		}
	}

	// Commit consumer telemetry and starvation status.
	for i, id := range consIDs {
		c := n.Consumers[id]
		pn := pNode[nodeIndex[c.InletNode]]
		c.InletPressureBar = pn
		c.ActualFlowLPM = consFlow[i]
		c.Starved = c.DemandFlowLPM > 0 && (pn < c.MinPressureBar || c.ActualFlowLPM < 0.95*c.DemandFlowLPM)

		if t, ok := tankAtNode[c.InletNode]; ok {
			tankNetFlow[t.ID] -= c.ActualFlowLPM
		}
	}

	// Integrate tank volumes and compute total mass & 3D fluid CG.
	for _, id := range tankIDs {
		t := n.Tanks[id]
		t.PressureBar = pNode[nodeIndex[t.EffectiveNodeID()]]
		leak := 0.0
		if t.LevelLiters > 0 && t.LeakRateLPM > 0 {
			leak = t.LeakRateLPM
		}
		netLPM := tankNetFlow[id] - leak
		t.NetFlowLPM = netLPM
		t.LevelLiters = clamp(t.LevelLiters+netLPM*(dtSec/60.0), 0, t.CapacityLiters)
	}

	n.SimTimeSec += dtSec
	return n.buildSnapshot(nodeIDs, pNode, tankIDs, pumpIDs, valveIDs, pipeIDs, consIDs), nil
}

func (n *FluidNetwork) resolveFluidProps(tankIDs []string) (FluidProperties, error) {
	if len(tankIDs) > 0 {
		return Properties(n.Tanks[tankIDs[0]].Fluid)
	}
	return Properties(n.DefaultFluid)
}

func tankBoundaryPressure(t *Tank) float64 {
	if t.LevelLiters <= 0 {
		return 0
	}
	base := t.HydrostaticHeadBar()
	if !t.Vented {
		base += t.PressurizedBar
	}
	return base
}

func isEmptyTank(t *Tank) bool {
	return t != nil && t.LevelLiters <= 0
}

func pipeConductance(props FluidProperties, p *Pipe, qEstLPM float64) float64 {
	lengthM := p.EffectiveLengthM()
	if lengthM <= 0 {
		return 1e5
	}
	qProbe := math.Max(math.Abs(qEstLPM), 1e-3)
	dropBar, _, _, _, err := DarcyWeisbachDropBar(props, p.InnerDiamMM, lengthM, p.RoughnessMM, qProbe)
	if err != nil || dropBar <= 1e-12 {
		return 1e5
	}
	return clamp(qProbe/dropBar, 1e-6, 1e5)
}

// valveExactFlow computes Q (LPM) from standard Cv orifice equation:
// Q_LPM = 14.42 * Cv * OpenFraction * sqrt(|dP_bar| / SG).
func valveExactFlow(v *Valve, sg, dp float64) float64 {
	const cvToLPM = 14.42
	switch v.Kind {
	case ValveCheck:
		effDP := dp - v.CrackPressureBar
		if effDP <= 0 {
			return 0
		}
		open := v.OpenFraction
		if open <= 0 {
			open = 1.0
		}
		return cvToLPM * v.Cv * open * math.Sqrt(effDP/sg)
	case ValveRelief:
		effDP := dp - v.CrackPressureBar
		if effDP <= 0 {
			return 0
		}
		return cvToLPM * v.Cv * math.Sqrt(effDP/sg)
	default:
		if v.OpenFraction <= 0 || dp == 0 {
			return 0
		}
		sign := 1.0
		if dp < 0 {
			sign = -1.0
		}
		return sign * cvToLPM * v.Cv * v.OpenFraction * math.Sqrt(math.Abs(dp)/sg)
	}
}

func valveLinearized(v *Valve, sg, dp, qEst float64) (conductance, dpOffset float64) {
	const cvToLPM = 14.42
	switch v.Kind {
	case ValveCheck:
		if dp <= v.CrackPressureBar {
			return 0, 0
		}
		open := v.OpenFraction
		if open <= 0 {
			open = 1.0
		}
		k := cvToLPM * v.Cv * open / math.Sqrt(sg)
		effDP := math.Max(dp-v.CrackPressureBar, 1e-4)
		return clamp(k/math.Sqrt(effDP), 1e-6, 1e5), v.CrackPressureBar
	case ValveRelief:
		if dp <= v.CrackPressureBar {
			return 0, 0
		}
		k := cvToLPM * v.Cv / math.Sqrt(sg)
		effDP := math.Max(dp-v.CrackPressureBar, 1e-4)
		return clamp(k/math.Sqrt(effDP), 1e-6, 1e5), v.CrackPressureBar
	default:
		if v.OpenFraction <= 0 {
			return 0, 0
		}
		k := cvToLPM * v.Cv * v.OpenFraction / math.Sqrt(sg)
		dpAbs := math.Max(math.Abs(dp), 1e-4)
		if math.Abs(qEst) > 1e-4 {
			dpAbs = math.Max(dpAbs, (qEst/k)*(qEst/k))
		}
		return clamp(k/math.Sqrt(dpAbs), 1e-6, 1e5), 0
	}
}

func consumerFlowForPressure(c *Consumer, pBar float64) float64 {
	if c.DemandFlowLPM <= 0 || pBar <= 1e-5 {
		return 0
	}
	if c.MinPressureBar <= 0 || pBar >= c.MinPressureBar {
		return c.DemandFlowLPM
	}
	return c.DemandFlowLPM * clamp(pBar/c.MinPressureBar, 0, 1)
}

func (n *FluidNetwork) buildSnapshot(
	nodeIDs []string,
	pNode []float64,
	tankIDs, pumpIDs, valveIDs, pipeIDs, consIDs []string,
) *FluidSnapshot {
	snap := &FluidSnapshot{
		SimTimeSec:       n.SimTimeSec,
		NodePressuresBar: make(map[string]float64, len(nodeIDs)),
		Tanks:            make(map[string]Tank, len(tankIDs)),
		Pumps:            make(map[string]Pump, len(pumpIDs)),
		Valves:           make(map[string]Valve, len(valveIDs)),
		Pipes:            make(map[string]Pipe, len(pipeIDs)),
		Consumers:        make(map[string]Consumer, len(consIDs)),
	}

	for i, nid := range nodeIDs {
		snap.NodePressuresBar[nid] = pNode[i]
	}

	var totalMass float64
	var moment [3]float64
	for _, id := range tankIDs {
		t := *n.Tanks[id]
		snap.Tanks[id] = t
		mKg := t.MassKg()
		totalMass += mKg
		moment[0] += mKg * t.PositionM[0]
		moment[1] += mKg * t.PositionM[1]
		moment[2] += mKg * t.PositionM[2]
	}
	snap.TotalFluidMassKg = totalMass
	if totalMass > 0 {
		snap.FluidCGM = [3]float64{
			moment[0] / totalMass,
			moment[1] / totalMass,
			moment[2] / totalMass,
		}
	}

	for _, id := range pumpIDs {
		p := *n.Pumps[id]
		snap.Pumps[id] = p
		snap.TotalPumpPowerW += p.PowerW
		snap.TotalPumpDrawAmps += p.DrawAmps
		if p.Cavitating {
			snap.AnyCavitating = true
		}
	}
	for _, id := range valveIDs {
		snap.Valves[id] = *n.Valves[id]
	}
	for _, id := range pipeIDs {
		p := *n.Pipes[id]
		snap.Pipes[id] = p
		if p.BurstWarning {
			snap.AnyBurstWarning = true
		}
	}
	for _, id := range consIDs {
		c := *n.Consumers[id]
		snap.Consumers[id] = c
		if c.Starved {
			snap.AnyStarved = true
		}
	}
	return snap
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
			return nil, fmt.Errorf("%w: singular fluid nodal matrix", ErrInvalidParam)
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
