package partplans

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func makeNACA0012Loop(nHalf int) []math3d.Vec2 {
	pts := make([]math3d.Vec2, 0, 2*nHalf)
	yt := func(x float64) float64 {
		return 5.0 * 0.12 * (0.2969*math.Sqrt(x) - 0.1260*x - 0.3516*x*x + 0.2843*x*x*x - 0.1036*x*x*x*x)
	}
	for i := 0; i < nHalf; i++ {
		u := float64(i) / float64(nHalf-1)
		x := 0.5 * (1.0 - math.Cos(math.Pi*u))
		pts = append(pts, math3d.Vec2{X: x, Y: yt(x)})
	}
	for i := nHalf - 2; i >= 1; i-- {
		u := float64(i) / float64(nHalf-1)
		x := 0.5 * (1.0 - math.Cos(math.Pi*u))
		pts = append(pts, math3d.Vec2{X: x, Y: -yt(x)})
	}
	return pts
}

func TestSliceFoilRibs_1to1MMAndSparCutouts(t *testing.T) {
	t.Parallel()

	loop := makeNACA0012Loop(16) // 30 vertices >= 20
	contours := SliceFoilRibs([]FoilRibSpec{
		{
			Label:         "ROOT_RIB",
			ChordMM:       400.0,
			ProfilePts:    loop,
			OffsetXMM:     10.0,
			OffsetYMM:     50.0,
			FrontSparFrac: 0.25,
			RearSparFrac:  0.65,
			SparWidthMM:   12.0,
		},
	})
	if len(contours) != 3 {
		t.Fatalf("expected 3 contours (1 OML + 2 spar cutouts), got %d", len(contours))
	}
	oml := contours[0]
	if oml.Layer != "OML" || !oml.Closed || len(oml.Points) < 20 {
		t.Fatalf("unexpected OML contour: layer=%q closed=%v pts=%d", oml.Layer, oml.Closed, len(oml.Points))
	}
	minX, maxX := math.Inf(1), math.Inf(-1)
	for _, p := range oml.Points {
		if p.X < minX {
			minX = p.X
		}
		if p.X > maxX {
			maxX = p.X
		}
	}
	if math.Abs((maxX-minX)-400.0) > 1e-6 {
		t.Errorf("1:1 rib chord = %.4f mm, want 400.0 mm", maxX-minX)
	}
	for i := 1; i <= 2; i++ {
		if contours[i].Layer != "CUTOUT" || !contours[i].Closed || len(contours[i].Points) != 4 {
			t.Errorf("spar cutout %d invalid: %+v", i, contours[i])
		}
	}
}

func TestSliceBodyBulkheads_1to1MMAndInnerLightening(t *testing.T) {
	t.Parallel()

	const (
		nPts    = 24
		radiusM = 0.25 // 500 mm diameter
	)
	ring := make([]math3d.Vec3, nPts)
	for i := 0; i < nPts; i++ {
		th := 2.0 * math.Pi * float64(i) / float64(nPts)
		ring[i] = math3d.Vec3{X: 1.5, Y: radiusM * math.Cos(th), Z: radiusM * math.Sin(th)}
	}

	contours := SliceBodyBulkheads([]BulkheadRingSpec{
		{
			Label:           "FS_1500",
			Ring3D:          ring,
			WallThicknessMM: 12.0,
			OffsetXMM:       300.0,
			OffsetYMM:       0.0,
		},
	})
	if len(contours) != 2 {
		t.Fatalf("expected 2 contours (OML + INNER cutout), got %d", len(contours))
	}
	oml, inner := contours[0], contours[1]
	if oml.Layer != "OML" || !oml.Closed || len(oml.Points) != nPts {
		t.Fatalf("unexpected bulkhead OML: layer=%q closed=%v pts=%d", oml.Layer, oml.Closed, len(oml.Points))
	}
	if inner.Layer != "CUTOUT" || !inner.Closed || len(inner.Points) != nPts {
		t.Fatalf("unexpected bulkhead INNER: layer=%q closed=%v pts=%d", inner.Layer, inner.Closed, len(inner.Points))
	}
	minX, maxX := math.Inf(1), math.Inf(-1)
	for _, p := range oml.Points {
		if p.X < minX {
			minX = p.X
		}
		if p.X > maxX {
			maxX = p.X
		}
	}
	if math.Abs((maxX-minX)-500.0) > 1e-6 {
		t.Errorf("1:1 bulkhead diameter = %.4f mm, want 500.0 mm", maxX-minX)
	}
}
