package viewport

import (
	"image"
	"math"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

const testW, testH = 800, 600

func gtxFor(ops *op.Ops, src input.Source, w, h int) layout.Context {
	return layout.Context{
		Ops:         ops,
		Source:      src,
		Constraints: layout.Exact(image.Pt(w, h)),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
	}
}

func topCamera() camera.State {
	cam := camera.DefaultIso()
	cam.Snap(camera.PresetTop)
	return cam
}

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

func TestProjectWorldToScreen(t *testing.T) {
	cam := camera.DefaultIso()
	pt, ok := ProjectWorldToScreen(cam, math3d.Vec3{}, testW, testH)
	if !ok || !near(float64(pt.X), testW/2, 0.5) || !near(float64(pt.Y), testH/2, 0.5) {
		t.Fatalf("target must project to viewport center, got %v ok=%v", pt, ok)
	}
	behind := cam.Eye().Add(cam.Eye().Sub(cam.Target))
	if _, ok := ProjectWorldToScreen(cam, behind, testW, testH); ok {
		t.Fatalf("point behind the eye must be rejected")
	}
	if _, ok := ProjectWorldToScreen(cam, math3d.Vec3{}, 1, testH); ok {
		t.Fatalf("degenerate viewport must be rejected")
	}

	// Top view: +Y is screen-right, +X is screen-down.
	top := topCamera()
	o, _ := ProjectWorldToScreen(top, math3d.Vec3{}, testW, testH)
	py, _ := ProjectWorldToScreen(top, math3d.Vec3{Y: 1}, testW, testH)
	px, _ := ProjectWorldToScreen(top, math3d.Vec3{X: 1}, testW, testH)
	if py.X <= o.X || !near(float64(py.Y), float64(o.Y), 1) {
		t.Errorf("+Y should map right of origin in top view: o=%v y=%v", o, py)
	}
	if px.Y <= o.Y || !near(float64(px.X), float64(o.X), 1) {
		t.Errorf("+X should map below origin in top view: o=%v x=%v", o, px)
	}
}

func TestViewportScrollZoomFactor(t *testing.T) {
	if f := ViewportScrollZoomFactor(0); f != 1 {
		t.Fatalf("zero scroll = %v, want 1", f)
	}
	if f := ViewportScrollZoomFactor(-1e6); f != 0.82 {
		t.Fatalf("min clamp = %v", f)
	}
	if f := ViewportScrollZoomFactor(1e6); f != 1.22 {
		t.Fatalf("max clamp = %v", f)
	}
	if a, b := ViewportScrollZoomFactor(10), ViewportScrollZoomFactor(40); !(1 < a && a < b) {
		t.Fatalf("factor must grow with scroll: %v %v", a, b)
	}
}

func TestProjectGizmoAxisDelta(t *testing.T) {
	cam := topCamera()
	wpp := cam.WorldPerPixel(testH, 0)

	// +Y is screen-right: a 50px rightward drag moves +50*wpp meters.
	if got := ProjectGizmoAxisDelta(cam, math3d.Vec3{}, 1, 50, 0, testW, testH, false); !near(got, 50*wpp, 1e-3) {
		t.Errorf("Y drag = %v, want %v", got, 50*wpp)
	}
	// Fine precision scales by 0.2.
	if got := ProjectGizmoAxisDelta(cam, math3d.Vec3{}, 1, 50, 0, testW, testH, true); !near(got, 10*wpp, 1e-3) {
		t.Errorf("fine Y drag = %v, want %v", got, 10*wpp)
	}
	// +X is screen-down: a horizontal drag barely moves X, a downward drag moves +X.
	if got := ProjectGizmoAxisDelta(cam, math3d.Vec3{}, 0, 50, 0, testW, testH, false); !near(got, 0, 1e-3) {
		t.Errorf("perpendicular drag = %v, want ~0", got)
	}
	if got := ProjectGizmoAxisDelta(cam, math3d.Vec3{}, 0, 0, 40, testW, testH, false); !near(got, 40*wpp, 1e-3) {
		t.Errorf("X drag = %v, want %v", got, 40*wpp)
	}
	// Signed direction: dragging along -Y.
	if got := ProjectGizmoDirDelta(cam, math3d.Vec3{}, math3d.Vec3{Y: -2}, 50, 0, testW, testH, false); !near(got, -50*wpp, 1e-3) {
		t.Errorf("-Y dir drag = %v, want %v", got, -50*wpp)
	}
	for _, axis := range []int{-1, 3} {
		if got := ProjectGizmoAxisDelta(cam, math3d.Vec3{}, axis, 50, 50, testW, testH, false); got != 0 {
			t.Errorf("invalid axis %d = %v, want 0", axis, got)
		}
	}
	if got := ProjectGizmoDirDelta(cam, math3d.Vec3{}, math3d.Vec3{}, 50, 50, testW, testH, false); got != 0 {
		t.Errorf("zero direction = %v, want 0", got)
	}
	if got := ProjectGizmoAxisDelta(cam, math3d.Vec3{}, 0, 50, 50, 0, testH, false); got != 0 {
		t.Errorf("zero-width viewport = %v, want 0", got)
	}
}

func TestHitTestGizmo2D(t *testing.T) {
	cam := camera.DefaultIso()
	axisLen := 2.0
	for i, dir := range worldBasis() {
		tip, ok := ProjectWorldToScreen(cam, dir.Scale(axisLen), testW, testH)
		if !ok {
			t.Fatalf("axis %d tip not visible", i)
		}
		if hit, ok := HitTestGizmo2D(math3d.Vec3{}, axisLen, cam, tip, testW, testH); !ok || hit != i {
			t.Errorf("tip of axis %d hit %d ok=%v", i, hit, ok)
		}
	}
	if hit, ok := HitTestGizmo2D(math3d.Vec3{}, axisLen, cam, f32.Pt(2, 2), testW, testH); ok || hit != GizmoHitNone {
		t.Errorf("corner should miss, got %d", hit)
	}
	if _, ok := HitTestGizmo2D(math3d.Vec3{}, 0, cam, f32.Pt(testW/2, testH/2), testW, testH); !ok {
		t.Errorf("origin with default axis length should hit a shaft")
	}
}

func TestGeometryHelpers(t *testing.T) {
	cw := [4]f32.Point{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 10}, {X: 0, Y: 10}}
	ccw := [4]f32.Point{cw[3], cw[2], cw[1], cw[0]}
	for _, q := range [][4]f32.Point{cw, ccw} {
		if !PointInConvexQuad(f32.Pt(5, 5), q) || !PointInConvexQuad(f32.Pt(0, 5), q) {
			t.Errorf("inside/boundary point rejected for %v", q)
		}
		if PointInConvexQuad(f32.Pt(11, 5), q) {
			t.Errorf("outside point accepted for %v", q)
		}
	}
	if d := PointToSegDist2D(5, 3, 0, 0, 10, 0); d != 3 {
		t.Errorf("perpendicular distance = %v, want 3", d)
	}
	if d := PointToSegDist2D(13, 4, 0, 0, 10, 0); d != 5 {
		t.Errorf("endpoint distance = %v, want 5", d)
	}
	if d := PointToSegDist2D(3, 4, 0, 0, 0, 0); d != 5 {
		t.Errorf("degenerate segment distance = %v, want 5", d)
	}
	r := RotateVec3EulerDeg(math3d.Vec3{X: 1}, math3d.Vec3{Z: 90})
	if !near(r.X, 0, 1e-9) || !near(r.Y, 1, 1e-9) || !near(r.Z, 0, 1e-9) {
		t.Errorf("yaw 90 of +X = %+v, want +Y", r)
	}
}

func TestProjectViewCubeFacesAndHitTest(t *testing.T) {
	const boxW, boxH = 156, 74

	faces, _ := ProjectViewCubeFaces(topCamera(), boxW, boxH, nil)
	if len(faces) != 1 || faces[0].Preset != camera.PresetTop || faces[0].Name != "TOP" {
		t.Fatalf("top view must show exactly TOP, got %+v", faces)
	}

	faces, _ = ProjectViewCubeFaces(camera.DefaultIso(), boxW, boxH, nil)
	if len(faces) != 3 {
		t.Fatalf("iso view must show 3 faces, got %d", len(faces))
	}
	for i := 1; i < len(faces); i++ {
		if faces[i].Depth < faces[i-1].Depth {
			t.Fatalf("faces must be sorted back-to-front")
		}
	}
	var top ViewCubeFace
	for _, f := range faces {
		if f.Preset == camera.PresetTop {
			top = f
		}
	}
	if top.Name == "" {
		t.Fatalf("TOP must be visible in the upper iso view")
	}
	if hit, ok := HitTestViewCubeFace(faces, top.Center); !ok || hit.Preset != camera.PresetTop {
		t.Errorf("TOP center hit %+v ok=%v", hit, ok)
	}
	if _, ok := HitTestViewCubeFace(faces, f32.Pt(boxW-2, 2)); ok {
		t.Errorf("triad corner must not hit a face")
	}

	labels := map[camera.Preset]string{camera.PresetLeft: "PORT", camera.PresetRight: "STBD", camera.PresetTop: "TOP", camera.PresetFront: "FRONT", camera.PresetRear: "AFT", camera.PresetBottom: "BOT"}
	faces, _ = ProjectViewCubeFaces(camera.DefaultIso(), boxW, boxH, labels)
	for _, f := range faces {
		if f.Name != labels[f.Preset] {
			t.Errorf("label override: %s -> %q", f.Preset, f.Name)
		}
	}
}

func TestDrawViewCubeClickSnapsPreset(t *testing.T) {
	const boxW, boxH = 156, 74
	th := theme.New()
	cam := camera.DefaultIso()
	var router input.Router
	var st ViewCubeState
	var snapped []camera.Preset
	frame := func(events ...event.Event) {
		router.Queue(events...)
		var ops op.Ops
		DrawViewCube(gtxFor(&ops, router.Source(), boxW, boxH), th, &st, cam, func(p camera.Preset) {
			snapped = append(snapped, p)
		})
		router.Frame(&ops)
	}

	faces, _ := ProjectViewCubeFaces(cam, boxW, boxH, nil)
	var topCenter f32.Point
	for _, f := range faces {
		if f.Preset == camera.PresetTop {
			topCenter = f.Center
		}
	}

	frame()
	frame(pointer.Event{Kind: pointer.Move, Position: topCenter})
	frame()
	if st.HoveredFace() != "TOP" {
		t.Fatalf("hovered face = %q, want TOP", st.HoveredFace())
	}
	frame(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: topCenter},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Position: topCenter},
	)
	if len(snapped) != 1 || snapped[0] != camera.PresetTop {
		t.Fatalf("snapped = %v, want [top]", snapped)
	}

	// Press on a face, release on empty plate: no snap.
	frame(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: topCenter},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Position: f32.Pt(boxW-3, 3)},
	)
	if len(snapped) != 1 {
		t.Fatalf("release off-face must not snap, got %v", snapped)
	}

	frame(pointer.Event{Kind: pointer.Move, Position: f32.Pt(-50, -50)})
	st.ForcedHover = "front"
	frame()
	if st.HoveredFace() != "front" {
		t.Errorf("forced hover = %q", st.HoveredFace())
	}
}

func TestGizmoMoveHitTest(t *testing.T) {
	cam := camera.DefaultIso()
	g := ResolveGizmoGeometry(GizmoSpec{AxisLen: 2}, cam, testW, testH)
	if !g.Valid || g.Mode != GizmoMove {
		t.Fatalf("invalid geometry %+v", g)
	}
	if g.Basis != worldBasis() {
		t.Fatalf("zero basis must default to world axes")
	}
	for i := range 3 {
		if !g.BadgeOK[i] {
			t.Fatalf("badge %d not resolved", i)
		}
		if hit, ok := HitTestGizmo(g, cam, g.BadgePts[i], testW, testH); !ok || hit != i {
			t.Errorf("badge %d hit %d", i, hit)
		}
		mid := f32.Pt((g.OriginPt.X+g.TipPts[i].X)/2, (g.OriginPt.Y+g.TipPts[i].Y)/2)
		if hit, ok := HitTestGizmo(g, cam, mid, testW, testH); !ok || hit != i {
			// The shaft midpoint may fall inside a planar square; that is the only allowed alternative.
			if hit < GizmoHitPlaneXY || hit > GizmoHitPlaneYZ {
				t.Errorf("shaft %d midpoint hit %d", i, hit)
			}
		}
	}
	quads := g.PlaneQuads(cam, testW, testH)
	xy := quads[0]
	if !xy.OK || xy.HitID != GizmoHitPlaneXY {
		t.Fatalf("XY quad not resolved: %+v", xy)
	}
	c := f32.Pt((xy.Pts[0].X+xy.Pts[2].X)/2, (xy.Pts[0].Y+xy.Pts[2].Y)/2)
	if hit, ok := HitTestGizmo(g, cam, c, testW, testH); !ok || hit != GizmoHitPlaneXY {
		t.Errorf("XY quad center hit %d", hit)
	}
	if hit, ok := HitTestGizmo(g, cam, f32.Pt(3, 3), testW, testH); ok || hit != GizmoHitNone {
		t.Errorf("corner should miss, got %d", hit)
	}
	if hit, ok := HitTestGizmo(GizmoGeometry{}, cam, c, testW, testH); ok || hit != GizmoHitNone {
		t.Errorf("invalid geometry must miss")
	}
}

func TestGizmoScaleSixHandles(t *testing.T) {
	cam := camera.DefaultIso()
	spec := GizmoSpec{
		Mode: GizmoScale, AxisLen: 2,
		HasBounds: true, BoundsCenter: math3d.Vec3{X: 0.5}, BoundsHalf: [3]float64{1.0, 0.6, 0.3},
	}
	g := ResolveGizmoGeometry(spec, cam, testW, testH)
	if q := g.PlaneQuads(cam, testW, testH); q[0].OK || q[1].OK || q[2].OK {
		t.Fatalf("scale mode must not expose planar squares")
	}
	seen := map[int]bool{}
	for k := range 6 {
		if !g.ScaleBadgeOK[k] {
			t.Fatalf("scale handle %d unresolved", k)
		}
		want := ScaleHandleHitID(k)
		hit, ok := HitTestGizmo(g, cam, g.ScaleBadgePts[k], testW, testH)
		if !ok || hit != want {
			t.Errorf("scale badge %d hit %d, want %d", k, hit, want)
		}
		seen[hit] = true
		if !IsGizmoAxisHit(want) {
			t.Errorf("hit %d must be an axis hit", want)
		}
	}
	if len(seen) != 6 {
		t.Fatalf("expected 6 distinct handles, got %v", seen)
	}
	// Opposite handles sit on opposite faces: +X base is farther along screen +X dir than -X base.
	plusX, _ := ProjectWorldToScreen(cam, math3d.Vec3{X: 1.5}, testW, testH)
	minusX, _ := ProjectWorldToScreen(cam, math3d.Vec3{X: -0.5}, testW, testH)
	if dist(g.ScaleBasePts[0], plusX) > 1 || dist(g.ScaleBasePts[3], minusX) > 1 {
		t.Errorf("scale bases not on bounds faces: %v %v", g.ScaleBasePts[0], g.ScaleBasePts[3])
	}
	if d := GizmoAxisDir(GizmoHitAxisNegY, g.Basis); d != (math3d.Vec3{Y: -1}) {
		t.Errorf("-Y dir = %+v", d)
	}
	if l := GizmoAxisLabel(GizmoHitAxisNegZ); l != "-Z" {
		t.Errorf("label = %q", l)
	}
	if n := GizmoPlaneNormal(GizmoHitPlaneXZ, g.Basis); n != (math3d.Vec3{Y: 1}) {
		t.Errorf("XZ normal = %+v", n)
	}
}

func TestGizmoRotateRings(t *testing.T) {
	cam := camera.DefaultIso()
	g := ResolveGizmoGeometry(GizmoSpec{Mode: GizmoRotate, AxisLen: 2}, cam, testW, testH)
	r := g.AxisLen * gizmoRingRadiusFactor
	for i := range 3 {
		u, v := g.Basis[(i+1)%3], g.Basis[(i+2)%3]
		onRing := u.Scale(r * math.Cos(math.Pi/4)).Add(v.Scale(r * math.Sin(math.Pi/4)))
		pt, ok := ProjectWorldToScreen(cam, onRing, testW, testH)
		if !ok {
			t.Fatalf("ring %d sample not visible", i)
		}
		if hit, ok := HitTestGizmo(g, cam, pt, testW, testH); !ok || hit != i {
			t.Errorf("ring %d hit %d", i, hit)
		}
	}
	if hit, ok := HitTestGizmo(g, cam, g.OriginPt, testW, testH); ok {
		t.Errorf("ring center must miss, got %d", hit)
	}
}

func dist(a, b f32.Point) float64 {
	return math.Hypot(float64(a.X-b.X), float64(a.Y-b.Y))
}

func TestDrawSmokeAllModesAndThemes(t *testing.T) {
	cam := camera.DefaultIso()
	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		for _, mode := range []GizmoMode{GizmoMove, GizmoScale, GizmoRotate} {
			for _, sz := range [][2]int{{1, 1}, {64, 48}, {testW, testH}} {
				g := ResolveGizmoGeometry(GizmoSpec{Mode: mode}, cam, sz[0], sz[1])
				var ops op.Ops
				DrawGizmo(gtxFor(&ops, input.Source{}, sz[0], sz[1]), th, g, cam, sz[0], sz[1], GizmoHitNone, GizmoHitAxisY)
				DrawGizmo(gtxFor(&ops, input.Source{}, sz[0], sz[1]), th, g, cam, sz[0], sz[1], GizmoHitAxisX, GizmoHitNone)
			}
		}
		for _, sz := range [][2]int{{10, 10}, {40, 30}, {156, 74}, {600, 600}} {
			var ops op.Ops
			var st ViewCubeState
			st.ForcedHover = "TOP"
			if d := DrawViewCube(gtxFor(&ops, input.Source{}, sz[0], sz[1]), th, &st, cam, nil); d.Size != image.Pt(sz[0], sz[1]) {
				t.Fatalf("viewcube size %v, want %v", d.Size, sz)
			}
		}
		var ops op.Ops
		DrawViewCube(gtxFor(&ops, input.Source{}, 156, 74), th, nil, cam, nil)
	}
}

func TestFrameLRUEviction(t *testing.T) {
	c := newFrameLRU(2)
	k := func(s string) previewFrameKey { return previewFrameKey{subject: s, w: 1, h: 1} }
	c.put(k("a"), paint.ImageOp{})
	c.put(k("b"), paint.ImageOp{})
	if _, ok := c.get(k("a")); !ok {
		t.Fatalf("a must be cached")
	}
	c.put(k("c"), paint.ImageOp{}) // evicts b (a was refreshed)
	if _, ok := c.get(k("b")); ok {
		t.Fatalf("b must be evicted")
	}
	if _, ok := c.get(k("a")); !ok {
		t.Fatalf("a must survive")
	}
	c.put(k("c"), paint.ImageOp{})
	if c.len() != 2 {
		t.Fatalf("len = %d, want 2", c.len())
	}
	if newFrameLRU(0).cap != 1 {
		t.Fatalf("capacity must be at least 1")
	}
}

func TestPreview3DCachingAndOrbit(t *testing.T) {
	renders := 0
	var lastCam camera.State
	render := func(cam camera.State, w, h int, dark bool) image.Image {
		renders++
		lastCam = cam
		return image.NewRGBA(image.Rect(0, 0, w, h))
	}
	bbox := math3d.BBox3{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}

	p := NewPreview3D()
	if _, ok := p.Frame(100, 80, true); ok {
		t.Fatalf("frame without subject must fail")
	}
	p.SetSubject("valve-dn50", bbox, render)
	iso := camera.DefaultIso()
	if yaw, pitch := p.Angles(); yaw != iso.YawRad || pitch != iso.PitchRad {
		t.Fatalf("new subject must start at iso view")
	}

	p.Frame(100, 80, true)
	p.Frame(100, 80, true)
	if renders != 1 {
		t.Fatalf("identical frames must hit cache, renders=%d", renders)
	}
	if lastCam.YawRad != iso.YawRad {
		t.Fatalf("render camera must use the orbit yaw")
	}

	p.Orbit(0.1, 0) // < half-degree quantum
	p.Frame(100, 80, true)
	if renders != 1 {
		t.Fatalf("sub-quantum orbit must hit cache, renders=%d", renders)
	}
	p.Orbit(30, 0)
	p.Frame(100, 80, true)
	p.Frame(100, 80, false)
	p.Frame(10, 10, false) // clamped to minimum size
	if renders != 4 {
		t.Fatalf("orbit/theme/size changes must re-render, renders=%d", renders)
	}

	p.Orbit(0, 1e6)
	if _, pitch := p.Angles(); pitch != previewMaxPitch {
		t.Fatalf("pitch must clamp, got %v", pitch)
	}
	p.Orbit(math.NaN(), 0)
	if yaw, _ := p.Angles(); math.IsNaN(yaw) {
		t.Fatalf("NaN orbit must be ignored")
	}

	p.SetSubject("pump-p101", bbox, render)
	if yaw, _ := p.Angles(); yaw != iso.YawRad {
		t.Fatalf("subject change must reset orbit")
	}

	nilRender := NewPreview3D()
	nilRender.SetSubject("x", bbox, func(camera.State, int, int, bool) image.Image { return nil })
	if _, ok := nilRender.Frame(64, 64, true); ok {
		t.Fatalf("nil image must report failure")
	}
}

func TestPreview3DDragToOrbit(t *testing.T) {
	th := theme.New()
	var router input.Router
	p := NewPreview3D()
	p.SetSubject("part", math3d.BBox3{Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}, func(_ camera.State, w, h int, _ bool) image.Image {
		return image.NewRGBA(image.Rect(0, 0, w, h))
	})
	frame := func(events ...event.Event) {
		router.Queue(events...)
		var ops op.Ops
		p.Layout(gtxFor(&ops, router.Source(), 200, 160), th)
		router.Frame(&ops)
	}
	frame()
	yaw0, pitch0 := p.Angles()
	frame(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: f32.Pt(100, 80)},
		pointer.Event{Kind: pointer.Move, Buttons: pointer.ButtonPrimary, Position: f32.Pt(140, 100)},
	)
	if !p.Dragging() {
		t.Fatalf("expected dragging after press")
	}
	frame(pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Position: f32.Pt(140, 100)})
	yaw1, pitch1 := p.Angles()
	if !near(yaw1, yaw0-40*previewOrbitYawPerPx, 1e-9) || !near(pitch1, pitch0+20*previewOrbitPitchPerPx, 1e-9) {
		t.Fatalf("orbit = (%v, %v), want (%v, %v)", yaw1, pitch1, yaw0-40*previewOrbitYawPerPx, pitch0+20*previewOrbitPitchPerPx)
	}
	if p.Dragging() {
		t.Fatalf("release must end the drag")
	}

	var ops op.Ops
	if d := p.Layout(gtxFor(&ops, input.Source{}, 20, 20), th); d.Size != image.Pt(20, 20) {
		t.Fatalf("tiny layout size = %v", d.Size)
	}
}
