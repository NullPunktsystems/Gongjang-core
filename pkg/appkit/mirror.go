package appkit

import (
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// MirrorPlane selects the reflection plane for 3D CAD mirror operations.
type MirrorPlane string

const (
	MirrorPlaneX MirrorPlane = "X" // Fore <-> Aft across X = pivotX
	MirrorPlaneY MirrorPlane = "Y" // Left <-> Right across Y = pivotY (typically 0)
	MirrorPlaneZ MirrorPlane = "Z" // Top <-> Bottom across Z = pivotZ (typically 0)
)

// ParseMirrorPlane normalizes a plane string ("x", "y", "z"), defaulting to MirrorPlaneY.
func ParseMirrorPlane(raw string) MirrorPlane {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "X":
		return MirrorPlaneX
	case "Z":
		return MirrorPlaneZ
	default:
		return MirrorPlaneY
	}
}

func normalizeMirrorAngleDeg(deg float64) float64 {
	if math.IsNaN(deg) || math.IsInf(deg, 0) {
		return 0
	}
	deg = math.Mod(deg, 360.0)
	if deg > 180.0 {
		deg -= 360.0
	} else if deg <= -180.0 {
		deg += 360.0
	}
	if deg == 0 {
		return 0
	}
	return deg
}

// MirrorPoint reflects pt across plane positioned at pivotCoord along the plane's normal axis.
func MirrorPoint(pt math3d.Vec3, plane MirrorPlane, pivotCoord float64) math3d.Vec3 {
	if math.IsNaN(pivotCoord) || math.IsInf(pivotCoord, 0) {
		pivotCoord = 0
	}
	out := pt
	switch plane {
	case MirrorPlaneX:
		out.X = 2*pivotCoord - pt.X
	case MirrorPlaneZ:
		out.Z = 2*pivotCoord - pt.Z
	default:
		out.Y = 2*pivotCoord - pt.Y
	}
	return out
}

// MirrorEulerDeg reflects intrinsic XYZ Euler rotation angles (degrees) across plane.
func MirrorEulerDeg(rotDeg math3d.Vec3, plane MirrorPlane) math3d.Vec3 {
	out := rotDeg
	switch plane {
	case MirrorPlaneX:
		out.Y = normalizeMirrorAngleDeg(-rotDeg.Y)
		out.Z = normalizeMirrorAngleDeg(-rotDeg.Z)
	case MirrorPlaneZ:
		out.X = normalizeMirrorAngleDeg(-rotDeg.X)
		out.Y = normalizeMirrorAngleDeg(-rotDeg.Y)
	default:
		out.X = normalizeMirrorAngleDeg(-rotDeg.X)
		out.Z = normalizeMirrorAngleDeg(-rotDeg.Z)
	}
	return out
}

// ReverseContour2D reverses a 2D contour slice in-place to preserve outward
// counter-clockwise winding after reflecting one coordinate axis.
func ReverseContour2D(pts [][2]float64) {
	for i, j := 0, len(pts)-1; i < j; i, j = i+1, j-1 {
		pts[i], pts[j] = pts[j], pts[i]
	}
}
