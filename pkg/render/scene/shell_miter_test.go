package scene

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestInsetClosedRing2DConvexAndNonConvex(t *testing.T) {
	// Convex 2x2 square centered at origin.
	sq := [][2]float64{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}}
	in := InsetClosedRing2D(sq, 0.1)
	if len(in) != len(sq) {
		t.Fatalf("len = %d, want %d", len(in), len(sq))
	}
	outerArea := math.Abs(PolygonSignedArea2D(sq))
	innerArea := math.Abs(PolygonSignedArea2D(in))
	if innerArea <= 0 || innerArea >= outerArea {
		t.Fatalf("expected strictly smaller positive inner area: outer=%v inner=%v", outerArea, innerArea)
	}

	// Non-convex L-shape must remain non-inverted with smaller area.
	lshape := [][2]float64{{0, 0}, {2, 0}, {2, 0.5}, {0.5, 0.5}, {0.5, 2}, {0, 2}}
	inL := InsetClosedRing2D(lshape, 0.1)
	if PolygonSignedArea2D(inL)*PolygonSignedArea2D(lshape) <= 0 {
		t.Fatalf("non-convex inset inverted orientation")
	}

	// NaN / zero thickness safely returns copy.
	same := InsetClosedRing2D(sq, math.NaN())
	if len(same) != len(sq) || same[0] != sq[0] {
		t.Fatalf("NaN thickness should return unmodified copy")
	}

	// 3D YZ wrapper preserves X station.
	ring3D := make([]math3d.Vec3, len(sq))
	for i, p := range sq {
		ring3D[i] = math3d.Vec3{X: 3.5, Y: p[0], Z: p[1]}
	}
	in3D := InsetClosedRingYZ(ring3D, 0.1)
	for i, p := range in3D {
		if p.X != 3.5 {
			t.Fatalf("vertex %d X = %v, want 3.5", i, p.X)
		}
	}
}

func BenchmarkInsetClosedRing2D_64(b *testing.B) {
	ring := make([][2]float64, 64)
	for i := range ring {
		th := 2 * math.Pi * float64(i) / float64(len(ring))
		ring[i] = [2]float64{math.Cos(th), 0.7 * math.Sin(th)}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = InsetClosedRing2D(ring, 0.05)
	}
}
