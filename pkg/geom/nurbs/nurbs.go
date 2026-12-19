// Package nurbs implements pure-Go rational B-spline (NURBS) curves, surfaces,
// analytical derivatives, skinned lofting, and exact trimmed B-Rep / PMI solids
// consumed by both the aerodynamic meshers and pkg/blueprint.
package nurbs

import (
	"errors"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// FindSpan returns the knot span index i such that U[i] <= u < U[i+1]
// (Piegl & Tiller Algorithm A2.1), with n = numCtrlPts - 1 and degree p.
func FindSpan(n, p int, u float64, knots []float64) int {
	if len(knots) == 0 || n < 0 {
		return 0
	}
	if p < 0 {
		p = 0
	}
	if n+1 >= len(knots) {
		n = len(knots) - 2
		if n < 0 {
			return 0
		}
	}
	if p > n {
		p = n
	}
	if u >= knots[n+1] {
		return n
	}
	if u <= knots[p] {
		return p
	}
	low, high := p, n+1
	mid := (low + high) >> 1
	for low+1 < high && (u < knots[mid] || u >= knots[mid+1]) {
		if u < knots[mid] {
			high = mid
		} else {
			low = mid
		}
		mid = (low + high) >> 1
	}
	return mid
}

// BasisFuns computes the p+1 non-vanishing B-spline basis functions N_{i-p,p}(u) .. N_{i,p}(u)
// (Piegl & Tiller Algorithm A2.2).
func BasisFuns(span int, u float64, p int, knots []float64) []float64 {
	if p < 0 || len(knots) == 0 || span < p || span+p >= len(knots) || math.IsNaN(u) || math.IsInf(u, 0) {
		return nil
	}
	N := make([]float64, p+1)
	basisFunsInto(N, span, u, p, knots)
	return N
}

func basisFunsInto(N []float64, span int, u float64, p int, knots []float64) {
	if p < 0 || len(N) <= p || len(knots) == 0 || span < p || span+p >= len(knots) || math.IsNaN(u) || math.IsInf(u, 0) {
		return
	}
	var leftStack, rightStack [16]float64
	var left, right []float64
	if p < len(leftStack) {
		left = leftStack[:p+1]
		right = rightStack[:p+1]
	} else {
		left = make([]float64, p+1)
		right = make([]float64, p+1)
	}
	N[0] = 1.0
	for j := 1; j <= p; j++ {
		left[j] = u - knots[span+1-j]
		right[j] = knots[span+j] - u
		saved := 0.0
		for r := 0; r < j; r++ {
			denom := right[r+1] + left[j-r]
			var temp float64
			if denom != 0 {
				temp = N[r] / denom
			}
			N[r] = saved + right[r+1]*temp
			saved = left[j-r] * temp
		}
		N[j] = saved
	}
}

func safeDiv(num, den float64) float64 {
	if den == 0 {
		return 0
	}
	return num / den
}

// DersBasisFuns computes non-vanishing basis functions and their derivatives up to order nDers
// (Piegl & Tiller Algorithm A2.3). Returns ders[k][j] = k-th derivative of N_{span-p+j,p}(u).
func DersBasisFuns(span int, u float64, p, nDers int, knots []float64) [][]float64 {
	if p < 0 || nDers < 0 || len(knots) == 0 || span < p || span+p >= len(knots) || math.IsNaN(u) || math.IsInf(u, 0) {
		return nil
	}
	if nDers > p {
		nDers = p
	}
	stride := p + 1
	flat := make([]float64, (nDers+1)*stride)
	ders := make([][]float64, nDers+1)
	for i := range ders {
		ders[i] = flat[i*stride : (i+1)*stride]
	}
	dersBasisFunsFlat(flat, span, u, p, nDers, knots)
	return ders
}

// dersBasisFunsFlat writes (nDers+1)x(p+1) basis derivatives into flat in row-major order
// with zero heap allocations for degrees p <= 8.
func dersBasisFunsFlat(flat []float64, span int, u float64, p, nDers int, knots []float64) {
	if p < 0 || nDers < 0 || len(knots) == 0 || span < p || span+p >= len(knots) || math.IsNaN(u) || math.IsInf(u, 0) {
		return
	}
	if nDers > p {
		nDers = p
	}
	stride := p + 1
	if len(flat) < (nDers+1)*stride {
		return
	}

	var nduStack [9 * 9]float64
	var leftStack, rightStack [9]float64
	var aStack [2 * 9]float64

	var ndu, left, right, a0, a1 []float64
	if stride <= 9 {
		ndu = nduStack[:stride*stride]
		left = leftStack[:stride]
		right = rightStack[:stride]
		a0 = aStack[:stride]
		a1 = aStack[stride : 2*stride]
	} else {
		ndu = make([]float64, stride*stride)
		left = make([]float64, stride)
		right = make([]float64, stride)
		a0 = make([]float64, stride)
		a1 = make([]float64, stride)
	}

	ndu[0] = 1.0
	for j := 1; j <= p; j++ {
		left[j] = u - knots[span+1-j]
		right[j] = knots[span+j] - u
		saved := 0.0
		jOff := j * stride
		for r := 0; r < j; r++ {
			ndu[jOff+r] = right[r+1] + left[j-r]
			var temp float64
			if ndu[jOff+r] != 0 {
				temp = ndu[r*stride+j-1] / ndu[jOff+r]
			}
			ndu[r*stride+j] = saved + right[r+1]*temp
			saved = left[j-r] * temp
		}
		ndu[jOff+j] = saved
	}

	for j := 0; j <= p; j++ {
		flat[j] = ndu[j*stride+p]
	}

	a := [2][]float64{a0, a1}
	for r := 0; r <= p; r++ {
		s1, s2 := 0, 1
		a[0][0] = 1.0
		for k := 1; k <= nDers; k++ {
			d := 0.0
			rk := r - k
			pk := p - k
			pk1Off := (pk + 1) * stride
			if r >= k {
				a[s2][0] = safeDiv(a[s1][0], ndu[pk1Off+rk])
				d = a[s2][0] * ndu[rk*stride+pk]
			}
			j1 := 1
			if rk < -1 {
				j1 = -rk
			}
			j2 := k - 1
			if r-1 > pk {
				j2 = p - r
			}
			for j := j1; j <= j2; j++ {
				a[s2][j] = safeDiv(a[s1][j]-a[s1][j-1], ndu[pk1Off+rk+j])
				d += a[s2][j] * ndu[(rk+j)*stride+pk]
			}
			if r <= pk {
				a[s2][k] = safeDiv(-a[s1][k-1], ndu[pk1Off+r])
				d += a[s2][k] * ndu[r*stride+pk]
			}
			flat[k*stride+r] = d
			s1, s2 = s2, s1
		}
	}
	r := float64(p)
	for k := 1; k <= nDers; k++ {
		kOff := k * stride
		for j := 0; j <= p; j++ {
			flat[kOff+j] *= r
		}
		r *= float64(p - k)
	}
}

// ClampedUniformKnots builds a clamped uniform knot vector in [0, 1] for nCtrl control points and degree p.
func ClampedUniformKnots(nCtrl, p int) []float64 {
	m := nCtrl + p + 1
	knots := make([]float64, m)
	for i := 0; i <= p; i++ {
		knots[i] = 0
	}
	nInt := nCtrl - p - 1
	for i := 1; i <= nInt; i++ {
		knots[p+i] = float64(i) / float64(nInt+1)
	}
	for i := nCtrl; i < m; i++ {
		knots[i] = 1
	}
	return knots
}

// NURBSCurve is a rational B-spline curve in 3D CAD coordinates.
type NURBSCurve struct {
	Degree  int
	Knots   []float64
	CtrlPts []math3d.Vec3
	Weights []float64
}

func (c *NURBSCurve) valid() bool {
	return c != nil && len(c.CtrlPts) > 0 && c.Degree >= 0 && c.Degree < len(c.CtrlPts) &&
		len(c.Knots) >= len(c.CtrlPts)+c.Degree+1
}

// Eval evaluates the curve point C(u) at u in [0, 1].
func (c *NURBSCurve) Eval(u float64) math3d.Vec3 {
	if !c.valid() {
		return math3d.Vec3{}
	}
	n := len(c.CtrlPts) - 1
	span := FindSpan(n, c.Degree, u, c.Knots)
	var nStack [16]float64
	var N []float64
	if c.Degree < len(nStack) {
		N = nStack[:c.Degree+1]
	} else {
		N = make([]float64, c.Degree+1)
	}
	basisFunsInto(N, span, u, c.Degree, c.Knots)
	var num math3d.Vec3
	var den float64
	for j := 0; j <= c.Degree; j++ {
		idx := span - c.Degree + j
		w := 1.0
		if len(c.Weights) > idx {
			w = c.Weights[idx]
		}
		nw := N[j] * w
		num = num.Add(c.CtrlPts[idx].Scale(nw))
		den += nw
	}
	if den == 0 {
		return math3d.Vec3{}
	}
	return num.Scale(1.0 / den)
}

// EvalDeriv evaluates C(u) and first derivative C'(u).
func (c *NURBSCurve) EvalDeriv(u float64) (pt, d1 math3d.Vec3) {
	if !c.valid() {
		return math3d.Vec3{}, math3d.Vec3{}
	}
	n := len(c.CtrlPts) - 1
	span := FindSpan(n, c.Degree, u, c.Knots)
	ders := DersBasisFuns(span, u, c.Degree, 1, c.Knots)
	var a0, a1 math3d.Vec3
	var w0, w1 float64
	for j := 0; j <= c.Degree; j++ {
		idx := span - c.Degree + j
		w := 1.0
		if len(c.Weights) > idx {
			w = c.Weights[idx]
		}
		p := c.CtrlPts[idx]
		a0 = a0.Add(p.Scale(ders[0][j] * w))
		w0 += ders[0][j] * w
		if len(ders) > 1 {
			a1 = a1.Add(p.Scale(ders[1][j] * w))
			w1 += ders[1][j] * w
		}
	}
	if w0 == 0 {
		return math3d.Vec3{}, math3d.Vec3{}
	}
	pt = a0.Scale(1.0 / w0)
	d1 = a1.Sub(pt.Scale(w1)).Scale(1.0 / w0)
	return pt, d1
}

// NURBSSurface is a tensor-product rational B-spline surface S(u, v) in 3D CAD coordinates.
// CtrlPts and Weights are stored row-major [i*NumV + j] where i in [0..NumU-1], j in [0..NumV-1].
type NURBSSurface struct {
	DegreeU int
	DegreeV int
	KnotsU  []float64
	KnotsV  []float64
	NumU    int
	NumV    int
	CtrlPts []math3d.Vec3
	Weights []float64
}

func (s *NURBSSurface) valid() bool {
	return s != nil && s.NumU > 0 && s.NumV > 0 &&
		s.DegreeU >= 0 && s.DegreeV >= 0 &&
		s.DegreeU < s.NumU && s.DegreeV < s.NumV &&
		len(s.CtrlPts) >= s.NumU*s.NumV &&
		len(s.KnotsU) >= s.NumU+s.DegreeU+1 &&
		len(s.KnotsV) >= s.NumV+s.DegreeV+1
}

// Eval evaluates S(u, v) at (u, v) in [0, 1]^2.
func (s *NURBSSurface) Eval(u, v float64) math3d.Vec3 {
	if !s.valid() {
		return math3d.Vec3{}
	}
	spanU := FindSpan(s.NumU-1, s.DegreeU, u, s.KnotsU)
	spanV := FindSpan(s.NumV-1, s.DegreeV, v, s.KnotsV)
	var nuStack, nvStack [16]float64
	var Nu, Nv []float64
	if s.DegreeU < len(nuStack) {
		Nu = nuStack[:s.DegreeU+1]
	} else {
		Nu = make([]float64, s.DegreeU+1)
	}
	if s.DegreeV < len(nvStack) {
		Nv = nvStack[:s.DegreeV+1]
	} else {
		Nv = make([]float64, s.DegreeV+1)
	}
	basisFunsInto(Nu, spanU, u, s.DegreeU, s.KnotsU)
	basisFunsInto(Nv, spanV, v, s.DegreeV, s.KnotsV)

	var num math3d.Vec3
	var den float64
	for i := 0; i <= s.DegreeU; i++ {
		iu := spanU - s.DegreeU + i
		for j := 0; j <= s.DegreeV; j++ {
			jv := spanV - s.DegreeV + j
			idx := iu*s.NumV + jv
			w := 1.0
			if len(s.Weights) > idx {
				w = s.Weights[idx]
			}
			nw := Nu[i] * Nv[j] * w
			num = num.Add(s.CtrlPts[idx].Scale(nw))
			den += nw
		}
	}
	if den == 0 {
		return math3d.Vec3{}
	}
	return num.Scale(1.0 / den)
}

// EvalDeriv evaluates S(u,v), partial derivatives Su, Sv, and unit normal (Su x Sv).Normalized().
func (s *NURBSSurface) EvalDeriv(u, v float64) (pt, su, sv, normal math3d.Vec3) {
	if !s.valid() {
		return math3d.Vec3{}, math3d.Vec3{}, math3d.Vec3{}, math3d.Vec3{}
	}
	spanU := FindSpan(s.NumU-1, s.DegreeU, u, s.KnotsU)
	spanV := FindSpan(s.NumV-1, s.DegreeV, v, s.KnotsV)
	nDersU := 1
	if s.DegreeU == 0 {
		nDersU = 0
	}
	nDersV := 1
	if s.DegreeV == 0 {
		nDersV = 0
	}
	strideU := s.DegreeU + 1
	strideV := s.DegreeV + 1
	var duStack, dvStack [18]float64
	var duFlat, dvFlat []float64
	if (nDersU+1)*strideU <= len(duStack) {
		duFlat = duStack[:(nDersU+1)*strideU]
	} else {
		duFlat = make([]float64, (nDersU+1)*strideU)
	}
	if (nDersV+1)*strideV <= len(dvStack) {
		dvFlat = dvStack[:(nDersV+1)*strideV]
	} else {
		dvFlat = make([]float64, (nDersV+1)*strideV)
	}
	dersBasisFunsFlat(duFlat, spanU, u, s.DegreeU, nDersU, s.KnotsU)
	dersBasisFunsFlat(dvFlat, spanV, v, s.DegreeV, nDersV, s.KnotsV)

	du0 := duFlat[:strideU]
	var du1 []float64
	if nDersU >= 1 {
		du1 = duFlat[strideU : 2*strideU]
	}
	dv0 := dvFlat[:strideV]
	var dv1 []float64
	if nDersV >= 1 {
		dv1 = dvFlat[strideV : 2*strideV]
	}

	var a0, au, av math3d.Vec3
	var w0, wu, wv float64
	for i := 0; i <= s.DegreeU; i++ {
		iu := spanU - s.DegreeU + i
		rowOff := iu * s.NumV
		u0 := du0[i]
		u1 := 0.0
		if len(du1) > 0 {
			u1 = du1[i]
		}
		for j := 0; j <= s.DegreeV; j++ {
			jv := spanV - s.DegreeV + j
			idx := rowOff + jv
			w := 1.0
			if len(s.Weights) > idx {
				w = s.Weights[idx]
			}
			p := s.CtrlPts[idx]
			v0w := dv0[j] * w
			b00 := u0 * v0w
			a0 = a0.Add(p.Scale(b00))
			w0 += b00
			if len(du1) > 0 {
				b10 := u1 * v0w
				au = au.Add(p.Scale(b10))
				wu += b10
			}
			if len(dv1) > 0 {
				b01 := u0 * dv1[j] * w
				av = av.Add(p.Scale(b01))
				wv += b01
			}
		}
	}
	if w0 == 0 {
		return math3d.Vec3{}, math3d.Vec3{}, math3d.Vec3{}, math3d.Vec3{}
	}
	invW := 1.0 / w0
	pt = a0.Scale(invW)
	su = au.Sub(pt.Scale(wu)).Scale(invW)
	sv = av.Sub(pt.Scale(wv)).Scale(invW)
	normal = su.Cross(sv).Normalized()
	return pt, su, sv, normal
}

// LoftSections skins a list of cross-section point rings (each with identical point count numV)
// into a NURBSSurface of degree (degU, degV). degU=1 gives exact ruled lofting (ideal for wings);
// degU=min(3, numSections-1) gives smooth C2 fuselage lofting.
func LoftSections(sections [][]math3d.Vec3, degU, degV int) (*NURBSSurface, error) {
	numU := len(sections)
	if numU < 2 {
		return nil, errors.New("nurbs: loft requires at least 2 sections")
	}
	numV := len(sections[0])
	if numV < 2 {
		return nil, errors.New("nurbs: loft section requires at least 2 points")
	}
	for _, sec := range sections {
		if len(sec) != numV {
			return nil, errors.New("nurbs: all loft sections must have equal point count")
		}
	}
	if degU >= numU {
		degU = numU - 1
	}
	if degV >= numV {
		degV = numV - 1
	}
	if degU < 1 {
		degU = 1
	}
	if degV < 1 {
		degV = 1
	}

	ctrl := make([]math3d.Vec3, numU*numV)
	weights := make([]float64, numU*numV)
	for i := 0; i < numU; i++ {
		for j := 0; j < numV; j++ {
			ctrl[i*numV+j] = sections[i][j]
			weights[i*numV+j] = 1.0
		}
	}
	return &NURBSSurface{
		DegreeU: degU,
		DegreeV: degV,
		KnotsU:  ClampedUniformKnots(numU, degU),
		KnotsV:  ClampedUniformKnots(numV, degV),
		NumU:    numU,
		NumV:    numV,
		CtrlPts: ctrl,
		Weights: weights,
	}, nil
}

// BBox computes the conservative control-polygon axis-aligned bounding box.
func (s *NURBSSurface) BBox() math3d.BBox3 {
	bb := math3d.EmptyBBox3()
	for _, p := range s.CtrlPts {
		bb.Expand(p)
	}
	return bb
}

// ApproxArea integrates surface area ||Su x Sv|| du dv using midpoint quadrature.
func (s *NURBSSurface) ApproxArea(nu, nv int) float64 {
	if nu < 4 {
		nu = 16
	}
	if nv < 4 {
		nv = 16
	}
	du := 1.0 / float64(nu)
	dv := 1.0 / float64(nv)
	dA := du * dv
	var area float64
	for i := 0; i < nu; i++ {
		u := (float64(i) + 0.5) * du
		for j := 0; j < nv; j++ {
			v := (float64(j) + 0.5) * dv
			_, su, sv, _ := s.EvalDeriv(u, v)
			area += su.Cross(sv).Norm()
		}
	}
	return area * dA
}

// ExactUnitCircleCurve constructs a rational quadratic NURBS quarter-circle in XY (for V&V).
func ExactUnitQuarterCircle() *NURBSCurve {
	w := math.Sqrt2 / 2.0
	return &NURBSCurve{
		Degree:  2,
		Knots:   []float64{0, 0, 0, 1, 1, 1},
		CtrlPts: []math3d.Vec3{{X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
		Weights: []float64{1, w, 1},
	}
}
