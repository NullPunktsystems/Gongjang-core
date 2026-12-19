package math3d

import (
	"errors"
	"math"
	"sort"
)

var ErrInvalidGrid = errors.New("math3d: invalid interpolation grid")

// PCHIP1D implements Fritsch–Carlson monotone piecewise cubic Hermite interpolation.
// It preserves monotonicity without overshoot, ideal for aerodynamic polars CL(alpha).
type PCHIP1D struct {
	X []float64
	Y []float64
	D []float64 // Nodal derivatives dy/dx
}

func isFiniteScalar(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// NewPCHIP1D constructs a monotone cubic interpolator over strictly increasing x.
func NewPCHIP1D(x, y []float64) (*PCHIP1D, error) {
	n := len(x)
	if n < 2 || len(y) != n {
		return nil, ErrInvalidGrid
	}
	if !isFiniteScalar(x[0]) || !isFiniteScalar(y[0]) {
		return nil, ErrInvalidGrid
	}
	for i := 1; i < n; i++ {
		if !isFiniteScalar(x[i]) || !isFiniteScalar(y[i]) || !(x[i] > x[i-1]) {
			return nil, ErrInvalidGrid
		}
	}
	xc := make([]float64, n)
	yc := make([]float64, n)
	copy(xc, x)
	copy(yc, y)

	d := make([]float64, n)
	if n == 2 {
		slope := (yc[1] - yc[0]) / (xc[1] - xc[0])
		d[0], d[1] = slope, slope
		return &PCHIP1D{X: xc, Y: yc, D: d}, nil
	}

	h := make([]float64, n-1)
	delta := make([]float64, n-1)
	for i := 0; i < n-1; i++ {
		h[i] = xc[i+1] - xc[i]
		delta[i] = (yc[i+1] - yc[i]) / h[i]
	}

	// Interior points: weighted harmonic mean when adjacent slopes share sign.
	for i := 1; i < n-1; i++ {
		if delta[i-1]*delta[i] > 0 {
			w1 := 2*h[i] + h[i-1]
			w2 := h[i] + 2*h[i-1]
			d[i] = (w1 + w2) / (w1/delta[i-1] + w2/delta[i])
		}
	}

	// Endpoints: non-centered three-point shape-preserving formula.
	d[0] = pchipEndpoint(h[0], h[1], delta[0], delta[1])
	d[n-1] = pchipEndpoint(h[n-2], h[n-3], delta[n-2], delta[n-3])

	return &PCHIP1D{X: xc, Y: yc, D: d}, nil
}

//syubil:requires finite(h1) && finite(h2) && finite(del1) && finite(del2) && h1 >= 1e-12 && h1 <= 1e12 && h2 >= 1e-12 && h2 <= 1e12 && del1 >= -1e12 && del1 <= 1e12 && del2 >= -1e12 && del2 <= 1e12
//syubil:ensures finite(result)
//syubil:no_div_zero
//syubil:no_nan
func pchipEndpoint(h1, h2, del1, del2 float64) float64 {
	d := ((2*h1+h2)*del1 - h1*del2) / (h1 + h2)
	if d*del1 <= 0 {
		return 0
	}
	if del1*del2 <= 0 && math.Abs(d) > 3*math.Abs(del1) {
		return 3 * del1
	}
	return d
}

// Eval evaluates the PCHIP spline at xq (clamped to boundary values if outside range).
func (p *PCHIP1D) Eval(xq float64) float64 {
	n := len(p.X)
	if xq <= p.X[0] {
		return p.Y[0]
	}
	if xq >= p.X[n-1] {
		return p.Y[n-1]
	}
	i := sort.SearchFloat64s(p.X, xq) - 1
	if i < 0 {
		i = 0
	}
	if i >= n-1 {
		i = n - 2
	}
	h := p.X[i+1] - p.X[i]
	t := (xq - p.X[i]) / h
	t2 := t * t
	t3 := t2 * t
	h00 := 2*t3 - 3*t2 + 1
	h10 := t3 - 2*t2 + t
	h01 := -2*t3 + 3*t2
	h11 := t3 - t2
	return h00*p.Y[i] + h10*h*p.D[i] + h01*p.Y[i+1] + h11*h*p.D[i+1]
}

// MultilinearND performs zero-allocation-friendly N-dimensional multilinear interpolation
// over a rectilinear tensor stored in row-major order (last axis varies fastest).
type MultilinearND struct {
	Axes    [][]float64
	Strides []int
	Values  []float64
}

func NewMultilinearND(axes [][]float64, values []float64) (*MultilinearND, error) {
	dims := len(axes)
	if dims == 0 || dims > 12 {
		return nil, ErrInvalidGrid
	}
	total := 1
	strides := make([]int, dims)
	axesCopy := make([][]float64, dims)
	for d := dims - 1; d >= 0; d-- {
		n := len(axes[d])
		if n < 1 || !isFiniteScalar(axes[d][0]) {
			return nil, ErrInvalidGrid
		}
		for i := 1; i < n; i++ {
			if !isFiniteScalar(axes[d][i]) || !(axes[d][i] > axes[d][i-1]) {
				return nil, ErrInvalidGrid
			}
		}
		strides[d] = total
		total *= n
		axesCopy[d] = make([]float64, n)
		copy(axesCopy[d], axes[d])
	}
	if len(values) != total {
		return nil, ErrInvalidGrid
	}
	for _, v := range values {
		if !isFiniteScalar(v) {
			return nil, ErrInvalidGrid
		}
	}
	valsCopy := make([]float64, total)
	copy(valsCopy, values)
	return &MultilinearND{Axes: axesCopy, Strides: strides, Values: valsCopy}, nil
}

// Eval evaluates the N-D tensor at query point q (clamping out-of-bounds axes to boundary).
// Returns (value, clamped).
func (m *MultilinearND) Eval(q []float64) (float64, bool) {
	dims := len(m.Axes)
	var idx0 [12]int
	var idx1 [12]int
	var frac [12]float64
	clamped := false

	for d := 0; d < dims; d++ {
		ax := m.Axes[d]
		n := len(ax)
		if d >= len(q) || math.IsNaN(q[d]) {
			clamped = true
			idx0[d], idx1[d], frac[d] = 0, 0, 0
			continue
		}
		x := q[d]
		if n == 1 {
			idx0[d], idx1[d], frac[d] = 0, 0, 0
			continue
		}
		if x <= ax[0] {
			if x < ax[0] {
				clamped = true
			}
			idx0[d], idx1[d], frac[d] = 0, 0, 0
			continue
		}
		if x >= ax[n-1] {
			if x > ax[n-1] {
				clamped = true
			}
			idx0[d], idx1[d], frac[d] = n-1, n-1, 0
			continue
		}
		lo := 0
		hi := n - 1
		for hi-lo > 1 {
			mid := (lo + hi) >> 1
			if ax[mid] <= x {
				lo = mid
			} else {
				hi = mid
			}
		}
		idx0[d] = lo
		idx1[d] = hi
		frac[d] = (x - ax[lo]) / (ax[hi] - ax[lo])
	}

	corners := 1 << dims
	var sum float64
	for mask := 0; mask < corners; mask++ {
		w := 1.0
		offset := 0
		for d := 0; d < dims; d++ {
			if (mask>>d)&1 == 0 {
				w *= 1.0 - frac[d]
				offset += idx0[d] * m.Strides[d]
			} else {
				w *= frac[d]
				offset += idx1[d] * m.Strides[d]
			}
		}
		if w != 0 {
			sum += w * m.Values[offset]
		}
	}
	return sum, clamped
}
