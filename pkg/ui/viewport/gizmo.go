package viewport

import (
	"image"
	"image/color"
	"math"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// GizmoMode selects the transform gizmo handle set.
type GizmoMode uint8

const (
	GizmoMove   GizmoMode = iota // 3 axis arrows + 3 planar squares
	GizmoScale                   // 6 directional cube-capped handles on the bounds faces
	GizmoRotate                  // 3 orthogonal rings
)

// Gizmo hit IDs. Axis IDs 0..2 double as basis indices; rotate rings reuse 0..2
// (ring i rotates about axis i).
const (
	GizmoHitNone     = -1
	GizmoHitAxisX    = 0
	GizmoHitAxisY    = 1
	GizmoHitAxisZ    = 2
	GizmoHitPlaneXY  = 3
	GizmoHitPlaneXZ  = 4
	GizmoHitPlaneYZ  = 5
	GizmoHitAxisNegX = 6
	GizmoHitAxisNegY = 7
	GizmoHitAxisNegZ = 8
)

const (
	gizmoAxisHitRadiusPx  = 20.0
	gizmoScaleHitRadiusPx = 22.0
	gizmoRingHitRadiusPx  = 14.0
	gizmoRingSegments     = 40
	gizmoRingRadiusFactor = 0.88
	gizmoBadgeOffsetPx    = 16
	gizmoShaftOvershootPx = 12
)

// GizmoSpec describes a transform gizmo in world space.
type GizmoSpec struct {
	Origin  math3d.Vec3
	AxisLen float64        // <= 0 uses DefaultGizmoAxisLen
	Basis   [3]math3d.Vec3 // zero value uses the world X/Y/Z axes
	Mode    GizmoMode

	// Scale handles sit on the faces of this box; without bounds a small cube
	// around Origin is used.
	HasBounds    bool
	BoundsCenter math3d.Vec3
	BoundsHalf   [3]float64
}

// GizmoGeometry is the screen-space projection of a GizmoSpec shared by
// rendering and hit-testing so both always agree.
type GizmoGeometry struct {
	Valid    bool
	Mode     GizmoMode
	Origin   math3d.Vec3
	OriginPt f32.Point
	AxisLen  float64
	Basis    [3]math3d.Vec3

	TipPts   [3]f32.Point
	TipOK    [3]bool
	BadgePts [3]f32.Point
	BadgeOK  [3]bool

	// Scale handles: index 0..2 = +X/+Y/+Z, 3..5 = -X/-Y/-Z (see ScaleHandleHitID).
	ScaleBasePts  [6]f32.Point
	ScaleBaseOK   [6]bool
	ScaleTipPts   [6]f32.Point
	ScaleTipOK    [6]bool
	ScaleBadgePts [6]f32.Point
	ScaleBadgeOK  [6]bool
}

// GizmoPlaneQuad is one projected planar-move square.
type GizmoPlaneQuad struct {
	HitID int
	A, B  int // basis indices spanning the plane
	Pts   [4]f32.Point
	OK    bool
}

// IsGizmoAxisHit reports whether hit is a +/- axis handle.
func IsGizmoAxisHit(hit int) bool {
	return (hit >= GizmoHitAxisX && hit <= GizmoHitAxisZ) || (hit >= GizmoHitAxisNegX && hit <= GizmoHitAxisNegZ)
}

// GizmoAxisDir returns the signed world direction of an axis handle.
func GizmoAxisDir(hit int, basis [3]math3d.Vec3) math3d.Vec3 {
	switch {
	case hit >= GizmoHitAxisX && hit <= GizmoHitAxisZ:
		return basis[hit]
	case hit >= GizmoHitAxisNegX && hit <= GizmoHitAxisNegZ:
		return basis[hit-GizmoHitAxisNegX].Scale(-1)
	default:
		return math3d.Vec3{X: 1}
	}
}

// GizmoAxisLabel returns "+X", "-Y", ... for axis handles.
func GizmoAxisLabel(hit int) string {
	switch hit {
	case GizmoHitAxisX:
		return "+X"
	case GizmoHitAxisY:
		return "+Y"
	case GizmoHitAxisZ:
		return "+Z"
	case GizmoHitAxisNegX:
		return "-X"
	case GizmoHitAxisNegY:
		return "-Y"
	case GizmoHitAxisNegZ:
		return "-Z"
	default:
		return ""
	}
}

// GizmoPlaneNormal returns the normal of a planar handle.
func GizmoPlaneNormal(hit int, basis [3]math3d.Vec3) math3d.Vec3 {
	switch hit {
	case GizmoHitPlaneXY:
		return basis[2]
	case GizmoHitPlaneXZ:
		return basis[1]
	case GizmoHitPlaneYZ:
		return basis[0]
	default:
		return math3d.Vec3{Z: 1}
	}
}

// ScaleHandleHitID maps scale handle index 0..5 to its hit ID.
func ScaleHandleHitID(idx int) int {
	if idx < 3 {
		return idx
	}
	return GizmoHitAxisNegX + (idx - 3)
}

// ResolveGizmoGeometry projects spec into a w x h viewport.
func ResolveGizmoGeometry(spec GizmoSpec, cam camera.State, w, h int) GizmoGeometry {
	if w < 2 || h < 2 {
		return GizmoGeometry{}
	}
	oPt, ok := ProjectWorldToScreen(cam, spec.Origin, w, h)
	if !ok {
		return GizmoGeometry{}
	}
	basis := spec.Basis
	if basis == ([3]math3d.Vec3{}) {
		basis = worldBasis()
	}
	axisLen := spec.AxisLen
	if axisLen <= 0 {
		axisLen = DefaultGizmoAxisLen(cam)
	}
	g := GizmoGeometry{
		Valid:    true,
		Mode:     spec.Mode,
		Origin:   spec.Origin,
		OriginPt: oPt,
		AxisLen:  axisLen,
		Basis:    basis,
	}

	for i := range 3 {
		tPt, ok := ProjectWorldToScreen(cam, spec.Origin.Add(basis[i].Scale(axisLen)), w, h)
		if !ok {
			continue
		}
		g.TipPts[i], g.TipOK[i] = tPt, true
		if b, ok := extendPast(oPt, tPt, gizmoBadgeOffsetPx, 10); ok {
			g.BadgePts[i], g.BadgeOK[i] = b, true
		}
	}

	if spec.Mode != GizmoScale {
		return g
	}
	center, half := spec.BoundsCenter, spec.BoundsHalf
	if !spec.HasBounds {
		center = spec.Origin
		half = [3]float64{axisLen * 0.25, axisLen * 0.25, axisLen * 0.25}
	}
	handleLen := clampF64(axisLen*0.58, 0.35, 1.35)
	for k := range 6 {
		ax := k % 3
		sign := 1.0
		if k >= 3 {
			sign = -1.0
		}
		dir := basis[ax].Scale(sign)
		baseWorld := center.Add(dir.Scale(half[ax]))
		bPt, bOK := ProjectWorldToScreen(cam, baseWorld, w, h)
		tPt, tOK := ProjectWorldToScreen(cam, baseWorld.Add(dir.Scale(handleLen)), w, h)
		if !bOK || !tOK {
			continue
		}
		g.ScaleBasePts[k], g.ScaleBaseOK[k] = bPt, true
		g.ScaleTipPts[k], g.ScaleTipOK[k] = tPt, true
		if b, ok := extendPast(bPt, tPt, gizmoBadgeOffsetPx, 4); ok {
			g.ScaleBadgePts[k] = b
		} else {
			g.ScaleBadgePts[k] = tPt
		}
		g.ScaleBadgeOK[k] = true
	}
	return g
}

// extendPast returns the point offsetPx beyond b along a->b, when |ab| > minLen.
func extendPast(a, b f32.Point, offsetPx, minLen float32) (f32.Point, bool) {
	dx, dy := b.X-a.X, b.Y-a.Y
	d := float32(math.Hypot(float64(dx), float64(dy)))
	if d <= minLen {
		return f32.Point{}, false
	}
	return f32.Pt(b.X+dx/d*offsetPx, b.Y+dy/d*offsetPx), true
}

// PlaneQuads projects the XY/XZ/YZ planar move squares (Move mode only).
func (g GizmoGeometry) PlaneQuads(cam camera.State, w, h int) [3]GizmoPlaneQuad {
	var quads [3]GizmoPlaneQuad
	if !g.Valid || g.Mode != GizmoMove {
		return quads
	}
	specs := [3]struct{ hitID, a, b int }{
		{GizmoHitPlaneXY, 0, 1},
		{GizmoHitPlaneXZ, 0, 2},
		{GizmoHitPlaneYZ, 1, 2},
	}
	p0, p1 := g.AxisLen*0.14, g.AxisLen*0.40
	for idx, sp := range specs {
		da, db := g.Basis[sp.a], g.Basis[sp.b]
		corners := [4]math3d.Vec3{
			g.Origin.Add(da.Scale(p0)).Add(db.Scale(p0)),
			g.Origin.Add(da.Scale(p1)).Add(db.Scale(p0)),
			g.Origin.Add(da.Scale(p1)).Add(db.Scale(p1)),
			g.Origin.Add(da.Scale(p0)).Add(db.Scale(p1)),
		}
		q := GizmoPlaneQuad{HitID: sp.hitID, A: sp.a, B: sp.b, OK: true}
		for i, c := range corners {
			pt, ok := ProjectWorldToScreen(cam, c, w, h)
			q.Pts[i] = pt
			q.OK = q.OK && ok
		}
		quads[idx] = q
	}
	return quads
}

func quadArea2(q [4]f32.Point) float64 {
	tri := func(a, b, c f32.Point) float64 {
		return math.Abs(float64((b.X-a.X)*(c.Y-a.Y) - (c.X-a.X)*(b.Y-a.Y)))
	}
	return tri(q[0], q[1], q[2]) + tri(q[0], q[2], q[3])
}

// handleEnd extends a shaft through its badge by the overshoot so grabbing just
// past the badge still hits.
func handleEnd(base, tip, badge f32.Point, badgeOK bool) f32.Point {
	if !badgeOK {
		return tip
	}
	if p, ok := extendPast(base, badge, gizmoShaftOvershootPx, 1e-3); ok {
		return p
	}
	return badge
}

// HitTestGizmo hit-tests pos against g. Priority: rotate rings (Rotate);
// badges then shafts (Scale); badges, planar squares, then shafts (Move).
func HitTestGizmo(g GizmoGeometry, cam camera.State, pos f32.Point, w, h int) (int, bool) {
	if !g.Valid {
		return GizmoHitNone, false
	}
	px, py := float64(pos.X), float64(pos.Y)
	nearest := func(radius float64, n int, dist func(i int) (float64, bool), id func(i int) int) int {
		best, bestDist := GizmoHitNone, radius+1.0
		for i := range n {
			d, ok := dist(i)
			if ok && d <= radius && d < bestDist {
				best, bestDist = id(i), d
			}
		}
		return best
	}
	identity := func(i int) int { return i }
	ptDist := func(p f32.Point) float64 { return math.Hypot(px-float64(p.X), py-float64(p.Y)) }
	segDist := func(a, b f32.Point) float64 {
		return PointToSegDist2D(px, py, float64(a.X), float64(a.Y), float64(b.X), float64(b.Y))
	}

	switch g.Mode {
	case GizmoRotate:
		radius := g.AxisLen * gizmoRingRadiusFactor
		best := nearest(gizmoRingHitRadiusPx, 3, func(i int) (float64, bool) {
			u, v := g.Basis[(i+1)%3], g.Basis[(i+2)%3]
			minD, found := math.Inf(1), false
			var prev f32.Point
			hasPrev := false
			for s := 0; s <= gizmoRingSegments; s++ {
				ang := float64(s) * 2.0 * math.Pi / gizmoRingSegments
				cur, ok := ProjectWorldToScreen(cam, g.Origin.Add(u.Scale(radius*math.Cos(ang))).Add(v.Scale(radius*math.Sin(ang))), w, h)
				if !ok {
					hasPrev = false
					continue
				}
				if hasPrev {
					minD = math.Min(minD, segDist(prev, cur))
					found = true
				}
				prev, hasPrev = cur, true
			}
			return minD, found
		}, identity)
		return best, best >= 0

	case GizmoScale:
		if best := nearest(gizmoScaleHitRadiusPx, 6, func(k int) (float64, bool) {
			return ptDist(g.ScaleBadgePts[k]), g.ScaleBadgeOK[k]
		}, ScaleHandleHitID); best >= 0 {
			return best, true
		}
		best := nearest(gizmoScaleHitRadiusPx, 6, func(k int) (float64, bool) {
			if !g.ScaleBaseOK[k] || !g.ScaleTipOK[k] {
				return 0, false
			}
			return segDist(g.ScaleBasePts[k], handleEnd(g.ScaleBasePts[k], g.ScaleTipPts[k], g.ScaleBadgePts[k], g.ScaleBadgeOK[k])), true
		}, ScaleHandleHitID)
		return best, best >= 0
	}

	// Move: badges always win, then planar squares, then shafts.
	if best := nearest(gizmoAxisHitRadiusPx, 3, func(i int) (float64, bool) {
		return ptDist(g.BadgePts[i]), g.BadgeOK[i]
	}, identity); best >= 0 {
		return best, true
	}
	for _, q := range g.PlaneQuads(cam, w, h) {
		// Reject degenerate edge-on quads (< 16 px^2 projected area).
		if q.OK && quadArea2(q.Pts) >= 32.0 && PointInConvexQuad(pos, q.Pts) {
			return q.HitID, true
		}
	}
	best := nearest(gizmoAxisHitRadiusPx, 3, func(i int) (float64, bool) {
		if !g.TipOK[i] {
			return 0, false
		}
		return segDist(g.OriginPt, handleEnd(g.OriginPt, g.TipPts[i], g.BadgePts[i], g.BadgeOK[i])), true
	}, identity)
	return best, best >= 0
}

type gizmoAxisStyle struct {
	col, bright color.NRGBA
	label       string
}

// gizmoAxisStyles returns X/Y/Z handle colors: Crimson / Amber / SteelBlue with
// brightened hover variants.
func gizmoAxisStyles(pal CadOverlayPalette) [3]gizmoAxisStyle {
	return [3]gizmoAxisStyle{
		{pal.Crimson, brighten(pal.Crimson), "X"},
		{pal.Amber, brighten(pal.Amber), "Y"},
		{pal.SteelBlue, brighten(pal.SteelBlue), "Z"},
	}
}

func brighten(c color.NRGBA) color.NRGBA {
	lift := func(v uint8) uint8 { return uint8(min(255, int(v)+(255-int(v))*2/5)) }
	return color.NRGBA{R: lift(c.R), G: lift(c.G), B: lift(c.B), A: c.A}
}

// DrawGizmo renders g as a bold flat-vector overlay: haloed shafts with solid
// cones (Move), translucent planar squares (Move), cube-capped directional
// handles (Scale), or rings (Rotate), plus circular axis badges and a pivot ring.
// active (being dragged) takes precedence over hover for highlighting; pass
// GizmoHitNone for either when unused.
func DrawGizmo(gtx layout.Context, th *theme.Theme, g GizmoGeometry, cam camera.State, w, h, active, hover int) {
	if !g.Valid {
		return
	}
	pal := NewCadOverlayPalette(th)
	halo := pal.Halo
	badgeInk := color.NRGBA{R: 0x0C, G: 0x0E, B: 0x10, A: 0xFF}
	styles := gizmoAxisStyles(pal)
	isHi := func(hitID int) bool {
		return active == hitID || (active < 0 && hover == hitID)
	}
	view := image.Rect(0, 0, w, h)
	badge := func(center f32.Point, r float32, col color.NRGBA, label string) {
		drawFilledCircle(gtx.Ops, center, r+1.4, halo)
		drawFilledCircle(gtx.Ops, center, r, col)
		drawLabelCenteredAt(gtx, th, label, center, font.Bold, badgeInk, view)
	}

	switch g.Mode {
	case GizmoRotate:
		for i, st := range styles {
			col, strokeW, haloW := st.col, float32(4.2), float32(6.4)
			if isHi(i) {
				col, strokeW, haloW = st.bright, 5.8, 8.0
			}
			u, v := g.Basis[(i+1)%3], g.Basis[(i+2)%3]
			r := g.AxisLen * gizmoRingRadiusFactor
			drawProjected3DRing(gtx.Ops, cam, g.Origin, u, v, r, halo, haloW, w, h)
			drawProjected3DRing(gtx.Ops, cam, g.Origin, u, v, r, col, strokeW, w, h)
		}

	case GizmoScale:
		if hover != GizmoHitNone {
			pointer.CursorGrab.Add(gtx.Ops)
		}
		for k := range 6 {
			if !g.ScaleBaseOK[k] || !g.ScaleTipOK[k] {
				continue
			}
			hitID := ScaleHandleHitID(k)
			st := styles[k%3]
			hi := isHi(hitID)
			col, strokeW, haloW, r := st.col, float32(4.5), float32(6.5), float32(12.0)
			if hi {
				col, strokeW, haloW, r = st.bright, 6.0, 8.0, 13.5
			}
			drawBoldArrow(gtx.Ops, g.ScaleBasePts[k], g.ScaleTipPts[k], col, halo, strokeW, haloW, true, hi)
			if g.ScaleBadgeOK[k] {
				badge(g.ScaleBadgePts[k], r, col, GizmoAxisLabel(hitID))
			}
		}

	default:
		// Planar squares: XY tinted by Z, XZ by Y, YZ by X (the plane normal's color).
		planeStyle := [3]gizmoAxisStyle{styles[2], styles[1], styles[0]}
		for idx, q := range g.PlaneQuads(cam, w, h) {
			if !q.OK {
				continue
			}
			hi := isHi(q.HitID)
			base := planeStyle[idx].col
			fill, edge, edgeW := base, base, float32(1.6)
			fill.A, edge.A = 0x48, 0xCC
			if hi {
				base = planeStyle[idx].bright
				fill, edge, edgeW = base, base, 2.6
				fill.A, edge.A = 0x8C, 0xFF
			}
			fillQuad(gtx.Ops, q.Pts, fill)
			strokeQuad(gtx.Ops, q.Pts, edge, edgeW)
		}
		for i, st := range styles {
			if !g.TipOK[i] {
				continue
			}
			hi := isHi(i)
			col, strokeW, haloW, r := st.col, float32(5.0), float32(7.0), float32(11.0)
			if hi {
				col, strokeW, haloW, r = st.bright, 6.5, 8.5, 12.5
			}
			drawBoldArrow(gtx.Ops, g.OriginPt, g.TipPts[i], col, halo, strokeW, haloW, false, hi)
			if g.BadgeOK[i] {
				badge(g.BadgePts[i], r, col, st.label)
			}
		}
	}

	// Pivot: dark halo, light core, Signal Orange ring.
	drawFilledCircle(gtx.Ops, g.OriginPt, 8.6, halo)
	drawFilledCircle(gtx.Ops, g.OriginPt, 5.4, color.NRGBA{R: 0xF5, G: 0xF7, B: 0xFA, A: 0xFF})
	drawCircleStroke(gtx.Ops, g.OriginPt, 7.2, pal.SignalOrange, 2.2)
}
