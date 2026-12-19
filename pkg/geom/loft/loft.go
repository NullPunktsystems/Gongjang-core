// Package loft provides domain-agnostic 3D Euler/radial/mirror geometric
// transforms and parametric bodies of revolution (Von Karman, tangent ogive,
// secant ogive, conical) for CAD lofting and mesh generation.
package loft

import (
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

const degToRad = math.Pi / 180.0

// RevolutionLaw identifies an analytical body-of-revolution profile law.
const (
	LawVonKarman    = "von_karman"
	LawTangentOgive = "tangent_ogive"
	LawSecantOgive  = "secant_ogive"
	LawConical      = "conical"
)

// RevolutionSection represents one circular cross-section station along +X.
type RevolutionSection struct {
	StationX float64 `json:"station_x"`
	Diameter float64 `json:"diameter"`
}

// RotatePointAboutEulerDeg rotates point p about pivot by Euler angles (Roll X,
// Pitch Y, Yaw Z) in degrees using R = Rz(yaw) * Ry(pitch) * Rx(roll).
func RotatePointAboutEulerDeg(p, pivot, rotDeg math3d.Vec3) math3d.Vec3 {
	if (rotDeg.X == 0 && rotDeg.Y == 0 && rotDeg.Z == 0) ||
		!rotDeg.IsFinite() || !p.IsFinite() || !pivot.IsFinite() {
		return p
	}
	rel := p.Sub(pivot)
	sx, cx := math.Sincos(rotDeg.X * degToRad)
	sy, cy := math.Sincos(rotDeg.Y * degToRad)
	sz, cz := math.Sincos(rotDeg.Z * degToRad)

	// Rx(roll)
	y1 := rel.Y*cx - rel.Z*sx
	z1 := rel.Y*sx + rel.Z*cx
	x1 := rel.X

	// Ry(pitch)
	x2 := x1*cy + z1*sy
	y2 := y1
	z2 := -x1*sy + z1*cy

	// Rz(yaw)
	return math3d.Vec3{
		X: x2*cz - y2*sz + pivot.X,
		Y: x2*sz + y2*cz + pivot.Y,
		Z: z2 + pivot.Z,
	}
}

// RotatePointAroundXAxisDeg rotates p by deg degrees about the longitudinal
// X-axis centerline passing through (pivotX, 0, 0).
func RotatePointAroundXAxisDeg(p math3d.Vec3, pivotX, deg float64) math3d.Vec3 {
	if math.Abs(deg) < 1e-12 || math.IsNaN(deg) || math.IsInf(deg, 0) || !p.IsFinite() {
		return p
	}
	s, c := math.Sincos(deg * degToRad)
	_ = pivotX // X coordinate is invariant under pure X-axis roll.
	return math3d.Vec3{
		X: p.X,
		Y: p.Y*c - p.Z*s,
		Z: p.Y*s + p.Z*c,
	}
}

// RadialRollAnglesDeg returns N evenly spaced roll angles [0, 360/N, ...] for
// radialCount >= 2, or [0] otherwise.
func RadialRollAnglesDeg(radialCount int) []float64 {
	if radialCount < 2 {
		return []float64{0}
	}
	angles := make([]float64, radialCount)
	step := 360.0 / float64(radialCount)
	for i := 0; i < radialCount; i++ {
		angles[i] = float64(i) * step
	}
	return angles
}

// MirrorPointY mirrors point p across the Y = 0 symmetry plane.
func MirrorPointY(p math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{X: p.X, Y: -p.Y, Z: p.Z}
}

// MirrorRingY mirrors a closed 3D ring across Y = 0 and reverses vertex order
// (keeping index 0 anchored) so outward normal winding is preserved.
func MirrorRingY(pts []math3d.Vec3) []math3d.Vec3 {
	n := len(pts)
	if n == 0 {
		return nil
	}
	out := make([]math3d.Vec3, n)
	out[0] = MirrorPointY(pts[0])
	for i := 1; i < n; i++ {
		out[i] = MirrorPointY(pts[n-i])
	}
	return out
}

// RevolutionRadiusAt evaluates the analytical body-of-revolution radius r(x)
// at axial station x in [0, lengthM] for baseRadiusM.
func RevolutionRadiusAt(law string, x, lengthM, baseRadiusM float64) float64 {
	if lengthM <= 1e-9 || baseRadiusM <= 1e-9 || x <= 0 ||
		math.IsNaN(x) || math.IsNaN(lengthM) || math.IsNaN(baseRadiusM) {
		return 0
	}
	if x >= lengthM {
		return baseRadiusM
	}
	L, R := lengthM, baseRadiusM
	lNorm := normalizeRevolutionLaw(law)
	switch lNorm {
	case LawConical:
		return R * (x / L)
	case LawTangentOgive:
		rho := (R*R + L*L) / (2.0 * R)
		dx := L - x
		rad := math.Max(0, rho*rho-dx*dx)
		return math.Max(0, math.Min(R, math.Sqrt(rad)+R-rho))
	case LawSecantOgive:
		rhoTan := (R*R + L*L) / (2.0 * R)
		rhoS := 1.5 * rhoTan
		chord := math.Hypot(L, R)
		cosArg := math.Max(-1.0, math.Min(1.0, chord/(2.0*rhoS)))
		alpha := math.Atan2(R, L) - math.Acos(cosArg)
		dx := rhoS*math.Cos(alpha) - x
		rad := math.Max(0, rhoS*rhoS-dx*dx)
		return math.Max(0, math.Min(R, math.Sqrt(rad)+rhoS*math.Sin(alpha)))
	default: // LawVonKarman (LD-Haack, C=0)
		cosT := math.Max(-1.0, math.Min(1.0, 1.0-2.0*x/L))
		theta := math.Acos(cosT)
		inner := math.Max(0, theta-0.5*math.Sin(2.0*theta))
		return math.Max(0, math.Min(R, (R/math.Sqrt(math.Pi))*math.Sqrt(inner)))
	}
}

func normalizeRevolutionLaw(law string) string {
	switch law {
	case LawVonKarman, LawTangentOgive, LawSecantOgive, LawConical:
		return law
	case "":
		return LawVonKarman
	}
	lNorm := strings.ToLower(strings.TrimSpace(law))
	if lNorm == "" {
		return LawVonKarman
	}
	return lNorm
}

// BuildRevolutionStations generates cosine-clustered axial stations along [0, lengthM]
// for a parametric body of revolution with base diameter baseDiaM.
func BuildRevolutionStations(law string, lengthM, baseDiaM float64, nStations int) []RevolutionSection {
	if lengthM <= 1e-4 || math.IsNaN(lengthM) || math.IsInf(lengthM, 0) {
		lengthM = 0.45
	}
	if baseDiaM <= 1e-4 || math.IsNaN(baseDiaM) || math.IsInf(baseDiaM, 0) {
		baseDiaM = 0.12
	}
	if nStations < 5 {
		nStations = 17
	}
	rBase := 0.5 * baseDiaM
	lNorm := normalizeRevolutionLaw(law)

	secs := make([]RevolutionSection, nStations)
	invNm1 := 1.0 / float64(nStations-1)
	halfL := 0.5 * lengthM

	switch lNorm {
	case LawConical:
		for i := 1; i < nStations; i++ {
			cosT := math.Cos(math.Pi * float64(i) * invNm1)
			t := 0.5 * (1.0 - cosT)
			secs[i] = RevolutionSection{
				StationX: t * lengthM,
				Diameter: t * baseDiaM,
			}
		}
	case LawTangentOgive:
		rho := (rBase*rBase + lengthM*lengthM) / (2.0 * rBase)
		rho2 := rho * rho
		rMinusRho := rBase - rho
		for i := 1; i < nStations; i++ {
			x := halfL * (1.0 - math.Cos(math.Pi*float64(i)*invNm1))
			dx := lengthM - x
			rad := rho2 - dx*dx
			if rad < 0 {
				rad = 0
			}
			r := math.Sqrt(rad) + rMinusRho
			if r < 0 {
				r = 0
			} else if r > rBase {
				r = rBase
			}
			secs[i] = RevolutionSection{StationX: x, Diameter: 2.0 * r}
		}
	case LawSecantOgive:
		rhoTan := (rBase*rBase + lengthM*lengthM) / (2.0 * rBase)
		rhoS := 1.5 * rhoTan
		rhoS2 := rhoS * rhoS
		chord := math.Hypot(lengthM, rBase)
		cosArg := chord / (2.0 * rhoS)
		if cosArg < -1.0 {
			cosArg = -1.0
		} else if cosArg > 1.0 {
			cosArg = 1.0
		}
		alpha := math.Atan2(rBase, lengthM) - math.Acos(cosArg)
		sinA, cosA := math.Sincos(alpha)
		xCenter := rhoS * cosA
		yCenter := rhoS * sinA
		for i := 1; i < nStations; i++ {
			x := halfL * (1.0 - math.Cos(math.Pi*float64(i)*invNm1))
			dx := xCenter - x
			rad := rhoS2 - dx*dx
			if rad < 0 {
				rad = 0
			}
			r := math.Sqrt(rad) + yCenter
			if r < 0 {
				r = 0
			} else if r > rBase {
				r = rBase
			}
			secs[i] = RevolutionSection{StationX: x, Diameter: 2.0 * r}
		}
	default: // LawVonKarman (LD-Haack, C=0): theta = pi*u directly since cos(theta) = 1 - 2x/L
		scaleDia := baseDiaM / math.Sqrt(math.Pi)
		for i := 1; i < nStations-1; i++ {
			theta := math.Pi * float64(i) * invNm1
			sinT, cosT := math.Sincos(theta)
			x := halfL * (1.0 - cosT)
			inner := theta - sinT*cosT // theta - 0.5*sin(2*theta)
			if inner < 0 {
				inner = 0
			}
			dia := scaleDia * math.Sqrt(inner)
			if dia > baseDiaM {
				dia = baseDiaM
			}
			secs[i] = RevolutionSection{StationX: x, Diameter: dia}
		}
		secs[nStations-1] = RevolutionSection{StationX: lengthM, Diameter: baseDiaM}
	}
	return secs
}
