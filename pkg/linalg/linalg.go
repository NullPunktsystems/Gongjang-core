// Package linalg provides high-performance pure-Go numerical linear algebra
// kernels for industrial CAE/simulation solvers: cache-blocked dense LU
// factorization with partial pivoting and multi-RHS reuse, restarted GMRES(m)
// with Jacobi preconditioning, and deterministic bounded goroutine worker pools.
package linalg

import (
	"context"
	"errors"
	"math"
	"runtime"
	"sync"
)

var (
	ErrSingularMatrix = errors.New("linalg: matrix is singular or ill-conditioned")
	ErrDimMismatch    = errors.New("linalg: dimension mismatch")
	ErrNotConverged   = errors.New("linalg: iterative solver did not converge")
)

// DenseLU stores an in-place row-major LU factorization with partial pivoting
// supporting fast O(N^2) reuse across multiple right-hand sides.
type DenseLU struct {
	N       int
	Data    []float64 // Row-major N*N containing L (unit diag) and U
	Piv     []int     // Row pivot indices
	invDiag []float64 // Precomputed 1.0 / U[i,i] for fast back-substitution
	CondEst float64   // Cheap 1-norm diagonal ratio condition estimate
}

// FactorLU computes a partial-pivoted LU factorization of the row-major N x N
// matrix a (copied so caller's slice is not mutated). Uses right-looking
// cache-blocked panel factorization with 4x4 register-blocked trailing updates.
func FactorLU(n int, a []float64) (*DenseLU, error) {
	if n <= 0 || len(a) != n*n {
		return nil, ErrDimMismatch
	}
	lu := make([]float64, n*n)
	copy(lu, a)
	return FactorLUInPlace(n, lu)
}

// FactorLUInPlace computes a partial-pivoted LU factorization in-place on the
// caller-owned row-major N x N slice lu, avoiding an extra N*N allocation and copy.
func FactorLUInPlace(n int, lu []float64) (*DenseLU, error) {
	if n <= 0 || len(lu) != n*n {
		return nil, ErrDimMismatch
	}
	for _, v := range lu {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, ErrSingularMatrix
		}
	}
	piv := make([]int, n)
	invDiag := make([]float64, n)
	for i := 0; i < n; i++ {
		piv[i] = i
	}

	const nb = 32
	workers := runtime.GOMAXPROCS(0)
	if workers > 6 {
		workers = 6
	}

	var maxDiag, minDiag float64
	minDiag = math.Inf(1)

	for kb := 0; kb < n; kb += nb {
		kEnd := kb + nb
		if kEnd > n {
			kEnd = n
		}

		// 1. Panel factorization for columns [kb, kEnd)
		for k := kb; k < kEnd; k++ {
			pivRow := k
			pivVal := math.Abs(lu[k*n+k])
			for i := k + 1; i < n; i++ {
				v := math.Abs(lu[i*n+k])
				if v > pivVal {
					pivVal = v
					pivRow = i
				}
			}
			if math.IsNaN(pivVal) || math.IsInf(pivVal, 0) || pivVal < 1e-14 {
				return nil, ErrSingularMatrix
			}
			if pivVal > maxDiag {
				maxDiag = pivVal
			}
			if pivVal < minDiag {
				minDiag = pivVal
			}
			if pivRow != k {
				piv[k], piv[pivRow] = piv[pivRow], piv[k]
				r1 := lu[k*n : (k+1)*n]
				r2 := lu[pivRow*n : (pivRow+1)*n]
				_ = r1[n-1]
				_ = r2[n-1]
				for j := 0; j < n; j++ {
					r1[j], r2[j] = r2[j], r1[j]
				}
			}

			invD := 1.0 / lu[k*n+k]
			invDiag[k] = invD
			rowK := lu[k*n : k*n+kEnd]
			for i := k + 1; i < n; i++ {
				rowI := lu[i*n : i*n+kEnd]
				f := rowI[k] * invD
				rowI[k] = f
				for j := k + 1; j < kEnd; j++ {
					rowI[j] -= f * rowK[j]
				}
			}
		}

		if kEnd >= n {
			break
		}

		// 2. Solve L11 * U12 = A12 for the upper trailing strip [kb:kEnd, kEnd:n]
		for i := kb + 1; i < kEnd; i++ {
			rowI := lu[i*n : (i+1)*n]
			_ = rowI[n-1]
			for kk := kb; kk < i; kk++ {
				f := rowI[kk]
				if f == 0 {
					continue
				}
				rowK := lu[kk*n : (kk+1)*n]
				_ = rowK[n-1]
				j := kEnd
				for ; j+3 < n; j += 4 {
					rowI[j] -= f * rowK[j]
					rowI[j+1] -= f * rowK[j+1]
					rowI[j+2] -= f * rowK[j+2]
					rowI[j+3] -= f * rowK[j+3]
				}
				for ; j < n; j++ {
					rowI[j] -= f * rowK[j]
				}
			}
		}

		// 3. Trailing submatrix GEMM update: A22 -= L21 * U12
		// Parallelize across row strips when trailing work is large enough.
		remRows := n - kEnd
		remCols := n - kEnd
		updateRows := func(iStart, iEnd int) {
			i := iStart
			// Process 4 rows of A22 simultaneously to reuse U12 loads 4x in registers.
			for ; i+3 < iEnd; i += 4 {
				r0 := lu[i*n : (i+1)*n]
				r1 := lu[(i+1)*n : (i+2)*n]
				r2 := lu[(i+2)*n : (i+3)*n]
				r3 := lu[(i+3)*n : (i+4)*n]
				_ = r0[n-1]
				_ = r1[n-1]
				_ = r2[n-1]
				_ = r3[n-1]
				for kk := kb; kk < kEnd; kk++ {
					f0 := r0[kk]
					f1 := r1[kk]
					f2 := r2[kk]
					f3 := r3[kk]
					rowK := lu[kk*n : (kk+1)*n]
					_ = rowK[n-1]
					j := kEnd
					for ; j+3 < n; j += 4 {
						u0 := rowK[j]
						u1 := rowK[j+1]
						u2 := rowK[j+2]
						u3 := rowK[j+3]
						r0[j] -= f0 * u0
						r0[j+1] -= f0 * u1
						r0[j+2] -= f0 * u2
						r0[j+3] -= f0 * u3
						r1[j] -= f1 * u0
						r1[j+1] -= f1 * u1
						r1[j+2] -= f1 * u2
						r1[j+3] -= f1 * u3
						r2[j] -= f2 * u0
						r2[j+1] -= f2 * u1
						r2[j+2] -= f2 * u2
						r2[j+3] -= f2 * u3
						r3[j] -= f3 * u0
						r3[j+1] -= f3 * u1
						r3[j+2] -= f3 * u2
						r3[j+3] -= f3 * u3
					}
					for ; j < n; j++ {
						u := rowK[j]
						r0[j] -= f0 * u
						r1[j] -= f1 * u
						r2[j] -= f2 * u
						r3[j] -= f3 * u
					}
				}
			}
			for ; i < iEnd; i++ {
				rowI := lu[i*n : (i+1)*n]
				_ = rowI[n-1]
				for kk := kb; kk < kEnd; kk++ {
					f := rowI[kk]
					rowK := lu[kk*n : (kk+1)*n]
					_ = rowK[n-1]
					j := kEnd
					for ; j+3 < n; j += 4 {
						rowI[j] -= f * rowK[j]
						rowI[j+1] -= f * rowK[j+1]
						rowI[j+2] -= f * rowK[j+2]
						rowI[j+3] -= f * rowK[j+3]
					}
					for ; j < n; j++ {
						rowI[j] -= f * rowK[j]
					}
				}
			}
		}

		if workers > 1 && remRows >= 64 && remRows*remCols >= 16384 {
			ParallelFor(context.Background(), kEnd, n, workers, updateRows)
		} else {
			updateRows(kEnd, n)
		}
	}

	cond := 1.0
	if minDiag > 0 {
		cond = maxDiag / minDiag
	}
	return &DenseLU{N: n, Data: lu, Piv: piv, invDiag: invDiag, CondEst: cond}, nil
}

// Solve solves A*x = b using the precomputed LU factorization. Safe for concurrent
// calls with distinct b/x slices.
func (f *DenseLU) Solve(b []float64) ([]float64, error) {
	if len(b) != f.N {
		return nil, ErrDimMismatch
	}
	x := make([]float64, f.N)
	f.SolveInto(b, x)
	return x, nil
}

// SolveInto solves A*x = b writing into preallocated dst (len == N) with 0 allocs.
func (f *DenseLU) SolveInto(b, dst []float64) {
	n := f.N
	if n == 0 {
		return
	}
	lu := f.Data
	piv := f.Piv
	_ = dst[n-1]
	_ = piv[n-1]
	for i := 0; i < n; i++ {
		dst[i] = b[piv[i]]
	}
	// Forward substitution L*y = P*b
	for i := 0; i < n; i++ {
		row := lu[i*n : i*n+i]
		var s0, s1, s2, s3 float64
		j := 0
		for ; j+3 < i; j += 4 {
			s0 += row[j] * dst[j]
			s1 += row[j+1] * dst[j+1]
			s2 += row[j+2] * dst[j+2]
			s3 += row[j+3] * dst[j+3]
		}
		sum := dst[i] - ((s0 + s1) + (s2 + s3))
		for ; j < i; j++ {
			sum -= row[j] * dst[j]
		}
		dst[i] = sum
	}
	// Back substitution U*x = y
	invD := f.invDiag
	for i := n - 1; i >= 0; i-- {
		row := lu[i*n : (i+1)*n]
		var s0, s1, s2, s3 float64
		j := i + 1
		for ; j+3 < n; j += 4 {
			s0 += row[j] * dst[j]
			s1 += row[j+1] * dst[j+1]
			s2 += row[j+2] * dst[j+2]
			s3 += row[j+3] * dst[j+3]
		}
		sum := dst[i] - ((s0 + s1) + (s2 + s3))
		for ; j < n; j++ {
			sum -= row[j] * dst[j]
		}
		if len(invD) == n {
			dst[i] = sum * invD[i]
		} else {
			dst[i] = sum / row[i]
		}
	}
}

// GMRESResult reports convergence diagnostics for GMRES(m).
type GMRESResult struct {
	X          []float64
	Converged  bool
	Iterations int
	Residual   float64
}

// MatVecFunc computes y = A*x into preallocated y (len N).
type MatVecFunc func(x, y []float64)

// GMRES solves A*x = b via right-preconditioned restarted GMRES(restart).
// diagInv is optional (pass nil for unpreconditioned; otherwise 1/diag(A)).
func GMRES(ctx context.Context, n int, matvec MatVecFunc, b []float64, diagInv []float64, restart, maxIter int, tol float64) (GMRESResult, error) {
	if len(b) != n || n <= 0 || matvec == nil {
		return GMRESResult{}, ErrDimMismatch
	}
	if diagInv != nil && len(diagInv) < n {
		return GMRESResult{}, ErrDimMismatch
	}
	for _, v := range b {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return GMRESResult{}, ErrSingularMatrix
		}
	}
	if diagInv != nil {
		for _, v := range diagInv[:n] {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return GMRESResult{}, ErrSingularMatrix
			}
		}
	}
	if restart <= 0 || restart > n {
		restart = min(40, n)
	}
	if maxIter <= 0 {
		maxIter = 200
	}
	if tol <= 0 {
		tol = 1e-8
	}

	x := make([]float64, n)
	r := make([]float64, n)
	ax := make([]float64, n)
	w := make([]float64, n)
	z := make([]float64, n)

	bNorm := vecNorm(b)
	if bNorm == 0 {
		return GMRESResult{X: x, Converged: true, Iterations: 0, Residual: 0}, nil
	}

	// Arnoldi basis V (restart+1 vectors of length n)
	V := make([][]float64, restart+1)
	for i := range V {
		V[i] = make([]float64, n)
	}
	// Upper Hessenberg H ((restart+1) x restart)
	H := make([][]float64, restart+1)
	for i := range H {
		H[i] = make([]float64, restart)
	}
	cs := make([]float64, restart)
	sn := make([]float64, restart)
	g := make([]float64, restart+1)

	totalIter := 0
	var relRes float64

	for totalIter < maxIter {
		if ctx != nil && ctx.Err() != nil {
			return GMRESResult{X: x, Converged: false, Iterations: totalIter, Residual: relRes}, ctx.Err()
		}
		matvec(x, ax)
		for i := 0; i < n; i++ {
			r[i] = b[i] - ax[i]
		}
		beta := vecNorm(r)
		relRes = beta / bNorm
		if relRes <= tol {
			return GMRESResult{X: x, Converged: true, Iterations: totalIter, Residual: relRes}, nil
		}

		invBeta := 1.0 / beta
		for i := 0; i < n; i++ {
			V[0][i] = r[i] * invBeta
		}
		for i := range g {
			g[i] = 0
		}
		g[0] = beta

		kEnd := 0
		for j := 0; j < restart && totalIter < maxIter; j++ {
			totalIter++
			kEnd = j + 1

			// Right preconditioning: z = M^{-1} * V[j]
			if diagInv != nil {
				for i := 0; i < n; i++ {
					z[i] = diagInv[i] * V[j][i]
				}
				matvec(z, w)
			} else {
				matvec(V[j], w)
			}

			// Modified Gram-Schmidt
			for i := 0; i <= j; i++ {
				hij := vecDot(w, V[i])
				H[i][j] = hij
				for idx := 0; idx < n; idx++ {
					w[idx] -= hij * V[i][idx]
				}
			}
			hNext := vecNorm(w)
			H[j+1][j] = hNext
			if hNext > 1e-15 {
				invH := 1.0 / hNext
				for idx := 0; idx < n; idx++ {
					V[j+1][idx] = w[idx] * invH
				}
			}

			// Apply previous Givens rotations to column j
			for i := 0; i < j; i++ {
				tmp := cs[i]*H[i][j] + sn[i]*H[i+1][j]
				H[i+1][j] = -sn[i]*H[i][j] + cs[i]*H[i+1][j]
				H[i][j] = tmp
			}
			// Compute new Givens rotation
			denom := math.Hypot(H[j][j], H[j+1][j])
			if denom == 0 {
				cs[j], sn[j] = 1, 0
			} else {
				cs[j] = H[j][j] / denom
				sn[j] = H[j+1][j] / denom
			}
			H[j][j] = cs[j]*H[j][j] + sn[j]*H[j+1][j]
			H[j+1][j] = 0
			g[j+1] = -sn[j] * g[j]
			g[j] = cs[j] * g[j]

			relRes = math.Abs(g[j+1]) / bNorm
			if relRes <= tol {
				break
			}
		}

		// Back-substitute H[0:kEnd, 0:kEnd] * y = g[0:kEnd]
		y := make([]float64, kEnd)
		for i := kEnd - 1; i >= 0; i-- {
			sum := g[i]
			for j := i + 1; j < kEnd; j++ {
				sum -= H[i][j] * y[j]
			}
			if math.Abs(H[i][i]) > 1e-15 {
				y[i] = sum / H[i][i]
			}
		}
		// Update x += M^{-1} * V * y
		for i := 0; i < n; i++ {
			var acc float64
			for j := 0; j < kEnd; j++ {
				acc += V[j][i] * y[j]
			}
			if diagInv != nil {
				x[i] += diagInv[i] * acc
			} else {
				x[i] += acc
			}
		}
		if relRes <= tol {
			return GMRESResult{X: x, Converged: true, Iterations: totalIter, Residual: relRes}, nil
		}
	}
	return GMRESResult{X: x, Converged: false, Iterations: totalIter, Residual: relRes}, ErrNotConverged
}

// ParallelFor partitions [start, end) into deterministic contiguous chunks
// executed across at most maxWorkers goroutines.
func ParallelFor(ctx context.Context, start, end, maxWorkers int, fn func(chunkStart, chunkEnd int)) {
	total := end - start
	if total <= 0 {
		return
	}
	if maxWorkers <= 0 {
		maxWorkers = runtime.GOMAXPROCS(0)
	}
	if maxWorkers == 1 || total <= 1 {
		fn(start, end)
		return
	}
	if maxWorkers > total {
		maxWorkers = total
	}
	var wg sync.WaitGroup
	wg.Add(maxWorkers)
	for w := 0; w < maxWorkers; w++ {
		cStart := start + (total*w)/maxWorkers
		cEnd := start + (total*(w+1))/maxWorkers
		go func(s, e int) {
			defer wg.Done()
			if ctx != nil && ctx.Err() != nil {
				return
			}
			fn(s, e)
		}(cStart, cEnd)
	}
	wg.Wait()
}

func vecDot(a, b []float64) float64 {
	var s float64
	for i := range a {
		s += a[i] * b[i]
	}
	return s
}

func vecNorm(a []float64) float64 {
	return math.Sqrt(vecDot(a, a))
}
