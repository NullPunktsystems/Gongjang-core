// Package topology implements a 2D SIMP (Solid Isotropic Material with
// Penalization) structural topology optimizer for ribs, bulkheads, brackets,
// and chassis plates. It includes a matrix-free Jacobi-PCG Q4 finite-element
// solver, mesh-independent sensitivity filtering, Optimality Criteria (OC)
// density updates, optional TPMS Gyroid lattice infill masking, and
// marching-squares lightening-hole contour extraction into [][]math3d.Vec2
// ready for 1:1 CNC DXF export.
package topology

import (
	"context"
	"fmt"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// LoadCase selects canonical structural boundary & loading conditions.
type LoadCase string

const (
	LoadCaseCantilever LoadCase = "cantilever"
	LoadCaseMBB        LoadCase = "mbb"
	LoadCaseWingRib    LoadCase = "wing_rib"
)

// SIMPConfig configures a 2D Q4 SIMP structural topology optimization run.
type SIMPConfig struct {
	Nx              int                                          `json:"nx"`               // Elements along X (chord/length)
	Ny              int                                          `json:"ny"`               // Elements along Y (height)
	WidthM          float64                                      `json:"width_m"`          // Physical domain width [m] (default 1.0)
	HeightM         float64                                      `json:"height_m"`         // Physical domain height [m] (default 0.4)
	VolumeFrac      float64                                      `json:"volume_frac"`      // Target solid volume fraction (0.15..0.85, default 0.45)
	Penal           float64                                      `json:"penal"`            // SIMP penalization exponent p (default 3.0)
	RMin            float64                                      `json:"rmin"`             // Sensitivity filter radius in elements (default 1.5)
	MaxIter         int                                          `json:"max_iter"`         // Maximum OC iterations (default 40)
	ConvTol         float64                                      `json:"conv_tol"`         // Max |delta rho| convergence tolerance (default 0.01)
	E0              float64                                      `json:"e0"`               // Base Young's modulus (normalized 1.0 or SI Pa)
	Nu              float64                                      `json:"nu"`               // Poisson's ratio (default 0.30)
	LoadCase        LoadCase                                     `json:"load_case"`        // cantilever, mbb, wing_rib
	AppliedForceN   float64                                      `json:"applied_force_n"`  // Applied shear/bending force magnitude (default 1.0)
	GyroidInfill    bool                                         `json:"gyroid_infill"`    // Apply TPMS Gyroid lattice infill mask to intermediate zones
	GyroidFreq      float64                                      `json:"gyroid_freq"`      // Spatial frequency of Gyroid cells (default 4.0)
	CutoutThreshold float64                                      `json:"cutout_threshold"` // Density below which voids become CNC lightening-hole cutouts (default 0.45)
	OnProgress      func(iter, maxIter int, compliance float64)  `json:"-"`                // Optional per-iteration progress callback
}

func isFiniteF64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// SanitizeSIMPConfig clamps extreme, zero, negative, or non-finite topology
// inputs into safe physical bounds before invoking the Q4 SIMP solver.
func SanitizeSIMPConfig(c SIMPConfig) SIMPConfig {
	if c.Nx <= 0 {
		c.Nx = 24
	} else if c.Nx < 2 {
		c.Nx = 2
	} else if c.Nx > 120 {
		c.Nx = 120
	}
	if c.Ny <= 0 {
		c.Ny = 10
	} else if c.Ny < 2 {
		c.Ny = 2
	} else if c.Ny > 120 {
		c.Ny = 120
	}
	if !isFiniteF64(c.WidthM) || c.WidthM <= 0 {
		c.WidthM = 1.0
	}
	if !isFiniteF64(c.HeightM) || c.HeightM <= 0 {
		c.HeightM = c.WidthM * float64(c.Ny) / float64(c.Nx)
	}
	if !isFiniteF64(c.VolumeFrac) || c.VolumeFrac == 0 {
		c.VolumeFrac = 0.45
	} else if c.VolumeFrac < 0.05 {
		c.VolumeFrac = 0.05
	} else if c.VolumeFrac > 0.98 {
		c.VolumeFrac = 0.98
	}
	if !isFiniteF64(c.Penal) || c.Penal <= 0 {
		c.Penal = 3.0
	} else if c.Penal < 1.0 {
		c.Penal = 1.0
	} else if c.Penal > 10.0 {
		c.Penal = 10.0
	}
	if !isFiniteF64(c.RMin) || c.RMin <= 0 {
		c.RMin = 1.5
	} else if c.RMin < 1.05 {
		c.RMin = 1.05
	} else if c.RMin > 12.0 {
		c.RMin = 12.0
	}
	if c.MaxIter < 1 {
		c.MaxIter = 40
	} else if c.MaxIter > 500 {
		c.MaxIter = 500
	}
	if !isFiniteF64(c.ConvTol) || c.ConvTol <= 0 {
		c.ConvTol = 0.01
	}
	if !isFiniteF64(c.E0) || c.E0 <= 0 {
		c.E0 = 1.0
	}
	if !isFiniteF64(c.Nu) || c.Nu <= 0 || c.Nu >= 0.49 {
		c.Nu = 0.30
	}
	if c.LoadCase == "" {
		c.LoadCase = LoadCaseWingRib
	}
	if !isFiniteF64(c.AppliedForceN) || c.AppliedForceN <= 0 {
		c.AppliedForceN = 1.0
	}
	if !isFiniteF64(c.GyroidFreq) || c.GyroidFreq <= 0 {
		c.GyroidFreq = 4.0
	}
	if !isFiniteF64(c.CutoutThreshold) || c.CutoutThreshold <= 0 || c.CutoutThreshold >= 1 {
		c.CutoutThreshold = 0.45
	}
	return c
}

// Normalized fills default values for zero/out-of-range or non-finite fields.
func (c SIMPConfig) Normalized() SIMPConfig {
	return SanitizeSIMPConfig(c)
}

// SIMPResult contains the converged density field, compliance history, mass reduction,
// optional Gyroid lattice mask, and extracted 2D CNC lightening-hole cutout contours.
type SIMPResult struct {
	Config            SIMPConfig      `json:"config"`
	Iterations        int             `json:"iterations"`
	InitialCompliance float64         `json:"initial_compliance"`
	FinalCompliance   float64         `json:"final_compliance"`
	ComplianceHistory []float64       `json:"compliance_history"`
	VolumeFraction    float64         `json:"volume_fraction"`
	MassReductionPct  float64         `json:"mass_reduction_pct"`
	Densities         []float64       `json:"densities"` // Row-major [iy*Nx + ix] in [0, 1]
	GyroidMask        []float64       `json:"gyroid_mask,omitempty"`
	CutoutContours    [][]math3d.Vec2 `json:"cutout_contours"` // Closed 2D void loops in [0..WidthM, 0..HeightM]
}

// q4ElementStiffness returns the exact 8x8 plane-stress stiffness matrix for a unit square Q4 element.
func q4ElementStiffness(nu float64) [8][8]float64 {
	k := [8]float64{
		0.5 - nu/6.0,
		0.125 + nu/8.0,
		-0.25 - nu/12.0,
		-0.125 + 3.0*nu/8.0,
		-0.25 + nu/12.0,
		-0.125 - nu/8.0,
		nu / 6.0,
		0.125 - 3.0*nu/8.0,
	}
	idx := [8][8]int{
		{0, 1, 2, 3, 4, 5, 6, 7},
		{1, 0, 7, 6, 5, 4, 3, 2},
		{2, 7, 0, 5, 6, 3, 4, 1},
		{3, 6, 5, 0, 7, 2, 1, 4},
		{4, 5, 6, 7, 0, 1, 2, 3},
		{5, 4, 3, 2, 1, 0, 7, 6},
		{6, 3, 4, 1, 2, 7, 0, 5},
		{7, 2, 1, 4, 3, 6, 5, 0},
	}
	scale := 1.0 / (1.0 - nu*nu)
	var ke [8][8]float64
	for i := 0; i < 8; i++ {
		for j := 0; j < 8; j++ {
			ke[i][j] = scale * k[idx[i][j]]
		}
	}
	return ke
}

// elemDOFs returns the 8 global DOF indices for element (ex, ey) in Sigmund order:
// lower-left (ex, ey+1), lower-right (ex+1, ey+1), upper-right (ex+1, ey), upper-left (ex, ey)
// matching standard top-down iy=0..ny-1 indexing.
func elemDOFs(ex, ey, ny int) [8]int {
	n1 := ex*(ny+1) + ey          // top-left
	n2 := (ex+1)*(ny+1) + ey      // top-right
	n3 := (ex+1)*(ny+1) + ey + 1  // bottom-right
	n4 := ex*(ny+1) + ey + 1      // bottom-left
	return [8]int{
		2 * n4, 2*n4 + 1,
		2 * n3, 2*n3 + 1,
		2 * n2, 2*n2 + 1,
		2 * n1, 2*n1 + 1,
	}
}

type sensitivityFilterCSR struct {
	offsets   []int32
	indices   []int32
	weights   []float64
	weightSum []float64
}

func buildSensitivityFilter(nx, ny int, rmin float64) sensitivityFilterCSR {
	ne := nx * ny
	rCeil := int(math.Ceil(rmin))
	span := 2*rCeil - 1
	if span < 1 {
		span = 1
	}
	estEntries := ne * span * span
	offsets := make([]int32, ne+1)
	indices := make([]int32, 0, estEntries)
	weights := make([]float64, 0, estEntries)
	weightSum := make([]float64, ne)
	rminSq := rmin * rmin

	for ey := 0; ey < ny; ey++ {
		yMin := maxInt(0, ey-rCeil+1)
		yMax := minInt(ny-1, ey+rCeil-1)
		for ex := 0; ex < nx; ex++ {
			e := ey*nx + ex
			offsets[e] = int32(len(indices))
			wsum := 0.0
			xMin := maxInt(0, ex-rCeil+1)
			xMax := minInt(nx-1, ex+rCeil-1)
			for jy := yMin; jy <= yMax; jy++ {
				dy := float64(ey - jy)
				dySq := dy * dy
				rowOff := jy * nx
				for jx := xMin; jx <= xMax; jx++ {
					dx := float64(ex - jx)
					distSq := dx*dx + dySq
					if distSq < rminSq {
						w := rmin - math.Sqrt(distSq)
						if w > 0 {
							indices = append(indices, int32(rowOff+jx))
							weights = append(weights, w)
							wsum += w
						}
					}
				}
			}
			weightSum[e] = wsum
		}
	}
	offsets[ne] = int32(len(indices))
	return sensitivityFilterCSR{
		offsets:   offsets,
		indices:   indices,
		weights:   weights,
		weightSum: weightSum,
	}
}

// RunSIMP executes deterministic 2D Q4 SIMP structural topology optimization
// with sanitized inputs and finite-value output guarantees.
func RunSIMP(ctx context.Context, cfg SIMPConfig) (*SIMPResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg = SanitizeSIMPConfig(cfg)
	nx, ny := cfg.Nx, cfg.Ny
	ne := nx * ny
	ndof := 2 * (nx + 1) * (ny + 1)

	ke := q4ElementStiffness(cfg.Nu)
	const eMinRatio = 1e-9
	e0 := cfg.E0
	eMin := eMinRatio * e0

	// Precompute element DOF table
	edofs := make([][8]int, ne)
	for ey := 0; ey < ny; ey++ {
		for ex := 0; ex < nx; ex++ {
			edofs[ey*nx+ex] = elemDOFs(ex, ey, ny)
		}
	}

	// Build boundary conditions & load vector
	fixed := make([]bool, ndof)
	f := make([]float64, ndof)
	applyLoadCase(cfg, fixed, f)
	fixedIdx := make([]int, 0, 2*(ny+2))
	for i, fx := range fixed {
		if fx {
			fixedIdx = append(fixedIdx, i)
		}
	}

	// Precompute sensitivity filter (flat CSR)
	filt := buildSensitivityFilter(nx, ny, cfg.RMin)

	// Initialize uniform density field at target VolumeFrac
	rho := make([]float64, ne)
	for i := range rho {
		rho[i] = cfg.VolumeFrac
	}

	u := make([]float64, ndof)
	dc := make([]float64, ne)
	dcFilt := make([]float64, ne)
	eEff := make([]float64, ne)
	rhoNew := make([]float64, ne)
	sqrtNegDC := make([]float64, ne)

	// Scratch buffers for PCG
	r := make([]float64, ndof)
	z := make([]float64, ndof)
	p := make([]float64, ndof)
	ap := make([]float64, ndof)
	diag := make([]float64, ndof)

	history := make([]float64, 0, cfg.MaxIter)
	initialComp := 0.0
	finalComp := 0.0
	iters := 0

	for iter := 1; iter <= cfg.MaxIter; iter++ {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		iters = iter

		// 1. Compute penalized element stiffnesses E_e(rho_e)
		dE := e0 - eMin
		switch cfg.Penal {
		case 3.0:
			for e := 0; e < ne; e++ {
				re := rho[e]
				eEff[e] = eMin + (re*re*re)*dE
			}
		case 2.0:
			for e := 0; e < ne; e++ {
				re := rho[e]
				eEff[e] = eMin + (re*re)*dE
			}
		default:
			for e := 0; e < ne; e++ {
				eEff[e] = eMin + math.Pow(rho[e], cfg.Penal)*dE
			}
		}

		// 2. Solve K(rho) * u = f via matrix-free Jacobi-PCG (warm-started from previous u)
		solvePCG(ndof, ne, edofs, &ke, eEff, fixed, fixedIdx, f, u, r, z, p, ap, diag, 1e-6, 2000)

		// 3. Compute compliance C = u^T K u and element sensitivities dC/drho_e
		comp := 0.0
		negPenalDE := -cfg.Penal * dE
		k0, k1, k2, k3 := ke[0][0], ke[0][1], ke[0][2], ke[0][3]
		k4, k5, k6, k7 := ke[0][4], ke[0][5], ke[0][6], ke[0][7]
		for e := 0; e < ne; e++ {
			dofs := edofs[e]
			u0, u1, u2, u3 := u[dofs[0]], u[dofs[1]], u[dofs[2]], u[dofs[3]]
			u4, u5, u6, u7 := u[dofs[4]], u[dofs[5]], u[dofs[6]], u[dofs[7]]
			ce := u0*(k0*u0+k1*u1+k2*u2+k3*u3+k4*u4+k5*u5+k6*u6+k7*u7) +
				u1*(k1*u0+k0*u1+k7*u2+k6*u3+k5*u4+k4*u5+k3*u6+k2*u7) +
				u2*(k2*u0+k7*u1+k0*u2+k5*u3+k6*u4+k3*u5+k4*u6+k1*u7) +
				u3*(k3*u0+k6*u1+k5*u2+k0*u3+k7*u4+k2*u5+k1*u6+k4*u7) +
				u4*(k4*u0+k5*u1+k6*u2+k7*u3+k0*u4+k1*u5+k2*u6+k3*u7) +
				u5*(k5*u0+k4*u1+k3*u2+k2*u3+k1*u4+k0*u5+k7*u6+k6*u7) +
				u6*(k6*u0+k3*u1+k4*u2+k1*u3+k2*u4+k7*u5+k0*u6+k5*u7) +
				u7*(k7*u0+k2*u1+k1*u2+k4*u3+k3*u4+k6*u5+k5*u6+k0*u7)
			comp += eEff[e] * ce
			re := rho[e]
			switch cfg.Penal {
			case 3.0:
				dc[e] = negPenalDE * (re * re) * ce
			case 2.0:
				dc[e] = negPenalDE * re * ce
			default:
				dc[e] = negPenalDE * math.Pow(re, cfg.Penal-1.0) * ce
			}
		}
		if iter == 1 {
			initialComp = comp
		}
		finalComp = comp
		history = append(history, comp)

		// 4. Mesh-independent sensitivity filtering (flat CSR)
		for e := 0; e < ne; e++ {
			ws := filt.weightSum[e]
			if ws <= 0 {
				dcFilt[e] = dc[e]
				continue
			}
			num := 0.0
			start, end := filt.offsets[e], filt.offsets[e+1]
			for k := start; k < end; k++ {
				nbIdx := filt.indices[k]
				num += filt.weights[k] * rho[nbIdx] * dc[nbIdx]
			}
			re := rho[e]
			if re < 1e-3 {
				re = 1e-3
			}
			dcFilt[e] = num / (re * ws)
		}

		// 5. Optimality Criteria (OC) update with bisection for volume constraint
		maxChange := ocUpdate(rho, dcFilt, rhoNew, sqrtNegDC, cfg.VolumeFrac)
		if cfg.OnProgress != nil {
			cfg.OnProgress(iter, cfg.MaxIter, comp)
		}
		if iter >= 5 && maxChange < cfg.ConvTol {
			break
		}
	}

	// Optional TPMS Gyroid lattice infill mask for intermediate-density regions
	var gyroidMask []float64
	if cfg.GyroidInfill {
		gyroidMask = applyGyroidInfill(rho, nx, ny, cfg.GyroidFreq)
	}

	// Final volume fraction & mass reduction with finite-value guards
	for i, d := range rho {
		if !isFiniteF64(d) || d < 0 {
			rho[i] = 0
		} else if d > 1 {
			rho[i] = 1
		}
	}
	volSum := 0.0
	for _, v := range rho {
		volSum += v
	}
	volFrac := volSum / float64(ne)
	if !isFiniteF64(volFrac) || volFrac < 0 || volFrac > 1 {
		volFrac = cfg.VolumeFrac
	}
	massRedPct := (1.0 - volFrac) * 100.0
	if !isFiniteF64(massRedPct) {
		massRedPct = (1.0 - cfg.VolumeFrac) * 100.0
	}
	if !isFiniteF64(initialComp) || initialComp < 0 {
		initialComp = 0
	}
	if !isFiniteF64(finalComp) || finalComp < 0 {
		finalComp = initialComp
	}

	// Extract closed 2D lightening-hole cutout contours in physical coordinates
	contours := extractVoidContours(rho, nx, ny, cfg.WidthM, cfg.HeightM, cfg.CutoutThreshold)

	return &SIMPResult{
		Config:            cfg,
		Iterations:        iters,
		InitialCompliance: initialComp,
		FinalCompliance:   finalComp,
		ComplianceHistory: history,
		VolumeFraction:    volFrac,
		MassReductionPct:  massRedPct,
		Densities:         rho,
		GyroidMask:        gyroidMask,
		CutoutContours:    contours,
	}, nil
}

func applyLoadCase(cfg SIMPConfig, fixed []bool, f []float64) {
	nx, ny := cfg.Nx, cfg.Ny
	node := func(ix, iy int) int { return ix*(ny+1) + iy }

	switch cfg.LoadCase {
	case LoadCaseMBB:
		// Half-MBB beam: left edge symmetry (ux=0), bottom-right roller (uy=0), downward load at top-left
		for iy := 0; iy <= ny; iy++ {
			fixed[2*node(0, iy)] = true
		}
		fixed[2*node(nx, ny)+1] = true
		f[2*node(0, 0)+1] = -cfg.AppliedForceN

	case LoadCaseCantilever:
		// Cantilevered bracket: left edge fully clamped, downward shear at right-mid node
		for iy := 0; iy <= ny; iy++ {
			n := node(0, iy)
			fixed[2*n] = true
			fixed[2*n+1] = true
		}
		f[2*node(nx, ny/2)+1] = -cfg.AppliedForceN

	case LoadCaseWingRib:
		fallthrough
	default:
		// Wingbox rib: front spar (ix=0) clamped, rear spar (ix=nx) vertical shear support (uy=0),
		// combined aerodynamic crushing load along upper skin + rear-mid actuator load
		for iy := 0; iy <= ny; iy++ {
			n := node(0, iy)
			fixed[2*n] = true
			fixed[2*n+1] = true
		}
		fixed[2*node(nx, ny)+1] = true
		f[2*node(nx/2, 0)+1] = -0.6 * cfg.AppliedForceN
		f[2*node(nx, ny/2)+1] = -0.4 * cfg.AppliedForceN
	}
}

func matVec(ndof, ne int, edofs [][8]int, ke *[8][8]float64, eEff []float64, fixedIdx []int, x, out []float64) {
	clear(out[:ndof])
	k0, k1, k2, k3 := ke[0][0], ke[0][1], ke[0][2], ke[0][3]
	k4, k5, k6, k7 := ke[0][4], ke[0][5], ke[0][6], ke[0][7]
	// Caller (solvePCG) guarantees x[d] == 0 for all fixed DOFs; mask out once after
	// element assembly so the inner 8x8 kernel is completely branch-free.
	for e := 0; e < ne; e++ {
		ee := eEff[e]
		d := edofs[e]
		d0, d1, d2, d3, d4, d5, d6, d7 := d[0], d[1], d[2], d[3], d[4], d[5], d[6], d[7]
		x0, x1, x2, x3 := x[d0], x[d1], x[d2], x[d3]
		x4, x5, x6, x7 := x[d4], x[d5], x[d6], x[d7]
		out[d0] += ee * (k0*x0 + k1*x1 + k2*x2 + k3*x3 + k4*x4 + k5*x5 + k6*x6 + k7*x7)
		out[d1] += ee * (k1*x0 + k0*x1 + k7*x2 + k6*x3 + k5*x4 + k4*x5 + k3*x6 + k2*x7)
		out[d2] += ee * (k2*x0 + k7*x1 + k0*x2 + k5*x3 + k6*x4 + k3*x5 + k4*x6 + k1*x7)
		out[d3] += ee * (k3*x0 + k6*x1 + k5*x2 + k0*x3 + k7*x4 + k2*x5 + k1*x6 + k4*x7)
		out[d4] += ee * (k4*x0 + k5*x1 + k6*x2 + k7*x3 + k0*x4 + k1*x5 + k2*x6 + k3*x7)
		out[d5] += ee * (k5*x0 + k4*x1 + k3*x2 + k2*x3 + k1*x4 + k0*x5 + k7*x6 + k6*x7)
		out[d6] += ee * (k6*x0 + k3*x1 + k4*x2 + k1*x3 + k2*x4 + k7*x5 + k0*x6 + k5*x7)
		out[d7] += ee * (k7*x0 + k2*x1 + k1*x2 + k4*x3 + k3*x4 + k6*x5 + k5*x6 + k0*x7)
	}
	for _, i := range fixedIdx {
		out[i] = 0
	}
}

func solvePCG(
	ndof, ne int,
	edofs [][8]int,
	ke *[8][8]float64,
	eEff []float64,
	fixed []bool,
	fixedIdx []int,
	f, u, r, z, p, ap, diag []float64,
	tol float64,
	maxIter int,
) {
	// Zero fixed DOFs in u and assemble Jacobi diagonal preconditioner
	clear(diag[:ndof])
	for _, i := range fixedIdx {
		u[i] = 0
	}
	kDiag := ke[0][0]
	for e := 0; e < ne; e++ {
		ek := eEff[e] * kDiag
		dofs := edofs[e]
		diag[dofs[0]] += ek
		diag[dofs[1]] += ek
		diag[dofs[2]] += ek
		diag[dofs[3]] += ek
		diag[dofs[4]] += ek
		diag[dofs[5]] += ek
		diag[dofs[6]] += ek
		diag[dofs[7]] += ek
	}
	for _, i := range fixedIdx {
		diag[i] = 0
	}
	for i := 0; i < ndof; i++ {
		if diag[i] > 1e-30 {
			diag[i] = 1.0 / diag[i]
		} else {
			diag[i] = 0
		}
	}

	// r = f - K*u
	matVec(ndof, ne, edofs, ke, eEff, fixedIdx, u, ap)
	fNormSq := 0.0
	rNormSq := 0.0
	rzOld := 0.0
	for i := 0; i < ndof; i++ {
		if fixed[i] {
			r[i], z[i], p[i] = 0, 0, 0
			continue
		}
		fi := f[i]
		fNormSq += fi * fi
		ri := fi - ap[i]
		r[i] = ri
		rNormSq += ri * ri
		zi := diag[i] * ri
		z[i] = zi
		p[i] = zi
		rzOld += ri * zi
	}
	if fNormSq < 1e-30 {
		return
	}
	tolSq := tol * tol * fNormSq

	for iter := 0; iter < maxIter; iter++ {
		if rNormSq <= tolSq {
			break
		}

		matVec(ndof, ne, edofs, ke, eEff, fixedIdx, p, ap)
		pAp := 0.0
		for i := 0; i < ndof; i++ {
			pAp += p[i] * ap[i]
		}
		if pAp <= 1e-30 {
			break
		}
		alpha := rzOld / pAp
		rzNew := 0.0
		rNormSq = 0.0
		// Fixed DOFs maintain p[i]==ap[i]==r[i]==z[i]==diag[i]==0, so these loops
		// are branch-free across all DOFs.
		for i := 0; i < ndof; i++ {
			u[i] += alpha * p[i]
			ri := r[i] - alpha*ap[i]
			r[i] = ri
			rNormSq += ri * ri
			zi := diag[i] * ri
			z[i] = zi
			rzNew += ri * zi
		}
		if rzOld <= 1e-30 {
			break
		}
		beta := rzNew / rzOld
		for i := 0; i < ndof; i++ {
			p[i] = z[i] + beta*p[i]
		}
		rzOld = rzNew
	}
}

func ocUpdate(rho, dc, rhoNew, sqrtNegDC []float64, volFrac float64) float64 {
	const (
		move   = 0.2
		rhoMin = 1e-3
	)
	ne := len(rho)
	l1, l2 := 0.0, 1e9
	for i, v := range dc {
		if isFiniteF64(v) && -v*1e4 > l2 {
			l2 = -v * 1e4
		}
		if isFiniteF64(v) && v < 0 {
			sqrtNegDC[i] = math.Sqrt(-v)
		} else {
			sqrtNegDC[i] = 0
		}
	}

	targetVol := volFrac * float64(ne)
	const minBe = 1e-15 // sqrt(1e-30)
	for iter := 0; iter < 100 && (l2-l1)/(l1+l2+1e-30) > 1e-4; iter++ {
		lmid := 0.5 * (l1 + l2)
		invSqrtLmid := 1.0 / math.Sqrt(lmid+1e-30)
		sum := 0.0
		for i := 0; i < ne; i++ {
			be := sqrtNegDC[i] * invSqrtLmid
			if be < minBe {
				be = minBe
			}
			ri := rho[i]
			cand := ri * be
			lo := ri - move
			if lo < rhoMin {
				lo = rhoMin
			}
			hi := ri + move
			if hi > 1.0 {
				hi = 1.0
			}
			if cand < lo {
				cand = lo
			} else if cand > hi {
				cand = hi
			}
			rhoNew[i] = cand
			sum += cand
		}
		if sum > targetVol {
			l1 = lmid
		} else {
			l2 = lmid
		}
	}

	maxChange := 0.0
	for i := 0; i < ne; i++ {
		diff := math.Abs(rhoNew[i] - rho[i])
		if diff > maxChange {
			maxChange = diff
		}
		rho[i] = rhoNew[i]
	}
	return maxChange
}

// applyGyroidInfill computes a 2D slice of a Triply Periodic Minimal Surface (TPMS)
// Gyroid field and blends it into intermediate-density regions for lightweighting.
func applyGyroidInfill(rho []float64, nx, ny int, freq float64) []float64 {
	mask := make([]float64, len(rho))
	const z0 = 0.25 * math.Pi
	for ey := 0; ey < ny; ey++ {
		y := 2.0 * math.Pi * freq * (float64(ey) + 0.5) / float64(ny)
		for ex := 0; ex < nx; ex++ {
			x := 2.0 * math.Pi * freq * (float64(ex) + 0.5) / float64(nx)
			phi := math.Sin(x)*math.Cos(y) + math.Sin(y)*math.Cos(z0) + math.Sin(z0)*math.Cos(x)
			gyroid := 0.5 * (1.0 + math.Tanh(3.0*(0.35-math.Abs(phi))))
			idx := ey*nx + ex
			mask[idx] = gyroid
			if rho[idx] > 0.25 && rho[idx] < 0.85 {
				rho[idx] = 0.7*rho[idx] + 0.3*gyroid
			}
		}
	}
	return mask
}

// extractVoidContours extracts closed 2D lightening-hole boundary polylines around
// connected void regions (rho < threshold) in physical [0..widthM] x [0..heightM] coordinates.
func extractVoidContours(rho []float64, nx, ny int, widthM, heightM, threshold float64) [][]math3d.Vec2 {
	isVoid := func(ex, ey int) bool {
		if ex < 0 || ex >= nx || ey < 0 || ey >= ny {
			return false
		}
		return rho[ey*nx+ex] < threshold
	}

	// Each grid vertex on a 2D cell grid has at most 2 outgoing CCW void boundary edges.
	stride := nx + 1
	nVerts := stride * (ny + 1)
	type outEdges struct {
		dst   [2]int32
		used  [2]bool
		count uint8
	}
	adj := make([]outEdges, nVerts)
	addEdge := func(ax, ay, bx, by int) {
		u := ay*stride + ax
		v := int32(by*stride + bx)
		e := &adj[u]
		if e.count < 2 {
			e.dst[e.count] = v
			e.count++
		}
	}

	for ey := 0; ey < ny; ey++ {
		for ex := 0; ex < nx; ex++ {
			if !isVoid(ex, ey) {
				continue
			}
			if !isVoid(ex, ey-1) {
				addEdge(ex, ey, ex+1, ey)
			}
			if !isVoid(ex+1, ey) {
				addEdge(ex+1, ey, ex+1, ey+1)
			}
			if !isVoid(ex, ey+1) {
				addEdge(ex+1, ey+1, ex, ey+1)
			}
			if !isVoid(ex-1, ey) {
				addEdge(ex, ey+1, ex, ey)
			}
		}
	}

	dx := widthM / float64(nx)
	dy := heightM / float64(ny)
	maxSteps := 4 * nx * ny
	var loops [][]math3d.Vec2

	for start := int32(0); start < int32(nVerts); start++ {
		se := &adj[start]
		for slot := uint8(0); slot < se.count; slot++ {
			if se.used[slot] {
				continue
			}
			se.used[slot] = true
			loop := make([]math3d.Vec2, 0, 16)
			cur := start
			next := se.dst[slot]
			for steps := 0; steps <= maxSteps; steps++ {
				cx := int(cur) % stride
				cy := int(cur) / stride
				loop = append(loop, math3d.Vec2{
					X: float64(cx) * dx,
					Y: float64(ny-cy) * dy,
				})
				cur = next
				if cur == start {
					break
				}
				ce := &adj[cur]
				found := false
				for k := uint8(0); k < ce.count; k++ {
					if !ce.used[k] {
						ce.used[k] = true
						next = ce.dst[k]
						found = true
						break
					}
				}
				if !found {
					break
				}
			}
			if len(loop) >= 4 {
				loop = append(loop, loop[0])
				loops = append(loops, loop)
			}
		}
	}
	return loops
}

// SummaryString formats a concise engineering summary of the SIMP topology run.
func (r *SIMPResult) SummaryString() string {
	return fmt.Sprintf("SIMP %dx%d (%s): C=%.4g->%.4g (%.1f%% stiffer), Vf=%.3f (%.1f%% mass red), %d cutouts in %d iters",
		r.Config.Nx, r.Config.Ny, r.Config.LoadCase,
		r.InitialCompliance, r.FinalCompliance,
		(1.0-r.FinalCompliance/math.Max(1e-30, r.InitialCompliance))*100.0,
		r.VolumeFraction, r.MassReductionPct, len(r.CutoutContours), r.Iterations)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
