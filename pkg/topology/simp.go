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

type filterNeighbor struct {
	idx    int
	weight float64
}

func buildSensitivityFilter(nx, ny int, rmin float64) ([][]filterNeighbor, []float64) {
	ne := nx * ny
	neighbors := make([][]filterNeighbor, ne)
	weightSum := make([]float64, ne)
	rCeil := int(math.Ceil(rmin))

	for ey := 0; ey < ny; ey++ {
		for ex := 0; ex < nx; ex++ {
			e := ey*nx + ex
			var list []filterNeighbor
			wsum := 0.0
			yMin := maxInt(0, ey-rCeil+1)
			yMax := minInt(ny-1, ey+rCeil-1)
			xMin := maxInt(0, ex-rCeil+1)
			xMax := minInt(nx-1, ex+rCeil-1)
			for jy := yMin; jy <= yMax; jy++ {
				for jx := xMin; jx <= xMax; jx++ {
					dist := math.Hypot(float64(ex-jx), float64(ey-jy))
					w := rmin - dist
					if w > 0 {
						list = append(list, filterNeighbor{idx: jy*nx + jx, weight: w})
						wsum += w
					}
				}
			}
			neighbors[e] = list
			weightSum[e] = wsum
		}
	}
	return neighbors, weightSum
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

	// Precompute sensitivity filter
	neighbors, weightSum := buildSensitivityFilter(nx, ny, cfg.RMin)

	// Initialize uniform density field at target VolumeFrac
	rho := make([]float64, ne)
	for i := range rho {
		rho[i] = cfg.VolumeFrac
	}

	u := make([]float64, ndof)
	dc := make([]float64, ne)
	dcFilt := make([]float64, ne)
	eEff := make([]float64, ne)

	// Scratch buffers for PCG
	r := make([]float64, ndof)
	z := make([]float64, ndof)
	p := make([]float64, ndof)
	ap := make([]float64, ndof)
	diag := make([]float64, ndof)

	var history []float64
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
		solvePCG(ndof, ne, edofs, ke, eEff, fixed, f, u, r, z, p, ap, diag, 1e-6, 2000)

		// 3. Compute compliance C = u^T K u and element sensitivities dC/drho_e
		comp := 0.0
		negPenalDE := -cfg.Penal * dE
		for e := 0; e < ne; e++ {
			dofs := edofs[e]
			u0, u1, u2, u3 := u[dofs[0]], u[dofs[1]], u[dofs[2]], u[dofs[3]]
			u4, u5, u6, u7 := u[dofs[4]], u[dofs[5]], u[dofs[6]], u[dofs[7]]
			ce := u0*(ke[0][0]*u0+ke[0][1]*u1+ke[0][2]*u2+ke[0][3]*u3+ke[0][4]*u4+ke[0][5]*u5+ke[0][6]*u6+ke[0][7]*u7) +
				u1*(ke[1][0]*u0+ke[1][1]*u1+ke[1][2]*u2+ke[1][3]*u3+ke[1][4]*u4+ke[1][5]*u5+ke[1][6]*u6+ke[1][7]*u7) +
				u2*(ke[2][0]*u0+ke[2][1]*u1+ke[2][2]*u2+ke[2][3]*u3+ke[2][4]*u4+ke[2][5]*u5+ke[2][6]*u6+ke[2][7]*u7) +
				u3*(ke[3][0]*u0+ke[3][1]*u1+ke[3][2]*u2+ke[3][3]*u3+ke[3][4]*u4+ke[3][5]*u5+ke[3][6]*u6+ke[3][7]*u7) +
				u4*(ke[4][0]*u0+ke[4][1]*u1+ke[4][2]*u2+ke[4][3]*u3+ke[4][4]*u4+ke[4][5]*u5+ke[4][6]*u6+ke[4][7]*u7) +
				u5*(ke[5][0]*u0+ke[5][1]*u1+ke[5][2]*u2+ke[5][3]*u3+ke[5][4]*u4+ke[5][5]*u5+ke[5][6]*u6+ke[5][7]*u7) +
				u6*(ke[6][0]*u0+ke[6][1]*u1+ke[6][2]*u2+ke[6][3]*u3+ke[6][4]*u4+ke[6][5]*u5+ke[6][6]*u6+ke[6][7]*u7) +
				u7*(ke[7][0]*u0+ke[7][1]*u1+ke[7][2]*u2+ke[7][3]*u3+ke[7][4]*u4+ke[7][5]*u5+ke[7][6]*u6+ke[7][7]*u7)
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

		// 4. Mesh-independent sensitivity filtering
		for e := 0; e < ne; e++ {
			if weightSum[e] <= 0 {
				dcFilt[e] = dc[e]
				continue
			}
			num := 0.0
			for _, nb := range neighbors[e] {
				num += nb.weight * rho[nb.idx] * dc[nb.idx]
			}
			dcFilt[e] = num / (math.Max(1e-3, rho[e]) * weightSum[e])
		}

		// 5. Optimality Criteria (OC) update with bisection for volume constraint
		maxChange := ocUpdate(rho, dcFilt, cfg.VolumeFrac)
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

func matVec(ndof, ne int, edofs [][8]int, ke [8][8]float64, eEff []float64, fixed []bool, x, out []float64) {
	clear(out[:ndof])
	// Caller (solvePCG) guarantees x[d] == 0 for all fixed DOFs; mask out once after
	// element assembly so the inner 8x8 kernel is completely branch-free.
	for e := 0; e < ne; e++ {
		ee := eEff[e]
		d := edofs[e]
		d0, d1, d2, d3, d4, d5, d6, d7 := d[0], d[1], d[2], d[3], d[4], d[5], d[6], d[7]
		x0, x1, x2, x3 := x[d0], x[d1], x[d2], x[d3]
		x4, x5, x6, x7 := x[d4], x[d5], x[d6], x[d7]
		out[d0] += ee * (ke[0][0]*x0 + ke[0][1]*x1 + ke[0][2]*x2 + ke[0][3]*x3 + ke[0][4]*x4 + ke[0][5]*x5 + ke[0][6]*x6 + ke[0][7]*x7)
		out[d1] += ee * (ke[1][0]*x0 + ke[1][1]*x1 + ke[1][2]*x2 + ke[1][3]*x3 + ke[1][4]*x4 + ke[1][5]*x5 + ke[1][6]*x6 + ke[1][7]*x7)
		out[d2] += ee * (ke[2][0]*x0 + ke[2][1]*x1 + ke[2][2]*x2 + ke[2][3]*x3 + ke[2][4]*x4 + ke[2][5]*x5 + ke[2][6]*x6 + ke[2][7]*x7)
		out[d3] += ee * (ke[3][0]*x0 + ke[3][1]*x1 + ke[3][2]*x2 + ke[3][3]*x3 + ke[3][4]*x4 + ke[3][5]*x5 + ke[3][6]*x6 + ke[3][7]*x7)
		out[d4] += ee * (ke[4][0]*x0 + ke[4][1]*x1 + ke[4][2]*x2 + ke[4][3]*x3 + ke[4][4]*x4 + ke[4][5]*x5 + ke[4][6]*x6 + ke[4][7]*x7)
		out[d5] += ee * (ke[5][0]*x0 + ke[5][1]*x1 + ke[5][2]*x2 + ke[5][3]*x3 + ke[5][4]*x4 + ke[5][5]*x5 + ke[5][6]*x6 + ke[5][7]*x7)
		out[d6] += ee * (ke[6][0]*x0 + ke[6][1]*x1 + ke[6][2]*x2 + ke[6][3]*x3 + ke[6][4]*x4 + ke[6][5]*x5 + ke[6][6]*x6 + ke[6][7]*x7)
		out[d7] += ee * (ke[7][0]*x0 + ke[7][1]*x1 + ke[7][2]*x2 + ke[7][3]*x3 + ke[7][4]*x4 + ke[7][5]*x5 + ke[7][6]*x6 + ke[7][7]*x7)
	}
	for i := 0; i < ndof; i++ {
		if fixed[i] {
			out[i] = 0
		}
	}
}

func solvePCG(
	ndof, ne int,
	edofs [][8]int,
	ke [8][8]float64,
	eEff []float64,
	fixed []bool,
	f, u, r, z, p, ap, diag []float64,
	tol float64,
	maxIter int,
) {
	// Zero fixed DOFs in u and assemble Jacobi diagonal preconditioner
	for i := 0; i < ndof; i++ {
		if fixed[i] {
			u[i] = 0
		}
		diag[i] = 0
	}
	for e := 0; e < ne; e++ {
		ee := eEff[e]
		dofs := edofs[e]
		for i := 0; i < 8; i++ {
			d := dofs[i]
			if !fixed[d] {
				diag[d] += ee * ke[i][i]
			}
		}
	}
	for i := 0; i < ndof; i++ {
		if !fixed[i] && diag[i] > 1e-30 {
			diag[i] = 1.0 / diag[i]
		} else {
			diag[i] = 0
		}
	}

	// r = f - K*u
	matVec(ndof, ne, edofs, ke, eEff, fixed, u, ap)
	fNormSq := 0.0
	rzOld := 0.0
	for i := 0; i < ndof; i++ {
		if fixed[i] {
			r[i], z[i], p[i] = 0, 0, 0
			continue
		}
		fNormSq += f[i] * f[i]
		r[i] = f[i] - ap[i]
		z[i] = diag[i] * r[i]
		p[i] = z[i]
		rzOld += r[i] * z[i]
	}
	if fNormSq < 1e-30 {
		return
	}
	tolSq := tol * tol * fNormSq

	for iter := 0; iter < maxIter; iter++ {
		rNormSq := 0.0
		for i := 0; i < ndof; i++ {
			rNormSq += r[i] * r[i]
		}
		if rNormSq <= tolSq {
			break
		}

		matVec(ndof, ne, edofs, ke, eEff, fixed, p, ap)
		pAp := 0.0
		for i := 0; i < ndof; i++ {
			pAp += p[i] * ap[i]
		}
		if pAp <= 1e-30 {
			break
		}
		alpha := rzOld / pAp
		rzNew := 0.0
		for i := 0; i < ndof; i++ {
			if fixed[i] {
				continue
			}
			u[i] += alpha * p[i]
			r[i] -= alpha * ap[i]
			z[i] = diag[i] * r[i]
			rzNew += r[i] * z[i]
		}
		if rzOld <= 1e-30 {
			break
		}
		beta := rzNew / rzOld
		for i := 0; i < ndof; i++ {
			if !fixed[i] {
				p[i] = z[i] + beta*p[i]
			}
		}
		rzOld = rzNew
	}
}

func ocUpdate(rho, dc []float64, volFrac float64) float64 {
	const (
		move   = 0.2
		rhoMin = 1e-3
	)
	ne := len(rho)
	l1, l2 := 0.0, 1e9
	for _, v := range dc {
		if -v*1e4 > l2 {
			l2 = -v * 1e4
		}
	}
	rhoNew := make([]float64, ne)

	for (l2-l1)/(l1+l2+1e-30) > 1e-4 {
		lmid := 0.5 * (l1 + l2)
		sum := 0.0
		for i := 0; i < ne; i++ {
			be := math.Sqrt(math.Max(1e-30, -dc[i]/(lmid+1e-30)))
			cand := rho[i] * be
			lo := math.Max(rhoMin, rho[i]-move)
			hi := math.Min(1.0, rho[i]+move)
			if cand < lo {
				cand = lo
			} else if cand > hi {
				cand = hi
			}
			rhoNew[i] = cand
			sum += cand
		}
		if sum > volFrac*float64(ne) {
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
	type gridPt struct{ x, y int }
	type seg struct{ a, b gridPt }

	isVoid := func(ex, ey int) bool {
		if ex < 0 || ex >= nx || ey < 0 || ey >= ny {
			return false
		}
		return rho[ey*nx+ex] < threshold
	}

	// Collect directed boundary edges around void cells (CCW in grid space)
	adj := make(map[gridPt][]gridPt)
	for ey := 0; ey < ny; ey++ {
		for ex := 0; ex < nx; ex++ {
			if !isVoid(ex, ey) {
				continue
			}
			if !isVoid(ex, ey-1) {
				a, b := gridPt{ex, ey}, gridPt{ex + 1, ey}
				adj[a] = append(adj[a], b)
			}
			if !isVoid(ex+1, ey) {
				a, b := gridPt{ex + 1, ey}, gridPt{ex + 1, ey + 1}
				adj[a] = append(adj[a], b)
			}
			if !isVoid(ex, ey+1) {
				a, b := gridPt{ex + 1, ey + 1}, gridPt{ex, ey + 1}
				adj[a] = append(adj[a], b)
			}
			if !isVoid(ex-1, ey) {
				a, b := gridPt{ex, ey + 1}, gridPt{ex, ey}
				adj[a] = append(adj[a], b)
			}
		}
	}

	dx := widthM / float64(nx)
	dy := heightM / float64(ny)
	used := make(map[seg]bool)
	var loops [][]math3d.Vec2

	for gy := 0; gy <= ny; gy++ {
		for gx := 0; gx <= nx; gx++ {
			start := gridPt{gx, gy}
			nexts := adj[start]
			for _, nxt := range nexts {
				e0 := seg{start, nxt}
				if used[e0] {
					continue
				}
				var loop []math3d.Vec2
				cur := start
				next := nxt
				for steps := 0; steps <= 4*nx*ny; steps++ {
					used[seg{cur, next}] = true
					loop = append(loop, math3d.Vec2{
						X: float64(cur.x) * dx,
						Y: float64(ny-cur.y) * dy,
					})
					cur = next
					if cur == start {
						break
					}
					found := false
					for _, cand := range adj[cur] {
						if !used[seg{cur, cand}] {
							next = cand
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
