package spice

import (
	"fmt"
	"math"
	"math/cmplx"
	"math/rand"
	"sort"
	"strings"
	"sync"
)

func (c *Circuit) assembleACMatrix(idx *mnaIndex, dcX []float64, omega float64, stampSources bool) *complexMat {
	mat := newComplexMat(idx.size)
	for i := 0; i < idx.numNodes; i++ {
		mat.addA(i, i, complex(1e-12, 0))
	}
	for _, e := range c.Elements {
		switch e.Kind {
		case ElemResistor:
			if len(e.Nodes) >= 2 && e.Value > 0 {
				mat.stampY(idx.node(e.Nodes[0]), idx.node(e.Nodes[1]), complex(1.0/e.Value, 0))
			}
		case ElemCapacitor:
			if len(e.Nodes) >= 2 {
				mat.stampY(idx.node(e.Nodes[0]), idx.node(e.Nodes[1]), complex(0, omega*e.Value))
			}
		case ElemInductor:
			if len(e.Nodes) >= 2 {
				br := idx.branchRow(e.Name)
				np, nn := idx.node(e.Nodes[0]), idx.node(e.Nodes[1])
				if np > 0 {
					mat.addA(np-1, br, 1)
					mat.addA(br, np-1, 1)
				}
				if nn > 0 {
					mat.addA(nn-1, br, -1)
					mat.addA(br, nn-1, -1)
				}
				mat.addA(br, br, complex(0, -omega*e.Value))
			}
		case ElemVSource:
			if len(e.Nodes) >= 2 {
				br := idx.branchRow(e.Name)
				np, nn := idx.node(e.Nodes[0]), idx.node(e.Nodes[1])
				if np > 0 {
					mat.addA(np-1, br, 1)
					mat.addA(br, np-1, 1)
				}
				if nn > 0 {
					mat.addA(nn-1, br, -1)
					mat.addA(br, nn-1, -1)
				}
				if stampSources && e.ACMag != 0 {
					ph := e.ACPhaseDeg * math.Pi / 180.0
					mat.addB(br, cmplx.Rect(e.ACMag, ph))
				}
			}
		case ElemISource:
			if stampSources && len(e.Nodes) >= 2 && e.ACMag != 0 {
				ph := e.ACPhaseDeg * math.Pi / 180.0
				ival := cmplx.Rect(e.ACMag, ph)
				np, nn := idx.node(e.Nodes[0]), idx.node(e.Nodes[1])
				if np > 0 {
					mat.addB(np-1, -ival)
				}
				if nn > 0 {
					mat.addB(nn-1, ival)
				}
			}
		case ElemVCVS:
			if len(e.Nodes) >= 4 {
				br := idx.branchRow(e.Name)
				np, nn := idx.node(e.Nodes[0]), idx.node(e.Nodes[1])
				ncp, ncn := idx.node(e.Nodes[2]), idx.node(e.Nodes[3])
				if np > 0 {
					mat.addA(np-1, br, 1)
					mat.addA(br, np-1, 1)
				}
				if nn > 0 {
					mat.addA(nn-1, br, -1)
					mat.addA(br, nn-1, -1)
				}
				if ncp > 0 {
					mat.addA(br, ncp-1, complex(-e.Value, 0))
				}
				if ncn > 0 {
					mat.addA(br, ncn-1, complex(e.Value, 0))
				}
			}
		case ElemVCCS:
			if len(e.Nodes) >= 4 {
				stampComplexVCCS(mat, idx.node(e.Nodes[0]), idx.node(e.Nodes[1]), idx.node(e.Nodes[2]), idx.node(e.Nodes[3]), complex(e.Value, 0))
			}
		case ElemDiode:
			if len(e.Nodes) >= 2 {
				na, nk := idx.node(e.Nodes[0]), idx.node(e.Nodes[1])
				vd := nodeV(dcX, na) - nodeV(dcX, nk)
				m := c.lookupModel(e.ModelName, DefaultDiodeModel(e.ModelName))
				_, gd := diodeEval(vd, m)
				mat.stampY(na, nk, complex(gd, omega*m.Cjo))
			}
		case ElemBJT:
			if len(e.Nodes) >= 3 {
				nc, nb, ne := idx.node(e.Nodes[0]), idx.node(e.Nodes[1]), idx.node(e.Nodes[2])
				vbe := nodeV(dcX, nb) - nodeV(dcX, ne)
				vbc := nodeV(dcX, nb) - nodeV(dcX, nc)
				m := c.lookupModel(e.ModelName, DefaultBJTModel(e.ModelName, false))
				_, _, gce, gcc, gbe, gbc := bjtEval(vbe, vbc, m)
				stampComplexVCCS(mat, nc, ne, nb, ne, complex(gce, 0))
				stampComplexVCCS(mat, nc, ne, nb, nc, complex(gcc, 0))
				stampComplexVCCS(mat, nb, ne, nb, ne, complex(gbe, 0))
				stampComplexVCCS(mat, nb, ne, nb, nc, complex(gbc, 0))
			}
		case ElemMOSFET:
			if len(e.Nodes) >= 3 {
				nd, ng, ns := idx.node(e.Nodes[0]), idx.node(e.Nodes[1]), idx.node(e.Nodes[2])
				vgs := nodeV(dcX, ng) - nodeV(dcX, ns)
				vds := nodeV(dcX, nd) - nodeV(dcX, ns)
				m := c.lookupModel(e.ModelName, DefaultMOSFETModel(e.ModelName, false))
				_, gm, gds := mosfetEval(vgs, vds, m)
				mat.stampY(nd, ns, complex(gds, 0))
				stampComplexVCCS(mat, nd, ns, ng, ns, complex(gm, 0))
			}
		}
	}
	return mat
}

func buildFreqGrid(startHz, stopHz float64, ptsPerDec, linPts int, logScale bool) []float64 {
	if startHz == stopHz {
		return []float64{startHz}
	}
	if !logScale && linPts > 1 {
		out := make([]float64, linPts)
		step := (stopHz - startHz) / float64(linPts-1)
		for i := range linPts {
			out[i] = startHz + float64(i)*step
		}
		return out
	}
	if ptsPerDec <= 0 {
		ptsPerDec = 20
	}
	decades := math.Log10(stopHz / startHz)
	total := int(math.Ceil(decades*float64(ptsPerDec))) + 1
	if total < 2 {
		total = 2
	}
	out := make([]float64, total)
	for i := range total {
		frac := float64(i) / float64(total-1)
		out[i] = startHz * math.Pow(10.0, frac*decades)
	}
	return out
}

// SimulateTransient performs adaptive-timestep Trapezoidal or Backward-Euler
// time-domain simulation with breakpoint alignment on PULSE/PWL sources.
func (c *Circuit) SimulateTransient(cfg TransientConfig) (*TransientResult, error) {
	if c == nil {
		return nil, ErrNilCircuit
	}
	if cfg.StopS <= 0 || cfg.StepS <= 0 {
		return nil, fmt.Errorf("spice: invalid transient config step=%.3g stop=%.3g", cfg.StepS, cfg.StopS)
	}
	maxStep := cfg.MaxStepS
	if maxStep <= 0 {
		maxStep = cfg.StepS
	}
	minStep := cfg.MinStepS
	if minStep <= 0 {
		minStep = cfg.StepS * 1e-4
	}

	idx := buildMNAIndex(c)
	var xPrev []float64
	if cfg.UseInitialConditions {
		xPrev = make([]float64, idx.size)
	} else {
		var err error
		xPrev, _, err = c.solveDCVec(idx, 1e-12, nil)
		if err != nil {
			return nil, fmt.Errorf("transient initial DC: %w", err)
		}
	}

	bpSet := []float64{}
	for _, e := range c.Elements {
		if e.Kind == ElemVSource || e.Kind == ElemISource {
			bpSet = append(bpSet, e.Wave.Breakpoints(cfg.StopS)...)
		}
	}
	sort.Float64s(bpSet)

	capIPrev := make(map[string]float64)
	indVPrev := make(map[string]float64)

	res := &TransientResult{
		Times:          []float64{0},
		NodeVoltages:   make(map[string][]float64, idx.numNodes),
		BranchCurrents: make(map[string][]float64, idx.numBranch),
	}
	for i := 1; i <= idx.numNodes; i++ {
		res.NodeVoltages[idx.nodeNames[i]] = []float64{xPrev[i-1]}
	}
	for i, name := range idx.branchSeq {
		res.BranchCurrents[name] = []float64{xPrev[idx.numNodes+i]}
	}

	t := 0.0
	dt := cfg.StepS
	stepNum := 0
	bpIdx := 0

	for t < cfg.StopS-1e-15 {
		for bpIdx < len(bpSet) && bpSet[bpIdx] <= t+1e-15 {
			bpIdx++
		}
		nextTarget := cfg.StopS
		hitBP := false
		if bpIdx < len(bpSet) && bpSet[bpIdx] < nextTarget {
			nextTarget = bpSet[bpIdx]
			hitBP = true
		}
		curDT := dt
		if t+curDT > nextTarget {
			curDT = nextTarget - t
		}
		if curDT < 1e-15 {
			break
		}

		useTrap := cfg.Method == MethodTrapezoidal && stepNum > 0 && !hitBP

		xNext, err := c.solveTransientStep(idx, t+curDT, curDT, useTrap, xPrev, capIPrev, indVPrev)
		if err != nil {
			if curDT > minStep*2 {
				dt = curDT * 0.5
				continue
			}
			return nil, fmt.Errorf("transient step at t=%.6g: %w", t+curDT, err)
		}

		for _, e := range c.Elements {
			switch e.Kind {
			case ElemCapacitor:
				if len(e.Nodes) < 2 {
					continue
				}
				n1, n2 := idx.node(e.Nodes[0]), idx.node(e.Nodes[1])
				vPrev := nodeV(xPrev, n1) - nodeV(xPrev, n2)
				vNext := nodeV(xNext, n1) - nodeV(xNext, n2)
				if useTrap {
					capIPrev[e.Name] = (2.0*e.Value/curDT)*(vNext-vPrev) - capIPrev[e.Name]
				} else {
					capIPrev[e.Name] = (e.Value / curDT) * (vNext - vPrev)
				}
			case ElemInductor:
				if len(e.Nodes) < 2 {
					continue
				}
				n1, n2 := idx.node(e.Nodes[0]), idx.node(e.Nodes[1])
				indVPrev[e.Name] = nodeV(xNext, n1) - nodeV(xNext, n2)
			}
		}

		maxDV := 0.0
		for i := 0; i < idx.numNodes; i++ {
			dv := math.Abs(xNext[i] - xPrev[i])
			if dv > maxDV {
				maxDV = dv
			}
		}
		if maxDV > 0.5 && dt > minStep {
			dt = math.Max(minStep, dt*0.7)
		} else if maxDV < 0.05 && dt < maxStep {
			dt = math.Min(maxStep, dt*1.25)
		}

		t += curDT
		xPrev = xNext
		stepNum++

		res.Times = append(res.Times, t)
		for i := 1; i <= idx.numNodes; i++ {
			res.NodeVoltages[idx.nodeNames[i]] = append(res.NodeVoltages[idx.nodeNames[i]], xNext[i-1])
		}
		for i, name := range idx.branchSeq {
			res.BranchCurrents[name] = append(res.BranchCurrents[name], xNext[idx.numNodes+i])
		}

		if stepNum > 500000 {
			break
		}
	}

	return res, nil
}

func (c *Circuit) solveTransientStep(
	idx *mnaIndex,
	tNext, dt float64,
	useTrap bool,
	xPrev []float64,
	capIPrev, indVPrev map[string]float64,
) ([]float64, error) {
	x := append([]float64(nil), xPrev...)
	maxIter := 1
	if c.hasNonlinear() {
		maxIter = 60
	}

	for iter := 1; iter <= maxIter; iter++ {
		mat := newDenseMat(idx.size)
		for i := 0; i < idx.numNodes; i++ {
			mat.addA(i, i, 1e-12)
		}

		for _, e := range c.Elements {
			switch e.Kind {
			case ElemResistor:
				if len(e.Nodes) >= 2 && e.Value > 0 {
					mat.stampG(idx.node(e.Nodes[0]), idx.node(e.Nodes[1]), 1.0/e.Value)
				}
			case ElemCapacitor:
				if len(e.Nodes) < 2 {
					continue
				}
				n1, n2 := idx.node(e.Nodes[0]), idx.node(e.Nodes[1])
				vPrev := nodeV(xPrev, n1) - nodeV(xPrev, n2)
				if useTrap {
					gEq := 2.0 * e.Value / dt
					iEq := -(gEq*vPrev + capIPrev[e.Name])
					mat.stampG(n1, n2, gEq)
					mat.stampCurrent(n1, n2, iEq)
				} else {
					gEq := e.Value / dt
					iEq := -gEq * vPrev
					mat.stampG(n1, n2, gEq)
					mat.stampCurrent(n1, n2, iEq)
				}
			case ElemInductor:
				if len(e.Nodes) < 2 {
					continue
				}
				n1, n2 := idx.node(e.Nodes[0]), idx.node(e.Nodes[1])
				br := idx.branchRow(e.Name)
				iPrev := xPrev[br]
				if useTrap {
					rEq := 2.0 * e.Value / dt
					vEq := -(rEq*iPrev + indVPrev[e.Name])
					mat.stampVSource(n1, n2, br, vEq)
					mat.addA(br, br, -rEq)
				} else {
					rEq := e.Value / dt
					vEq := -rEq * iPrev
					mat.stampVSource(n1, n2, br, vEq)
					mat.addA(br, br, -rEq)
				}
			case ElemVSource:
				if len(e.Nodes) < 2 {
					continue
				}
				vVal := e.Wave.Eval(tNext)
				if e.Wave.Kind == WaveDC && e.Wave.DC == 0 && e.Value != 0 {
					vVal = e.Value
				}
				mat.stampVSource(idx.node(e.Nodes[0]), idx.node(e.Nodes[1]), idx.branchRow(e.Name), vVal)
			case ElemISource:
				if len(e.Nodes) < 2 {
					continue
				}
				iVal := e.Wave.Eval(tNext)
				if e.Wave.Kind == WaveDC && e.Wave.DC == 0 && e.Value != 0 {
					iVal = e.Value
				}
				mat.stampCurrent(idx.node(e.Nodes[0]), idx.node(e.Nodes[1]), iVal)
			case ElemVCVS:
				if len(e.Nodes) < 4 {
					continue
				}
				br := idx.branchRow(e.Name)
				mat.stampVSource(idx.node(e.Nodes[0]), idx.node(e.Nodes[1]), br, 0)
				ncp, ncn := idx.node(e.Nodes[2]), idx.node(e.Nodes[3])
				if ncp > 0 {
					mat.addA(br, ncp-1, -e.Value)
				}
				if ncn > 0 {
					mat.addA(br, ncn-1, e.Value)
				}
			case ElemVCCS:
				if len(e.Nodes) >= 4 {
					stampVCCS(mat, idx.node(e.Nodes[0]), idx.node(e.Nodes[1]), idx.node(e.Nodes[2]), idx.node(e.Nodes[3]), e.Value)
				}
			}
		}

		stampNonlinear(c, idx, mat, x)
		xNew, err := solveReal(mat)
		if err != nil {
			return nil, err
		}

		maxDiff := 0.0
		for i := range x {
			if d := math.Abs(xNew[i] - x[i]); d > maxDiff {
				maxDiff = d
			}
		}
		x = xNew
		if !c.hasNonlinear() || maxDiff < 1e-8 {
			return x, nil
		}
	}
	return nil, ErrNoConvergence
}

// AnalyzeNoise computes output-referred thermal (4kTR) and shot (2qI) noise
// power spectral density (V/sqrt(Hz)) and integrated RMS noise over [StartHz, StopHz].
func (c *Circuit) AnalyzeNoise(cfg NoiseConfig) (*NoiseResult, error) {
	if c == nil {
		return nil, ErrNilCircuit
	}
	if cfg.StartHz <= 0 || cfg.StopHz < cfg.StartHz {
		return nil, fmt.Errorf("spice: invalid noise frequency range [%.3g, %.3g]", cfg.StartHz, cfg.StopHz)
	}
	tempK := cfg.TempK
	if tempK <= 0 {
		tempK = DefaultTempK
	}

	idx := buildMNAIndex(c)
	outNode := idx.node(cfg.OutputNode)
	if outNode <= 0 {
		return nil, fmt.Errorf("spice: noise output node %q not found", cfg.OutputNode)
	}

	dcX, _, err := c.solveDCVec(idx, 1e-12, nil)
	if err != nil {
		return nil, fmt.Errorf("noise DC operating point: %w", err)
	}

	freqs := buildFreqGrid(cfg.StartHz, cfg.StopHz, cfg.PointsPerDec, 0, true)
	psd := make([]float64, len(freqs))

	for fi, fHz := range freqs {
		omega := 2.0 * math.Pi * fHz
		mat := c.assembleACMatrix(idx, dcX, omega, false)
		adj := newComplexMat(idx.size)
		for r := 0; r < idx.size; r++ {
			for col := 0; col < idx.size; col++ {
				adj.a[r*idx.size+col] = mat.a[col*idx.size+r]
			}
		}
		adj.b[outNode-1] = 1.0
		z, err := solveComplex(adj)
		if err != nil {
			return nil, fmt.Errorf("noise adjoint solve at %.3g Hz: %w", fHz, err)
		}

		vNoiseSq := 0.0
		for _, e := range c.Elements {
			switch e.Kind {
			case ElemResistor:
				if len(e.Nodes) < 2 || e.Value <= 0 {
					continue
				}
				n1, n2 := idx.node(e.Nodes[0]), idx.node(e.Nodes[1])
				var zDiff complex128
				if n1 > 0 {
					zDiff += z[n1-1]
				}
				if n2 > 0 {
					zDiff -= z[n2-1]
				}
				iNoiseSq := 4.0 * BoltzmannK * tempK / e.Value
				vNoiseSq += iNoiseSq * real(zDiff*cmplx.Conj(zDiff))

			case ElemDiode:
				if len(e.Nodes) < 2 {
					continue
				}
				na, nk := idx.node(e.Nodes[0]), idx.node(e.Nodes[1])
				vd := nodeV(dcX, na) - nodeV(dcX, nk)
				m := c.lookupModel(e.ModelName, DefaultDiodeModel(e.ModelName))
				id, _ := diodeEval(vd, m)
				var zDiff complex128
				if na > 0 {
					zDiff += z[na-1]
				}
				if nk > 0 {
					zDiff -= z[nk-1]
				}
				iNoiseSq := 2.0 * ElectronQ * math.Abs(id)
				vNoiseSq += iNoiseSq * real(zDiff*cmplx.Conj(zDiff))
			}
		}
		psd[fi] = math.Sqrt(math.Max(0, vNoiseSq))
	}

	rmsSq := 0.0
	for i := 1; i < len(freqs); i++ {
		df := freqs[i] - freqs[i-1]
		rmsSq += 0.5 * (psd[i]*psd[i] + psd[i-1]*psd[i-1]) * df
	}

	return &NoiseResult{
		FreqsHz:       freqs,
		OutputPSD:     psd,
		IntegratedRMS: math.Sqrt(math.Max(0, rmsSq)),
	}, nil
}

// AnalyzeSensitivity computes DC sensitivity dV(targetNode)/dP for every
// resistive and independent-source element using central finite differences.
func (c *Circuit) AnalyzeSensitivity(targetNode string, deltaFrac float64) (*SensitivityResult, error) {
	if c == nil {
		return nil, ErrNilCircuit
	}
	if deltaFrac <= 0 || deltaFrac >= 0.5 {
		deltaFrac = 1e-4
	}
	nomDC, err := c.SolveDC()
	if err != nil {
		return nil, err
	}
	nomV, ok := lookupNodeVoltage(nomDC.NodeVoltages, targetNode)
	if !ok {
		return nil, fmt.Errorf("spice: target node %q not found", targetNode)
	}

	entries := []SensitivityEntry{}
	for i, e := range c.Elements {
		if e.Kind != ElemResistor && e.Kind != ElemVSource && e.Kind != ElemISource {
			continue
		}
		if e.Value == 0 {
			continue
		}
		dp := e.Value * deltaFrac

		cPlus := c.Clone()
		cPlus.Elements[i].Value = e.Value + dp
		if e.Kind == ElemVSource || e.Kind == ElemISource {
			cPlus.Elements[i].Wave.DC = e.Value + dp
		}
		dcPlus, err := cPlus.SolveDC()
		if err != nil {
			continue
		}
		vPlus, _ := lookupNodeVoltage(dcPlus.NodeVoltages, targetNode)

		cMinus := c.Clone()
		cMinus.Elements[i].Value = e.Value - dp
		if e.Kind == ElemVSource || e.Kind == ElemISource {
			cMinus.Elements[i].Wave.DC = e.Value - dp
		}
		dcMinus, err := cMinus.SolveDC()
		if err != nil {
			continue
		}
		vMinus, _ := lookupNodeVoltage(dcMinus.NodeVoltages, targetNode)

		dvdp := (vPlus - vMinus) / (2.0 * dp)
		norm := 0.0
		if math.Abs(nomV) > 1e-12 {
			norm = (e.Value / nomV) * dvdp
		}
		entries = append(entries, SensitivityEntry{
			ElementName: e.Name,
			Value:       e.Value,
			DVDParam:    dvdp,
			Normalized:  norm,
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].ElementName < entries[j].ElementName
	})
	return &SensitivityResult{
		TargetNode: targetNode,
		NominalV:   nomV,
		Entries:    entries,
	}, nil
}

// RunMonteCarlo executes parallel DC tolerance trials over all elements with Tolerance > 0.
func (c *Circuit) RunMonteCarlo(cfg MonteCarloConfig) (*MonteCarloResult, error) {
	if c == nil {
		return nil, ErrNilCircuit
	}
	if cfg.Trials <= 0 {
		return nil, fmt.Errorf("spice: invalid Monte Carlo trials %d", cfg.Trials)
	}
	workers := cfg.Workers
	if workers <= 0 {
		workers = 4
	}
	if workers > cfg.Trials {
		workers = cfg.Trials
	}

	samples := make([]float64, cfg.Trials)
	errs := make([]error, cfg.Trials)
	jobs := make(chan int, cfg.Trials)
	for i := range cfg.Trials {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for trial := range jobs {
				rng := rand.New(rand.NewSource(cfg.Seed + int64(trial)*7919 + 1))
				clone := c.Clone()
				for ei := range clone.Elements {
					tol := clone.Elements[ei].Tolerance
					if tol <= 0 {
						continue
					}
					var frac float64
					if cfg.Gaussian {
						frac = rng.NormFloat64() * (tol / 3.0)
					} else {
						frac = (rng.Float64()*2.0 - 1.0) * tol
					}
					scale := 1.0 + frac
					if scale < 0.05 {
						scale = 0.05
					}
					clone.Elements[ei].Value *= scale
					if clone.Elements[ei].Kind == ElemVSource || clone.Elements[ei].Kind == ElemISource {
						clone.Elements[ei].Wave.DC *= scale
					}
				}
				dc, err := clone.SolveDC()
				if err != nil {
					errs[trial] = err
					continue
				}
				v, ok := lookupNodeVoltage(dc.NodeVoltages, cfg.TargetNode)
				if !ok {
					errs[trial] = fmt.Errorf("spice: target node %q not found", cfg.TargetNode)
					continue
				}
				samples[trial] = v
			}
		}()
	}
	wg.Wait()

	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}

	minV, maxV := samples[0], samples[0]
	sum := 0.0
	pass := 0
	for _, v := range samples {
		sum += v
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
		if !cfg.CheckSpec || (v >= cfg.SpecMinV && v <= cfg.SpecMaxV) {
			pass++
		}
	}
	mean := sum / float64(len(samples))
	varSum := 0.0
	for _, v := range samples {
		d := v - mean
		varSum += d * d
	}
	stdDev := math.Sqrt(varSum / float64(len(samples)))

	return &MonteCarloResult{
		TargetNode: cfg.TargetNode,
		Samples:    samples,
		MeanV:      mean,
		StdDevV:    stdDev,
		MinV:       minV,
		MaxV:       maxV,
		PassCount:  pass,
		Yield:      float64(pass) / float64(len(samples)),
	}, nil
}

func lookupNodeVoltage(voltages map[string]float64, name string) (float64, bool) {
	if v, ok := voltages[name]; ok {
		return v, true
	}
	for k, v := range voltages {
		if strings.EqualFold(k, name) {
			return v, true
		}
	}
	return 0, false
}
