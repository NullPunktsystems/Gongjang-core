package mesh

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestEarClip2DConvexAndConcave(t *testing.T) {
	// L-shaped concave polygon (area = 3.0)
	lShape := [][2]float64{
		{0, 0}, {2, 0}, {2, 1}, {1, 1}, {1, 2}, {0, 2},
	}
	tris := EarClip2D(lShape)
	if len(tris) != 4 {
		t.Fatalf("expected 4 triangles for 6-vertex L-shape, got %d", len(tris))
	}
	var totalArea float64
	for _, tr := range tris {
		a, b, c := lShape[tr[0]], lShape[tr[1]], lShape[tr[2]]
		cr := (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
		if cr <= 0 {
			t.Fatalf("triangle %v is not CCW (cross=%g)", tr, cr)
		}
		totalArea += 0.5 * cr
	}
	if math.Abs(totalArea-3.0) > 1e-9 {
		t.Fatalf("expected area 3.0, got %g", totalArea)
	}

	// Reject non-finite input
	bad := [][2]float64{{0, 0}, {math.NaN(), 0}, {0, 1}}
	if got := EarClip2D(bad); len(got) != 0 {
		t.Fatalf("expected nil for NaN polygon, got %v", got)
	}
}

func TestInsetClosedRing2DAndOpenArc2D(t *testing.T) {
	// Square [0,2]x[0,2] inset by 0.2 -> inner square [0.2,1.8]x[0.2,1.8]
	sq := [][2]float64{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}}
	in := InsetClosedRing2D(sq, 0.2)
	if len(in) != 4 {
		t.Fatalf("expected 4 vertices, got %d", len(in))
	}
	outerArea := PolygonSignedArea2D(sq)
	innerArea := PolygonSignedArea2D(in)
	if innerArea <= 0 || innerArea >= outerArea {
		t.Fatalf("expected 0 < innerArea (%g) < outerArea (%g)", innerArea, outerArea)
	}

	// Open semicircle arc
	arc := make([][2]float64, 17)
	for i := range arc {
		ang := math.Pi * float64(i) / float64(len(arc)-1)
		arc[i] = [2]float64{math.Cos(ang), math.Sin(ang)}
	}
	inArc := InsetOpenArc2D(arc, 0.1)
	if len(inArc) != len(arc) {
		t.Fatalf("expected %d arc points, got %d", len(arc), len(inArc))
	}
	// Endpoints stay flush on Z=0 rim
	if math.Abs(inArc[0][1]) > 1e-6 || math.Abs(inArc[len(inArc)-1][1]) > 1e-6 {
		t.Fatalf("open arc endpoints drifted off rim: start=%v end=%v", inArc[0], inArc[len(inArc)-1])
	}
}

func TestRotateAndMirrorPanelMeshPreservesWatertightness(t *testing.T) {
	// Build a simple closed loft box shifted to +Y
	ring0 := []math3d.Vec3{
		{X: 0, Y: 1, Z: 0},
		{X: 0, Y: 2, Z: 0},
		{X: 0, Y: 2, Z: 1},
		{X: 0, Y: 1, Z: 1},
	}
	ring1 := []math3d.Vec3{
		{X: 2, Y: 1, Z: 0},
		{X: 2, Y: 2, Z: 0},
		{X: 2, Y: 2, Z: 1},
		{X: 2, Y: 1, Z: 1},
	}
	pm := BuildClosedLoftMesh([][]math3d.Vec3{ring0, ring1}, 1, 0)
	if !pm.IsWatertight() {
		t.Fatalf("base loft mesh must be watertight")
	}
	baseVol := pm.Volume()

	rot := RotateMeshRodrigues(pm, math3d.Vec3{X: 1, Y: 1.5, Z: 0.5}, math3d.Vec3{Z: 1}, math.Pi/3)
	if !rot.IsWatertight() {
		t.Fatalf("rotated mesh must remain watertight")
	}
	if math.Abs(rot.Volume()-baseVol) > 1e-6 {
		t.Fatalf("rotated volume %g != base %g", rot.Volume(), baseVol)
	}

	mir := MirrorMeshY(pm)
	if !mir.IsWatertight() {
		t.Fatalf("mirrored mesh must remain watertight")
	}
	if math.Abs(mir.Volume()-baseVol) > 1e-6 {
		t.Fatalf("mirrored volume %g != base %g", mir.Volume(), baseVol)
	}
	bb := mir.ComputeBBox()
	if bb.Max.Y > -0.99 || bb.Min.Y < -2.01 {
		t.Fatalf("mirrored Y bounds unexpected: [%g, %g]", bb.Min.Y, bb.Max.Y)
	}
}
