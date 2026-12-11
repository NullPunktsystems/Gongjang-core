package math3d

import (
	"errors"
	"math"
)

var (
	ErrDimensionMismatch = errors.New("math3d: matrix dimension mismatch")
	ErrNotPositiveDef    = errors.New("math3d: matrix is not symmetric positive definite")
	ErrDidNotConverge    = errors.New("math3d: iterative solver did not converge")
)

// DenseMat is a row-major dense matrix stored in a flat slice: Data[r*Cols + c].
type DenseMat struct {
	Rows, Cols int
	Data       []float64
}

func NewDenseMat(rows, cols int) *DenseMat {
	return &DenseMat{Rows: rows, Cols: cols, Data: make([]float64, rows*cols)}
}

func DenseMatFromSlice(rows, cols int, data []float64) (*DenseMat, error) {
	if len(data) != rows*cols {
		return nil, ErrDimensionMismatch
	}
	cp := make([]float64, len(data))
	copy(cp, data)
	return &DenseMat{Rows: rows, Cols: cols, Data: cp}, nil
}

func (m *DenseMat) At(r, c int) float64     { return m.Data[r*m.Cols+c] }
func (m *DenseMat) Set(r, c int, v float64) { m.Data[r*m.Cols+c] = v }

func (m *DenseMat) Clone() *DenseMat {
	cp := make([]float64, len(m.Data))
	copy(cp, m.Data)
	return &DenseMat{Rows: m.Rows, Cols: m.Cols, Data: cp}
}

func (m *DenseMat) MulVec(x []float64) ([]float64, error) {
	if len(x) != m.Cols {
		return nil, ErrDimensionMismatch
	}
	y := make([]float64, m.Rows)
	for i := 0; i < m.Rows; i++ {
		row := m.Data[i*m.Cols : (i+1)*m.Cols]
		var sum float64
		for j := 0; j < m.Cols; j++ {
			sum += row[j] * x[j]
		}
		y[i] = sum
	}
	return y, nil
}

// LUFactorization stores an in-place Doolittle LU decomposition with partial pivoting (P*A = L*U).
type LUFactorization struct {
	N    int
	LU   []float64
	Piv  []int
	Sign int
}

// FactorLU computes P*A = L*U with partial pivoting.
func FactorLU(a *DenseMat) (*LUFactorization, error) {
	if a.Rows != a.Cols || a.Rows == 0 {
		return nil, ErrDimensionMismatch
	}
	n := a.Rows
	lu := make([]float64, n*n)
	copy(lu, a.Data)
	piv := make([]int, n)
	for i := range piv {
		piv[i] = i
	}
	sign := 1

	for k := 0; k < n; k++ {
		// Find pivot row.
		pivRow := k
		maxVal := math.Abs(lu[k*n+k])
		for i := k + 1; i < n; i++ {
			if v := math.Abs(lu[i*n+k]); v > maxVal {
				maxVal = v
				pivRow = i
			}
		}
		if maxVal < 1e-15 {
			return nil, ErrSingularMatrix
		}
		if pivRow != k {
			for j := 0; j < n; j++ {
				lu[k*n+j], lu[pivRow*n+j] = lu[pivRow*n+j], lu[k*n+j]
			}
			piv[k], piv[pivRow] = piv[pivRow], piv[k]
			sign = -sign
		}
		invDiag := 1.0 / lu[k*n+k]
		for i := k + 1; i < n; i++ {
			factor := lu[i*n+k] * invDiag
			lu[i*n+k] = factor
			rowI := lu[i*n:]
			rowK := lu[k*n:]
			for j := k + 1; j < n; j++ {
				rowI[j] -= factor * rowK[j]
			}
		}
	}
	return &LUFactorization{N: n, LU: lu, Piv: piv, Sign: sign}, nil
}

// Solve solves A*x = b using the precomputed LU factorization.
func (f *LUFactorization) Solve(b []float64) ([]float64, error) {
	if len(b) != f.N {
		return nil, ErrDimensionMismatch
	}
	n := f.N
	x := make([]float64, n)
	for i := 0; i < n; i++ {
		x[i] = b[f.Piv[i]]
	}
	// Forward substitution L*y = P*b
	for i := 1; i < n; i++ {
		row := f.LU[i*n:]
		sum := x[i]
		for j := 0; j < i; j++ {
			sum -= row[j] * x[j]
		}
		x[i] = sum
	}
	// Back substitution U*x = y
	for i := n - 1; i >= 0; i-- {
		row := f.LU[i*n:]
		sum := x[i]
		for j := i + 1; j < n; j++ {
			sum -= row[j] * x[j]
		}
		x[i] = sum / row[i]
	}
	return x, nil
}

// SolveLU solves A*x = b in one step.
func SolveLU(a *DenseMat, b []float64) ([]float64, error) {
	fac, err := FactorLU(a)
	if err != nil {
		return nil, err
	}
	return fac.Solve(b)
}

// Cholesky computes lower-triangular L such that A = L*L^T for symmetric positive-definite A.
func Cholesky(a *DenseMat) (*DenseMat, error) {
	if a.Rows != a.Cols || a.Rows == 0 {
		return nil, ErrDimensionMismatch
	}
	n := a.Rows
	l := NewDenseMat(n, n)
	for i := 0; i < n; i++ {
		for j := 0; j <= i; j++ {
			var sum float64
			for k := 0; k < j; k++ {
				sum += l.At(i, k) * l.At(j, k)
			}
			if i == j {
				diag := a.At(i, i) - sum
				if diag <= 1e-15 {
					return nil, ErrNotPositiveDef
				}
				l.Set(i, j, math.Sqrt(diag))
			} else {
				l.Set(i, j, (a.At(i, j)-sum)/l.At(j, j))
			}
		}
	}
	return l, nil
}

// SolveCholesky solves A*x = b given lower-triangular Cholesky factor L (A = L*L^T).
func SolveCholesky(l *DenseMat, b []float64) ([]float64, error) {
	if l.Rows != l.Cols || len(b) != l.Rows {
		return nil, ErrDimensionMismatch
	}
	n := l.Rows
	y := make([]float64, n)
	for i := 0; i < n; i++ {
		sum := b[i]
		for j := 0; j < i; j++ {
			sum -= l.At(i, j) * y[j]
		}
		y[i] = sum / l.At(i, i)
	}
	x := make([]float64, n)
	for i := n - 1; i >= 0; i-- {
		sum := y[i]
		for j := i + 1; j < n; j++ {
			sum -= l.At(j, i) * x[j]
		}
		x[i] = sum / l.At(i, i)
	}
	return x, nil
}

// QRHouseholder computes A = Q*R for m >= n using Householder reflections.
func QRHouseholder(a *DenseMat) (q, r *DenseMat, err error) {
	m, n := a.Rows, a.Cols
	if m < n || m == 0 || n == 0 {
		return nil, nil, ErrDimensionMismatch
	}
	r = a.Clone()
	q = NewDenseMat(m, m)
	for i := 0; i < m; i++ {
		q.Set(i, i, 1.0)
	}
	v := make([]float64, m)

	for k := 0; k < n; k++ {
		var normSq float64
		for i := k; i < m; i++ {
			val := r.At(i, k)
			normSq += val * val
		}
		norm := math.Sqrt(normSq)
		if norm == 0 {
			continue
		}
		sign := 1.0
		if r.At(k, k) < 0 {
			sign = -1.0
		}
		u1 := r.At(k, k) + sign*norm
		v[k] = 1.0
		vNormSq := 1.0
		for i := k + 1; i < m; i++ {
			vi := r.At(i, k) / u1
			v[i] = vi
			vNormSq += vi * vi
		}
		beta := 2.0 / vNormSq

		// Apply H = I - beta*v*v^T to R from the left.
		for j := k; j < n; j++ {
			var dot float64
			for i := k; i < m; i++ {
				dot += v[i] * r.At(i, j)
			}
			scale := beta * dot
			for i := k; i < m; i++ {
				r.Set(i, j, r.At(i, j)-scale*v[i])
			}
		}
		// Accumulate Q = Q * H from the right.
		for i := 0; i < m; i++ {
			var dot float64
			for j := k; j < m; j++ {
				dot += q.At(i, j) * v[j]
			}
			scale := beta * dot
			for j := k; j < m; j++ {
				q.Set(i, j, q.At(i, j)-scale*v[j])
			}
		}
	}
	return q, r, nil
}

// EigenvaluesReal computes all real and complex-conjugate eigenvalues of a real
// square matrix A using upper-Hessenberg reduction followed by Francis double-shift
// QR iteration (suitable for 6-DOF state-space A matrices up to ~100x100).
func EigenvaluesReal(a *DenseMat) ([]complex128, error) {
	if a.Rows != a.Cols || a.Rows == 0 {
		return nil, ErrDimensionMismatch
	}
	n := a.Rows
	if n == 1 {
		return []complex128{complex(a.At(0, 0), 0)}, nil
	}

	// Copy into working matrix H and reduce to upper Hessenberg via Householder.
	h := a.Clone()
	for k := 0; k < n-2; k++ {
		var scale float64
		for i := k + 1; i < n; i++ {
			scale += math.Abs(h.At(i, k))
		}
		if scale == 0 {
			continue
		}
		var normSq float64
		v := make([]float64, n)
		for i := k + 1; i < n; i++ {
			vi := h.At(i, k) / scale
			v[i] = vi
			normSq += vi * vi
		}
		g := math.Sqrt(normSq)
		if v[k+1] >= 0 {
			g = -g
		}
		hNorm := normSq - v[k+1]*g
		v[k+1] -= g
		if hNorm == 0 {
			continue
		}
		// Left multiply H <- (I - v*v^T/hNorm) * H
		for j := k; j < n; j++ {
			var dot float64
			for i := k + 1; i < n; i++ {
				dot += v[i] * h.At(i, j)
			}
			f := dot / hNorm
			for i := k + 1; i < n; i++ {
				h.Set(i, j, h.At(i, j)-f*v[i])
			}
		}
		// Right multiply H <- H * (I - v*v^T/hNorm)
		for i := 0; i < n; i++ {
			var dot float64
			for j := k + 1; j < n; j++ {
				dot += h.At(i, j) * v[j]
			}
			f := dot / hNorm
			for j := k + 1; j < n; j++ {
				h.Set(i, j, h.At(i, j)-f*v[j])
			}
		}
	}

	// Implicit double-shift QR algorithm on upper Hessenberg H.
	eigs := make([]complex128, 0, n)
	const eps = 1e-13
	nn := n - 1
	maxIter := 60 * n
	iter := 0

	for nn >= 0 {
		// Look for single small subdiagonal element.
		l := nn
		for l > 0 {
			s := math.Abs(h.At(l-1, l-1)) + math.Abs(h.At(l, l))
			if s == 0 {
				s = 1.0
			}
			if math.Abs(h.At(l, l-1)) <= eps*s {
				h.Set(l, l-1, 0)
				break
			}
			l--
		}
		if l == nn {
			// 1x1 block: real eigenvalue.
			eigs = append(eigs, complex(h.At(nn, nn), 0))
			nn--
			continue
		}
		if l == nn-1 {
			// 2x2 block: real or complex conjugate pair.
			a11, a12 := h.At(nn-1, nn-1), h.At(nn-1, nn)
			a21, a22 := h.At(nn, nn-1), h.At(nn, nn)
			tr := 0.5 * (a11 + a22)
			det := (a11-tr)*(a22-tr) - a12*a21
			if det <= 0 {
				r := math.Sqrt(-det)
				eigs = append(eigs, complex(tr+r, 0), complex(tr-r, 0))
			} else {
				im := math.Sqrt(det)
				eigs = append(eigs, complex(tr, im), complex(tr, -im))
			}
			nn -= 2
			continue
		}

		iter++
		if iter > maxIter {
			return nil, ErrDidNotConverge
		}

		// Francis double shift from trailing 2x2 block (with exceptional shift every 10 iters).
		var s, t float64
		if iter%10 == 0 {
			w := math.Abs(h.At(nn, nn-1)) + math.Abs(h.At(nn-1, nn-2))
			s = 1.5 * w
			t = 0.5625 * w * w
		} else {
			s = h.At(nn-1, nn-1) + h.At(nn, nn)
			t = h.At(nn-1, nn-1)*h.At(nn, nn) - h.At(nn-1, nn)*h.At(nn, nn-1)
		}

		// First column of (H - lambda1 I)(H - lambda2 I) on active block [l..nn].
		x := h.At(l, l)*h.At(l, l) + h.At(l, l+1)*h.At(l+1, l) - s*h.At(l, l) + t
		y := h.At(l+1, l) * (h.At(l, l) + h.At(l+1, l+1) - s)
		z := h.At(l+1, l) * h.At(l+2, l+1)

		for k := l; k <= nn-1; k++ {
			notLast := k < nn-1
			var p, q, r float64
			if k == l {
				p, q, r = x, y, z
			} else {
				p = h.At(k, k-1)
				q = h.At(k+1, k-1)
				if notLast {
					r = h.At(k+2, k-1)
				}
			}
			scale := math.Abs(p) + math.Abs(q) + math.Abs(r)
			if scale == 0 {
				continue
			}
			p /= scale
			q /= scale
			r /= scale
			norm := math.Sqrt(p*p + q*q + r*r)
			if p < 0 {
				norm = -norm
			}
			if k != l {
				h.Set(k, k-1, -norm*scale)
				h.Set(k+1, k-1, 0)
				if notLast {
					h.Set(k+2, k-1, 0)
				}
			}
			p += norm
			u1 := p / norm
			u2 := q / norm
			u3 := r / norm
			q /= p
			r /= p

			// Row modification
			for j := k; j <= nn; j++ {
				val := h.At(k, j) + q*h.At(k+1, j)
				if notLast {
					val += r * h.At(k+2, j)
					h.Set(k+2, j, h.At(k+2, j)-val*u3)
				}
				h.Set(k+1, j, h.At(k+1, j)-val*u2)
				h.Set(k, j, h.At(k, j)-val*u1)
			}
			// Column modification
			endRow := k + 3
			if endRow > nn {
				endRow = nn
			}
			for i := l; i <= endRow; i++ {
				val := u1*h.At(i, k) + u2*h.At(i, k+1)
				if notLast {
					val += u3 * h.At(i, k+2)
					h.Set(i, k+2, h.At(i, k+2)-val*r)
				}
				h.Set(i, k+1, h.At(i, k+1)-val*q)
				h.Set(i, k, h.At(i, k)-val)
			}
		}
	}
	return eigs, nil
}
