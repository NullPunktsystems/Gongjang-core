package coord

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestCADBodyRoundTrip(t *testing.T) {
	ref := math3d.Vec3{X: 7.5, Y: 0.0, Z: 0.2}
	pCAD := math3d.Vec3{X: 3.2, Y: 4.5, Z: 1.1}
	pBody := CADToBodyPoint(pCAD, ref)
	// pCAD.X < ref.X means forward of CG -> +X in Body FRD
	if pBody.X <= 0 || pBody.Y <= 0 || pBody.Z >= 0 {
		t.Fatalf("unexpected Body FRD signs: %+v", pBody)
	}
	back := BodyToCADPoint(pBody, ref)
	if back.Dist(pCAD) > 1e-15 {
		t.Fatalf("CAD<->Body round-trip error: %e", back.Dist(pCAD))
	}
}

func TestWindBodyRoundTrip(t *testing.T) {
	alpha := 8.5 * math.Pi / 180.0
	beta := -3.2 * math.Pi / 180.0
	d, y, l := 1250.0, -340.0, 28500.0

	fb := WindForcesToBody(d, y, l, alpha, beta)
	d2, y2, l2 := BodyForcesToWind(fb, alpha, beta)
	if math.Abs(d-d2) > 1e-11 || math.Abs(y-y2) > 1e-11 || math.Abs(l-l2) > 1e-11 {
		t.Fatalf("Wind<->Body force round-trip failed: (%g,%g,%g) vs (%g,%g,%g)", d2, y2, l2, d, y, l)
	}

	// Verify velocity in Wind frame aligns strictly along +Xw.
	vaWant := 250.0
	vBody := DCMWindToBody(alpha, beta).MulVec(math3d.Vec3{X: vaWant, Y: 0, Z: 0})
	va, a2, b2 := AeroAngles(vBody)
	if math.Abs(va-vaWant) > 1e-12 || math.Abs(a2-alpha) > 1e-14 || math.Abs(b2-beta) > 1e-14 {
		t.Fatalf("AeroAngles mismatch: got (%g,%g,%g), want (%g,%g,%g)", va, a2, b2, vaWant, alpha, beta)
	}
}

func TestWGS84LLAECEFNEDRoundTrip(t *testing.T) {
	cases := []LLA{
		{Lat: 0, Lon: 0, Alt: 0},
		{Lat: 34.9054 * math.Pi / 180, Lon: -117.8837 * math.Pi / 180, Alt: 12000.0}, // Edwards AFB
		{Lat: -33.8688 * math.Pi / 180, Lon: 151.2093 * math.Pi / 180, Alt: 500.0},
		{Lat: 89.999 * math.Pi / 180, Lon: 0.5, Alt: 20000.0},
	}
	for _, want := range cases {
		ecef := LLAToECEF(want)
		got := ECEFToLLA(ecef)
		if math.Abs(got.Lat-want.Lat) > 1e-14 || math.Abs(got.Lon-want.Lon) > 1e-14 || math.Abs(got.Alt-want.Alt) > 1e-8 {
			t.Fatalf("LLA<->ECEF round-trip mismatch: got %+v, want %+v", got, want)
		}
	}

	ref := LLA{Lat: 34.9054 * math.Pi / 180, Lon: -117.8837 * math.Pi / 180, Alt: 700.0}
	pNED := math3d.Vec3{X: 1500.0, Y: -2400.0, Z: -3200.0}
	pECEF := NEDToECEF(pNED, ref)
	backNED := ECEFToNED(pECEF, ref)
	if backNED.Dist(pNED) > 1e-9 {
		t.Fatalf("NED<->ECEF round-trip error: %e m", backNED.Dist(pNED))
	}
}
