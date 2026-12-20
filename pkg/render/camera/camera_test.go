package camera

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestDefaultIsoAndEmptyFitBBoxResetToOrigin(t *testing.T) {
	t.Parallel()

	t.Run("DefaultIso centers on world origin", func(t *testing.T) {
		t.Parallel()
		cam := DefaultIso()
		wantTarget := math3d.Vec3{X: 0, Y: 0, Z: 0}
		if cam.Target != wantTarget {
			t.Fatalf("DefaultIso().Target = %+v, want %+v", cam.Target, wantTarget)
		}
		if cam.Distance != 14.0 {
			t.Fatalf("DefaultIso().Distance = %v, want 14.0", cam.Distance)
		}
		if cam.OrthoHalfH != 6.5 {
			t.Fatalf("DefaultIso().OrthoHalfH = %v, want 6.5", cam.OrthoHalfH)
		}
		if cam.FOVDeg != 38.0 {
			t.Fatalf("DefaultIso().FOVDeg = %v, want 38.0", cam.FOVDeg)
		}
	})

	t.Run("FitBBox on empty bbox resets offset camera to origin", func(t *testing.T) {
		t.Parallel()
		cam := DefaultIso()
		cam.Target = math3d.Vec3{X: 8, Y: 2, Z: 1}
		cam.Distance = 42.0
		cam.OrthoHalfH = 19.0

		cam.FitBBox(math3d.EmptyBBox3())

		wantTarget := math3d.Vec3{X: 0, Y: 0, Z: 0}
		if cam.Target != wantTarget {
			t.Fatalf("FitBBox(empty).Target = %+v, want %+v", cam.Target, wantTarget)
		}
		if cam.Distance != 14.0 {
			t.Fatalf("FitBBox(empty).Distance = %v, want 14.0", cam.Distance)
		}
		if cam.OrthoHalfH != 6.5 {
			t.Fatalf("FitBBox(empty).OrthoHalfH = %v, want 6.5", cam.OrthoHalfH)
		}
	})
}

func TestBasisContinuousNearPoles(t *testing.T) {
	t.Parallel()

	yaws := []float64{-2.3, -1.1, 0, 0.7, math.Pi}
	for _, yaw := range yaws {
		cam := DefaultIso()
		cam.YawRad = yaw

		// Sweep smoothly from -maxPitch to +maxPitch in 0.5-degree steps,
		// crossing the old ±87.44 deg gimbal-roll discontinuity.
		const maxPitch = math.Pi/2 - 0.01
		const steps = 360
		var prevRight, prevUp, prevFwd = cam.Basis()
		for i := 0; i <= steps; i++ {
			pitch := -maxPitch + (2*maxPitch)*float64(i)/float64(steps)
			cam.PitchRad = pitch
			r, u, f := cam.Basis()

			if math.Abs(r.Norm()-1) > 1e-6 || math.Abs(u.Norm()-1) > 1e-6 || math.Abs(f.Norm()-1) > 1e-6 {
				t.Fatalf("yaw=%.2f pitch=%.4f: non-unit basis norms r=%v u=%v f=%v", yaw, pitch, r.Norm(), u.Norm(), f.Norm())
			}
			if math.Abs(r.Dot(u)) > 1e-6 || math.Abs(r.Dot(f)) > 1e-6 || math.Abs(u.Dot(f)) > 1e-6 {
				t.Fatalf("yaw=%.2f pitch=%.4f: non-orthogonal basis", yaw, pitch)
			}
			if i > 0 {
				if r.Dot(prevRight) < 0.999 {
					t.Fatalf("yaw=%.2f pitch=%.4f: right vector discontinuity dot=%.6f", yaw, pitch, r.Dot(prevRight))
				}
				if u.Dot(prevUp) < 0.99 {
					t.Fatalf("yaw=%.2f pitch=%.4f: up vector discontinuity dot=%.6f", yaw, pitch, u.Dot(prevUp))
				}
				if f.Dot(prevFwd) < 0.99 {
					t.Fatalf("yaw=%.2f pitch=%.4f: fwd vector discontinuity dot=%.6f", yaw, pitch, f.Dot(prevFwd))
				}
			}
			prevRight, prevUp, prevFwd = r, u, f
		}
	}
}

func TestZoomInteriorFlyThroughAndClamps(t *testing.T) {
	t.Parallel()

	t.Run("perspective clamps to 0.12m and 250m", func(t *testing.T) {
		t.Parallel()
		cam := DefaultIso()
		cam.Zoom(0.0001)
		if cam.Distance != 0.12 {
			t.Fatalf("Zoom min distance = %v, want 0.12", cam.Distance)
		}
		if cam.OrthoHalfH != 0.06 {
			t.Fatalf("Zoom min ortho half-height = %v, want 0.06", cam.OrthoHalfH)
		}
		cam.Zoom(10000.0)
		if cam.Distance != 250.0 {
			t.Fatalf("Zoom max distance = %v, want 250.0", cam.Distance)
		}
		if cam.OrthoHalfH != 150.0 {
			t.Fatalf("Zoom max ortho half-height = %v, want 150.0", cam.OrthoHalfH)
		}
	})

	t.Run("perspective close zoom dollies target forward along view ray", func(t *testing.T) {
		t.Parallel()
		cam := DefaultIso()
		cam.Distance = 0.40
		origTarget := cam.Target
		origEye := cam.Eye()
		_, _, fwd := cam.Basis()

		cam.Zoom(0.85)
		deltaTarget := cam.Target.Sub(origTarget)
		if proj := deltaTarget.Dot(fwd); proj <= 0.05 {
			t.Fatalf("expected Target to dolly forward along fwd, dot=%.4f delta=%+v", proj, deltaTarget)
		}
		if cam.Distance >= 0.40 || cam.Distance < 0.12 {
			t.Fatalf("expected Distance in [0.12, 0.40), got %.4f", cam.Distance)
		}
		deltaEye := cam.Eye().Sub(origEye)
		if deltaEye.Dot(fwd) <= 0.10 {
			t.Fatalf("expected Eye to advance inside along fwd, dot=%.4f", deltaEye.Dot(fwd))
		}

		// Continued zoom-in at 0.12m keeps dollying smoothly into hollow interior
		cam.Distance = 0.12
		tBefore := cam.Target
		cam.Zoom(0.85)
		if cam.Distance != 0.12 {
			t.Fatalf("expected Distance clamped at 0.12, got %.4f", cam.Distance)
		}
		if step := cam.Target.Sub(tBefore).Dot(fwd); math.Abs(step-0.06) > 1e-6 {
			t.Fatalf("expected 0.06m interior dolly step at 0.12m, got %.6f", step)
		}

		// Zooming out from 0.12m increases Distance without dollying Target
		tOut := cam.Target
		cam.Zoom(1.20)
		if cam.Target != tOut {
			t.Fatalf("zoom out must not dolly Target: got %+v, want %+v", cam.Target, tOut)
		}
		if cam.Distance <= 0.12 {
			t.Fatalf("zoom out must increase Distance from 0.12, got %.4f", cam.Distance)
		}
	})

	t.Run("orthographic zoom does not dolly target", func(t *testing.T) {
		t.Parallel()
		cam := DefaultIso()
		cam.Proj = Orthographic
		cam.Distance = 0.25
		origTarget := cam.Target
		cam.Zoom(0.80)
		if cam.Target != origTarget {
			t.Fatalf("orthographic zoom must not dolly Target: got %+v, want %+v", cam.Target, origTarget)
		}
	})
}

func TestProjMatrixAdaptiveNearPlane(t *testing.T) {
	t.Parallel()

	// Helper: returns NDC depth cz/cw for a view-space point at (0, 0, -z).
	ndcDepth := func(m Mat4, z float32) float32 {
		_, _, cz, cw := m.TransformPoint(0, 0, -z)
		return cz / cw
	}

	// Far distance: near stays at 0.05m so z=0.02m is behind near (depth < 0).
	camFar := DefaultIso()
	camFar.Distance = 20.0
	pFar := camFar.ProjMatrix(16.0 / 9.0)
	if d := ndcDepth(pFar, 0.02); d >= 0 {
		t.Fatalf("expected z=0.02m behind near=0.05m at dist=20m, got ndcZ=%v", d)
	}
	if d := ndcDepth(pFar, 0.05); math.Abs(float64(d)) > 1e-4 {
		t.Fatalf("expected z=0.05m at near plane (ndcZ~0), got %v", d)
	}

	// Interior close distance: near adapts down to 0.015m so z=0.02m is inside [0, 1].
	camClose := DefaultIso()
	camClose.Distance = 0.12
	pClose := camClose.ProjMatrix(16.0 / 9.0)
	if d := ndcDepth(pClose, 0.015); math.Abs(float64(d)) > 1e-4 {
		t.Fatalf("expected z=0.015m at adapted near plane (ndcZ~0), got %v", d)
	}
	if d := ndcDepth(pClose, 0.02); d <= 0 || d >= 1 {
		t.Fatalf("expected z=0.02m visible inside clip range (0,1) at dist=0.12m, got ndcZ=%v", d)
	}
}

func TestCameraNaNInfAndInvalidFOVGuards(t *testing.T) {
	t.Parallel()

	cam := DefaultIso()
	orig := cam
	cam.Orbit(math.NaN(), 0.1)
	cam.Orbit(0.1, math.Inf(1))
	cam.Pan(math.NaN(), 0.1)
	cam.PanWorld(math.Inf(-1), 0.1)
	cam.Zoom(math.NaN())
	cam.Zoom(math.Inf(1))
	cam.Zoom(-1.0)
	if cam != orig {
		t.Fatalf("NaN/Inf/invalid inputs mutated camera: got %+v, want %+v", cam, orig)
	}

	cam.FOVDeg = 180.0
	pm := cam.ProjMatrix(math.NaN())
	for i, v := range pm {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("ProjMatrix produced non-finite entry [%d]=%v", i, v)
		}
	}
	_, dir := cam.RayFromNDC(0.5, -0.5, 0)
	if math.IsNaN(dir.X) || math.IsNaN(dir.Y) || math.IsNaN(dir.Z) || math.Abs(dir.Norm()-1.0) > 1e-6 {
		t.Fatalf("RayFromNDC returned invalid direction: %+v", dir)
	}
	wpp := cam.WorldPerPixel(0, 0)
	if math.IsNaN(wpp) || math.IsInf(wpp, 0) || wpp <= 0 {
		t.Fatalf("WorldPerPixel returned invalid value: %v", wpp)
	}
}

func TestFitBBoxAspect28DegFOV(t *testing.T) {
	t.Parallel()

	bb := math3d.BBox3{
		Min: math3d.Vec3{X: -2, Y: -1, Z: -0.5},
		Max: math3d.Vec3{X: 4, Y: 3, Z: 1.5},
	}
	corners := [8]math3d.Vec3{
		{X: bb.Min.X, Y: bb.Min.Y, Z: bb.Min.Z},
		{X: bb.Max.X, Y: bb.Min.Y, Z: bb.Min.Z},
		{X: bb.Max.X, Y: bb.Max.Y, Z: bb.Min.Z},
		{X: bb.Min.X, Y: bb.Max.Y, Z: bb.Min.Z},
		{X: bb.Min.X, Y: bb.Min.Y, Z: bb.Max.Z},
		{X: bb.Max.X, Y: bb.Min.Y, Z: bb.Max.Z},
		{X: bb.Max.X, Y: bb.Max.Y, Z: bb.Max.Z},
		{X: bb.Min.X, Y: bb.Max.Y, Z: bb.Max.Z},
	}

	for _, aspect := range []float64{16.0 / 9.0, 1.0, 0.55} {
		cam := DefaultIso()
		cam.FOVDeg = 28.0
		cam.FitBBoxAspect(bb, aspect)

		vp := cam.ViewProj(aspect)
		for i, c := range corners {
			cx, cy, cz, cw := vp.TransformPoint(float32(c.X), float32(c.Y), float32(c.Z))
			if cw <= 0 {
				t.Fatalf("aspect=%.2f corner %d behind camera (cw=%v)", aspect, i, cw)
			}
			ndcX := math.Abs(float64(cx / cw))
			ndcY := math.Abs(float64(cy / cw))
			ndcZ := float64(cz / cw)
			if ndcX > 0.98 || ndcY > 0.98 || ndcZ <= 0 || ndcZ >= 1 {
				t.Fatalf("aspect=%.2f corner %d outside padded frustum: ndc=(%.3f, %.3f, %.3f)", aspect, i, ndcX, ndcY, ndcZ)
			}
		}
	}
}

func TestZoomAtCursorWorldPointInvariance(t *testing.T) {
	t.Parallel()

	const aspect = 16.0 / 9.0
	const ndcX, ndcY = 0.45, -0.35

	projectNDC := func(cam State, pt math3d.Vec3) (float64, float64) {
		vp := cam.ViewProj(aspect)
		cx, cy, _, cw := vp.TransformPoint(float32(pt.X), float32(pt.Y), float32(pt.Z))
		return float64(cx / cw), float64(cy / cw)
	}

	for _, tc := range []struct {
		name   string
		proj   Projection
		factor float64
	}{
		{"persp_in", Perspective, 0.72},
		{"persp_out", Perspective, 1.35},
		{"ortho_in", Orthographic, 0.72},
		{"ortho_out", Orthographic, 1.35},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cam := DefaultIso()
			cam.Proj = tc.proj
			r, u, _ := cam.Basis()
			var worldPt math3d.Vec3
			if tc.proj == Orthographic {
				worldPt = cam.Target.Add(r.Scale(ndcX * aspect * cam.OrthoHalfH)).Add(u.Scale(ndcY * cam.OrthoHalfH))
			} else {
				hh := cam.Distance * math.Tan(cam.FOVDeg*math.Pi/360.0)
				worldPt = cam.Target.Add(r.Scale(ndcX * aspect * hh)).Add(u.Scale(ndcY * hh))
			}

			bx, by := projectNDC(cam, worldPt)
			if math.Abs(bx-ndcX) > 1e-4 || math.Abs(by-ndcY) > 1e-4 {
				t.Fatalf("pre-zoom NDC mismatch: got (%.5f, %.5f) want (%.5f, %.5f)", bx, by, ndcX, ndcY)
			}

			cam.ZoomAtCursor(ndcX, ndcY, tc.factor, aspect)

			ax, ay := projectNDC(cam, worldPt)
			if math.Abs(ax-ndcX) > 1e-4 || math.Abs(ay-ndcY) > 1e-4 {
				t.Fatalf("post-zoom NDC drifted: got (%.5f, %.5f) want (%.5f, %.5f)", ax, ay, ndcX, ndcY)
			}
		})
	}

	// NaN/Inf/invalid guards must not mutate camera.
	cam := DefaultIso()
	orig := cam
	cam.ZoomAtCursor(math.NaN(), 0, 0.8, aspect)
	cam.ZoomAtCursor(0, math.Inf(1), 0.8, aspect)
	cam.ZoomAtCursor(0, 0, -0.5, aspect)
	if cam != orig {
		t.Fatalf("invalid ZoomAtCursor inputs mutated camera: got %+v want %+v", cam, orig)
	}
}

func TestOffsetViewProjRayAndZoomRoundTrip(t *testing.T) {
	t.Parallel()

	const aspect = 16.0 / 9.0
	offsets := [][2]float64{
		{0.18, 0.0},
		{-0.22, 0.12},
		{0.35, -0.25},
	}
	ndcSamples := [][2]float64{
		{0.0, 0.0},
		{0.42, -0.31},
		{-0.65, 0.50},
	}

	for _, proj := range []Projection{Perspective, Orthographic} {
		for _, off := range offsets {
			cam := DefaultIso()
			cam.Proj = proj
			cam.OffsetX = off[0]
			cam.OffsetY = off[1]

			vp := cam.ViewProj(aspect)
			// Verify Target projects to (+2*OffsetX, +2*OffsetY).
			tcx, tcy, _, tcw := vp.TransformPoint(float32(cam.Target.X), float32(cam.Target.Y), float32(cam.Target.Z))
			wantTX, wantTY := off[0]*2.0, off[1]*2.0
			if math.Abs(float64(tcx/tcw)-wantTX) > 1e-4 || math.Abs(float64(tcy/tcw)-wantTY) > 1e-4 {
				t.Fatalf("proj=%v off=%v target projected to (%.5f, %.5f), want (%.5f, %.5f)",
					proj, off, float64(tcx/tcw), float64(tcy/tcw), wantTX, wantTY)
			}

			// Verify ViewProj + RayFromNDC round-trip across multiple NDC samples.
			for _, pt := range ndcSamples {
				orig, dir := cam.RayFromNDC(pt[0], pt[1], aspect)
				worldPt := orig.Add(dir.Scale(cam.Distance))
				cx, cy, _, cw := vp.TransformPoint(float32(worldPt.X), float32(worldPt.Y), float32(worldPt.Z))
				gotX, gotY := float64(cx/cw), float64(cy/cw)
				if math.Abs(gotX-pt[0]) > 1e-4 || math.Abs(gotY-pt[1]) > 1e-4 {
					t.Fatalf("proj=%v off=%v ndc=%v round-trip got (%.5f, %.5f)",
						proj, off, pt, gotX, gotY)
				}
			}

			// Verify ZoomAtCursor invariance under non-zero OffsetX/OffsetY.
			orig, dir := cam.RayFromNDC(0.30, -0.20, aspect)
			_, _, fwd := cam.Basis()
			denom := dir.Dot(fwd)
			tHit := cam.Target.Sub(orig).Dot(fwd) / denom
			anchor := orig.Add(dir.Scale(tHit))

			cam.ZoomAtCursor(0.30, -0.20, 0.75, aspect)
			vp2 := cam.ViewProj(aspect)
			cx, cy, _, cw := vp2.TransformPoint(float32(anchor.X), float32(anchor.Y), float32(anchor.Z))
			if math.Abs(float64(cx/cw)-0.30) > 1e-4 || math.Abs(float64(cy/cw)-(-0.20)) > 1e-4 {
				t.Fatalf("proj=%v off=%v ZoomAtCursor drifted anchor to (%.5f, %.5f), want (0.30, -0.20)",
					proj, off, float64(cx/cw), float64(cy/cw))
			}
		}
	}

	// Non-finite OffsetX/OffsetY must produce finite ProjMatrix.
	cam := DefaultIso()
	cam.OffsetX = math.NaN()
	cam.OffsetY = math.Inf(1)
	pm := cam.ProjMatrix(aspect)
	for i, v := range pm {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("ProjMatrix with non-finite offset produced invalid [%d]=%v", i, v)
		}
	}
}
