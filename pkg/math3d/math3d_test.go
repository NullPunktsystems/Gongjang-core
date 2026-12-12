package math3d

import (
	"math"
	"math/cmplx"
	"sort"
	"testing"
)

func TestQuatEulerAndRotation(t *testing.T) {
	phi, theta, psi := 0.35, -0.22, 1.15
	q := FromEulerZYX(phi, theta, psi)
	if math.Abs(q.Norm()-1.0) > 1e-15 {
		t.Fatalf("expected unit norm, got %.16f", q.Norm())
	}
	phi2, theta2, psi2 := q.ToEulerZYX()
	if math.Abs(phi-phi2) > 1e-14 || math.Abs(theta-theta2) > 1e-14 || math.Abs(psi-psi2) > 1e-14 {
		t.Fatalf("Euler round-trip mismatch: got (%g,%g,%g), want (%g,%g,%g)", phi2, theta2, psi2, phi, theta, psi)
	}

	v := Vec3{1.5, -2.3, 4.1}
	vQuat := q.RotateVec(v)
	vMat := q.ToMat3().MulVec(v)
	if vQuat.Dist(vMat) > 1e-14 {
		t.Fatalf("Quat vs Mat3 rotation mismatch: %v vs %v", vQuat, vMat)
	}
	vBack := q.InverseRotateVec(vQuat)
	if vBack.Dist(v) > 1e-14 {
		t.Fatalf("InverseRotateVec mismatch: %v vs %v", vBack, v)
	}

	// SLERP midpoint check
	qA := FromAxisAngle(Vec3{0, 0, 1}, 0)
	qB := FromAxisAngle(Vec3{0, 0, 1}, math.Pi/2)
	qMid := qA.SLERP(qB, 0.5)
	rotX := qMid.RotateVec(Vec3{1, 0, 0})
	want := Vec3{math.Sqrt2 / 2, math.Sqrt2 / 2, 0}
	if rotX.Dist(want) > 1e-14 {
		t.Fatalf("SLERP midpoint mismatch: got %v, want %v", rotX, want)
	}
}

func TestMat3AndTransform(t *testing.T) {
	m := Mat3{4, 7, 2, 3, 6, 1, 2, 5, 9}
	inv, err := m.Inv()
	if err != nil {
		t.Fatalf("Mat3.Inv failed: %v", err)
	}
	prod := m.Mul(inv)
	id := Identity3()
	for i := range id {
		if math.Abs(prod[i]-id[i]) > 1e-13 {
			t.Fatalf("M*M^-1 != I at %d: got %g", i, prod[i])
		}
	}

	tr := Transform{
		Translation: Vec3{10, -3, 2.5},
		Rotation:    FromEulerZYX(0.2, 0.3, -0.5),
	}
	p := Vec3{1, 2, 3}
	pRound := tr.Inverse().ApplyPoint(tr.ApplyPoint(p))
	if pRound.Dist(p) > 1e-13 {
		t.Fatalf("Transform inverse round-trip failed: %v vs %v", pRound, p)
	}
}

func TestDenseLUCholeskyQREigen(t *testing.T) {
	// LU solve
	a, _ := DenseMatFromSlice(3, 3, []float64{
		3, 2, -1,
		2, -2, 4,
		-1, 0.5, -1,
	})
	b := []float64{1, -2, 0}
	x, err := SolveLU(a, b)
	if err != nil {
		t.Fatalf("SolveLU failed: %v", err)
	}
	want := []float64{1, -2, -2}
	for i := range want {
		if math.Abs(x[i]-want[i]) > 1e-12 {
			t.Fatalf("SolveLU x[%d]=%g, want %g", i, x[i], want[i])
		}
	}

	// Cholesky solve on SPD matrix
	spd, _ := DenseMatFromSlice(3, 3, []float64{
		4, 12, -16,
		12, 37, -43,
		-16, -43, 98,
	})
	l, err := Cholesky(spd)
	if err != nil {
		t.Fatalf("Cholesky failed: %v", err)
	}
	bSpd := []float64{1, 2, 3}
	xSpd, err := SolveCholesky(l, bSpd)
	if err != nil {
		t.Fatalf("SolveCholesky failed: %v", err)
	}
	res, _ := spd.MulVec(xSpd)
	for i := range bSpd {
		if math.Abs(res[i]-bSpd[i]) > 1e-11 {
			t.Fatalf("Cholesky residual[%d]: got %g, want %g", i, res[i], bSpd[i])
		}
	}

	// QR check: Q^T*Q = I and Q*R = A
	q, r, err := QRHouseholder(a)
	if err != nil {
		t.Fatalf("QRHouseholder failed: %v", err)
	}
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			var qr float64
			for k := 0; k < 3; k++ {
				qr += q.At(i, k) * r.At(k, j)
			}
			if math.Abs(qr-a.At(i, j)) > 1e-12 {
				t.Fatalf("Q*R mismatch at (%d,%d): %g vs %g", i, j, qr, a.At(i, j))
			}
		}
	}

	// Eigenvalues of a 4x4 block-diagonal system with real and complex-conjugate pairs:
	// [-1, 2; -2, -1] -> -1 +/- 2i, and [-0.1, 0.3; -0.3, -0.1] -> -0.1 +/- 0.3i (like short-period & phugoid!)
	dyn, _ := DenseMatFromSlice(4, 4, []float64{
		-1.0, 2.0, 0.0, 0.0,
		-2.0, -1.0, 0.0, 0.0,
		0.0, 0.0, -0.1, 0.3,
		0.0, 0.0, -0.3, -0.1,
	})
	eigs, err := EigenvaluesReal(dyn)
	if err != nil {
		t.Fatalf("EigenvaluesReal failed: %v", err)
	}
	sort.Slice(eigs, func(i, j int) bool {
		if math.Abs(real(eigs[i])-real(eigs[j])) > 1e-9 {
			return real(eigs[i]) < real(eigs[j])
		}
		return imag(eigs[i]) < imag(eigs[j])
	})
	wantEigs := []complex128{
		complex(-1, -2), complex(-1, 2),
		complex(-0.1, -0.3), complex(-0.1, 0.3),
	}
	for i, we := range wantEigs {
		if cmplx.Abs(eigs[i]-we) > 1e-11 {
			t.Fatalf("eig[%d] = %v, want %v", i, eigs[i], we)
		}
	}
}

func TestPCHIPAndMultilinear(t *testing.T) {
	// Step-like monotone data: PCHIP must not overshoot [0, 1].
	p, err := NewPCHIP1D([]float64{0, 1, 2, 3, 4}, []float64{0, 0, 1, 1, 1})
	if err != nil {
		t.Fatalf("NewPCHIP1D failed: %v", err)
	}
	for x := 0.0; x <= 4.0; x += 0.05 {
		y := p.Eval(x)
		if y < -1e-12 || y > 1.0+1e-12 {
			t.Fatalf("PCHIP overshoot at x=%g: y=%g", x, y)
		}
	}

	// 3D trilinear exactness on f(x,y,z) = 2x + 3y - 5z + 1
	ax := [][]float64{{0, 2}, {0, 4}, {-1, 3}}
	vals := make([]float64, 8)
	idx := 0
	for _, x := range ax[0] {
		for _, y := range ax[1] {
			for _, z := range ax[2] {
				vals[idx] = 2*x + 3*y - 5*z + 1
				idx++
			}
		}
	}
	grid, err := NewMultilinearND(ax, vals)
	if err != nil {
		t.Fatalf("NewMultilinearND failed: %v", err)
	}
	got, clamped := grid.Eval([]float64{0.7, 2.5, 1.2})
	want := 2*0.7 + 3*2.5 - 5*1.2 + 1
	if clamped || math.Abs(got-want) > 1e-13 {
		t.Fatalf("MultilinearND got %g (clamped=%v), want %g", got, clamped, want)
	}
}

func TestInterpRejectsNonFiniteGridsAndShortQueryNoPanic(t *testing.T) {
	t.Parallel()

	// IEEE-754 NaN comparisons (NaN <= x is false) previously bypassed NewPCHIP1D & NewMultilinearND checks.
	if _, err := NewPCHIP1D([]float64{math.NaN(), 1.0, 2.0}, []float64{0, 1, 2}); err == nil {
		t.Fatal("expected NewPCHIP1D to reject NaN knot")
	}
	if _, err := NewPCHIP1D([]float64{0.0, math.Inf(1)}, []float64{0, 1}); err == nil {
		t.Fatal("expected NewPCHIP1D to reject +Inf knot")
	}
	if _, err := NewPCHIP1D([]float64{0.0, 1.0}, []float64{0, math.NaN()}); err == nil {
		t.Fatal("expected NewPCHIP1D to reject NaN value")
	}

	if _, err := NewMultilinearND([][]float64{{math.NaN(), 1.0}}, []float64{1.0, 2.0}); err == nil {
		t.Fatal("expected NewMultilinearND to reject NaN axis")
	}
	if _, err := NewMultilinearND([][]float64{{0.0, 1.0}}, []float64{1.0, math.Inf(-1)}); err == nil {
		t.Fatal("expected NewMultilinearND to reject Inf value")
	}

	grid, err := NewMultilinearND([][]float64{{0, 1}, {0, 1}}, []float64{10, 20, 30, 40})
	if err != nil {
		t.Fatalf("NewMultilinearND: %v", err)
	}
	// Short query slice must clamp cleanly instead of panicking with index out of range.
	val, clamped := grid.Eval([]float64{0.5})
	if !clamped || math.Abs(val-20.0) > 1e-12 {
		t.Fatalf("short query Eval = (%g, clamped=%v), want (20, true)", val, clamped)
	}

	// Zero-rotation Transform{Translation: v} must invert cleanly.
	trZero := Transform{Translation: Vec3{3, -4, 5}}
	round := trZero.Inverse().ApplyPoint(trZero.ApplyPoint(Vec3{1, 2, 3}))
	if round.Dist(Vec3{1, 2, 3}) > 1e-13 {
		t.Fatalf("zero-quat Transform.Inverse round-trip = %v, want {1,2,3}", round)
	}
}
