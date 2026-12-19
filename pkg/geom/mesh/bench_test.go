package mesh

import (
	"math"
	"testing"
)

func BenchmarkEarClip2D_Convex64(b *testing.B) {
	const n = 64
	pts := make([][2]float64, n)
	for i := 0; i < n; i++ {
		ang := 2 * math.Pi * float64(i) / float64(n)
		pts[i] = [2]float64{math.Cos(ang), math.Sin(ang)}
	}
	b.ReportAllocs()
	for b.Loop() {
		tris := EarClip2D(pts)
		if len(tris) != n-2 {
			b.Fatalf("got %d tris, want %d", len(tris), n-2)
		}
	}
}

func BenchmarkEarClip2D_Concave64(b *testing.B) {
	const n = 64
	pts := make([][2]float64, n)
	for i := 0; i < n; i++ {
		ang := 2 * math.Pi * float64(i) / float64(n)
		r := 1.0
		if i%2 == 1 {
			r = 0.55
		}
		pts[i] = [2]float64{r * math.Cos(ang), r * math.Sin(ang)}
	}
	b.ReportAllocs()
	for b.Loop() {
		tris := EarClip2D(pts)
		if len(tris) != n-2 {
			b.Fatalf("got %d tris, want %d", len(tris), n-2)
		}
	}
}

func BenchmarkBuildSphereMesh_24x48(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		m := BuildSphereMesh(1.0, 24, 48)
		if len(m.Faces) == 0 {
			b.Fatal("empty sphere")
		}
	}
}
