package linalg

import (
	"context"
	"errors"
	"math"
	"testing"
)

func buildDiagDomMatrix(n int) []float64 {
	a := make([]float64, n*n)
	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			if i == j {
				a[i*n+j] = 10.0 + float64(i)*0.1
			} else {
				a[i*n+j] = 1.0 / (1.0 + math.Abs(float64(i-j)))
			}
		}
	}
	return a
}

func TestDenseLUAndMultiRHS(t *testing.T) {
	t.Parallel()
	const n = 40
	a := buildDiagDomMatrix(n)
	lu, err := FactorLU(n, a)
	if err != nil {
		t.Fatalf("FactorLU: %v", err)
	}
	if lu.CondEst < 1.0 {
		t.Fatalf("expected CondEst >= 1.0, got %g", lu.CondEst)
	}
	for rhs := 0; rhs < 3; rhs++ {
		xTrue := make([]float64, n)
		for i := range xTrue {
			xTrue[i] = math.Sin(float64(i+1) * (float64(rhs) + 0.7))
		}
		b := make([]float64, n)
		for i := 0; i < n; i++ {
			var s float64
			for j := 0; j < n; j++ {
				s += a[i*n+j] * xTrue[j]
			}
			b[i] = s
		}
		xGot, err := lu.Solve(b)
		if err != nil {
			t.Fatalf("Solve: %v", err)
		}
		for i := range xGot {
			if math.Abs(xGot[i]-xTrue[i]) > 1e-11 {
				t.Fatalf("rhs %d idx %d: got %.12g want %.12g", rhs, i, xGot[i], xTrue[i])
			}
		}
	}
}

func TestFactorLUInPlaceLargeParallelBlocked(t *testing.T) {
	t.Parallel()
	// n = 135 exercises multi-block (nb=32), 4x4 register blocking, odd tails, and parallel trailing updates.
	const n = 135
	orig := buildDiagDomMatrix(n)
	work := append([]float64(nil), orig...)
	lu, err := FactorLUInPlace(n, work)
	if err != nil {
		t.Fatalf("FactorLUInPlace: %v", err)
	}
	xTrue := make([]float64, n)
	for i := range xTrue {
		xTrue[i] = math.Cos(float64(i)*0.17) - 0.3*math.Sin(float64(i)*0.41)
	}
	b := make([]float64, n)
	for i := 0; i < n; i++ {
		var s float64
		for j := 0; j < n; j++ {
			s += orig[i*n+j] * xTrue[j]
		}
		b[i] = s
	}
	dst := make([]float64, n)
	lu.SolveInto(b, dst)
	for i := range dst {
		if math.Abs(dst[i]-xTrue[i]) > 1e-10 {
			t.Fatalf("idx %d: got %.12g want %.12g", i, dst[i], xTrue[i])
		}
	}
}

func TestFactorLUPivotingAndValidation(t *testing.T) {
	t.Parallel()
	// Zero diagonal requires partial pivoting.
	a := []float64{
		0, 2, 1,
		1, -2, -3,
		-1, 1, 2,
	}
	lu, err := FactorLU(3, a)
	if err != nil {
		t.Fatalf("FactorLU pivoted: %v", err)
	}
	x, err := lu.Solve([]float64{8, -8, 3})
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	want := []float64{4, 3, 2}
	for i := range want {
		if math.Abs(x[i]-want[i]) > 1e-12 {
			t.Fatalf("x[%d] = %.12g, want %.12g", i, x[i], want[i])
		}
	}
	if _, err := FactorLU(0, nil); !errors.Is(err, ErrDimMismatch) {
		t.Fatalf("expected ErrDimMismatch for n=0, got %v", err)
	}
	if _, err := FactorLU(2, []float64{1, 2, 2, 4}); !errors.Is(err, ErrSingularMatrix) {
		t.Fatalf("expected ErrSingularMatrix for rank-1 matrix, got %v", err)
	}
	if _, err := lu.Solve([]float64{1, 2}); !errors.Is(err, ErrDimMismatch) {
		t.Fatalf("expected ErrDimMismatch on Solve, got %v", err)
	}
}

func TestFactorLURejectsNonFiniteMatrix(t *testing.T) {
	t.Parallel()
	cases := [][]float64{
		{math.NaN(), 0, 0, 1},
		{1, math.NaN(), 0, 1},
		{math.Inf(1), 0, 0, 1},
		{1, 0, 0, math.Inf(-1)},
	}
	for i, mat := range cases {
		if _, err := FactorLU(2, mat); err == nil {
			t.Errorf("case %d: FactorLU accepted non-finite matrix", i)
		}
	}
}

func TestGMRES(t *testing.T) {
	t.Parallel()
	const n = 60
	a := make([]float64, n*n)
	diagInv := make([]float64, n)
	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			if i == j {
				a[i*n+j] = 8.0 + 0.05*float64(i)
			} else if math.Abs(float64(i-j)) <= 3 {
				a[i*n+j] = 0.4 / float64(i-j)
			}
		}
		diagInv[i] = 1.0 / a[i*n+i]
	}
	xTrue := make([]float64, n)
	for i := range xTrue {
		xTrue[i] = math.Cos(float64(i) * 0.25)
	}
	b := make([]float64, n)
	matvec := func(x, y []float64) {
		for i := 0; i < n; i++ {
			var s float64
			row := a[i*n:]
			for j := 0; j < n; j++ {
				s += row[j] * x[j]
			}
			y[i] = s
		}
	}
	matvec(xTrue, b)
	res, err := GMRES(context.Background(), n, matvec, b, diagInv, 20, 100, 1e-11)
	if err != nil || !res.Converged {
		t.Fatalf("GMRES failed: err=%v res=%+v", err, res)
	}
	for i := range res.X {
		if math.Abs(res.X[i]-xTrue[i]) > 1e-9 {
			t.Fatalf("GMRES idx %d: got %.12g want %.12g", i, res.X[i], xTrue[i])
		}
	}
	// Unpreconditioned zero RHS should converge immediately in 0 iterations.
	zeroRes, err := GMRES(context.Background(), n, matvec, make([]float64, n), nil, 10, 50, 1e-9)
	if err != nil || !zeroRes.Converged || zeroRes.Iterations != 0 {
		t.Fatalf("GMRES zero RHS: err=%v res=%+v", err, zeroRes)
	}
}

func TestParallelForDeterminism(t *testing.T) {
	t.Parallel()
	const n = 257
	out := make([]int, n)
	ParallelFor(context.Background(), 0, n, 4, func(s, e int) {
		for i := s; i < e; i++ {
			out[i] = i*i + 1
		}
	})
	for i := 0; i < n; i++ {
		if out[i] != i*i+1 {
			t.Fatalf("out[%d] = %d, want %d", i, out[i], i*i+1)
		}
	}
}

func BenchmarkFactorLU128(b *testing.B) {
	const n = 128
	orig := buildDiagDomMatrix(n)
	work := make([]float64, n*n)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		copy(work, orig)
		lu, err := FactorLUInPlace(n, work)
		if err != nil || lu == nil {
			b.Fatalf("FactorLUInPlace: %v", err)
		}
	}
}

func BenchmarkFactorLU256(b *testing.B) {
	const n = 256
	orig := buildDiagDomMatrix(n)
	work := make([]float64, n*n)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		copy(work, orig)
		lu, err := FactorLUInPlace(n, work)
		if err != nil || lu == nil {
			b.Fatalf("FactorLUInPlace: %v", err)
		}
	}
}

func BenchmarkSolveInto256(b *testing.B) {
	const n = 256
	lu, err := FactorLU(n, buildDiagDomMatrix(n))
	if err != nil {
		b.Fatalf("FactorLU: %v", err)
	}
	rhs := make([]float64, n)
	for i := range rhs {
		rhs[i] = float64(i) * 0.1
	}
	dst := make([]float64, n)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		lu.SolveInto(rhs, dst)
	}
}
