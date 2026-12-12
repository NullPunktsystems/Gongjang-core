package math3d

import "math"

// Quat is a Hamilton quaternion (W scalar, X/Y/Z vector) representing a 3D rotation.
// Aerospace convention: q_nb rotates vectors from Body to NED (v_ned = q * v_b * q*),
// and its conjugate transforms vectors from NED to Body (v_b = q* * v_ned * q).
type Quat struct {
	W, X, Y, Z float64
}

// IdentityQuat returns the unit identity quaternion.
func IdentityQuat() Quat { return Quat{W: 1} }

func (q Quat) NormSq() float64 { return q.W*q.W + q.X*q.X + q.Y*q.Y + q.Z*q.Z }
func (q Quat) Norm() float64   { return math.Sqrt(q.NormSq()) }

func (q Quat) Normalized() Quat {
	n := q.Norm()
	if n == 0 {
		return IdentityQuat()
	}
	inv := 1.0 / n
	return Quat{q.W * inv, q.X * inv, q.Y * inv, q.Z * inv}
}

func (q Quat) Conj() Quat { return Quat{q.W, -q.X, -q.Y, -q.Z} }

func (q Quat) Mul(o Quat) Quat {
	return Quat{
		W: q.W*o.W - q.X*o.X - q.Y*o.Y - q.Z*o.Z,
		X: q.W*o.X + q.X*o.W + q.Y*o.Z - q.Z*o.Y,
		Y: q.W*o.Y - q.X*o.Z + q.Y*o.W + q.Z*o.X,
		Z: q.W*o.Z + q.X*o.Y - q.Y*o.X + q.Z*o.W,
	}
}

// RotateVec applies the active rotation q * (0, v) * q*.
func (q Quat) RotateVec(v Vec3) Vec3 {
	qv := Vec3{q.X, q.Y, q.Z}
	t := qv.Cross(v).Scale(2.0)
	return v.Add(t.Scale(q.W)).Add(qv.Cross(t))
}

// InverseRotateVec applies q* * (0, v) * q.
func (q Quat) InverseRotateVec(v Vec3) Vec3 {
	return q.Conj().RotateVec(v)
}

// FromAxisAngle constructs a unit quaternion rotating by angle (rad) about axis.
func FromAxisAngle(axis Vec3, angle float64) Quat {
	u := axis.Normalized()
	half := 0.5 * angle
	s, c := math.Sincos(half)
	return Quat{W: c, X: u.X * s, Y: u.Y * s, Z: u.Z * s}
}

// FromEulerZYX builds a unit quaternion from intrinsic Z-Y-X Euler angles:
// roll phi (about X), pitch theta (about Y), yaw psi (about Z).
// The resulting quaternion transforms Body vectors into NED (active rotation R_nb = Rz(psi)*Ry(theta)*Rx(phi)).
func FromEulerZYX(phi, theta, psi float64) Quat {
	sr, cr := math.Sincos(0.5 * phi)
	sp, cp := math.Sincos(0.5 * theta)
	sy, cy := math.Sincos(0.5 * psi)
	return Quat{
		W: cr*cp*cy + sr*sp*sy,
		X: sr*cp*cy - cr*sp*sy,
		Y: cr*sp*cy + sr*cp*sy,
		Z: cr*cp*sy - sr*sp*cy,
	}.Normalized()
}

// ToEulerZYX extracts intrinsic Z-Y-X Euler angles (phi roll, theta pitch, psi yaw) in radians.
func (q Quat) ToEulerZYX() (phi, theta, psi float64) {
	qn := q.Normalized()
	w, x, y, z := qn.W, qn.X, qn.Y, qn.Z

	sinrCosp := 2.0 * (w*x + y*z)
	cosrCosp := 1.0 - 2.0*(x*x+y*y)
	phi = math.Atan2(sinrCosp, cosrCosp)

	sinp := 2.0 * (w*y - z*x)
	if sinp >= 1.0 {
		theta = 0.5 * math.Pi
	} else if sinp <= -1.0 {
		theta = -0.5 * math.Pi
	} else {
		theta = math.Asin(sinp)
	}

	sinyCosp := 2.0 * (w*z + x*y)
	cosyCosp := 1.0 - 2.0*(y*y+z*z)
	psi = math.Atan2(sinyCosp, cosyCosp)
	return phi, theta, psi
}

// ToMat3 converts the unit quaternion to its active 3x3 rotation matrix R such that R*v == q.RotateVec(v).
func (q Quat) ToMat3() Mat3 {
	qn := q.Normalized()
	w, x, y, z := qn.W, qn.X, qn.Y, qn.Z
	xx, yy, zz := x*x, y*y, z*z
	xy, xz, yz := x*y, x*z, y*z
	wx, wy, wz := w*x, w*y, w*z
	return Mat3{
		1 - 2*(yy+zz), 2 * (xy - wz), 2 * (xz + wy),
		2 * (xy + wz), 1 - 2*(xx+zz), 2 * (yz - wx),
		2 * (xz - wy), 2 * (yz + wx), 1 - 2*(xx+yy),
	}
}

// Derivative returns q_dot = 0.5 * q * (0, omegaBody) for 6-DOF attitude kinematics
// where q = q_nb (Body->NED) and omegaBody = (p, q, r) in Body FRD (rad/s).
func (q Quat) Derivative(omegaBody Vec3) Quat {
	o := Quat{W: 0, X: omegaBody.X, Y: omegaBody.Y, Z: omegaBody.Z}
	dq := q.Mul(o)
	return Quat{0.5 * dq.W, 0.5 * dq.X, 0.5 * dq.Y, 0.5 * dq.Z}
}

// SLERP performs spherical linear interpolation between unit quaternions q (t=0) and o (t=1).
func (q Quat) SLERP(o Quat, t float64) Quat {
	q1 := q.Normalized()
	q2 := o.Normalized()
	dot := q1.W*q2.W + q1.X*q2.X + q1.Y*q2.Y + q1.Z*q2.Z
	if dot < 0 {
		dot = -dot
		q2 = Quat{-q2.W, -q2.X, -q2.Y, -q2.Z}
	}
	if dot > 0.999995 {
		return Quat{
			W: q1.W + t*(q2.W-q1.W),
			X: q1.X + t*(q2.X-q1.X),
			Y: q1.Y + t*(q2.Y-q1.Y),
			Z: q1.Z + t*(q2.Z-q1.Z),
		}.Normalized()
	}
	theta0 := math.Acos(dot)
	sinTheta0 := math.Sin(theta0)
	s1 := math.Sin((1-t)*theta0) / sinTheta0
	s2 := math.Sin(t*theta0) / sinTheta0
	return Quat{
		W: s1*q1.W + s2*q2.W,
		X: s1*q1.X + s2*q2.X,
		Y: s1*q1.Y + s2*q2.Y,
		Z: s1*q1.Z + s2*q2.Z,
	}.Normalized()
}

// Transform represents a rigid 3D pose (rotation + translation) in SI meters.
type Transform struct {
	Translation Vec3
	Rotation    Quat
}

func IdentityTransform() Transform {
	return Transform{Rotation: IdentityQuat()}
}

func (tr Transform) ApplyPoint(p Vec3) Vec3 {
	return tr.Rotation.RotateVec(p).Add(tr.Translation)
}

func (tr Transform) ApplyVector(v Vec3) Vec3 {
	return tr.Rotation.RotateVec(v)
}

func (tr Transform) Inverse() Transform {
	invRot := tr.Rotation.Normalized().Conj()
	return Transform{
		Rotation:    invRot,
		Translation: invRot.RotateVec(tr.Translation.Neg()),
	}
}

func (tr Transform) Compose(child Transform) Transform {
	return Transform{
		Rotation:    tr.Rotation.Mul(child.Rotation).Normalized(),
		Translation: tr.ApplyPoint(child.Translation),
	}
}
