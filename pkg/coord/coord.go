// Package coord implements Aperture's canonical aerospace coordinate systems and
// exact transformations:
//
//   - CAD  : +X aft (FS/STA), +Y right (BL), +Z up (WL), right-handed, SI meters.
//   - Body : FRD (AIAA/NASA), +X forward, +Y right, +Z down, right-handed.
//   - Stab : Body rotated by -alpha about +Yb.
//   - Wind : Stability rotated by +beta about +Zs (+Xw along airspeed vector).
//   - NED  : Local tangent North-East-Down, ZYX Euler (psi, theta, phi).
//   - ECEF : Earth-Centered Earth-Fixed (WGS-84).
//   - LLA  : Geodetic Latitude (rad), Longitude (rad), Altitude MSL/Ellipsoid (m).
package coord

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// WGS-84 Reference Ellipsoid constants (exact NGA/ICAO values).
const (
	WGS84A      = 6378137.0                   // Semi-major axis (m)
	WGS84InvF   = 298.257223563               // Inverse flattening
	WGS84F      = 1.0 / WGS84InvF             // Flattening
	WGS84B      = WGS84A * (1.0 - WGS84F)     // Semi-minor axis (m)
	WGS84E2     = WGS84F * (2.0 - WGS84F)     // First eccentricity squared
	WGS84EP2    = WGS84E2 / (1.0 - WGS84E2)   // Second eccentricity squared
	WGS84OmegaE = 7.292115e-5                 // Earth rotation rate (rad/s)
	WGS84GM     = 3.986004418e14              // Geocentric gravitational constant (m^3/s^2)
)

// LLA holds WGS-84 geodetic coordinates in SI units (radians, radians, meters).
type LLA struct {
	Lat float64 // Geodetic latitude (rad), [-pi/2, pi/2]
	Lon float64 // Geodetic longitude (rad), (-pi, pi]
	Alt float64 // Height above WGS-84 ellipsoid (m)
}

// CADToBodyPoint transforms a position from CAD (+X aft, +Y right, +Z up) to
// Body FRD (+X fwd, +Y right, +Z down) relative to refCAD (typically CG or MRC).
func CADToBodyPoint(pCAD, refCAD math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: -(pCAD.X - refCAD.X),
		Y: pCAD.Y - refCAD.Y,
		Z: -(pCAD.Z - refCAD.Z),
	}
}

// BodyToCADPoint transforms a position from Body FRD back to CAD coordinates.
func BodyToCADPoint(pBody, refCAD math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: refCAD.X - pBody.X,
		Y: refCAD.Y + pBody.Y,
		Z: refCAD.Z - pBody.Z,
	}
}

// CADToBodyVec transforms a free vector (force, velocity, normal) between CAD and Body FRD.
// The rotation is its own inverse (180 deg about +Y).
func CADToBodyVec(v math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{X: -v.X, Y: v.Y, Z: -v.Z}
}

// BodyToCADVec is the inverse of CADToBodyVec (identical involution).
func BodyToCADVec(v math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{X: -v.X, Y: v.Y, Z: -v.Z}
}

// AeroAngles computes true airspeed Va (m/s), angle of attack alpha (rad, +nose up),
// and sideslip beta (rad, +wind from right) from body-frame air-relative velocity (u, v, w).
func AeroAngles(velBody math3d.Vec3) (va, alpha, beta float64) {
	va = velBody.Norm()
	if va < 1e-12 {
		return 0, 0, 0
	}
	alpha = math.Atan2(velBody.Z, velBody.X)
	sBeta := velBody.Y / va
	if sBeta > 1.0 {
		sBeta = 1.0
	} else if sBeta < -1.0 {
		sBeta = -1.0
	}
	beta = math.Asin(sBeta)
	return va, alpha, beta
}

// DCMBodyToStab returns R_{s<-b}(alpha): rotation by -alpha about +Yb.
func DCMBodyToStab(alpha float64) math3d.Mat3 {
	sa, ca := math.Sincos(alpha)
	return math3d.Mat3{
		ca, 0, sa,
		0, 1, 0,
		-sa, 0, ca,
	}
}

// DCMStabToWind returns R_{w<-s}(beta): rotation by +beta about +Zs.
func DCMStabToWind(beta float64) math3d.Mat3 {
	sb, cb := math.Sincos(beta)
	return math3d.Mat3{
		cb, sb, 0,
		-sb, cb, 0,
		0, 0, 1,
	}
}

// DCMBodyToWind returns R_{w<-b}(alpha, beta) = R_{w<-s}(beta) * R_{s<-b}(alpha).
func DCMBodyToWind(alpha, beta float64) math3d.Mat3 {
	return DCMStabToWind(beta).Mul(DCMBodyToStab(alpha))
}

// DCMWindToBody returns R_{b<-w}(alpha, beta) = R_{w<-b}^T.
func DCMWindToBody(alpha, beta float64) math3d.Mat3 {
	return DCMBodyToWind(alpha, beta).Transpose()
}

// WindForcesToBody converts aerodynamic (Drag, Sideforce, Lift) in Wind frame
// (where F_wind = (-D, Y, -L)) to Body FRD forces (Fx, Fy, Fz).
func WindForcesToBody(drag, side, lift, alpha, beta float64) math3d.Vec3 {
	return DCMWindToBody(alpha, beta).MulVec(math3d.Vec3{X: -drag, Y: side, Z: -lift})
}

// BodyForcesToWind converts Body FRD aerodynamic forces (Fx, Fy, Fz) to (Drag, Sideforce, Lift).
func BodyForcesToWind(fBody math3d.Vec3, alpha, beta float64) (drag, side, lift float64) {
	fw := DCMBodyToWind(alpha, beta).MulVec(fBody)
	return -fw.X, fw.Y, -fw.Z
}

// LLAToECEF converts WGS-84 geodetic LLA (rad, rad, m) to ECEF (m).
func LLAToECEF(lla LLA) math3d.Vec3 {
	sLat, cLat := math.Sincos(lla.Lat)
	sLon, cLon := math.Sincos(lla.Lon)
	rn := WGS84A / math.Sqrt(1.0-WGS84E2*sLat*sLat)
	return math3d.Vec3{
		X: (rn + lla.Alt) * cLat * cLon,
		Y: (rn + lla.Alt) * cLat * sLon,
		Z: (rn*(1.0-WGS84E2) + lla.Alt) * sLat,
	}
}

// ECEFToLLA converts ECEF (m) to WGS-84 geodetic LLA (rad, rad, m) using
// Bowring's exact iterative refinement (converges to <1e-14 rad / <1e-9 m in <= 4 iterations).
func ECEFToLLA(ecef math3d.Vec3) LLA {
	lon := math.Atan2(ecef.Y, ecef.X)
	p := math.Hypot(ecef.X, ecef.Y)
	if p < 1e-12 {
		lat := 0.5 * math.Pi
		if ecef.Z < 0 {
			lat = -lat
		}
		return LLA{Lat: lat, Lon: 0, Alt: math.Abs(ecef.Z) - WGS84B}
	}
	// Initial Bowring estimate
	theta := math.Atan2(ecef.Z*WGS84A, p*WGS84B)
	sT, cT := math.Sincos(theta)
	lat := math.Atan2(
		ecef.Z+WGS84EP2*WGS84B*sT*sT*sT,
		p-WGS84E2*WGS84A*cT*cT*cT,
	)
	var rn float64
	for i := 0; i < 5; i++ {
		sLat := math.Sin(lat)
		rn = WGS84A / math.Sqrt(1.0-WGS84E2*sLat*sLat)
		nextLat := math.Atan2(ecef.Z+WGS84E2*rn*sLat, p)
		if math.Abs(nextLat-lat) < 1e-15 {
			lat = nextLat
			break
		}
		lat = nextLat
	}
	sLat, cLat := math.Sincos(lat)
	rn = WGS84A / math.Sqrt(1.0-WGS84E2*sLat*sLat)
	var alt float64
	if math.Abs(cLat) > 1e-10 {
		alt = p/cLat - rn
	} else {
		alt = ecef.Z/sLat - rn*(1.0-WGS84E2)
	}
	return LLA{Lat: lat, Lon: lon, Alt: alt}
}

// DCMECEFToNED returns the 3x3 rotation matrix transforming ECEF vectors to local NED
// at geodetic latitude lat (rad) and longitude lon (rad).
func DCMECEFToNED(lat, lon float64) math3d.Mat3 {
	sLat, cLat := math.Sincos(lat)
	sLon, cLon := math.Sincos(lon)
	return math3d.Mat3{
		-sLat * cLon, -sLat * sLon, cLat,
		-sLon, cLon, 0,
		-cLat * cLon, -cLat * sLon, -sLat,
	}
}

// DCMNEDToECEF returns the transpose of DCMECEFToNED.
func DCMNEDToECEF(lat, lon float64) math3d.Mat3 {
	return DCMECEFToNED(lat, lon).Transpose()
}

// ECEFToNED converts an ECEF position relative to refLLA into local tangent NED (m).
func ECEFToNED(pECEF math3d.Vec3, refLLA LLA) math3d.Vec3 {
	refECEF := LLAToECEF(refLLA)
	return DCMECEFToNED(refLLA.Lat, refLLA.Lon).MulVec(pECEF.Sub(refECEF))
}

// NEDToECEF converts a local tangent NED position (m) relative to refLLA into ECEF (m).
func NEDToECEF(pNED math3d.Vec3, refLLA LLA) math3d.Vec3 {
	refECEF := LLAToECEF(refLLA)
	return refECEF.Add(DCMNEDToECEF(refLLA.Lat, refLLA.Lon).MulVec(pNED))
}
