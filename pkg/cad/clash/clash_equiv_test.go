package clash

import (
	"math"
	"testing"
)

func makeGridMeshTris(ox, oy, oz float64, nx, ny int, step float64) ([]tri3, [3]float64, [3]float64) {
	tris := make([]tri3, 0, nx*ny*2)
	bMin := [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}
	bMax := [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	addTri := func(a, b, c [3]float64) {
		tMin := [3]float64{min3(a[0], b[0], c[0]), min3(a[1], b[1], c[1]), min3(a[2], b[2], c[2])}
		tMax := [3]float64{max3(a[0], b[0], c[0]), max3(a[1], b[1], c[1]), max3(a[2], b[2], c[2])}
		tris = append(tris, tri3{a: a, b: b, c: c, bMin: tMin, bMax: tMax})
		for k := 0; k < 3; k++ {
			if tMin[k] < bMin[k] {
				bMin[k] = tMin[k]
			}
			if tMax[k] > bMax[k] {
				bMax[k] = tMax[k]
			}
		}
	}
	for i := 0; i < nx; i++ {
		for j := 0; j < ny; j++ {
			x0, y0 := ox+float64(i)*step, oy+float64(j)*step
			z0 := oz + 0.01*math.Sin(float64(i+j))
			p0 := [3]float64{x0, y0, z0}
			p1 := [3]float64{x0 + step, y0, z0}
			p2 := [3]float64{x0 + step, y0 + step, z0}
			p3 := [3]float64{x0, y0 + step, z0}
			addTri(p0, p1, p2)
			addTri(p0, p2, p3)
		}
	}
	return tris, bMin, bMax
}

func TestNarrowPhaseBVHMatchesBruteForce(t *testing.T) {
	trisA, aMin, aMax := makeGridMeshTris(0, 0, 0, 8, 8, 0.05) // 128 tris
	cases := []struct {
		name      string
		oz        float64
		clearance float64
	}{
		{"intersecting", 0.0, 0.02},
		{"clearance_violation", 0.015, 0.03},
		{"clear_beyond_cutoff", 0.10, 0.03},
	}
	var sc clashScratch
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			trisB, bMin, bMax := makeGridMeshTris(0.1, 0.1, tc.oz, 8, 8, 0.05)
			wantHit, _, wantDist, _ := narrowPhaseMeshPair(trisA, trisB, tc.clearance)
			gotHit, _, gotDist, _ := sc.narrowPhaseMeshPair(trisA, aMin, aMax, trisB, bMin, bMax, tc.clearance)
			if gotHit != wantHit {
				t.Fatalf("hit mismatch: got %v, want %v", gotHit, wantHit)
			}
			if !gotHit {
				if math.IsInf(wantDist, 1) != math.IsInf(gotDist, 1) {
					t.Fatalf("inf mismatch: got %v, want %v", gotDist, wantDist)
				}
				if !math.IsInf(wantDist, 1) && math.Abs(gotDist-wantDist) > 1e-9 {
					t.Fatalf("minDist mismatch: got %v, want %v", gotDist, wantDist)
				}
			}
		})
	}
}
