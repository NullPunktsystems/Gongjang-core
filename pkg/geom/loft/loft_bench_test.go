package loft

import (
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func BenchmarkBuildRevolutionStations_64(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		secs := BuildRevolutionStations(LawVonKarman, 2.4, 0.42, 64)
		if len(secs) != 64 {
			b.Fatalf("got %d stations", len(secs))
		}
	}
}

func BenchmarkRotatePointAboutEulerDeg(b *testing.B) {
	p := math3d.Vec3{X: 1.5, Y: 0.4, Z: -0.2}
	piv := math3d.Vec3{X: 0.5, Y: 0, Z: 0}
	rot := math3d.Vec3{X: 12, Y: -8, Z: 25}
	b.ReportAllocs()
	for b.Loop() {
		_ = RotatePointAboutEulerDeg(p, piv, rot)
	}
}
