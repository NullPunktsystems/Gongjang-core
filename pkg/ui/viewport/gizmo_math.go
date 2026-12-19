package viewport

import (
	"math"

	"github.com/NullPunktsystems/santokki/f32"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
)

// Mat3 stores a 3x3 rotation matrix in row-major order.
type Mat3 [9]float64

// NormalizeAngleDeg wraps an angle in degrees into (-180, 180], returning 0 for
// non-finite values.
func NormalizeAngleDeg(deg float64) float64 {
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
		return 0 // normalize -0 to +0
	}
	return deg
}

// EulerDegToMat3 converts XYZ intrinsic roll/pitch/yaw Euler angles in degrees
// to a 3x3 rotation matrix R = Rz(rz) * Ry(ry) * Rx(rx).
func EulerDegToMat3(deg math3d.Vec3) Mat3 {
	rx := deg.X * math.Pi / 180.0
	ry := deg.Y * math.Pi / 180.0
	rz := deg.Z * math.Pi / 180.0
	sx, cx := math.Sincos(rx)
	sy, cy := math.Sincos(ry)
	sz, cz := math.Sincos(rz)
	return Mat3{
		cz * cy, cz*sy*sx - sz*cx, cz*sy*cx + sz*sx,
		sz * cy, sz*sy*sx + cz*cx, sz*sy*cx - cz*sx,
		-sy, cy * sx, cy * cx,
	}
}

// AxisAngleDegToMat3 constructs a 3x3 rotation matrix for a right-handed
// rotation of deg degrees about axis.
func AxisAngleDegToMat3(axis math3d.Vec3, deg float64) Mat3 {
	n := axis.Norm()
	if n < 1e-12 || math.Abs(deg) < 1e-12 || math.IsNaN(deg) || math.IsInf(deg, 0) {
		return Mat3{1, 0, 0, 0, 1, 0, 0, 0, 1}
	}
	ux, uy, uz := axis.X/n, axis.Y/n, axis.Z/n
	s, c := math.Sincos(deg * math.Pi / 180.0)
	t := 1.0 - c
	return Mat3{
		t*ux*ux + c, t*ux*uy - s*uz, t*ux*uz + s*uy,
		t*ux*uy + s*uz, t*uy*uy + c, t*uy*uz - s*ux,
		t*ux*uz - s*uy, t*uy*uz + s*ux, t*uz*uz + c,
	}
}

// MulMat3 multiplies two 3x3 row-major matrices (a * b).
func MulMat3(a, b Mat3) Mat3 {
	var out Mat3
	for r := 0; r < 3; r++ {
		for c := 0; c < 3; c++ {
			out[r*3+c] = a[r*3+0]*b[0*3+c] + a[r*3+1]*b[1*3+c] + a[r*3+2]*b[2*3+c]
		}
	}
	return out
}

// Mat3MulVec transforms v by m.
func Mat3MulVec(m Mat3, v math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: m[0]*v.X + m[1]*v.Y + m[2]*v.Z,
		Y: m[3]*v.X + m[4]*v.Y + m[5]*v.Z,
		Z: m[6]*v.X + m[7]*v.Y + m[8]*v.Z,
	}
}

// Mat3ToEulerDeg extracts normalized XYZ Euler angles in degrees from m,
// handling gimbal-lock poles cleanly.
func Mat3ToEulerDeg(m Mat3) math3d.Vec3 {
	sinY := clampF64(-m[6], -1.0, 1.0)
	y := math.Asin(sinY)
	var x, z float64
	if math.Abs(sinY) < 0.999999 {
		x = math.Atan2(m[7], m[8])
		z = math.Atan2(m[3], m[0])
	} else {
		x = 0
		z = math.Atan2(-m[1], m[4])
	}
	const radToDeg = 180.0 / math.Pi
	return math3d.Vec3{
		X: NormalizeAngleDeg(x * radToDeg),
		Y: NormalizeAngleDeg(y * radToDeg),
		Z: NormalizeAngleDeg(z * radToDeg),
	}
}

// ComposeRotationEulerDeg composes a rotation of deltaDeg around axisDir onto
// origDeg using 3x3 rotation matrices (R_new = R_delta * R_orig), avoiding
// Euler gimbal lock on 90-degree-rotated parts.
func ComposeRotationEulerDeg(origDeg, axisDir math3d.Vec3, deltaDeg float64) math3d.Vec3 {
	if math.IsNaN(deltaDeg) || math.IsInf(deltaDeg, 0) || math.Abs(deltaDeg) < 1e-9 || axisDir.Norm() < 1e-12 {
		return origDeg
	}
	rOrig := EulerDegToMat3(origDeg)
	rDelta := AxisAngleDegToMat3(axisDir, deltaDeg)
	return Mat3ToEulerDeg(MulMat3(rDelta, rOrig))
}

// RotatePointAroundAxisDeg rotates pt about pivot by deltaDeg around axisDir.
func RotatePointAroundAxisDeg(pt, pivot, axisDir math3d.Vec3, deltaDeg float64) math3d.Vec3 {
	rDelta := AxisAngleDegToMat3(axisDir, deltaDeg)
	return pivot.Add(Mat3MulVec(rDelta, pt.Sub(pivot)))
}

// ScaleVecAroundCentroidAxis scales pt relative to centroid along axis (0=X, 1=Y, 2=Z).
func ScaleVecAroundCentroidAxis(pt, centroid math3d.Vec3, axis int, factor float64) math3d.Vec3 {
	if math.IsNaN(factor) || math.IsInf(factor, 0) {
		return pt
	}
	off := pt.Sub(centroid)
	switch ((axis % 3) + 3) % 3 {
	case 0:
		off.X *= factor
	case 1:
		off.Y *= factor
	case 2:
		off.Z *= factor
	}
	return centroid.Add(off)
}

// QuantizeGizmoDelta quantizes a raw drag delta when snap is enabled:
// Move and Scale quantize to 0.05 m; Rotate converts meters-of-drag (25 deg/m)
// and quantizes to angleSnapDeg (defaulting to 5 degrees when omitted/non-positive).
func QuantizeGizmoDelta(raw float64, mode string, snap bool, angleSnapDeg ...float64) float64 {
	if math.IsNaN(raw) || math.IsInf(raw, 0) {
		return 0
	}
	if mode == "rotate" {
		deg := raw * 25.0
		if snap {
			step := 5.0
			if len(angleSnapDeg) > 0 && angleSnapDeg[0] > 0 && !math.IsNaN(angleSnapDeg[0]) && !math.IsInf(angleSnapDeg[0], 0) {
				step = angleSnapDeg[0]
			}
			deg = math.Round(deg/step) * step
		}
		return deg
	}
	if snap {
		return math.Round(raw/0.05) * 0.05
	}
	return raw
}

// GizmoPlaneAxes returns the two basis axis indices spanned by a planar move handle.
func GizmoPlaneAxes(hitID int) (int, int) {
	switch hitID {
	case GizmoHitPlaneXY:
		return 0, 1
	case GizmoHitPlaneXZ:
		return 0, 2
	case GizmoHitPlaneYZ:
		return 1, 2
	default:
		return 0, 1
	}
}

// GizmoPlaneName returns "XY", "XZ", or "YZ" for a planar move handle.
func GizmoPlaneName(hitID int) string {
	switch hitID {
	case GizmoHitPlaneXY:
		return "XY"
	case GizmoHitPlaneXZ:
		return "XZ"
	case GizmoHitPlaneYZ:
		return "YZ"
	default:
		return "XY"
	}
}

// IntersectScreenRayWithPlane intersects the camera pick ray at pixel pos with
// the plane passing through planeOrigin with normal planeNormal.
func IntersectScreenRayWithPlane(cam camera.State, pos f32.Point, w, h int, planeOrigin, planeNormal math3d.Vec3) (math3d.Vec3, bool) {
	if w <= 0 || h <= 0 {
		return math3d.Vec3{}, false
	}
	ndcX := (float64(pos.X)/float64(w))*2.0 - 1.0
	ndcY := 1.0 - (float64(pos.Y)/float64(h))*2.0
	aspect := float64(w) / float64(h)
	rayOrigin, rayDir := cam.RayFromNDC(ndcX, ndcY, aspect)

	denom := rayDir.Dot(planeNormal)
	if math.Abs(denom) < 1e-4 {
		return math3d.Vec3{}, false
	}
	t := planeOrigin.Sub(rayOrigin).Dot(planeNormal) / denom
	if cam.Proj != camera.Orthographic && t <= 0 {
		return math3d.Vec3{}, false
	}
	return rayOrigin.Add(rayDir.Scale(t)), true
}

// UnprojectScreenToPlaneZ intersects the camera ray at pixel pos with the
// horizontal plane Z = planeZ.
func UnprojectScreenToPlaneZ(cam camera.State, pos f32.Point, w, h int, planeZ float64) (math3d.Vec3, bool) {
	if w <= 0 || h <= 0 {
		return math3d.Vec3{}, false
	}
	ndcX := (float64(pos.X)/float64(w))*2.0 - 1.0
	ndcY := 1.0 - (float64(pos.Y)/float64(h))*2.0
	aspect := float64(w) / float64(h)
	rayOrigin, rayDir := cam.RayFromNDC(ndcX, ndcY, aspect)
	if math.Abs(rayDir.Z) < 1e-5 {
		return cam.Target, true
	}
	t := (planeZ - rayOrigin.Z) / rayDir.Z
	if t <= 0 {
		return cam.Target, false
	}
	return rayOrigin.Add(rayDir.Scale(t)), true
}

// ComputeGizmoRingRotateDeg computes the incremental rotation in degrees about
// axisDir at origin from screen-space pointer motion prevPos -> curPos.
// When viewing the ring nearly edge-on (|axisDir·viewDir| < 0.25), it projects
// the 3D front-rim tangent into screen space to prevent atan2/sign-flip jitter.
// When fine is true, the delta is scaled by 0.2.
func ComputeGizmoRingRotateDeg(cam camera.State, origin, axisDir math3d.Vec3, prevPos, curPos f32.Point, physW, physH int, fine bool) float64 {
	if axisDir.Norm() < 1e-12 {
		return 0
	}
	axis := axisDir.Normalized()
	var viewVec math3d.Vec3
	if cam.Proj == camera.Orthographic {
		_, _, fwd := cam.Basis()
		viewVec = fwd.Scale(-1)
	} else {
		viewVec = cam.Eye().Sub(origin)
	}
	viewDir := viewVec.Normalized()
	if viewDir.Norm() < 1e-9 {
		_, _, fwd := cam.Basis()
		viewDir = fwd.Scale(-1)
	}

	cosAng := axis.Dot(viewDir)
	var dDeg float64

	// Edge-on ring: use projected 3D front-rim tangent so crossing cosAng==0
	// never flips rotation sign or triggers an atan2 180-deg jump.
	if math.Abs(cosAng) < 0.25 {
		rFront := viewDir.Sub(axis.Scale(cosAng))
		if rFront.Norm() > 1e-6 {
			tangent3D := axis.Cross(rFront.Normalized()).Normalized()
			s0, ok0 := projectUnclipped(cam, origin, physW, physH)
			s1, ok1 := projectUnclipped(cam, origin.Add(tangent3D), physW, physH)
			if ok0 && ok1 {
				tx, ty := s1[0]-s0[0], s1[1]-s0[1]
				tLen := math.Hypot(tx, ty)
				if tLen > 1e-4 {
					dx := float64(curPos.X - prevPos.X)
					dy := float64(curPos.Y - prevPos.Y)
					dDeg = ((dx*tx + dy*ty) / tLen) * 0.55
					if fine {
						dDeg *= 0.2
					}
					return dDeg
				}
			}
		}
		dDeg = float64(curPos.X-prevPos.X) * 0.45
		if fine {
			dDeg *= 0.2
		}
		return dDeg
	}

	oPt, ok := ProjectWorldToScreen(cam, origin, physW, physH)
	if ok {
		rPrev := math.Hypot(float64(prevPos.X-oPt.X), float64(prevPos.Y-oPt.Y))
		rCur := math.Hypot(float64(curPos.X-oPt.X), float64(curPos.Y-oPt.Y))
		if rPrev >= 8.0 && rCur >= 8.0 {
			a0 := math.Atan2(float64(prevPos.Y-oPt.Y), float64(prevPos.X-oPt.X))
			a1 := math.Atan2(float64(curPos.Y-oPt.Y), float64(curPos.X-oPt.X))
			da := a1 - a0
			for da > math.Pi {
				da -= 2 * math.Pi
			}
			for da < -math.Pi {
				da += 2 * math.Pi
			}
			if cosAng >= 0 {
				da = -da
			}
			dDeg = da * 180.0 / math.Pi
		} else {
			dDeg = float64(curPos.X-prevPos.X) * 0.45
		}
	} else {
		dDeg = float64(curPos.X-prevPos.X) * 0.45
	}
	if fine {
		dDeg *= 0.2
	}
	return dDeg
}
