// Package units defines Aperture's strict SI internal scalar types and
// lossless conversion functions for UI, CLI, MCP, and file-I/O boundaries.
//
// All physics, geometry, and simulation code MUST operate strictly in SI units:
// meter (m), kilogram (kg), second (s), radian (rad), kelvin (K), pascal (Pa),
// newton (N), newton-meter (N*m), watt (W), joule (J).
package units

import "math"

// UnitSystem controls presentation formatting at UI/CLI/MCP boundaries.
type UnitSystem uint8

const (
	SystemSI       UnitSystem = iota // m, m/s, kg, N, Pa, K, rad/deg
	SystemAviation                   // ft, kt, fpm, lbm, lbf, inHg, °C, deg
	SystemImperial                   // ft, ft/s, slug, lbf, psf, °R, deg
)

// String returns the canonical display name of the unit system.
func (u UnitSystem) String() string {
	switch u {
	case SystemSI:
		return "SI"
	case SystemAviation:
		return "Aviation"
	case SystemImperial:
		return "Imperial"
	default:
		return "Unknown"
	}
}

// Typed SI scalar aliases prevent accidental argument transposition in public APIs.
type (
	Meter        float64
	SquareMeter  float64
	CubicMeter   float64
	Second       float64
	Kilogram     float64
	Radian       float64
	Newton       float64
	NewtonMeter  float64
	Pascal       float64
	Kelvin       float64
	Watt         float64
	Joule        float64
	MeterPerS    float64
	RadPerS      float64
	KgPerCubicM  float64
)

// Exact international / NIST / ICAO standard conversion constants.
const (
	MetersPerFoot         = 0.3048
	MetersPerInch         = 0.0254
	MetersPerNauticalMile = 1852.0
	MetersPerKilometer    = 1000.0
	MetersPerMillimeter   = 0.001

	SquareMetersPerSquareFoot = MetersPerFoot * MetersPerFoot
	CubicMetersPerCubicFoot   = MetersPerFoot * MetersPerFoot * MetersPerFoot
	CubicMetersPerLiter       = 0.001
	CubicMetersPerUSGallon    = 0.003785411784

	KilogramsPerPoundMass = 0.45359237
	StandardGravity       = 9.80665 // m/s^2 (exact ISO 80000-3)
	NewtonsPerPoundForce  = KilogramsPerPoundMass * StandardGravity
	KilogramsPerSlug      = NewtonsPerPoundForce / MetersPerFoot

	MeterPerSecPerKnot      = MetersPerNauticalMile / 3600.0
	MeterPerSecPerFootPerS  = MetersPerFoot
	MeterPerSecPerFootPerM  = MetersPerFoot / 60.0
	MeterPerSecPerKmPerHour = 1000.0 / 3600.0

	PascalsPerAtmosphere = 101325.0
	PascalsPerBar        = 100000.0
	PascalsPerHectopascal = 100.0
	PascalsPerPSI        = NewtonsPerPoundForce / (MetersPerInch * MetersPerInch)
	PascalsPerPSF        = NewtonsPerPoundForce / SquareMetersPerSquareFoot
	PascalsPerInHg       = 3386.388666666667 // 0°C standard mercury

	NewtonMetersPerFootPound = NewtonsPerPoundForce * MetersPerFoot
	WattsPerHorsepower       = 745.69987158227022

	KgPerM3PerSlugPerFt3 = KilogramsPerSlug / CubicMetersPerCubicFoot

	RadPerDeg = math.Pi / 180.0
	DegPerRad = 180.0 / math.Pi

	KelvinOffsetCelsius = 273.15
)

// --- Length ---
func FeetToMeters(ft float64) float64           { return ft * MetersPerFoot }
func MetersToFeet(m float64) float64            { return m / MetersPerFoot }
func InchesToMeters(in float64) float64         { return in * MetersPerInch }
func MetersToInches(m float64) float64          { return m / MetersPerInch }
func MillimetersToMeters(mm float64) float64    { return mm * MetersPerMillimeter }
func MetersToMillimeters(m float64) float64     { return m / MetersPerMillimeter }
func NauticalMilesToMeters(nm float64) float64  { return nm * MetersPerNauticalMile }
func MetersToNauticalMiles(m float64) float64   { return m / MetersPerNauticalMile }

// --- Area & Volume ---
func SqFeetToSqMeters(ft2 float64) float64      { return ft2 * SquareMetersPerSquareFoot }
func SqMetersToSqFeet(m2 float64) float64       { return m2 / SquareMetersPerSquareFoot }
func CuFeetToCuMeters(ft3 float64) float64      { return ft3 * CubicMetersPerCubicFoot }
func CuMetersToCuFeet(m3 float64) float64       { return m3 / CubicMetersPerCubicFoot }
func USGallonsToCuMeters(gal float64) float64   { return gal * CubicMetersPerUSGallon }
func CuMetersToUSGallons(m3 float64) float64    { return m3 / CubicMetersPerUSGallon }
func LitersToCuMeters(l float64) float64        { return l * CubicMetersPerLiter }
func CuMetersToLiters(m3 float64) float64       { return m3 / CubicMetersPerLiter }

// --- Speed ---
func KnotsToMPS(kt float64) float64             { return kt * MeterPerSecPerKnot }
func MPSToKnots(mps float64) float64            { return mps / MeterPerSecPerKnot }
func FPSToMPS(fps float64) float64              { return fps * MeterPerSecPerFootPerS }
func MPSToFPS(mps float64) float64              { return mps / MeterPerSecPerFootPerS }
func FPMToMPS(fpm float64) float64              { return fpm * MeterPerSecPerFootPerM }
func MPSToFPM(mps float64) float64              { return mps / MeterPerSecPerFootPerM }
func KPHToMPS(kph float64) float64              { return kph * MeterPerSecPerKmPerHour }
func MPSToKPH(mps float64) float64              { return mps / MeterPerSecPerKmPerHour }

// --- Mass & Density ---
func LbmToKg(lbm float64) float64               { return lbm * KilogramsPerPoundMass }
func KgToLbm(kg float64) float64                { return kg / KilogramsPerPoundMass }
func SlugsToKg(slug float64) float64            { return slug * KilogramsPerSlug }
func KgToSlugs(kg float64) float64              { return kg / KilogramsPerSlug }
func SlugPerFt3ToKgPerM3(s float64) float64     { return s * KgPerM3PerSlugPerFt3 }
func KgPerM3ToSlugPerFt3(rho float64) float64   { return rho / KgPerM3PerSlugPerFt3 }

// --- Force, Moment & Power ---
func LbfToNewtons(lbf float64) float64          { return lbf * NewtonsPerPoundForce }
func NewtonsToLbf(n float64) float64            { return n / NewtonsPerPoundForce }
func FtLbfToNm(ftlbf float64) float64           { return ftlbf * NewtonMetersPerFootPound }
func NmToFtLbf(nm float64) float64              { return nm / NewtonMetersPerFootPound }
func HorsepowerToWatts(hp float64) float64      { return hp * WattsPerHorsepower }
func WattsToHorsepower(w float64) float64       { return w / WattsPerHorsepower }

// --- Pressure ---
func PSIToPa(psi float64) float64               { return psi * PascalsPerPSI }
func PaToPSI(pa float64) float64                { return pa / PascalsPerPSI }
func PSFToPa(psf float64) float64               { return psf * PascalsPerPSF }
func PaToPSF(pa float64) float64                { return pa / PascalsPerPSF }
func InHgToPa(inhg float64) float64             { return inhg * PascalsPerInHg }
func PaToInHg(pa float64) float64               { return pa / PascalsPerInHg }
func BarToPa(bar float64) float64               { return bar * PascalsPerBar }
func PaToBar(pa float64) float64                { return pa / PascalsPerBar }

// --- Temperature ---
func CelsiusToKelvin(c float64) float64         { return c + KelvinOffsetCelsius }
func KelvinToCelsius(k float64) float64         { return k - KelvinOffsetCelsius }
func FahrenheitToKelvin(f float64) float64      { return (f-32.0)*5.0/9.0 + KelvinOffsetCelsius }
func KelvinToFahrenheit(k float64) float64      { return (k-KelvinOffsetCelsius)*9.0/5.0 + 32.0 }
func RankineToKelvin(r float64) float64         { return r * 5.0 / 9.0 }
func KelvinToRankine(k float64) float64         { return k * 9.0 / 5.0 }

// --- Angle & Angular Rate ---
func DegToRad(deg float64) float64              { return deg * RadPerDeg }
func RadToDeg(rad float64) float64              { return rad * DegPerRad }
func RPMToRadPerS(rpm float64) float64          { return rpm * (2.0 * math.Pi / 60.0) }
func RadPerSToRPM(radps float64) float64        { return radps * (60.0 / (2.0 * math.Pi)) }

// WrapAnglePi wraps an angle in radians into (-pi, pi].
func WrapAnglePi(rad float64) float64 {
	r := math.Mod(rad+math.Pi, 2.0*math.Pi)
	if r <= 0 {
		r += 2.0 * math.Pi
	}
	return r - math.Pi
}

// WrapAngle2Pi wraps an angle in radians into [0, 2*pi).
func WrapAngle2Pi(rad float64) float64 {
	r := math.Mod(rad, 2.0*math.Pi)
	if r < 0 {
		r += 2.0 * math.Pi
	}
	return r
}
