package units

import (
	"math"
	"testing"
)

func assertClose(t *testing.T, name string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s: got %.15g, want %.15g (diff %.3e > tol %.3e)", name, got, want, math.Abs(got-want), tol)
	}
}

func TestRoundTripConversions(t *testing.T) {
	const tol = 1e-12
	cases := []struct {
		name  string
		in    float64
		toSI  func(float64) float64
		fromSI func(float64) float64
	}{
		{"ft<->m", 35000.0, FeetToMeters, MetersToFeet},
		{"in<->m", 123.45, InchesToMeters, MetersToInches},
		{"mm<->m", 250.0, MillimetersToMeters, MetersToMillimeters},
		{"nm<->m", 500.0, NauticalMilesToMeters, MetersToNauticalMiles},
		{"ft2<->m2", 300.0, SqFeetToSqMeters, SqMetersToSqFeet},
		{"ft3<->m3", 45.0, CuFeetToCuMeters, CuMetersToCuFeet},
		{"gal<->m3", 120.0, USGallonsToCuMeters, CuMetersToUSGallons},
		{"L<->m3", 500.0, LitersToCuMeters, CuMetersToLiters},
		{"kt<->mps", 450.0, KnotsToMPS, MPSToKnots},
		{"fps<->mps", 800.0, FPSToMPS, MPSToFPS},
		{"fpm<->mps", 2500.0, FPMToMPS, MPSToFPM},
		{"kph<->mps", 900.0, KPHToMPS, MPSToKPH},
		{"lbm<->kg", 25000.0, LbmToKg, KgToLbm},
		{"slug<->kg", 750.0, SlugsToKg, KgToSlugs},
		{"slug/ft3<->kg/m3", 0.0023769, SlugPerFt3ToKgPerM3, KgPerM3ToSlugPerFt3},
		{"lbf<->N", 29000.0, LbfToNewtons, NewtonsToLbf},
		{"ft-lbf<->Nm", 1500.0, FtLbfToNm, NmToFtLbf},
		{"hp<->W", 180.0, HorsepowerToWatts, WattsToHorsepower},
		{"psi<->Pa", 14.6959, PSIToPa, PaToPSI},
		{"psf<->Pa", 2116.22, PSFToPa, PaToPSF},
		{"inHg<->Pa", 29.92, InHgToPa, PaToInHg},
		{"bar<->Pa", 1.01325, BarToPa, PaToBar},
		{"C<->K", 15.0, CelsiusToKelvin, KelvinToCelsius},
		{"F<->K", 59.0, FahrenheitToKelvin, KelvinToFahrenheit},
		{"R<->K", 518.67, RankineToKelvin, KelvinToRankine},
		{"deg<->rad", 45.0, DegToRad, RadToDeg},
		{"rpm<->rad/s", 2700.0, RPMToRadPerS, RadPerSToRPM},
	}
	for _, tc := range cases {
		si := tc.toSI(tc.in)
		back := tc.fromSI(si)
		assertClose(t, tc.name, back, tc.in, math.Abs(tc.in)*tol+tol)
	}
}

func TestPhysicalCheckpoints(t *testing.T) {
	assertClose(t, "15C->K", CelsiusToKelvin(15.0), 288.15, 1e-12)
	assertClose(t, "59F->K", FahrenheitToKelvin(59.0), 288.15, 1e-12)
	assertClose(t, "518.67R->K", RankineToKelvin(518.67), 288.15, 1e-12)
	assertClose(t, "1 slug/ft3", SlugPerFt3ToKgPerM3(0.0023769), 1.2250, 1e-4)
	assertClose(t, "180 deg", DegToRad(180.0), math.Pi, 1e-15)
	assertClose(t, "WrapAnglePi(-3pi/2)", WrapAnglePi(-1.5*math.Pi), 0.5*math.Pi, 1e-14)
	assertClose(t, "WrapAngle2Pi(-pi/2)", WrapAngle2Pi(-0.5*math.Pi), 1.5*math.Pi, 1e-14)
}
