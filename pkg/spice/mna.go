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

type compiledElem struct {
	kind     ElementKind
	n0       int
	n1       int
	n2       int
	n3       int
	br       int
	g        float64
	value    float64
	acMag    float64
	acVal    complex128
	isDCZero bool
	capIdx   int
	indIdx   int
	elemIdx  int
	model    DeviceModel
}

type mnaIndex struct {
	nodeIDs      map[string]int
	nodeNames    []string
	numNodes     int
	branchIdx    map[string]int
	branchSeq    []string
	numBranch    int
	size         int
	elems        []compiledElem
	fixedNode    []bool
	numCaps      int
	numInds      int
	hasNonlinear bool
}

func isGroundNode(name string) bool {
	s := strings.ToLower(strings.TrimSpace(name))
	return s == "" || s == "0" || s == "gnd"
}

func buildMNAIndex(c *Circuit) *mnaIndex {
	idx := &mnaIndex{
		nodeIDs:   make(map[string]int, len(c.Elements)*2),
		nodeNames: []string{"0"},
		branchIdx: map[string]int{},
		branchSeq: []string{},
		elems:     make([]compiledElem, 0, len(c.Elements)),
	}
	for ei, e := range c.Elements {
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
		ce := compiledElem{
			kind:     e.Kind,
			br:       -1,
			value:    e.Value,
			acMag:    e.ACMag,
			isDCZero: e.Wave.Kind == WaveDC && e.Wave.DC == 0 && e.Value != 0,
			capIdx:   -1,
			indIdx:   -1,
			elemIdx:  ei,
		}
		if e.ACMag != 0 {
			ce.acVal = cmplx.Rect(e.ACMag, e.ACPhaseDeg*math.Pi/180.0)
		}
		switch e.Kind {
		case ElemResistor:
			if e.Value > 0 {
				ce.g = 1.0 / e.Value
			}
		case ElemCapacitor:
			if len(e.Nodes) >= 2 {
				ce.capIdx = idx.numCaps
				idx.numCaps++
			}
		case ElemInductor:
			if len(e.Nodes) >= 2 {
				ce.indIdx = idx.numInds
				idx.numInds++
			}
		case ElemDiode:
			idx.hasNonlinear = true
			ce.model = c.lookupModel(e.ModelName, DefaultDiodeModel(e.ModelName))
		case ElemBJT:
			idx.hasNonlinear = true
			ce.model = c.lookupModel(e.ModelName, DefaultBJTModel(e.ModelName, false))
		case ElemMOSFET:
			idx.hasNonlinear = true
			ce.model = c.lookupModel(e.ModelName, DefaultMOSFETModel(e.ModelName, false))
		}
		idx.elems = append(idx.elems, ce)
	}
	idx.size = idx.numNodes + idx.numBranch
	idx.fixedNode = make([]bool, idx.numNodes+1)
	for i := range idx.elems {
		e := c.Elements[idx.elems[i].elemIdx]
		if len(e.Nodes) > 0 {
			idx.elems[i].n0 = idx.node(e.Nodes[0])
		}
		if len(e.Nodes) > 1 {
			idx.elems[i].n1 = idx.node(e.Nodes[1])
		}
		if len(e.Nodes) > 2 {
			idx.elems[i].n2 = idx.node(e.Nodes[2])
		}
		if len(e.Nodes) > 3 {
			idx.elems[i].n3 = idx.node(e.Nodes[3])
		}
		if e.Kind == ElemVSource || e.Kind == ElemInductor || e.Kind == ElemVCVS {
			idx.elems[i].br = idx.branchRow(e.Name)
		}
		if e.Kind == ElemVSource {
			if idx.elems[i].n0 > 0 && idx.elems[i].n1 == 0 {
				idx.fixedNode[idx.elems[i].n0] = true
			} else if idx.elems[i].n1 > 0 && idx.elems[i].n0 == 0 {
				idx.fixedNode[idx.elems[i].n1] = true
			}
		}
	}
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

func (m *denseMat) reset() {
	clear(m.a)
	clear(m.b)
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

func solveRealInPlace(m *denseMat, x []float64) error {
	n := m.n
	if n == 0 {
		return nil
	}
	a := m.a
	b := m.b

	for col := 0; col < n; col++ {
		colBase := col * n
		pivotRow := col
		maxAbs := math.Abs(a[colBase+col])
		for row := col + 1; row < n; row++ {
			v := math.Abs(a[row*n+col])
			if v > maxAbs {
				maxAbs = v
				pivotRow = row
			}
		}
		if maxAbs < 1e-18 || math.IsNaN(maxAbs) || math.IsInf(maxAbs, 0) {
			return ErrSingularMatrix
		}
		if pivotRow != col {
			pivBase := pivotRow * n
			colRow := a[colBase : colBase+n]
			pivRow := a[pivBase : pivBase+n]
			for k := col; k < n; k++ {
				colRow[k], pivRow[k] = pivRow[k], colRow[k]
			}
			b[col], b[pivotRow] = b[pivotRow], b[col]
		}
		colRow := a[colBase : colBase+n]
		invPiv := 1.0 / colRow[col]
		bCol := b[col]
		for row := col + 1; row < n; row++ {
			rowSlice := a[row*n : row*n+n]
			factor := rowSlice[col] * invPiv
			if factor == 0 {
				continue
			}
			for k := col + 1; k < n; k++ {
				rowSlice[k] -= factor * colRow[k]
			}
			b[row] -= factor * bCol
		}
	}

	for row := n - 1; row >= 0; row-- {
		rowSlice := a[row*n : row*n+n]
		sum := b[row]
		for k := row + 1; k < n; k++ {
			sum -= rowSlice[k] * x[k]
		}
		x[row] = sum / rowSlice[row]
		if math.IsNaN(x[row]) || math.IsInf(x[row], 0) {
			return ErrSingularMatrix
		}
	}
	return nil
}

// factorRealLU computes an in-place partial-pivoting LU factorization of m.a,
// recording row permutations in piv (len >= m.n).
func factorRealLU(m *denseMat, piv []int) error {
	n := m.n
	if n == 0 {
		return nil
	}
	a := m.a
	for i := 0; i < n; i++ {
		piv[i] = i
	}
	for col := 0; col < n; col++ {
		colBase := col * n
		pivotRow := col
		maxAbs := math.Abs(a[colBase+col])
		for row := col + 1; row < n; row++ {
			v := math.Abs(a[row*n+col])
			if v > maxAbs {
				maxAbs = v
				pivotRow = row
			}
		}
		if maxAbs < 1e-18 || math.IsNaN(maxAbs) || math.IsInf(maxAbs, 0) {
			return ErrSingularMatrix
		}
		if pivotRow != col {
			pivBase := pivotRow * n
			colRow := a[colBase : colBase+n]
			pivRow := a[pivBase : pivBase+n]
			for k := 0; k < n; k++ {
				colRow[k], pivRow[k] = pivRow[k], colRow[k]
			}
			piv[col], piv[pivotRow] = piv[pivotRow], piv[col]
		}
		colRow := a[colBase : colBase+n]
		invPiv := 1.0 / colRow[col]
		for row := col + 1; row < n; row++ {
			rowSlice := a[row*n : row*n+n]
			factor := rowSlice[col] * invPiv
			rowSlice[col] = factor
			if factor == 0 {
				continue
			}
			for k := col + 1; k < n; k++ {
				rowSlice[k] -= factor * colRow[k]
			}
		}
	}
	return nil
}

// solveRealLU solves A*x = b using a cached LU factorization from factorRealLU.
func solveRealLU(lu *denseMat, piv []int, b, x []float64) error {
	n := lu.n
	if n == 0 {
		return nil
	}
	a := lu.a
	for row := 0; row < n; row++ {
		rowSlice := a[row*n : row*n+n]
		sum := b[piv[row]]
		for k := 0; k < row; k++ {
			sum -= rowSlice[k] * x[k]
		}
		x[row] = sum
	}
	for row := n - 1; row >= 0; row-- {
		rowSlice := a[row*n : row*n+n]
		sum := x[row]
		for k := row + 1; k < n; k++ {
			sum -= rowSlice[k] * x[k]
		}
		xr := sum / rowSlice[row]
		if math.IsNaN(xr) || math.IsInf(xr, 0) {
			return ErrSingularMatrix
		}
		x[row] = xr
	}
	return nil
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

func (m *complexMat) reset() {
	clear(m.a)
	clear(m.b)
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

func solveComplexInPlace(m *complexMat, x []complex128) error {
	n := m.n
	if n == 0 {
		return nil
	}
	a := m.a
	b := m.b

	for col := 0; col < n; col++ {
		colBase := col * n
		pivotRow := col
		pv := a[colBase+col]
		maxAbsSq := real(pv)*real(pv) + imag(pv)*imag(pv)
		for row := col + 1; row < n; row++ {
			rv := a[row*n+col]
			vSq := real(rv)*real(rv) + imag(rv)*imag(rv)
			if vSq > maxAbsSq {
				maxAbsSq = vSq
				pivotRow = row
			}
		}
		if maxAbsSq < 1e-36 || math.IsNaN(maxAbsSq) || math.IsInf(maxAbsSq, 0) {
			return ErrSingularMatrix
		}
		if pivotRow != col {
			pivBase := pivotRow * n
			colRow := a[colBase : colBase+n]
			pivRow := a[pivBase : pivBase+n]
			for k := col; k < n; k++ {
				colRow[k], pivRow[k] = pivRow[k], colRow[k]
			}
			b[col], b[pivotRow] = b[pivotRow], b[col]
		}
		colRow := a[colBase : colBase+n]
		invPiv := 1.0 / colRow[col]
		bCol := b[col]
		for row := col + 1; row < n; row++ {
			rowSlice := a[row*n : row*n+n]
			factor := rowSlice[col] * invPiv
			if factor == 0 {
				continue
			}
			for k := col + 1; k < n; k++ {
				rowSlice[k] -= factor * colRow[k]
			}
			b[row] -= factor * bCol
		}
	}

	for row := n - 1; row >= 0; row-- {
		rowSlice := a[row*n : row*n+n]
		sum := b[row]
		for k := row + 1; k < n; k++ {
			sum -= rowSlice[k] * x[k]
		}
		x[row] = sum / rowSlice[row]
		if math.IsNaN(real(x[row])) || math.IsInf(real(x[row]), 0) || math.IsNaN(imag(x[row])) || math.IsInf(imag(x[row]), 0) {
			return ErrSingularMatrix
		}
	}
	return nil
}

func nodeV(x []float64, n int) float64 {
	if n <= 0 || n-1 >= len(x) {
		return 0
	}
	return x[n-1]
}

func stampNonlinearCompiled(c *Circuit, idx *mnaIndex, mat *denseMat, x []float64) {
	for i := range idx.elems {
		ce := &idx.elems[i]
		switch ce.kind {
		case ElemDiode:
			if len(c.Elements[ce.elemIdx].Nodes) < 2 {
				continue
			}
			na, nk := ce.n0, ce.n1
			vd := nodeV(x, na) - nodeV(x, nk)
			id, gd := diodeEval(vd, ce.model)
			ieq := id - gd*vd
			mat.stampG(na, nk, gd)
			mat.stampCurrent(na, nk, ieq)

		case ElemBJT:
			if len(c.Elements[ce.elemIdx].Nodes) < 3 {
				continue
			}
			nc, nb, ne := ce.n0, ce.n1, ce.n2
			vbe := nodeV(x, nb) - nodeV(x, ne)
			vbc := nodeV(x, nb) - nodeV(x, nc)
			ic, ib, gce, gcc, gbe, gbc := bjtEval(vbe, vbc, ce.model)

			icEq := ic - gce*vbe - gcc*vbc
			ibEq := ib - gbe*vbe - gbc*vbc

			stampVCCS(mat, nc, ne, nb, ne, gce)
			stampVCCS(mat, nc, ne, nb, nc, gcc)
			mat.stampCurrent(nc, ne, icEq)

			stampVCCS(mat, nb, ne, nb, ne, gbe)
			stampVCCS(mat, nb, ne, nb, nc, gbc)
			mat.stampCurrent(nb, ne, ibEq)

		case ElemMOSFET:
			if len(c.Elements[ce.elemIdx].Nodes) < 3 {
				continue
			}
			nd, ng, ns := ce.n0, ce.n1, ce.n2
			vgs := nodeV(x, ng) - nodeV(x, ns)
			vds := nodeV(x, nd) - nodeV(x, ns)
			ids, gm, gds := mosfetEval(vgs, vds, ce.model)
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

func (c *Circuit) solveDCWithGmin(idx *mnaIndex) ([]float64, int, error) {
	x, iters, err := c.solveDCVec(idx, 1e-12, 1.0, nil)
	if err == nil {
		return x, iters, nil
	}
	// Homotopy 1: SPICE3 Gmin-stepping from 10 S down to 1e-12 S.
	// Starting at 10 S stabilizes positive-feedback / negative-conductance loops
	// (e.g. Schmitt triggers, latches) onto a physical clamped branch.
	xCur := make([]float64, idx.size)
	gminOK := true
	for _, gmin := range []float64{10.0, 1.0, 1e-1, 1e-2, 1e-3, 1e-5, 1e-7, 1e-9, 1e-12} {
		xNext, it, stepErr := c.solveDCVec(idx, gmin, 1.0, xCur)
		iters += it
		if stepErr != nil {
			gminOK = false
			break
		}
		xCur = xNext
	}
	if gminOK {
		return xCur, iters, nil
	}
	// Homotopy 2: SPICE3 source stepping (ramp independent sources 0 -> 1).
	xCur = make([]float64, idx.size)
	for _, scale := range []float64{0.0, 0.05, 0.1, 0.2, 0.4, 0.6, 0.8, 1.0} {
		xNext, it, stepErr := c.solveDCVec(idx, 1e-12, scale, xCur)
		iters += it
		if stepErr != nil {
			return nil, iters, stepErr
		}
		xCur = xNext
	}
	return xCur, iters, nil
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

	x, iters, err := c.solveDCWithGmin(idx)
	if err != nil {
		return nil, err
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

func (c *Circuit) solveDCVec(idx *mnaIndex, gmin, srcScale float64, xInit []float64) ([]float64, int, error) {
	x := make([]float64, idx.size)
	xNew := make([]float64, idx.size)
	if len(xInit) == idx.size {
		copy(x, xInit)
	}
	hasNL := idx.hasNonlinear
	maxIter := 1
	if hasNL {
		maxIter = 120
	}
	fixedNode := idx.fixedNode
	mat := newDenseMat(idx.size)

	for iter := 1; iter <= maxIter; iter++ {
		mat.reset()
		for i := 0; i < idx.numNodes; i++ {
			mat.addA(i, i, gmin)
		}

		for i := range idx.elems {
			ce := &idx.elems[i]
			e := &c.Elements[ce.elemIdx]
			if math.IsNaN(ce.value) || math.IsInf(ce.value, 0) || math.IsNaN(ce.g) || math.IsInf(ce.g, 0) {
				return nil, iter, ErrSingularMatrix
			}
			switch ce.kind {
			case ElemResistor:
				if len(e.Nodes) < 2 || ce.value <= 0 {
					continue
				}
				mat.stampG(ce.n0, ce.n1, ce.g)
			case ElemCapacitor:
				if len(e.Nodes) >= 2 {
					mat.stampG(ce.n0, ce.n1, 1e-12)
				}
			case ElemInductor:
				if len(e.Nodes) < 2 {
					continue
				}
				mat.stampVSource(ce.n0, ce.n1, ce.br, 0)
				mat.addA(ce.br, ce.br, -1e-9)
			case ElemVSource:
				if len(e.Nodes) < 2 {
					continue
				}
				vDC := e.Wave.Eval(0)
				if ce.isDCZero {
					vDC = ce.value
				}
				mat.stampVSource(ce.n0, ce.n1, ce.br, vDC*srcScale)
			case ElemISource:
				if len(e.Nodes) < 2 {
					continue
				}
				iDC := e.Wave.Eval(0)
				if ce.isDCZero {
					iDC = ce.value
				}
				mat.stampCurrent(ce.n0, ce.n1, iDC*srcScale)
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
				if len(e.Nodes) < 4 {
					continue
				}
				stampVCCS(mat, ce.n0, ce.n1, ce.n2, ce.n3, ce.value)
			}
		}

		if hasNL {
			stampNonlinearCompiled(c, idx, mat, x)
		}

		if err := solveRealInPlace(mat, xNew); err != nil {
			return nil, iter, err
		}

		converged := true
		for i := range x {
			diff := math.Abs(xNew[i] - x[i])
			if diff > 1e-9+1e-7*math.Abs(xNew[i]) {
				converged = false
			}
		}
		if hasNL {
			for i := range idx.elems {
				ce := &idx.elems[i]
				if ce.kind == ElemDiode && len(c.Elements[ce.elemIdx].Nodes) >= 2 {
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
						if na > 0 && !fixedNode[na] {
							xNew[na-1] += delta
						} else if nk > 0 && !fixedNode[nk] {
							xNew[nk-1] -= delta
						} else if na > 0 {
							xNew[na-1] += delta
						} else if nk > 0 {
							xNew[nk-1] -= delta
						}
						converged = false
					}
				}
			}
		}

		x, xNew = xNew, x
		if !hasNL || converged {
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
	if math.IsNaN(cfg.StartHz) || math.IsInf(cfg.StartHz, 0) ||
		math.IsNaN(cfg.StopHz) || math.IsInf(cfg.StopHz, 0) ||
		cfg.StartHz <= 0 || cfg.StopHz < cfg.StartHz {
		return nil, fmt.Errorf("spice: invalid AC sweep range [%.3g, %.3g]", cfg.StartHz, cfg.StopHz)
	}
	idx := buildMNAIndex(c)
	dcX, _, err := c.solveDCWithGmin(idx)
	if err != nil {
		return nil, fmt.Errorf("ac operating point: %w", err)
	}

	freqs := buildFreqGrid(cfg.StartHz, cfg.StopHz, cfg.PointsPerDec, cfg.LinearPoints, cfg.LogScale)
	nFreq := len(freqs)
	res := &ACResult{
		FreqsHz:         freqs,
		ComplexVoltages: make(map[string][]complex128, idx.numNodes),
		MagDB:           make(map[string][]float64, idx.numNodes),
		PhaseDeg:        make(map[string][]float64, idx.numNodes),
	}
	nodeComplex := make([][]complex128, idx.numNodes)
	nodeMag := make([][]float64, idx.numNodes)
	nodePhase := make([][]float64, idx.numNodes)
	cSlab := make([]complex128, idx.numNodes*nFreq)
	mSlab := make([]float64, idx.numNodes*nFreq)
	pSlab := make([]float64, idx.numNodes*nFreq)
	for i := 0; i < idx.numNodes; i++ {
		name := idx.nodeNames[i+1]
		off := i * nFreq
		cBuf := cSlab[off : off+nFreq : off+nFreq]
		mBuf := mSlab[off : off+nFreq : off+nFreq]
		pBuf := pSlab[off : off+nFreq : off+nFreq]
		nodeComplex[i] = cBuf
		nodeMag[i] = mBuf
		nodePhase[i] = pBuf
		res.ComplexVoltages[name] = cBuf
		res.MagDB[name] = mBuf
		res.PhaseDeg[name] = pBuf
	}

	mat := newComplexMat(idx.size)
	sol := make([]complex128, idx.size)
	const radToDeg = 180.0 / math.Pi
	for fi, fHz := range freqs {
		omega := 2.0 * math.Pi * fHz
		c.assembleACMatrixInto(mat, idx, dcX, omega, true)
		if err := solveComplexInPlace(mat, sol); err != nil {
			return nil, fmt.Errorf("ac solve at %.3g Hz: %w", fHz, err)
		}
		for i := 0; i < idx.numNodes; i++ {
			v := sol[i]
			magSq := real(v)*real(v) + imag(v)*imag(v)
			magDB := -200.0
			if magSq > 1e-30 {
				magDB = 10.0 * math.Log10(magSq)
			}
			nodeComplex[i][fi] = v
			nodeMag[i][fi] = magDB
			nodePhase[i][fi] = math.Atan2(imag(v), real(v)) * radToDeg
		}
	}
	return res, nil
}
