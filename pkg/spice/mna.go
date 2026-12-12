package spice

import (
	"errors"
	"fmt"
	"math"
	"math/cmplx"
	"strings"
)

var (
	// ErrNilCircuit indicates a nil *Circuit was passed to a simulation routine.
	ErrNilCircuit = errors.New("spice: nil circuit")
	// ErrSingularMatrix indicates the MNA matrix is singular (e.g. floating node or voltage source loop).
	ErrSingularMatrix = errors.New("spice: singular MNA matrix")
	// ErrNoConvergence indicates Newton-Raphson failed to converge within iteration limits.
	ErrNoConvergence = errors.New("spice: newton-raphson failed to converge")
)

// DCResult holds the DC operating point node voltages and voltage-source/inductor currents.
type DCResult struct {
	NodeVoltages   map[string]float64
	BranchCurrents map[string]float64
	Converged      bool
	Iterations     int
}

// ACSweepConfig configures an AC small-signal frequency sweep.
type ACSweepConfig struct {
	StartHz      float64
	StopHz       float64
	PointsPerDec int
	LinearPoints int
	LogScale     bool
}

// ACResult holds complex frequency response and Bode magnitude (dB) / phase (deg).
type ACResult struct {
	FreqsHz         []float64
	ComplexVoltages map[string][]complex128
	MagDB           map[string][]float64
	PhaseDeg        map[string][]float64
}

// IntegrationMethod selects the transient numerical integrator.
type IntegrationMethod uint8

const (
	MethodTrapezoidal IntegrationMethod = iota
	MethodBackwardEuler
)

// TransientConfig configures a transient time-domain simulation.
type TransientConfig struct {
	StepS                float64
	StopS                float64
	MaxStepS             float64
	MinStepS             float64
	Method               IntegrationMethod
	UseInitialConditions bool
}

// TransientResult holds time-domain waveforms for all circuit nodes and branches.
type TransientResult struct {
	Times          []float64
	NodeVoltages   map[string][]float64
	BranchCurrents map[string][]float64
}

// NoiseConfig configures thermal/shot noise power spectral density analysis.
type NoiseConfig struct {
	OutputNode   string
	StartHz      float64
	StopHz       float64
	PointsPerDec int
	TempK        float64
}

// NoiseResult holds output noise spectral density (V/sqrt(Hz)) and integrated RMS noise.
type NoiseResult struct {
	FreqsHz       []float64
	OutputPSD     []float64
	IntegratedRMS float64
}

// SensitivityEntry reports DC sensitivity of a target node to one component value.
type SensitivityEntry struct {
	ElementName string
	Value       float64
	DVDParam    float64
	Normalized  float64
}

// SensitivityResult holds DC sensitivity entries sorted by element name.
type SensitivityResult struct {
	TargetNode string
	NominalV   float64
	Entries    []SensitivityEntry
}

// MonteCarloConfig configures a parallel Monte Carlo DC tolerance sweep.
type MonteCarloConfig struct {
	TargetNode string
	Trials     int
	Seed       int64
	Gaussian   bool
	SpecMinV   float64
	SpecMaxV   float64
	CheckSpec  bool
	Workers    int
}

// MonteCarloResult holds statistical distribution and yield results.
type MonteCarloResult struct {
	TargetNode string
	Samples    []float64
	MeanV      float64
	StdDevV    float64
	MinV       float64
	MaxV       float64
	PassCount  int
	Yield      float64
}

type mnaIndex struct {
	nodeIDs   map[string]int
	nodeNames []string
	numNodes  int
	branchIdx map[string]int
	branchSeq []string
	numBranch int
	size      int
}

func isGroundNode(name string) bool {
	s := strings.ToLower(strings.TrimSpace(name))
	return s == "" || s == "0" || s == "gnd"
}

func buildMNAIndex(c *Circuit) *mnaIndex {
	idx := &mnaIndex{
		nodeIDs:   map[string]int{},
		nodeNames: []string{"0"},
		branchIdx: map[string]int{},
		branchSeq: []string{},
	}
	for _, e := range c.Elements {
		for _, n := range e.Nodes {
			if isGroundNode(n) {
				continue
			}
			key := strings.ToLower(strings.TrimSpace(n))
			if _, ok := idx.nodeIDs[key]; !ok {
				idx.numNodes++
				idx.nodeIDs[key] = idx.numNodes
				idx.nodeNames = append(idx.nodeNames, strings.TrimSpace(n))
			}
		}
		if e.Kind == ElemVSource || e.Kind == ElemInductor || e.Kind == ElemVCVS {
			idx.branchIdx[e.Name] = idx.numBranch
			idx.branchSeq = append(idx.branchSeq, e.Name)
			idx.numBranch++
		}
	}
	idx.size = idx.numNodes + idx.numBranch
	return idx
}

func (m *mnaIndex) node(name string) int {
	if isGroundNode(name) {
		return 0
	}
	return m.nodeIDs[strings.ToLower(strings.TrimSpace(name))]
}

func (m *mnaIndex) branchRow(name string) int {
	return m.numNodes + m.branchIdx[name]
}

type denseMat struct {
	n int
	a []float64
	b []float64
}

func newDenseMat(n int) *denseMat {
	return &denseMat{
		n: n,
		a: make([]float64, n*n),
		b: make([]float64, n),
	}
}

func (m *denseMat) addA(r, c int, v float64) {
	if r < 0 || c < 0 {
		return
	}
	m.a[r*m.n+c] += v
}

func (m *denseMat) addB(r int, v float64) {
	if r < 0 {
		return
	}
	m.b[r] += v
}

func (m *denseMat) stampG(n1, n2 int, g float64) {
	if n1 > 0 {
		m.addA(n1-1, n1-1, g)
	}
	if n2 > 0 {
		m.addA(n2-1, n2-1, g)
	}
	if n1 > 0 && n2 > 0 {
		m.addA(n1-1, n2-1, -g)
		m.addA(n2-1, n1-1, -g)
	}
}

func (m *denseMat) stampCurrent(nPos, nNeg int, iVal float64) {
	if nPos > 0 {
		m.addB(nPos-1, -iVal)
	}
	if nNeg > 0 {
		m.addB(nNeg-1, iVal)
	}
}

func (m *denseMat) stampVSource(nPos, nNeg, brRow int, vVal float64) {
	if nPos > 0 {
		m.addA(nPos-1, brRow, 1.0)
		m.addA(brRow, nPos-1, 1.0)
	}
	if nNeg > 0 {
		m.addA(nNeg-1, brRow, -1.0)
		m.addA(brRow, nNeg-1, -1.0)
	}
	m.addB(brRow, vVal)
}

func solveReal(m *denseMat) ([]float64, error) {
	n := m.n
	if n == 0 {
		return []float64{}, nil
	}
	a := append([]float64(nil), m.a...)
	b := append([]float64(nil), m.b...)

	for col := 0; col < n; col++ {
		pivotRow := col
		maxAbs := math.Abs(a[col*n+col])
		for row := col + 1; row < n; row++ {
			v := math.Abs(a[row*n+col])
			if v > maxAbs {
				maxAbs = v
				pivotRow = row
			}
		}
		if maxAbs < 1e-18 || math.IsNaN(maxAbs) {
			return nil, ErrSingularMatrix
		}
		if pivotRow != col {
			for k := col; k < n; k++ {
				a[col*n+k], a[pivotRow*n+k] = a[pivotRow*n+k], a[col*n+k]
			}
			b[col], b[pivotRow] = b[pivotRow], b[col]
		}
		piv := a[col*n+col]
		for row := col + 1; row < n; row++ {
			factor := a[row*n+col] / piv
			if factor == 0 {
				continue
			}
			for k := col + 1; k < n; k++ {
				a[row*n+k] -= factor * a[col*n+k]
			}
			b[row] -= factor * b[col]
		}
	}

	x := make([]float64, n)
	for row := n - 1; row >= 0; row-- {
		sum := b[row]
		for k := row + 1; k < n; k++ {
			sum -= a[row*n+k] * x[k]
		}
		x[row] = sum / a[row*n+row]
	}
	return x, nil
}

type complexMat struct {
	n int
	a []complex128
	b []complex128
}

func newComplexMat(n int) *complexMat {
	return &complexMat{
		n: n,
		a: make([]complex128, n*n),
		b: make([]complex128, n),
	}
}

func (m *complexMat) addA(r, c int, v complex128) {
	if r < 0 || c < 0 {
		return
	}
	m.a[r*m.n+c] += v
}

func (m *complexMat) addB(r int, v complex128) {
	if r < 0 {
		return
	}
	m.b[r] += v
}

func (m *complexMat) stampY(n1, n2 int, y complex128) {
	if n1 > 0 {
		m.addA(n1-1, n1-1, y)
	}
	if n2 > 0 {
		m.addA(n2-1, n2-1, y)
	}
	if n1 > 0 && n2 > 0 {
		m.addA(n1-1, n2-1, -y)
		m.addA(n2-1, n1-1, -y)
	}
}

func solveComplex(m *complexMat) ([]complex128, error) {
	n := m.n
	if n == 0 {
		return []complex128{}, nil
	}
	a := append([]complex128(nil), m.a...)
	b := append([]complex128(nil), m.b...)

	for col := 0; col < n; col++ {
		pivotRow := col
		maxAbs := cmplx.Abs(a[col*n+col])
		for row := col + 1; row < n; row++ {
			v := cmplx.Abs(a[row*n+col])
			if v > maxAbs {
				maxAbs = v
				pivotRow = row
			}
		}
		if maxAbs < 1e-18 || math.IsNaN(maxAbs) {
			return nil, ErrSingularMatrix
		}
		if pivotRow != col {
			for k := col; k < n; k++ {
				a[col*n+k], a[pivotRow*n+k] = a[pivotRow*n+k], a[col*n+k]
			}
			b[col], b[pivotRow] = b[pivotRow], b[col]
		}
		piv := a[col*n+col]
		for row := col + 1; row < n; row++ {
			factor := a[row*n+col] / piv
			if factor == 0 {
				continue
			}
			for k := col + 1; k < n; k++ {
				a[row*n+k] -= factor * a[col*n+k]
			}
			b[row] -= factor * b[col]
		}
	}

	x := make([]complex128, n)
	for row := n - 1; row >= 0; row-- {
		sum := b[row]
		for k := row + 1; k < n; k++ {
			sum -= a[row*n+k] * x[k]
		}
		x[row] = sum / a[row*n+row]
	}
	return x, nil
}

func nodeV(x []float64, n int) float64 {
	if n <= 0 || n-1 >= len(x) {
		return 0
	}
	return x[n-1]
}

func stampNonlinear(c *Circuit, idx *mnaIndex, mat *denseMat, x []float64) {
	for _, e := range c.Elements {
		switch e.Kind {
		case ElemDiode:
			if len(e.Nodes) < 2 {
				continue
			}
			na, nk := idx.node(e.Nodes[0]), idx.node(e.Nodes[1])
			vd := nodeV(x, na) - nodeV(x, nk)
			m := c.lookupModel(e.ModelName, DefaultDiodeModel(e.ModelName))
			id, gd := diodeEval(vd, m)
			ieq := id - gd*vd
			mat.stampG(na, nk, gd)
			mat.stampCurrent(na, nk, ieq)

		case ElemBJT:
			if len(e.Nodes) < 3 {
				continue
			}
			nc, nb, ne := idx.node(e.Nodes[0]), idx.node(e.Nodes[1]), idx.node(e.Nodes[2])
			vbe := nodeV(x, nb) - nodeV(x, ne)
			vbc := nodeV(x, nb) - nodeV(x, nc)
			m := c.lookupModel(e.ModelName, DefaultBJTModel(e.ModelName, false))
			ic, ib, gce, gcc, gbe, gbc := bjtEval(vbe, vbc, m)

			icEq := ic - gce*vbe - gcc*vbc
			ibEq := ib - gbe*vbe - gbc*vbc

			stampVCCS(mat, nc, ne, nb, ne, gce)
			stampVCCS(mat, nc, ne, nb, nc, gcc)
			mat.stampCurrent(nc, ne, icEq)

			stampVCCS(mat, nb, ne, nb, ne, gbe)
			stampVCCS(mat, nb, ne, nb, nc, gbc)
			mat.stampCurrent(nb, ne, ibEq)

		case ElemMOSFET:
			if len(e.Nodes) < 3 {
				continue
			}
			nd, ng, ns := idx.node(e.Nodes[0]), idx.node(e.Nodes[1]), idx.node(e.Nodes[2])
			vgs := nodeV(x, ng) - nodeV(x, ns)
			vds := nodeV(x, nd) - nodeV(x, ns)
			m := c.lookupModel(e.ModelName, DefaultMOSFETModel(e.ModelName, false))
			ids, gm, gds := mosfetEval(vgs, vds, m)
			ieq := ids - gm*vgs - gds*vds

			mat.stampG(nd, ns, gds)
			stampVCCS(mat, nd, ns, ng, ns, gm)
			mat.stampCurrent(nd, ns, ieq)
		}
	}
}

func stampVCCS(mat *denseMat, nOutP, nOutN, nCtrlP, nCtrlN int, gm float64) {
	if nOutP > 0 {
		if nCtrlP > 0 {
			mat.addA(nOutP-1, nCtrlP-1, gm)
		}
		if nCtrlN > 0 {
			mat.addA(nOutP-1, nCtrlN-1, -gm)
		}
	}
	if nOutN > 0 {
		if nCtrlP > 0 {
			mat.addA(nOutN-1, nCtrlP-1, -gm)
		}
		if nCtrlN > 0 {
			mat.addA(nOutN-1, nCtrlN-1, gm)
		}
	}
}

func stampComplexVCCS(mat *complexMat, nOutP, nOutN, nCtrlP, nCtrlN int, gm complex128) {
	if nOutP > 0 {
		if nCtrlP > 0 {
			mat.addA(nOutP-1, nCtrlP-1, gm)
		}
		if nCtrlN > 0 {
			mat.addA(nOutP-1, nCtrlN-1, -gm)
		}
	}
	if nOutN > 0 {
		if nCtrlP > 0 {
			mat.addA(nOutN-1, nCtrlP-1, -gm)
		}
		if nCtrlN > 0 {
			mat.addA(nOutN-1, nCtrlN-1, gm)
		}
	}
}

func (c *Circuit) hasNonlinear() bool {
	for _, e := range c.Elements {
		if e.Kind == ElemDiode || e.Kind == ElemBJT || e.Kind == ElemMOSFET {
			return true
		}
	}
	return false
}

// SolveDC computes the DC operating point of c using damped Newton-Raphson
// with automatic Gmin-stepping fallback for stiff nonlinear circuits.
func (c *Circuit) SolveDC() (*DCResult, error) {
	if c == nil {
		return nil, ErrNilCircuit
	}
	idx := buildMNAIndex(c)
	if idx.size == 0 {
		return &DCResult{
			NodeVoltages:   map[string]float64{},
			BranchCurrents: map[string]float64{},
			Converged:      true,
		}, nil
	}

	x, iters, err := c.solveDCVec(idx, 1e-12, nil)
	if err != nil {
		xCur := make([]float64, idx.size)
		for _, gmin := range []float64{1e-3, 1e-5, 1e-7, 1e-9, 1e-12} {
			xNext, it, stepErr := c.solveDCVec(idx, gmin, xCur)
			if stepErr != nil {
				return nil, stepErr
			}
			xCur = xNext
			iters += it
		}
		x = xCur
	}

	res := &DCResult{
		NodeVoltages:   make(map[string]float64, idx.numNodes),
		BranchCurrents: make(map[string]float64, idx.numBranch),
		Converged:      true,
		Iterations:     iters,
	}
	for i := 1; i <= idx.numNodes; i++ {
		res.NodeVoltages[idx.nodeNames[i]] = x[i-1]
	}
	for i, name := range idx.branchSeq {
		res.BranchCurrents[name] = x[idx.numNodes+i]
	}
	return res, nil
}

func (c *Circuit) solveDCVec(idx *mnaIndex, gmin float64, xInit []float64) ([]float64, int, error) {
	x := make([]float64, idx.size)
	if len(xInit) == idx.size {
		copy(x, xInit)
	}
	maxIter := 1
	if c.hasNonlinear() {
		maxIter = 120
	}

	for iter := 1; iter <= maxIter; iter++ {
		mat := newDenseMat(idx.size)
		for i := 0; i < idx.numNodes; i++ {
			mat.addA(i, i, gmin)
		}

		for _, e := range c.Elements {
			switch e.Kind {
			case ElemResistor:
				if len(e.Nodes) < 2 || e.Value <= 0 {
					continue
				}
				mat.stampG(idx.node(e.Nodes[0]), idx.node(e.Nodes[1]), 1.0/e.Value)
			case ElemCapacitor:
				if len(e.Nodes) >= 2 {
					mat.stampG(idx.node(e.Nodes[0]), idx.node(e.Nodes[1]), 1e-12)
				}
			case ElemInductor:
				if len(e.Nodes) < 2 {
					continue
				}
				br := idx.branchRow(e.Name)
				mat.stampVSource(idx.node(e.Nodes[0]), idx.node(e.Nodes[1]), br, 0)
				mat.addA(br, br, -1e-9)
			case ElemVSource:
				if len(e.Nodes) < 2 {
					continue
				}
				vDC := e.Wave.Eval(0)
				if e.Wave.Kind == WaveDC && e.Wave.DC == 0 && e.Value != 0 {
					vDC = e.Value
				}
				mat.stampVSource(idx.node(e.Nodes[0]), idx.node(e.Nodes[1]), idx.branchRow(e.Name), vDC)
			case ElemISource:
				if len(e.Nodes) < 2 {
					continue
				}
				iDC := e.Wave.Eval(0)
				if e.Wave.Kind == WaveDC && e.Wave.DC == 0 && e.Value != 0 {
					iDC = e.Value
				}
				mat.stampCurrent(idx.node(e.Nodes[0]), idx.node(e.Nodes[1]), iDC)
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
				if len(e.Nodes) < 4 {
					continue
				}
				stampVCCS(mat, idx.node(e.Nodes[0]), idx.node(e.Nodes[1]), idx.node(e.Nodes[2]), idx.node(e.Nodes[3]), e.Value)
			}
		}

		stampNonlinear(c, idx, mat, x)

		xNew, err := solveReal(mat)
		if err != nil {
			return nil, iter, err
		}

		maxDiff := 0.0
		for i := range x {
			diff := math.Abs(xNew[i] - x[i])
			if i < idx.numNodes && diff > 2.0 && c.hasNonlinear() {
				xNew[i] = x[i] + math.Copysign(2.0, xNew[i]-x[i])
				diff = math.Abs(xNew[i] - x[i])
			}
			if diff > maxDiff {
				maxDiff = diff
			}
		}
		for _, e := range c.Elements {
			if e.Kind == ElemDiode && len(e.Nodes) >= 2 {
				na, nk := idx.node(e.Nodes[0]), idx.node(e.Nodes[1])
				m := c.lookupModel(e.ModelName, DefaultDiodeModel(e.ModelName))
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
					if na > 0 {
						xNew[na-1] += delta
					} else if nk > 0 {
						xNew[nk-1] -= delta
					}
					maxDiff = math.Max(maxDiff, math.Abs(vdLim-vdOld))
				}
			}
		}

		x = xNew
		if !c.hasNonlinear() || maxDiff < 1e-9 {
			return x, iter, nil
		}
	}
	return nil, maxIter, ErrNoConvergence
}

// SweepAC performs AC small-signal frequency analysis around the DC operating point.
func (c *Circuit) SweepAC(cfg ACSweepConfig) (*ACResult, error) {
	if c == nil {
		return nil, ErrNilCircuit
	}
	if cfg.StartHz <= 0 || cfg.StopHz < cfg.StartHz {
		return nil, fmt.Errorf("spice: invalid AC sweep range [%.3g, %.3g]", cfg.StartHz, cfg.StopHz)
	}
	idx := buildMNAIndex(c)
	dcX, _, err := c.solveDCVec(idx, 1e-12, nil)
	if err != nil {
		return nil, fmt.Errorf("ac operating point: %w", err)
	}

	freqs := buildFreqGrid(cfg.StartHz, cfg.StopHz, cfg.PointsPerDec, cfg.LinearPoints, cfg.LogScale)
	res := &ACResult{
		FreqsHz:         freqs,
		ComplexVoltages: make(map[string][]complex128, idx.numNodes),
		MagDB:           make(map[string][]float64, idx.numNodes),
		PhaseDeg:        make(map[string][]float64, idx.numNodes),
	}
	for i := 1; i <= idx.numNodes; i++ {
		name := idx.nodeNames[i]
		res.ComplexVoltages[name] = make([]complex128, len(freqs))
		res.MagDB[name] = make([]float64, len(freqs))
		res.PhaseDeg[name] = make([]float64, len(freqs))
	}

	for fi, fHz := range freqs {
		omega := 2.0 * math.Pi * fHz
		mat := c.assembleACMatrix(idx, dcX, omega, true)
		sol, err := solveComplex(mat)
		if err != nil {
			return nil, fmt.Errorf("ac solve at %.3g Hz: %w", fHz, err)
		}
		for i := 1; i <= idx.numNodes; i++ {
			name := idx.nodeNames[i]
			v := sol[i-1]
			mag := cmplx.Abs(v)
			magDB := -200.0
			if mag > 1e-15 {
				magDB = 20.0 * math.Log10(mag)
			}
			res.ComplexVoltages[name][fi] = v
			res.MagDB[name][fi] = magDB
			res.PhaseDeg[name][fi] = cmplx.Phase(v) * 180.0 / math.Pi
		}
	}
	return res, nil
}
