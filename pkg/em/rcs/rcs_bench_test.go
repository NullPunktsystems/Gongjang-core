package rcs

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func BenchmarkBVHOccluded(b *testing.B) {
	pm := BuildSphereMesh(1.0, 24, 36)
	bvh := BuildBVH(pm)
	orig := math3d.Vec3{X: -3.0, Y: 0.1, Z: 0.05}
	dir := math3d.Vec3{X: 1, Y: 0, Z: 0}

	b.ReportAllocs()
	b.ResetTimer()
	var sink bool
	for i := 0; i < b.N; i++ {
		sink = bvh.Occluded(orig, dir, 1e-4, 1e9)
	}
	if !sink {
		b.Fatal("expected ray to hit sphere")
	}
}

func BenchmarkSolveAspect(b *testing.B) {
	pm := BuildSphereMesh(0.5, 24, 36)
	cfg := DefaultConfig()
	cfg.FreqHz = 3e9
	cfg.EnableShadowing = true
	cfg.EnableSBR = true
	cfg.SBRGridN = 24
	cfg.EnablePTD = true
	solver := NewSolver(pm, cfg)
	az := 30.0 * math.Pi / 180.0
	el := 15.0 * math.Pi / 180.0

	b.ReportAllocs()
	b.ResetTimer()
	var sink float64
	for i := 0; i < b.N; i++ {
		res := solver.SolveAspect(az, el, nil)
		sink += res.TotalM2
	}
	if sink <= 0 {
		b.Fatal("expected positive RCS")
	}
}
