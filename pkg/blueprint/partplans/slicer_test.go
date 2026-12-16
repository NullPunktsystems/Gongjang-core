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

func rotateVec3ZY(p math3d.Vec3, yawDeg, pitchDeg float64) math3d.Vec3 {
	// Pitch around Y, then yaw around Z.
	pr := pitchDeg * math.Pi / 180.0
	cp, sp := math.Cos(pr), math.Sin(pr)
	x1 := p.X*cp + p.Z*sp
	y1 := p.Y
	z1 := -p.X*sp + p.Z*cp

	yr := yawDeg * math.Pi / 180.0
	cy, sy := math.Cos(yr), math.Sin(yr)
	return math3d.Vec3{
		X: x1*cy - y1*sy,
		Y: x1*sy + y1*cy,
		Z: z1,
	}
}

func contourSpanMM(pts []math3d.Vec2) (w, h float64) {
	minX, maxX := math.Inf(1), math.Inf(-1)
	minY, maxY := math.Inf(1), math.Inf(-1)
	for _, p := range pts {
		if p.X < minX {
			minX = p.X
		}
		if p.X > maxX {
			maxX = p.X
		}
		if p.Y < minY {
			minY = p.Y
		}
		if p.Y > maxY {
			maxY = p.Y
		}
	}
	return maxX - minX, maxY - minY
}

func TestSliceBodyBulkheads_RotatedBodyLocalPlane(t *testing.T) {
	t.Parallel()

	const (
		nPts    = 36
		radiusM = 0.25 // 500 mm diameter
		wallMM  = 12.0
	)
	baseRing := make([]math3d.Vec3, nPts)
	for i := range nPts {
		th := 2.0 * math.Pi * float64(i) / float64(nPts)
		baseRing[i] = math3d.Vec3{X: 1.5, Y: radiusM * math.Cos(th), Z: radiusM * math.Sin(th)}
	}

	cases := []struct {
		name     string
		yawDeg   float64
		pitchDeg float64
	}{
		{name: "yaw_90_xz_plane", yawDeg: 90, pitchDeg: 0},
		{name: "pitch_35_yaw_40", yawDeg: 40, pitchDeg: 35},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rotated := make([]math3d.Vec3, nPts)
			for i, p := range baseRing {
				rotated[i] = rotateVec3ZY(p, tc.yawDeg, tc.pitchDeg)
			}
			contours := SliceBodyBulkheads([]BulkheadRingSpec{
				{
					Label:           "ROT_BH",
					Ring3D:          rotated,
					WallThicknessMM: wallMM,
					OffsetXMM:       100.0,
					OffsetYMM:       50.0,
				},
			})
			if len(contours) != 2 {
				t.Fatalf("expected 2 contours (OML + INNER), got %d", len(contours))
			}
			oml, inner := contours[0], contours[1]
			if oml.Layer != "OML" || !oml.Closed {
				t.Fatalf("unexpected OML: layer=%q closed=%v", oml.Layer, oml.Closed)
			}
			if inner.Layer != "CUTOUT" || !inner.Closed {
				t.Fatalf("unexpected INNER: layer=%q closed=%v", inner.Layer, inner.Closed)
			}
			w, h := contourSpanMM(oml.Points)
			if math.Abs(w-500.0) > 1.0 || math.Abs(h-500.0) > 1.0 {
				t.Errorf("rotated bulkhead local-plane OML span = (%.3f, %.3f) mm, want ~(500, 500) mm", w, h)
			}
			iw, ih := contourSpanMM(inner.Points)
			wantInner := 500.0 - 2.0*wallMM
			if math.Abs(iw-wantInner) > 1.0 || math.Abs(ih-wantInner) > 1.0 {
				t.Errorf("rotated bulkhead INNER span = (%.3f, %.3f) mm, want ~(%.1f, %.1f) mm", iw, ih, wantInner, wantInner)
			}
		})
	}
}

func TestSliceBodyBulkheads_OpenLoopCanopyArch(t *testing.T) {
	t.Parallel()

	// Semicircular canopy arch (0..180 deg, width 800 mm, height 400 mm), pitched 25 deg.
	const (
		nPts    = 19
		radiusM = 0.40
	)
	arch := make([]math3d.Vec3, nPts)
	for i := range nPts {
		th := math.Pi * float64(i) / float64(nPts-1)
		p := math3d.Vec3{X: 2.0, Y: radiusM * math.Cos(th), Z: radiusM * math.Sin(th)}
		arch[i] = rotateVec3ZY(p, 0, 25)
	}

	contours := SliceBodyBulkheads([]BulkheadRingSpec{
		{
			Label:           "CANOPY_ARCH_01",
			Ring3D:          arch,
			WallThicknessMM: 12.0,
			OffsetXMM:       200.0,
			OffsetYMM:       100.0,
			OpenLoop:        true,
		},
	})
	if len(contours) != 1 {
		t.Fatalf("OpenLoop canopy arch must emit exactly 1 OML contour (zero bogus inner cutout rings), got %d: %+v", len(contours), contours)
	}
	oml := contours[0]
	if oml.Layer != "OML" || oml.Closed || len(oml.Points) != nPts {
		t.Fatalf("unexpected OpenLoop OML contour: layer=%q closed=%v pts=%d", oml.Layer, oml.Closed, len(oml.Points))
	}
	w, h := contourSpanMM(oml.Points)
	if math.Abs(w-800.0) > 1e-3 || math.Abs(h-400.0) > 1e-3 {
		t.Errorf("OpenLoop canopy arch 1:1 span = (%.3f, %.3f) mm, want (800.0, 400.0) mm", w, h)
	}
}
