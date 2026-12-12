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
		if cam.FOVDeg != 28.0 {
			t.Fatalf("DefaultIso().FOVDeg = %v, want 28.0", cam.FOVDeg)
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
