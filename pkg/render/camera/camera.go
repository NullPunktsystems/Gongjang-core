// Package camera provides industrial CAD turntable/trackball cameras,
// perspective and orthographic projections, canonical 3-view snaps, and ray casting.
package camera

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// Projection selects perspective or distortion-free orthographic CAD viewing.
type Projection uint8

const (
	Perspective Projection = iota
	Orthographic
)

// Preset identifies canonical CAD orthographic and isometric views.
type Preset string

const (
	PresetIso    Preset = "iso"
	PresetTop    Preset = "top"
	PresetBottom Preset = "bottom"
	PresetFront  Preset = "front"
	PresetRear   Preset = "rear"
	PresetRight  Preset = "right"
	PresetLeft   Preset = "left"
)

// State holds a Z-up CAD camera (CAD frame: +X aft, +Y right, +Z up).
type State struct {
	Target     math3d.Vec3 // Look-at point in CAD meters
	YawRad     float64     // Azimuth around +Z (0 = looking from +X toward -X)
	PitchRad   float64     // Elevation above XY plane [-pi/2+eps, pi/2-eps]
	Distance   float64     // Distance from Target to Eye (m)
	FOVDeg     float64     // Vertical FOV for perspective (default 38 deg, 50mm CAD lens)
	OrthoHalfH float64     // Half-height in meters for orthographic projection
	Near       float64
	Far        float64
	Proj       Projection
	OffsetX    float64 // Normalized NDC center shift [-0.5..0.5] (0 = centered)
	OffsetY    float64 // Normalized NDC center shift [-0.5..0.5] (0 = centered)
}

func (c State) clampedOffset() (ox, oy float64) {
	if !math.IsNaN(c.OffsetX) && !math.IsInf(c.OffsetX, 0) {
		ox = math.Max(-0.5, math.Min(0.5, c.OffsetX))
	}
	if !math.IsNaN(c.OffsetY) && !math.IsInf(c.OffsetY, 0) {
		oy = math.Max(-0.5, math.Min(0.5, c.OffsetY))
	}
	return ox, oy
}

// DefaultIso returns a classic aerospace front-3/4 upper isometric CAD camera
// centered on the world origin.
func DefaultIso() State {
	return State{
		Target:     math3d.Vec3{X: 0, Y: 0, Z: 0},
		YawRad:     -2.30, // Front-3/4 upper-left view (nose toward front-left/bottom-left)
		PitchRad:   0.44,  // ~25 deg elevation above XY plane
		Distance:   14.0,
		FOVDeg:     38.0,
		OrthoHalfH: 6.5,
		Near:       0.05,
		Far:        5000.0,
		Proj:       Perspective,
	}
}

// Eye returns the camera world position in CAD meters.
func (c State) Eye() math3d.Vec3 {
	cp := math.Cos(c.PitchRad)
	sp := math.Sin(c.PitchRad)
	cy := math.Cos(c.YawRad)
	sy := math.Sin(c.YawRad)
	offset := math3d.Vec3{
		X: c.Distance * cp * cy,
		Y: c.Distance * cp * sy,
		Z: c.Distance * sp,
	}
	return c.Target.Add(offset)
}

// Basis returns the right-handed camera basis (right, up, forward-toward-target).
func (c State) Basis() (right, up, fwd math3d.Vec3) {
	cp, sp := math.Cos(c.PitchRad), math.Sin(c.PitchRad)
	cy, sy := math.Cos(c.YawRad), math.Sin(c.YawRad)
	fwd = math3d.Vec3{X: -cp * cy, Y: -cp * sy, Z: -sp}.Normalized()
	right = math3d.Vec3{X: -sy, Y: cy, Z: 0}
	up = right.Cross(fwd).Normalized()
	return right, up, fwd
}

// Orbit rotates the camera around Target in turntable Z-up mode.
func (c *State) Orbit(dYaw, dPitch float64) {
	if math.IsNaN(dYaw) || math.IsInf(dYaw, 0) || math.IsNaN(dPitch) || math.IsInf(dPitch, 0) {
		return
	}
	c.YawRad += dYaw
	c.PitchRad += dPitch
	const maxPitch = math.Pi/2 - 0.01
	if c.PitchRad > maxPitch {
		c.PitchRad = maxPitch
	}
	if c.PitchRad < -maxPitch {
		c.PitchRad = -maxPitch
	}
}

// Pan translates Target in the camera image plane using normalized viewport deltas.
func (c *State) Pan(dxNorm, dyNorm float64) {
	if math.IsNaN(dxNorm) || math.IsInf(dxNorm, 0) || math.IsNaN(dyNorm) || math.IsInf(dyNorm, 0) {
		return
	}
	right, up, _ := c.Basis()
	scale := c.Distance * 0.8
	if c.Proj == Orthographic {
		scale = c.OrthoHalfH * 2.0
	}
	c.Target = c.Target.Add(right.Scale(-dxNorm * scale)).Add(up.Scale(dyNorm * scale))
}

// PanWorld translates Target in the camera image plane by exact world-meter deltas
// (1:1 cursor-locked CAD pan).
func (c *State) PanWorld(dxWorld, dyWorld float64) {
	if math.IsNaN(dxWorld) || math.IsInf(dxWorld, 0) || math.IsNaN(dyWorld) || math.IsInf(dyWorld, 0) {
		return
	}
	right, up, _ := c.Basis()
	c.Target = c.Target.Add(right.Scale(-dxWorld)).Add(up.Scale(dyWorld))
}

// WorldPerPixel returns the exact world-meters per viewport pixel at depth dist
// (using c.Distance when dist <= 0) for perspective or orthographic projection.
func (c State) WorldPerPixel(viewH int, dist float64) float64 {
	if viewH < 1 {
		viewH = 1
	}
	if c.Proj == Orthographic {
		return (2.0 * c.OrthoHalfH) / float64(viewH)
	}
	if dist <= 0 {
		dist = c.Distance
	}
	fovDeg := c.FOVDeg
	if !(fovDeg > 1.0 && fovDeg < 179.0) {
		fovDeg = 38.0
	}
	fovRad := fovDeg * math.Pi / 180.0
	return (2.0 * dist * math.Tan(fovRad*0.5)) / float64(viewH)
}

// Zoom scales distance / ortho half-height multiplicatively (factor < 1 zooms in).
// In perspective mode, scrolling in past 0.45m smoothly dollies Target forward
// along the view ray so the camera can fly inside hollow cockpits, intakes, and nacelles.
func (c *State) Zoom(factor float64) {
	if math.IsNaN(factor) || math.IsInf(factor, 0) || factor <= 0 {
		return
	}
	nextDist := c.Distance * factor
	if c.Proj == Perspective && factor < 1.0 && (c.Distance <= 0.45 || nextDist < 0.45) {
		step := (1.0 - factor) * math.Max(0.40, c.Distance*1.5)
		_, _, fwd := c.Basis()
		c.Target = c.Target.Add(fwd.Scale(step))
	}
	c.Distance = nextDist
	if c.Distance < 0.12 {
		c.Distance = 0.12
	}
	if c.Distance > 250.0 {
		c.Distance = 250.0
	}
	c.OrthoHalfH *= factor
	if c.OrthoHalfH < 0.06 {
		c.OrthoHalfH = 0.06
	}
	if c.OrthoHalfH > 150.0 {
		c.OrthoHalfH = 150.0
	}
}

// ZoomAtCursor zooms by factor (< 1 zooms in) while keeping the world point on
// the camera's target plane under normalized device coordinates (ndcX, ndcY) in
// [-1, 1] (y up) anchored under the cursor for both perspective and orthographic
// projections.
func (c *State) ZoomAtCursor(ndcX, ndcY, factor, aspect float64) {
	if math.IsNaN(ndcX) || math.IsInf(ndcX, 0) ||
		math.IsNaN(ndcY) || math.IsInf(ndcY, 0) ||
		math.IsNaN(factor) || math.IsInf(factor, 0) || factor <= 0 {
		return
	}
	if !(aspect > 0) || math.IsInf(aspect, 0) {
		aspect = 1.0
	}

	ox, oy := c.clampedOffset()
	effX := ndcX - ox*2.0
	effY := ndcY - oy*2.0

	r, u, _ := c.Basis()
	if c.Proj == Orthographic {
		h0 := c.OrthoHalfH
		if !(h0 > 0) || math.IsInf(h0, 0) {
			h0 = 5.0
		}
		c.Zoom(factor)
		h1 := c.OrthoHalfH
		dh := h0 - h1
		if dh != 0 {
			c.Target = c.Target.Add(r.Scale(effX * aspect * dh)).Add(u.Scale(effY * dh))
		}
		return
	}

	fovDeg := c.FOVDeg
	if !(fovDeg > 1.0 && fovDeg < 179.0) {
		fovDeg = 38.0
	}
	tanHalf := math.Tan(fovDeg * math.Pi / 360.0)
	d0 := c.Distance
	if !(d0 > 0) || math.IsInf(d0, 0) {
		d0 = 14.0
	}
	hh0 := d0 * tanHalf

	c.Zoom(factor)

	hh1 := c.Distance * tanHalf
	dh := hh0 - hh1
	if dh != 0 {
		c.Target = c.Target.Add(r.Scale(effX * aspect * dh)).Add(u.Scale(effY * dh))
	}
}

// Snap sets the camera to a canonical engineering view preset.
func (c *State) Snap(p Preset) {
	switch p {
	case PresetTop:
		c.YawRad = 0
		c.PitchRad = math.Pi/2 - 1e-4
		c.Proj = Orthographic
	case PresetBottom:
		c.YawRad = 0
		c.PitchRad = -math.Pi/2 + 1e-4
		c.Proj = Orthographic
	case PresetFront:
		c.YawRad = math.Pi
		c.PitchRad = 0
		c.Proj = Orthographic
	case PresetRear:
		c.YawRad = 0
		c.PitchRad = 0
		c.Proj = Orthographic
	case PresetRight:
		c.YawRad = math.Pi / 2
		c.PitchRad = 0
		c.Proj = Orthographic
	case PresetLeft:
		c.YawRad = -math.Pi / 2
		c.PitchRad = 0
		c.Proj = Orthographic
	default: // PresetIso
		c.YawRad = -2.30
		c.PitchRad = 0.44
		c.Proj = Perspective
	}
}

// FitBBox frames a 3D bounding box cleanly within a standard viewport.
func (c *State) FitBBox(b math3d.BBox3) {
	c.FitBBoxAspect(b, 1.0)
}

// FitBBoxAspect frames a 3D bounding box cleanly inside a viewport of the given
// width/height aspect ratio with ~15% margin on both axes, preventing clipping on
// narrow/tall viewports (aspect < 1).
func (c *State) FitBBoxAspect(b math3d.BBox3, aspect float64) {
	if b.IsEmpty() {
		c.Target = math3d.Vec3{X: 0, Y: 0, Z: 0}
		c.Distance = 14.0
		c.OrthoHalfH = 6.5
		return
	}
	if !(aspect > 0.05) || math.IsInf(aspect, 0) {
		aspect = 1.0
	}
	center := b.Min.Add(b.Max).Scale(0.5)
	radius := b.Max.Sub(b.Min).Norm() * 0.5
	if radius < 0.1 {
		radius = 1.0
	}
	c.Target = center
	fovDeg := c.FOVDeg
	if !(fovDeg > 1.0 && fovDeg < 179.0) {
		fovDeg = 38.0
	}
	fovRad := fovDeg * math.Pi / 180.0
	halfVFOV := fovRad * 0.5
	sinHalf := math.Sin(halfVFOV)
	if aspect < 1.0 {
		halfHFOV := math.Atan(math.Tan(halfVFOV) * aspect)
		if sh := math.Sin(halfHFOV); sh < sinHalf {
			sinHalf = sh
		}
	}
	const margin = 1.18 // ~15% margin (1.28x wider than previous 0.92)
	c.Distance = (radius / sinHalf) * margin
	orthoH := radius * margin
	if aspect < 1.0 {
		orthoH = radius * margin / aspect
	}
	c.OrthoHalfH = orthoH
}

// Mat4 is a column-major 4x4 single-precision matrix matching Vulkan/GL conventions.
type Mat4 [16]float32

// Mul multiplies two column-major 4x4 matrices (a * b).
func (a Mat4) Mul(b Mat4) Mat4 {
	var out Mat4
	for col := 0; col < 4; col++ {
		for row := 0; row < 4; row++ {
			out[col*4+row] =
				a[0*4+row]*b[col*4+0] +
					a[1*4+row]*b[col*4+1] +
					a[2*4+row]*b[col*4+2] +
					a[3*4+row]*b[col*4+3]
		}
	}
	return out
}

// TransformPoint transforms a 3D point (w=1) and returns clip-space (x, y, z, w).
func (m Mat4) TransformPoint(x, y, z float32) (cx, cy, cz, cw float32) {
	cx = m[0]*x + m[4]*y + m[8]*z + m[12]
	cy = m[1]*x + m[5]*y + m[9]*z + m[13]
	cz = m[2]*x + m[6]*y + m[10]*z + m[14]
	cw = m[3]*x + m[7]*y + m[11]*z + m[15]
	return
}

// ViewMatrix returns the column-major world-to-camera matrix.
func (c State) ViewMatrix() Mat4 {
	r, u, f := c.Basis()
	eye := c.Eye()
	return Mat4{
		float32(r.X), float32(u.X), float32(-f.X), 0,
		float32(r.Y), float32(u.Y), float32(-f.Y), 0,
		float32(r.Z), float32(u.Z), float32(-f.Z), 0,
		float32(-r.Dot(eye)), float32(-u.Dot(eye)), float32(f.Dot(eye)), 1,
	}
}

// ProjMatrix returns a column-major projection matrix mapping Z to [0, 1].
func (c State) ProjMatrix(aspect float64) Mat4 {
	if !(aspect > 0) || math.IsInf(aspect, 0) {
		aspect = 1.0
	}
	near := c.Near
	if !(near > 0) || math.IsInf(near, 0) {
		near = 0.05
	}
	if c.Proj == Perspective && c.Distance > 0 && !math.IsInf(c.Distance, 0) {
		near = math.Min(near, math.Max(0.015, c.Distance*0.03))
	}
	far := c.Far
	if !(far > near+1) || math.IsInf(far, 0) {
		far = 5000.0
	}
	ox, oy := c.clampedOffset()
	if c.Proj == Orthographic {
		h := c.OrthoHalfH
		if !(h > 0) || math.IsInf(h, 0) {
			h = 5.0
		}
		w := h * aspect
		m := Mat4{
			float32(1.0 / w), 0, 0, 0,
			0, float32(1.0 / h), 0, 0,
			0, 0, float32(-1.0 / (far - near)), 0,
			0, 0, float32(-near / (far - near)), 1,
		}
		m[12] += float32(ox * 2.0)
		m[13] += float32(oy * 2.0)
		return m
	}
	fov := c.FOVDeg
	if !(fov > 1 && fov < 179) {
		fov = 38.0
	}
	f := 1.0 / math.Tan(fov*math.Pi/360.0)
	m := Mat4{
		float32(f / aspect), 0, 0, 0,
		0, float32(f), 0, 0,
		0, 0, float32(far / (near - far)), -1,
		0, 0, float32((far * near) / (near - far)), 0,
	}
	m[8] -= float32(ox * 2.0)
	m[9] -= float32(oy * 2.0)
	return m
}

// ViewProj returns ProjMatrix(aspect) * ViewMatrix().
func (c State) ViewProj(aspect float64) Mat4 {
	return c.ProjMatrix(aspect).Mul(c.ViewMatrix())
}

// RayFromNDC returns a world-space ray (origin, unit dir) for NDC in [-1, 1] (y up).
func (c State) RayFromNDC(ndcX, ndcY, aspect float64) (origin, dir math3d.Vec3) {
	if !(aspect > 0) || math.IsInf(aspect, 0) {
		aspect = 1.0
	}
	ox, oy := c.clampedOffset()
	effX := ndcX - ox*2.0
	effY := ndcY - oy*2.0
	r, u, f := c.Basis()
	eye := c.Eye()
	if c.Proj == Orthographic {
		h := c.OrthoHalfH
		if !(h > 0) || math.IsInf(h, 0) {
			h = 5.0
		}
		w := h * aspect
		origin = eye.Add(r.Scale(effX * w)).Add(u.Scale(effY * h))
		return origin, f
	}
	fov := c.FOVDeg
	if !(fov > 1 && fov < 179) {
		fov = 38.0
	}
	tanHalf := math.Tan(fov * math.Pi / 360.0)
	dir = f.Add(r.Scale(effX * aspect * tanHalf)).Add(u.Scale(effY * tanHalf)).Normalized()
	return eye, dir
}
