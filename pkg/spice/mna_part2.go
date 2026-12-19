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

func (c *Circuit) assembleACMatrixInto(mat *complexMat, idx *mnaIndex, dcX []float64, omega float64, stampSources bool) {
	mat.reset()
	for i := 0; i < idx.numNodes; i++ {
		mat.addA(i, i, complex(1e-12, 0))
	}
	for i := range idx.elems {
		ce := &idx.elems[i]
		e := &c.Elements[ce.elemIdx]
		switch ce.kind {
		case ElemResistor:
			if len(e.Nodes) >= 2 && ce.value > 0 {
				mat.stampY(ce.n0, ce.n1, complex(ce.g, 0))
			}
		case ElemCapacitor:
			if len(e.Nodes) >= 2 {
				mat.stampY(ce.n0, ce.n1, complex(0, omega*ce.value))
			}
		case ElemInductor:
			if len(e.Nodes) >= 2 {
				br := ce.br
				np, nn := ce.n0, ce.n1
				if np > 0 {
					mat.addA(np-1, br, 1)
					mat.addA(br, np-1, 1)
				}
				if nn > 0 {
					mat.addA(nn-1, br, -1)
					mat.addA(br, nn-1, -1)
				}
				mat.addA(br, br, complex(0, -omega*ce.value))
			}
		case ElemVSource:
			if len(e.Nodes) >= 2 {
				br := ce.br
				np, nn := ce.n0, ce.n1
				if np > 0 {
					mat.addA(np-1, br, 1)
					mat.addA(br, np-1, 1)
				}
				if nn > 0 {
					mat.addA(nn-1, br, -1)
					mat.addA(br, nn-1, -1)
				}
				if stampSources && ce.acMag != 0 {
					mat.addB(br, ce.acVal)
				}
			}
		case ElemISource:
			if stampSources && len(e.Nodes) >= 2 && ce.acMag != 0 {
				ival := ce.acVal
				np, nn := ce.n0, ce.n1
				if np > 0 {
					mat.addB(np-1, -ival)
				}
				if nn > 0 {
					mat.addB(nn-1, ival)
				}
			}
		case ElemVCVS:
			if len(e.Nodes) >= 4 {
				br := ce.br
				np, nn := ce.n0, ce.n1
				ncp, ncn := ce.n2, ce.n3
				if np > 0 {
					mat.addA(np-1, br, 1)
					mat.addA(br, np-1, 1)
				}
				if nn > 0 {
					mat.addA(nn-1, br, -1)
					mat.addA(br, nn-1, -1)
				}
				if ncp > 0 {
					mat.addA(br, ncp-1, complex(-ce.value, 0))
				}
				if ncn > 0 {
					mat.addA(br, ncn-1, complex(ce.value, 0))
				}
			}
		case ElemVCCS:
			if len(e.Nodes) >= 4 {
				stampComplexVCCS(mat, ce.n0, ce.n1, ce.n2, ce.n3, complex(ce.value, 0))
			}
		case ElemDiode:
			if len(e.Nodes) >= 2 {
				na, nk := ce.n0, ce.n1
				vd := nodeV(dcX, na) - nodeV(dcX, nk)
				_, gd := diodeEval(vd, ce.model)
				mat.stampY(na, nk, complex(gd, omega*ce.model.Cjo))
			}
		case ElemBJT:
			if len(e.Nodes) >= 3 {
				nc, nb, ne := ce.n0, ce.n1, ce.n2
				vbe := nodeV(dcX, nb) - nodeV(dcX, ne)
				vbc := nodeV(dcX, nb) - nodeV(dcX, nc)
				_, _, gce, gcc, gbe, gbc := bjtEval(vbe, vbc, ce.model)
				stampComplexVCCS(mat, nc, ne, nb, ne, complex(gce, 0))
				stampComplexVCCS(mat, nc, ne, nb, nc, complex(gcc, 0))
				stampComplexVCCS(mat, nb, ne, nb, ne, complex(gbe, 0))
				stampComplexVCCS(mat, nb, ne, nb, nc, complex(gbc, 0))
			}
		case ElemMOSFET:
			if len(e.Nodes) >= 3 {
				nd, ng, ns := ce.n0, ce.n1, ce.n2
				vgs := nodeV(dcX, ng) - nodeV(dcX, ns)
				vds := nodeV(dcX, nd) - nodeV(dcX, ns)
				_, gm, gds := mosfetEval(vgs, vds, ce.model)
				mat.stampY(nd, ns, complex(gds, 0))
				stampComplexVCCS(mat, nd, ns, ng, ns, complex(gm, 0))
			}
		}
	}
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
	ratio := math.Pow(stopHz/startHz, 1.0/float64(total-1))
	f := startHz
	for i := range total - 1 {
		out[i] = f
		f *= ratio
	}
	out[total-1] = stopHz
	return out
}

// SimulateTransient performs adaptive-timestep Trapezoidal or Backward-Euler
// time-domain simulation with breakpoint alignment on PULSE/PWL sources.
func (c *Circuit) SimulateTransient(cfg TransientConfig) (*TransientResult, error) {
	if c == nil {
		return nil, ErrNilCircuit
	}
	if math.IsNaN(cfg.StepS) || math.IsInf(cfg.StepS, 0) ||
		math.IsNaN(cfg.StopS) || math.IsInf(cfg.StopS, 0) ||
		cfg.StopS <= 0 || cfg.StepS <= 0 {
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
		xPrev, _, err = c.solveDCWithGmin(idx)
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

	capIPrev := make([]float64, idx.numCaps)
	indVPrev := make([]float64, idx.numInds)

	estSteps := int(cfg.StopS/cfg.StepS) + 2
	if estSteps < 16 {
		estSteps = 16
	}
	if estSteps > 500001 {
		estSteps = 500001
	}

	times := make([]float64, 1, estSteps)
	times[0] = 0
	nodeWaves := make([][]float64, idx.numNodes)
	branchWaves := make([][]float64, idx.numBranch)
	res := &TransientResult{
		NodeVoltages:   make(map[string][]float64, idx.numNodes),
		BranchCurrents: make(map[string][]float64, idx.numBranch),
	}
	for i := 0; i < idx.numNodes; i++ {
		w := make([]float64, 1, estSteps)
		w[0] = xPrev[i]
		nodeWaves[i] = w
	}
	for i := 0; i < idx.numBranch; i++ {
		w := make([]float64, 1, estSteps)
		w[0] = xPrev[idx.numNodes+i]
		branchWaves[i] = w
	}

	mat := newDenseMat(idx.size)
	var luMat *denseMat
	var luPiv []int
	luValid := false
	luDT := 0.0
	luTrap := false
	if !idx.hasNonlinear {
		luMat = newDenseMat(idx.size)
		luPiv = make([]int, idx.size)
	}
	xCur := make([]float64, idx.size)
	xNew := make([]float64, idx.size)

	t := 0.0
	dt := cfg.StepS
	stepNum := 0
	bpIdx := 0
	prevLandedOnBP := false

	for t < cfg.StopS-1e-15 {
		for bpIdx < len(bpSet) && bpSet[bpIdx] <= t+1e-15 {
			bpIdx++
		}
		nextTarget := cfg.StopS
		hasBPTarget := false
		if bpIdx < len(bpSet) && bpSet[bpIdx] < nextTarget {
			nextTarget = bpSet[bpIdx]
			hasBPTarget = true
		}
		curDT := dt
		landedOnBP := false
		if t+curDT >= nextTarget-1e-15 {
			curDT = nextTarget - t
			landedOnBP = hasBPTarget
		}
		if curDT < 1e-15 {
			if hasBPTarget {
				bpIdx++
				continue
			}
			break
		}

		useTrap := cfg.Method == MethodTrapezoidal && stepNum > 0 && !prevLandedOnBP

		var xNext []float64
		var err error
		if !idx.hasNonlinear {
			if !luValid || curDT != luDT || useTrap != luTrap {
				luValid = false
				if err = c.factorLinearTransientLU(idx, curDT, useTrap, 1e-12, luMat, luPiv); err == nil {
					luValid = true
					luDT = curDT
					luTrap = useTrap
				}
			}
			if err == nil {
				c.stampLinearTransientRHS(idx, t+curDT, curDT, useTrap, xPrev, capIPrev, indVPrev, mat)
				err = solveRealLU(luMat, luPiv, mat.b, xNew)
				xNext = xNew
			}
		} else {
			xNext, err = c.solveTransientStepScratch(idx, t+curDT, curDT, useTrap, xPrev, capIPrev, indVPrev, mat, xCur, xNew)
		}
		if err != nil {
			if curDT > minStep*2 {
				dt = curDT * 0.5
				continue
			}
			return nil, fmt.Errorf("transient step at t=%.6g: %w", t+curDT, err)
		}

		for i := range idx.elems {
			ce := &idx.elems[i]
			switch ce.kind {
			case ElemCapacitor:
				if ce.capIdx < 0 {
					continue
				}
				vPrev := nodeV(xPrev, ce.n0) - nodeV(xPrev, ce.n1)
				vNext := nodeV(xNext, ce.n0) - nodeV(xNext, ce.n1)
				if useTrap {
					capIPrev[ce.capIdx] = (2.0*ce.value/curDT)*(vNext-vPrev) - capIPrev[ce.capIdx]
				} else {
					capIPrev[ce.capIdx] = (ce.value / curDT) * (vNext - vPrev)
				}
			case ElemInductor:
				if ce.indIdx < 0 {
					continue
				}
				indVPrev[ce.indIdx] = nodeV(xNext, ce.n0) - nodeV(xNext, ce.n1)
			}
		}

		maxDV := 0.0
		for i := 0; i < idx.numNodes; i++ {
			dv := math.Abs(xNext[i]-xPrev[i]) / (1.0 + 0.05*math.Abs(xNext[i]))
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
		stepNum++
		prevLandedOnBP = landedOnBP

		times = append(times, t)
		for i := 0; i < idx.numNodes; i++ {
			nodeWaves[i] = append(nodeWaves[i], xNext[i])
		}
		for i := 0; i < idx.numBranch; i++ {
			branchWaves[i] = append(branchWaves[i], xNext[idx.numNodes+i])
		}

		oldPrev := xPrev
		if idx.size > 0 && &xNext[0] == &xNew[0] {
			xNew = oldPrev
		} else {
			xCur = oldPrev
		}
		xPrev = xNext

		if stepNum > 500000 {
			break
		}
	}

	res.Times = times
	for i := 0; i < idx.numNodes; i++ {
		res.NodeVoltages[idx.nodeNames[i+1]] = nodeWaves[i]
	}
	for i, name := range idx.branchSeq {
		res.BranchCurrents[name] = branchWaves[i]
	}
	return res, nil
}

func (c *Circuit) solveTransientStepScratch(
	idx *mnaIndex,
	tNext, dt float64,
	useTrap bool,
	xPrev, capIPrev, indVPrev []float64,
	mat *denseMat,
	x, xNew []float64,
) ([]float64, error) {
	copy(x, xPrev)
	res, err := c.solveTransientStepGmin(idx, tNext, dt, useTrap, 1e-12, xPrev, capIPrev, indVPrev, mat, x, xNew)
	if err == nil || !idx.hasNonlinear {
		return res, err
	}
	// Gmin-homotopy fallback for snap-through bistable nonlinear transitions
	// (e.g. hysteresis switches / Schmitt triggers crossing a negative-conductance region).
	copy(x, xPrev)
	for _, gmin := range []float64{10.0, 1.0, 1e-1, 1e-2, 1e-3, 1e-5, 1e-7, 1e-9, 1e-12} {
		next, stepErr := c.solveTransientStepGmin(idx, tNext, dt, useTrap, gmin, xPrev, capIPrev, indVPrev, mat, x, xNew)
		if stepErr != nil {
			return nil, stepErr
		}
		copy(x, next)
	}
	return x, nil
}

func (c *Circuit) solveTransientStepGmin(
	idx *mnaIndex,
	tNext, dt float64,
	useTrap bool,
	gmin float64,
	xPrev, capIPrev, indVPrev []float64,
	mat *denseMat,
	x, xNew []float64,
) ([]float64, error) {
	hasNL := idx.hasNonlinear
	maxIter := 1
	if hasNL {
		maxIter = 80
	}

	for iter := 1; iter <= maxIter; iter++ {
		mat.reset()
		for i := 0; i < idx.numNodes; i++ {
			mat.addA(i, i, gmin)
		}

		for i := range idx.elems {
			ce := &idx.elems[i]
			e := &c.Elements[ce.elemIdx]
			if math.IsNaN(ce.value) || math.IsInf(ce.value, 0) || math.IsNaN(ce.g) || math.IsInf(ce.g, 0) {
				return nil, ErrSingularMatrix
			}
			switch ce.kind {
			case ElemResistor:
				if len(e.Nodes) >= 2 && ce.value > 0 {
					mat.stampG(ce.n0, ce.n1, ce.g)
				}
			case ElemCapacitor:
				if ce.capIdx < 0 {
					continue
				}
				vPrev := nodeV(xPrev, ce.n0) - nodeV(xPrev, ce.n1)
				if useTrap {
					gEq := 2.0 * ce.value / dt
					iEq := -(gEq*vPrev + capIPrev[ce.capIdx])
					mat.stampG(ce.n0, ce.n1, gEq)
					mat.stampCurrent(ce.n0, ce.n1, iEq)
				} else {
					gEq := ce.value / dt
					iEq := -gEq * vPrev
					mat.stampG(ce.n0, ce.n1, gEq)
					mat.stampCurrent(ce.n0, ce.n1, iEq)
				}
			case ElemInductor:
				if ce.indIdx < 0 {
					continue
				}
				br := ce.br
				iPrev := xPrev[br]
				if useTrap {
					rEq := 2.0 * ce.value / dt
					vEq := -(rEq*iPrev + indVPrev[ce.indIdx])
					mat.stampVSource(ce.n0, ce.n1, br, vEq)
					mat.addA(br, br, -rEq)
				} else {
					rEq := ce.value / dt
					vEq := -rEq * iPrev
					mat.stampVSource(ce.n0, ce.n1, br, vEq)
					mat.addA(br, br, -rEq)
				}
			case ElemVSource:
				if len(e.Nodes) < 2 {
					continue
				}
				vVal := e.Wave.Eval(tNext)
				if ce.isDCZero {
					vVal = ce.value
				}
				mat.stampVSource(ce.n0, ce.n1, ce.br, vVal)
			case ElemISource:
				if len(e.Nodes) < 2 {
					continue
				}
				iVal := e.Wave.Eval(tNext)
				if ce.isDCZero {
					iVal = ce.value
				}
				mat.stampCurrent(ce.n0, ce.n1, iVal)
			case ElemVCVS:
				if len(e.Nodes) < 4 {
					continue
				}
				mat.stampVSource(ce.n0, ce.n1, ce.br, 0)
				if ce.n2 > 0 {
					mat.addA(ce.br, ce.n2-1, -ce.value)
				}
				if ce.n3 > 0 {
					mat.addA(ce.br, ce.n3-1, ce.value)
				}
			case ElemVCCS:
				if len(e.Nodes) >= 4 {
					stampVCCS(mat, ce.n0, ce.n1, ce.n2, ce.n3, ce.value)
				}
			}
		}

		if hasNL {
			stampNonlinearCompiled(c, idx, mat, x)
		}
		if err := solveRealInPlace(mat, xNew); err != nil {
			return nil, err
		}

		converged := true
		if hasNL {
			for i := range x {
				diff := math.Abs(xNew[i] - x[i])
				if diff > 1e-8+1e-6*math.Abs(xNew[i]) {
					converged = false
				}
			}
			for i := range idx.elems {
				ce := &idx.elems[i]
				switch ce.kind {
				case ElemDiode:
					if len(c.Elements[ce.elemIdx].Nodes) < 2 {
						continue
					}
					na, nk := ce.n0, ce.n1
					m := ce.model
					n := m.N
					if n <= 0 {
						n = 1.0
					}
					is := m.Is
					if is <= 0 {
						is = 1e-14
					}
					vt := n * ThermalVoltageV
					vCrit := vt * math.Log(vt/(math.Sqrt2*is))
					vdOld := nodeV(x, na) - nodeV(x, nk)
					vdNew := nodeV(xNew, na) - nodeV(xNew, nk)
					vdLim := pnjlim(vdNew, vdOld, vt, vCrit)
					if vdLim != vdNew {
						delta := vdLim - vdNew
						naFixed := na > 0 && idx.fixedNode[na]
						nkFixed := nk > 0 && idx.fixedNode[nk]
						if na > 0 && !naFixed {
							xNew[na-1] += delta
						} else if nk > 0 && !nkFixed {
							xNew[nk-1] -= delta
						} else if na > 0 {
							xNew[na-1] += delta
						} else if nk > 0 {
							xNew[nk-1] -= delta
						}
						converged = false
					}
				case ElemBJT:
					if len(c.Elements[ce.elemIdx].Nodes) < 3 {
						continue
					}
					nb, ne := ce.n1, ce.n2
					m := ce.model
					sign := 1.0
					if strings.EqualFold(m.Type, "PNP") {
						sign = -1.0
					}
					nf := m.NF
					if nf <= 0 {
						nf = 1.0
					}
					is := m.Is
					if is <= 0 {
						is = 1e-14
					}
					vt := nf * ThermalVoltageV
					vCrit := vt * math.Log(vt/(math.Sqrt2*is))
					vbeOld := sign * (nodeV(x, nb) - nodeV(x, ne))
					vbeNew := sign * (nodeV(xNew, nb) - nodeV(xNew, ne))
					vbeLim := pnjlim(vbeNew, vbeOld, vt, vCrit)
					if vbeLim != vbeNew {
						delta := sign * (vbeLim - vbeNew)
						if nb > 0 {
							xNew[nb-1] += delta
						} else if ne > 0 {
							xNew[ne-1] -= delta
						}
						converged = false
					}
				}
			}
		}
		x, xNew = xNew, x
		if !hasNL || converged {
			return x, nil
		}
	}
	return nil, ErrNoConvergence
}

func isGroundedVSourceNode(idx *mnaIndex, node int) bool {
	for i := range idx.elems {
		ce := &idx.elems[i]
		if ce.kind == ElemVSource {
			if (ce.n0 == node && ce.n1 == 0) || (ce.n1 == node && ce.n0 == 0) {
				return true
			}
		}
	}
	return false
}

// AnalyzeNoise computes output-referred thermal (4kTR) and shot (2qI) noise
// power spectral density (V/sqrt(Hz)) and integrated RMS noise over [StartHz, StopHz].
func (c *Circuit) AnalyzeNoise(cfg NoiseConfig) (*NoiseResult, error) {
	if c == nil {
		return nil, ErrNilCircuit
	}
	if math.IsNaN(cfg.StartHz) || math.IsInf(cfg.StartHz, 0) ||
		math.IsNaN(cfg.StopHz) || math.IsInf(cfg.StopHz, 0) ||
		cfg.StartHz <= 0 || cfg.StopHz < cfg.StartHz {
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

	dcX, _, err := c.solveDCWithGmin(idx)
	if err != nil {
		return nil, fmt.Errorf("noise DC operating point: %w", err)
	}

	freqs := buildFreqGrid(cfg.StartHz, cfg.StopHz, cfg.PointsPerDec, 0, true)
	psd := make([]float64, len(freqs))

	mat := newComplexMat(idx.size)
	adj := newComplexMat(idx.size)
	z := make([]complex128, idx.size)

	for fi, fHz := range freqs {
		omega := 2.0 * math.Pi * fHz
		c.assembleACMatrixInto(mat, idx, dcX, omega, false)
		adj.reset()
		for r := 0; r < idx.size; r++ {
			for col := 0; col < idx.size; col++ {
				adj.a[r*idx.size+col] = mat.a[col*idx.size+r]
			}
		}
		adj.b[outNode-1] = 1.0
		if err := solveComplexInPlace(adj, z); err != nil {
			return nil, fmt.Errorf("noise adjoint solve at %.3g Hz: %w", fHz, err)
		}

		vNoiseSq := 0.0
		for i := range idx.elems {
			ce := &idx.elems[i]
			e := &c.Elements[ce.elemIdx]
			if math.IsNaN(ce.value) || math.IsInf(ce.value, 0) || math.IsNaN(ce.g) || math.IsInf(ce.g, 0) {
				return nil, ErrSingularMatrix
			}
			switch ce.kind {
			case ElemResistor:
				if len(e.Nodes) < 2 || ce.value <= 0 {
					continue
				}
				var zDiff complex128
				if ce.n0 > 0 {
					zDiff += z[ce.n0-1]
				}
				if ce.n1 > 0 {
					zDiff -= z[ce.n1-1]
				}
				iNoiseSq := 4.0 * BoltzmannK * tempK * ce.g
				vNoiseSq += iNoiseSq * real(zDiff*cmplx.Conj(zDiff))

			case ElemDiode:
				if len(e.Nodes) < 2 {
					continue
				}
				na, nk := ce.n0, ce.n1
				vd := nodeV(dcX, na) - nodeV(dcX, nk)
				id, _ := diodeEval(vd, ce.model)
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
