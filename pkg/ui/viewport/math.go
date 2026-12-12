// Package viewport provides domain-agnostic 3D CAD viewport primitives for Gio:
// world-to-screen projection, wheel zoom mapping, gizmo drag projection and
// hit-testing, an interactive ViewCube, a Move/Scale/Rotate transform gizmo,
// and a cached drag-to-orbit offscreen 3D preview widget.
package viewport

import (
	"image/color"
	"math"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// CadOverlayPalette holds the machined-plate and signal colors shared by every
// on-canvas overlay. Axis triads use Crimson / Amber / SteelBlue for X / Y / Z.
type CadOverlayPalette struct {
	SignalOrange color.NRGBA
	SignalTint   color.NRGBA
	Crimson      color.NRGBA
	Amber        color.NRGBA
	SteelBlue    color.NRGBA
	Slate        color.NRGBA
	PlateBg      color.NRGBA
	PlateBorder  color.NRGBA
	InkPrimary   color.NRGBA
	InkSecondary color.NRGBA
	Halo         color.NRGBA
}

// NewCadOverlayPalette returns the overlay palette matching th's dark/light mode.
func NewCadOverlayPalette(th *theme.Theme) CadOverlayPalette {
	halo := color.NRGBA{R: 0x0C, G: 0x0E, B: 0x10, A: 0xBF}
	if th.Dark {
		return CadOverlayPalette{
			SignalOrange: color.NRGBA{R: 0xE8, G: 0x6F, B: 0x3A, A: 0xFF},
			SignalTint:   color.NRGBA{R: 0x2C, G: 0x1F, B: 0x1A, A: 0xF0},
			Crimson:      color.NRGBA{R: 0xD4, G: 0x58, B: 0x58, A: 0xFF},
			Amber:        color.NRGBA{R: 0xD9, G: 0x9B, B: 0x38, A: 0xFF},
			SteelBlue:    color.NRGBA{R: 0x5A, G: 0x94, B: 0xD6, A: 0xFF},
			Slate:        color.NRGBA{R: 0x9A, G: 0xA3, B: 0xB0, A: 0xFF},
			PlateBg:      color.NRGBA{R: 0x16, G: 0x18, B: 0x1C, A: 0xEC},
			PlateBorder:  th.Pal.BorderStrong,
			InkPrimary:   th.Pal.TextPrimary,
			InkSecondary: th.Pal.TextSecondary,
			Halo:         halo,
		}
	}
	return CadOverlayPalette{
		SignalOrange: color.NRGBA{R: 0xB8, G: 0x43, B: 0x16, A: 0xFF},
		SignalTint:   color.NRGBA{R: 0xF5, G: 0xE8, B: 0xE2, A: 0xF2},
		Crimson:      color.NRGBA{R: 0xC9, G: 0x2A, B: 0x2A, A: 0xFF},
		Amber:        color.NRGBA{R: 0xB4, G: 0x53, B: 0x09, A: 0xFF},
		SteelBlue:    color.NRGBA{R: 0x2B, G: 0x6C, B: 0xB0, A: 0xFF},
		Slate:        color.NRGBA{R: 0x55, G: 0x5D, B: 0x68, A: 0xFF},
		PlateBg:      color.NRGBA{R: 0xF6, G: 0xF5, B: 0xF0, A: 0xF0},
		PlateBorder:  th.Pal.BorderStrong,
		InkPrimary:   th.Pal.TextPrimary,
		InkSecondary: th.Pal.TextSecondary,
		Halo:         halo,
	}
}

// PointerFilter returns the pointer filter for a 3D viewport surface, including
// explicit non-zero scroll ranges required for Wayland/X11 wheel zoom.
func PointerFilter(target event.Tag) pointer.Filter {
	return pointer.Filter{
		Target:  target,
		Kinds:   pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll | pointer.Move | pointer.Leave,
		ScrollY: pointer.ScrollRange{Min: -10000, Max: 10000},
		ScrollX: pointer.ScrollRange{Min: -10000, Max: 10000},
	}
}

// ProjectWorldToScreen projects a world point onto viewport pixel coordinates
// (origin top-left). ok is false behind the camera, outside the depth range, or
// for viewports smaller than 2x2 px.
func ProjectWorldToScreen(cam camera.State, pt math3d.Vec3, w, h int) (f32.Point, bool) {
	if w < 2 || h < 2 {
		return f32.Point{}, false
	}
	vp := cam.ViewProj(float64(w) / float64(h))
	cx, cy, cz, cw := vp.TransformPoint(float32(pt.X), float32(pt.Y), float32(pt.Z))
	if cw <= 1e-4 {
		return f32.Point{}, false
	}
	ndcX := float64(cx) / float64(cw)
	ndcY := float64(cy) / float64(cw)
	ndcZ := float64(cz) / float64(cw)
	if ndcZ < -1.2 || ndcZ > 1.2 {
		return f32.Point{}, false
	}
	return f32.Pt(float32((ndcX+1.0)*0.5*float64(w)), float32((1.0-ndcY)*0.5*float64(h))), true
}

// ViewportScrollZoomFactor converts a pointer scroll delta into a smooth clamped
// multiplicative camera zoom factor for both notched wheels and trackpads.
func ViewportScrollZoomFactor(scrollY float32) float64 {
	if scrollY == 0 {
		return 1.0
	}
	return clampF64(math.Pow(1.0012, float64(scrollY)), 0.82, 1.22)
}

// ProjectGizmoAxisDelta projects a pixel drag (dxPx, dyPx) onto the screen-space
// direction of world axis 0/1/2 (X/Y/Z) at origin and returns the cursor-locked
// world-meter translation (scaled by 0.2 when fine is true).
func ProjectGizmoAxisDelta(cam camera.State, origin math3d.Vec3, axis int, dxPx, dyPx float64, w, h int, fine bool) float64 {
	if axis < 0 || axis > 2 {
		return 0
	}
	return ProjectGizmoDirDelta(cam, origin, worldBasis()[axis], dxPx, dyPx, w, h, fine)
}

// ProjectGizmoDirDelta is ProjectGizmoAxisDelta for an arbitrary world direction.
func ProjectGizmoDirDelta(cam camera.State, origin, dir math3d.Vec3, dxPx, dyPx float64, w, h int, fine bool) float64 {
	if w < 1 || h < 1 {
		return 0
	}
	n := dir.Norm()
	if n <= 1e-9 {
		return 0
	}
	dir = dir.Scale(1.0 / n)

	s0, ok0 := projectUnclipped(cam, origin, w, h)
	s1, ok1 := projectUnclipped(cam, origin.Add(dir), w, h)
	if !ok0 || !ok1 {
		return 0
	}
	axSx, axSy := s1[0]-s0[0], s1[1]-s0[1]
	axLen := math.Hypot(axSx, axSy)
	if axLen < 1e-4 {
		return 0
	}
	projPx := (dxPx*axSx + dyPx*axSy) / axLen

	dist := origin.Sub(cam.Eye()).Norm()
	if dist < 1e-3 {
		dist = cam.Distance
	}
	wpp := cam.WorldPerPixel(h, dist)
	// Grazing-angle floor (0.25/wpp) prevents blowup when looking nearly down the axis.
	denom := math.Max(axLen, 0.25/wpp)
	delta := projPx / denom
	if fine {
		delta *= 0.2
	}
	return delta
}

// projectUnclipped projects pt without depth-range rejection (only w > 0).
func projectUnclipped(cam camera.State, pt math3d.Vec3, w, h int) ([2]float64, bool) {
	vp := cam.ViewProj(float64(w) / float64(h))
	cx, cy, _, cw := vp.TransformPoint(float32(pt.X), float32(pt.Y), float32(pt.Z))
	if cw <= 1e-4 {
		return [2]float64{}, false
	}
	return [2]float64{
		(float64(cx)/float64(cw) + 1.0) * float64(w) * 0.5,
		(1.0 - float64(cy)/float64(cw)) * float64(h) * 0.5,
	}, true
}

// DefaultGizmoAxisLen returns a camera-distance-scaled gizmo axis length in meters.
func DefaultGizmoAxisLen(cam camera.State) float64 {
	return clampF64(cam.Distance*0.13, 0.75, 2.6)
}

// HitTestGizmo2D hit-tests the projected world X/Y/Z shafts of a simple axis
// gizmo at origin (extended 28px past the tip for the badge) within 20px.
// axisLen <= 0 uses DefaultGizmoAxisLen. Returns the axis index 0..2.
func HitTestGizmo2D(origin math3d.Vec3, axisLen float64, cam camera.State, pos f32.Point, w, h int) (int, bool) {
	if w < 2 || h < 2 {
		return GizmoHitNone, false
	}
	if axisLen <= 0 {
		axisLen = DefaultGizmoAxisLen(cam)
	}
	o, ok := projectUnclipped(cam, origin, w, h)
	if !ok {
		return GizmoHitNone, false
	}
	const hitRadiusPx = 20.0
	px, py := float64(pos.X), float64(pos.Y)
	best, bestDist := GizmoHitNone, hitRadiusPx+1.0
	for i, dir := range worldBasis() {
		t, ok := projectUnclipped(cam, origin.Add(dir.Scale(axisLen)), w, h)
		if !ok {
			continue
		}
		ex, ey := t[0], t[1]
		if segLen := math.Hypot(t[0]-o[0], t[1]-o[1]); segLen > 10.0 {
			ex += (t[0] - o[0]) / segLen * 28.0
			ey += (t[1] - o[1]) / segLen * 28.0
		}
		if d := PointToSegDist2D(px, py, o[0], o[1], ex, ey); d <= hitRadiusPx && d < bestDist {
			best, bestDist = i, d
		}
	}
	return best, best >= 0
}

// PointToSegDist2D returns the distance from (px, py) to segment (ax, ay)-(bx, by).
func PointToSegDist2D(px, py, ax, ay, bx, by float64) float64 {
	vx, vy := bx-ax, by-ay
	segLen2 := vx*vx + vy*vy
	if segLen2 < 1e-4 {
		return math.Hypot(px-ax, py-ay)
	}
	t := clampF64(((px-ax)*vx+(py-ay)*vy)/segLen2, 0, 1)
	return math.Hypot(px-(ax+t*vx), py-(ay+t*vy))
}

// PointInConvexQuad reports whether pt lies inside or on the boundary of convex quad q
// (either winding order).
func PointInConvexQuad(pt f32.Point, q [4]f32.Point) bool {
	hasPos, hasNeg := false, false
	for i := range 4 {
		a, b := q[i], q[(i+1)%4]
		cross := (b.X-a.X)*(pt.Y-a.Y) - (b.Y-a.Y)*(pt.X-a.X)
		if cross > 1e-4 {
			hasPos = true
		} else if cross < -1e-4 {
			hasNeg = true
		}
		if hasPos && hasNeg {
			return false
		}
	}
	return true
}

// RotateVec3EulerDeg rotates v by roll X, then pitch Y, then yaw Z (degrees).
func RotateVec3EulerDeg(v, rotDeg math3d.Vec3) math3d.Vec3 {
	rx := rotDeg.X * math.Pi / 180.0
	ry := rotDeg.Y * math.Pi / 180.0
	rz := rotDeg.Z * math.Pi / 180.0
	cx, sx := math.Cos(rx), math.Sin(rx)
	v = math3d.Vec3{X: v.X, Y: v.Y*cx - v.Z*sx, Z: v.Y*sx + v.Z*cx}
	cy, sy := math.Cos(ry), math.Sin(ry)
	v = math3d.Vec3{X: v.X*cy + v.Z*sy, Y: v.Y, Z: -v.X*sy + v.Z*cy}
	cz, sz := math.Cos(rz), math.Sin(rz)
	return math3d.Vec3{X: v.X*cz - v.Y*sz, Y: v.X*sz + v.Y*cz, Z: v.Z}
}

func worldBasis() [3]math3d.Vec3 {
	return [3]math3d.Vec3{{X: 1}, {Y: 1}, {Z: 1}}
}

func clampF64(v, lo, hi float64) float64 {
	return math.Max(lo, math.Min(v, hi))
}
