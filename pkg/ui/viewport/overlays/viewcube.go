// Package overlays provides shared 3D CAD viewport overlays: interactive
// ViewCube with face hover highlight and smooth snap-orbit animation, rotating
// origin axis triad, measurement ruler HUD, section-cut plane HUD, gizmo mode
// readout, and FPS/frame-time telemetry counter.
package overlays

import (
	"image"
	"image/color"
	"math"
	"strings"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

const overlayMinTextSp = unit.Sp(12)

// ProjectedFace describes one front-facing 3D ViewCube quad projected into
// local ViewCube pixel coordinates.
type ProjectedFace struct {
	Name   string
	Preset camera.Preset
	Quad   [4]f32.Point
	Center f32.Point
	Depth  float64
	Tone   uint8
}

// SnapAnimator smoothly interpolates camera YawRad and PitchRad toward a
// target canonical ViewCube preset over Duration.
type SnapAnimator struct {
	Active     bool
	StartTime  time.Time
	Duration   time.Duration
	FromYaw    float64
	FromPitch  float64
	ToYaw      float64
	ToPitch    float64
	TargetProj camera.Projection
}

// Start begins a smooth snap-orbit transition from cam toward preset.
func (a *SnapAnimator) Start(cam camera.State, preset camera.Preset, now time.Time) {
	dst := cam
	dst.Snap(preset)
	a.Active = true
	a.StartTime = now
	if a.Duration <= 0 {
		a.Duration = 220 * time.Millisecond
	}
	a.FromYaw = cam.YawRad
	a.FromPitch = cam.PitchRad
	a.ToYaw = dst.YawRad
	a.ToPitch = dst.PitchRad
	a.TargetProj = dst.Proj
}

// Step advances the animation at now and writes the interpolated orientation
// onto cam. Returns true while animation is still in progress.
func (a *SnapAnimator) Step(cam *camera.State, now time.Time) bool {
	if !a.Active || cam == nil {
		return false
	}
	dur := a.Duration
	if dur <= 0 {
		dur = 220 * time.Millisecond
	}
	t := now.Sub(a.StartTime).Seconds() / dur.Seconds()
	if t >= 1.0 {
		cam.YawRad = a.ToYaw
		cam.PitchRad = a.ToPitch
		cam.Proj = a.TargetProj
		a.Active = false
		return false
	}
	if t < 0 {
		t = 0
	}
	// Smooth cubic ease-out.
	u := 1.0 - math.Pow(1.0-t, 3.0)
	dYaw := wrapAngleDelta(a.ToYaw - a.FromYaw)
	cam.YawRad = a.FromYaw + dYaw*u
	cam.PitchRad = a.FromPitch + (a.ToPitch-a.FromPitch)*u
	return true
}

func wrapAngleDelta(rad float64) float64 {
	for rad > math.Pi {
		rad -= 2 * math.Pi
	}
	for rad < -math.Pi {
		rad += 2 * math.Pi
	}
	return rad
}

// ProjectViewCubeFaces projects all 6 ViewCube faces using the live camera
// basis, filters front-facing quads, and sorts them back-to-front.
func ProjectViewCubeFaces(cam camera.State, boxW, boxH int) ([]ProjectedFace, [8]f32.Point) {
	var buf [6]ProjectedFace
	visible, pts := projectViewCubeFacesInto(cam, boxW, boxH, &buf)
	out := make([]ProjectedFace, len(visible))
	copy(out, visible)
	return out, pts
}

func projectViewCubeFacesInto(cam camera.State, boxW, boxH int, buf *[6]ProjectedFace) ([]ProjectedFace, [8]f32.Point) {
	right, up, fwd := cam.Basis()
	cubeCX := float32(boxW) * 0.34
	cubeCY := float32(boxH) * 0.52
	cubeScale := float32(min(boxW, boxH)) * 0.27

	verts := [8]math3d.Vec3{
		{X: -1, Y: -1, Z: -1},
		{X: 1, Y: -1, Z: -1},
		{X: 1, Y: 1, Z: -1},
		{X: -1, Y: 1, Z: -1},
		{X: -1, Y: -1, Z: 1},
		{X: 1, Y: -1, Z: 1},
		{X: 1, Y: 1, Z: 1},
		{X: -1, Y: 1, Z: 1},
	}
	var pts [8]f32.Point
	for i, v := range verts {
		px := float32(v.Dot(right)) * cubeScale
		py := -float32(v.Dot(up)) * cubeScale
		pts[i] = f32.Pt(cubeCX+px, cubeCY+py)
	}

	type faceSpec struct {
		name   string
		preset camera.Preset
		idx    [4]int
		normal math3d.Vec3
		tone   uint8
	}
	specs := [6]faceSpec{
		{"TOP", camera.PresetTop, [4]int{4, 5, 6, 7}, math3d.Vec3{Z: 1}, 0x36},
		{"BOT", camera.PresetBottom, [4]int{0, 3, 2, 1}, math3d.Vec3{Z: -1}, 0x1E},
		{"PORT", camera.PresetLeft, [4]int{0, 1, 5, 4}, math3d.Vec3{Y: -1}, 0x2A},
		{"STBD", camera.PresetRight, [4]int{2, 3, 7, 6}, math3d.Vec3{Y: 1}, 0x26},
		{"FRONT", camera.PresetFront, [4]int{0, 4, 7, 3}, math3d.Vec3{X: -1}, 0x30},
		{"AFT", camera.PresetRear, [4]int{1, 2, 6, 5}, math3d.Vec3{X: 1}, 0x22},
	}

	visible := buf[:0]
	for _, sp := range specs {
		depth := -sp.normal.Dot(fwd)
		if depth <= 0.02 {
			continue
		}
		q := [4]f32.Point{pts[sp.idx[0]], pts[sp.idx[1]], pts[sp.idx[2]], pts[sp.idx[3]]}
		cx := (q[0].X + q[1].X + q[2].X + q[3].X) * 0.25
		cy := (q[0].Y + q[1].Y + q[2].Y + q[3].Y) * 0.25
		visible = append(visible, ProjectedFace{
			Name:   sp.name,
			Preset: sp.preset,
			Quad:   q,
			Center: f32.Pt(cx, cy),
			Depth:  depth,
			Tone:   sp.tone,
		})
	}
	// Inline insertion sort (<= 3 visible faces) avoids reflect.Swapper heap allocs.
	for i := 1; i < len(visible); i++ {
		cur := visible[i]
		j := i - 1
		for j >= 0 && visible[j].Depth > cur.Depth {
			visible[j+1] = visible[j]
			j--
		}
		visible[j+1] = cur
	}
	return visible, pts
}

// PointInConvexQuad reports whether pt lies inside or on the boundary of q.
func PointInConvexQuad(pt f32.Point, q [4]f32.Point) bool {
	hasPos := false
	hasNeg := false
	for i := 0; i < 4; i++ {
		a := q[i]
		b := q[(i+1)%4]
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

// HitTestFace returns the front-most projected ViewCube face containing pt.
func HitTestFace(faces []ProjectedFace, pt f32.Point) (ProjectedFace, bool) {
	for i := len(faces) - 1; i >= 0; i-- {
		if PointInConvexQuad(pt, faces[i].Quad) {
			return faces[i], true
		}
	}
	return ProjectedFace{}, false
}

// ViewCubeCallbacks wires ViewCube clicks and drags to camera preset snaps,
// projection toggles, and free-orbit drag deltas.
type ViewCubeCallbacks struct {
	OnSnapPreset       func(preset camera.Preset)
	OnToggleProjection func()
	// OnOrbit is invoked when the user drags on the 3D ViewCube (delta yaw/pitch in radians).
	OnOrbit func(dYaw, dPitch float64)
}

// OppositePreset returns the opposite orthographic view preset for repeat-click
// face flipping (TOP<->BOT, PORT<->STBD, FRONT<->AFT).
func OppositePreset(p camera.Preset) camera.Preset {
	switch p {
	case camera.PresetTop:
		return camera.PresetBottom
	case camera.PresetBottom:
		return camera.PresetTop
	case camera.PresetLeft:
		return camera.PresetRight
	case camera.PresetRight:
		return camera.PresetLeft
	case camera.PresetFront:
		return camera.PresetRear
	case camera.PresetRear:
		return camera.PresetFront
	default:
		return p
	}
}

// CameraMatchesPreset reports whether cam is currently aligned with canonical preset p.
func CameraMatchesPreset(cam camera.State, p camera.Preset) bool {
	if p == camera.PresetIso {
		return false
	}
	dst := cam
	dst.Snap(p)
	if math.Abs(cam.PitchRad-dst.PitchRad) > 0.08 {
		return false
	}
	if p == camera.PresetTop || p == camera.PresetBottom {
		return true
	}
	return math.Abs(wrapAngleDelta(cam.YawRad-dst.YawRad)) <= 0.08
}

// viewCubeFaceLabel returns the concise resting/hover label rendered on a ViewCube quad.
func viewCubeFaceLabel(name string) string {
	if strings.EqualFold(name, "FRONT") {
		return "FWD"
	}
	return name
}

// ViewCubeOpts configures optional frosted Liquid Glass backdrop compositing
// and positioning for ViewCube.LayoutWithOpts.
type ViewCubeOpts struct {
	BackdropOp       paint.ImageOp // Optional cached blurred 3D viewport backdrop
	BackdropImg      *image.RGBA   // Optional cached blurred 1/4-res RGBA for Snell's Law Liquid Glass optics
	BackdropVersion  uint64        // Monotonic scene version keying the Liquid Lens cache (0ms idle)
	BackdropFullSize image.Point   // Full viewport pixel size that BackdropOp / BackdropImg spans
	BackdropOffset   image.Point   // Optional explicit offset; when zero, computed from (ox, oy)
	RightOffsetPx    int           // Additional right margin in pixels (e.g. to clear a floating right inspector)
	TopOffsetPx      int           // Additional top margin in pixels
}

// ViewCube holds retained Gio widget state for the interactive 3D ViewCube
// and rotating orientation triad overlay.
type ViewCube struct {
	Snap SnapAnimator

	vcTop   widget.Clickable
	vcPort  widget.Clickable
	vcFront widget.Clickable
	vcAft   widget.Clickable
	vcIso   widget.Clickable
	vcProj  widget.Clickable

	btnHover      [6]bool
	cubeTag       int
	pointerInside bool
	hoverPos      f32.Point
	pressedFace   string
	pressPos      f32.Point
	lastDragPos   f32.Point
	dragging      bool
	forcedHover   string
	backdropOpts  ViewCubeOpts

	labelMetric  unit.Metric
	labelMat     *material.Theme
	labelSizes   [6][2]image.Point
	labelSizesOK [6][2]bool
}

func viewCubeFaceLabelIdx(lbl string) int {
	switch lbl {
	case "TOP":
		return 0
	case "BOT":
		return 1
	case "PORT":
		return 2
	case "STBD":
		return 3
	case "FWD":
		return 4
	case "AFT":
		return 5
	default:
		return -1
	}
}

func (v *ViewCube) measureFaceLabel(gtx layout.Context, th *theme.Theme, lbl string, bold bool) image.Point {
	idx := viewCubeFaceLabelIdx(lbl)
	if idx < 0 {
		return measureOverlayLabel(gtx, th, lbl, bold)
	}
	if v.labelMetric != gtx.Metric || v.labelMat != th.Mat {
		v.labelMetric = gtx.Metric
		v.labelMat = th.Mat
		v.labelSizesOK = [6][2]bool{}
	}
	b := 0
	if bold {
		b = 1
	}
	if !v.labelSizesOK[idx][b] {
		v.labelSizes[idx][b] = measureOverlayLabel(gtx, th, lbl, bold)
		v.labelSizesOK[idx][b] = true
	}
	return v.labelSizes[idx][b]
}

// SetBackdrop configures a cached frosted viewport backdrop and optional safe
// margins used by subsequent Layout calls.
func (v *ViewCube) SetBackdrop(opts ViewCubeOpts) {
	v.backdropOpts = opts
}

// SetForcedHoverFace overrides the highlighted ViewCube face (useful for QA tests).
func (v *ViewCube) SetForcedHoverFace(name string) {
	n := strings.ToUpper(strings.TrimSpace(name))
	if n == "FWD" {
		n = "FRONT"
	}
	v.forcedHover = n
}

// Layout draws the top-right frosted Liquid Glass 3D ViewCube, live rotating
// XYZ triad, clickable face pills (TOP, PORT, FWD, AFT, ISO), and PERSP/ORTHO toggle.
func (v *ViewCube) Layout(
	gtx layout.Context,
	th *theme.Theme,
	cam camera.State,
	physW, physH int,
	cb ViewCubeCallbacks,
) layout.Dimensions {
	return v.LayoutWithOpts(gtx, th, cam, physW, physH, cb, v.backdropOpts)
}

// LayoutWithOpts draws the frosted Liquid Glass 3D ViewCube with explicit
// backdrop compositing and safe-offset options.
func (v *ViewCube) LayoutWithOpts(
	gtx layout.Context,
	th *theme.Theme,
	cam camera.State,
	physW, physH int,
	cb ViewCubeCallbacks,
	opts ViewCubeOpts,
) layout.Dimensions {
	if th == nil || physW < 300 || physH < 200 {
		return layout.Dimensions{}
	}

	boxW := gtx.Dp(unit.Dp(164))
	cubeH := gtx.Dp(unit.Dp(74))
	btnH := gtx.Dp(unit.Dp(22))
	rowGap := gtx.Dp(unit.Dp(3))
	pad := gtx.Dp(unit.Dp(4))
	boxH := cubeH + 2*btnH + rowGap + pad*2
	marginR := gtx.Dp(unit.Dp(10)) + max(0, opts.RightOffsetPx)
	marginT := gtx.Dp(unit.Dp(10)) + max(0, opts.TopOffsetPx)
	ox := max(4, physW-boxW-marginR)
	oy := marginT

	off := op.Offset(image.Pt(ox, oy)).Push(gtx.Ops)
	defer off.Pop()

	bOff := opts.BackdropOffset
	if bOff == (image.Point{}) && (opts.BackdropOp.Size().X > 0 || opts.BackdropImg != nil) {
		bOff = image.Pt(ox, oy)
	}

	cgtx := gtx
	cgtx.Constraints = layout.Exact(image.Pt(boxW, boxH))
	return components.GlassSurface(cgtx, th, components.GlassOpts{
		Radius:           th.RadiusCard,
		Clear:            true,
		BackdropOp:       opts.BackdropOp,
		BackdropImg:      opts.BackdropImg,
		BackdropVersion:  opts.BackdropVersion,
		BackdropFullSize: opts.BackdropFullSize,
		BackdropOffset:   bOff,
	}, func(gtx layout.Context) layout.Dimensions {
		v.drawInteractiveCube(gtx, th, cam, boxW, cubeH, cb)

		// Row 1: TOP/BOT | PORT/STBD | FWD (borderless tonal pills).
		topLabel, topPreset := "TOP", camera.PresetTop
		if CameraMatchesPreset(cam, camera.PresetTop) {
			topLabel, topPreset = "BOT", camera.PresetBottom
		}
		portLabel, portPreset := "PORT", camera.PresetLeft
		if CameraMatchesPreset(cam, camera.PresetLeft) {
			portLabel, portPreset = "STBD", camera.PresetRight
		}
		innerW := max(1, boxW-pad*2)
		row1Off := op.Offset(image.Pt(pad, cubeH+pad)).Push(gtx.Ops)
		r1Gtx := gtx
		r1Gtx.Constraints = layout.Exact(image.Pt(innerW, btnH))
		layout.Flex{Axis: layout.Horizontal}.Layout(r1Gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return viewCubeBtn(gtx, th, &v.vcTop, &v.btnHover[0], topLabel, CameraMatchesPreset(cam, camera.PresetBottom), btnH, func() {
					v.triggerSnap(cam, topPreset, gtx.Now, cb)
				})
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(3)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return viewCubeBtn(gtx, th, &v.vcPort, &v.btnHover[1], portLabel, CameraMatchesPreset(cam, camera.PresetRight), btnH, func() {
					v.triggerSnap(cam, portPreset, gtx.Now, cb)
				})
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(3)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return viewCubeBtn(gtx, th, &v.vcFront, &v.btnHover[2], "FWD", CameraMatchesPreset(cam, camera.PresetFront), btnH, func() {
					v.triggerSnapOrFlip(cam, camera.PresetFront, gtx.Now, cb)
				})
			}),
		)
		row1Off.Pop()

		// Row 2: AFT | ISO | PERSP/ORTHO
		isOrtho := cam.Proj == camera.Orthographic
		projLbl := "PERSP"
		if isOrtho {
			projLbl = "ORTHO"
		}
		row2Off := op.Offset(image.Pt(pad, cubeH+pad+btnH+rowGap)).Push(gtx.Ops)
		r2Gtx := gtx
		r2Gtx.Constraints = layout.Exact(image.Pt(innerW, btnH))
		layout.Flex{Axis: layout.Horizontal}.Layout(r2Gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return viewCubeBtn(gtx, th, &v.vcAft, &v.btnHover[3], "AFT", CameraMatchesPreset(cam, camera.PresetRear), btnH, func() {
					v.triggerSnapOrFlip(cam, camera.PresetRear, gtx.Now, cb)
				})
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(3)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return viewCubeBtn(gtx, th, &v.vcIso, &v.btnHover[4], "ISO", false, btnH, func() {
					v.triggerSnap(cam, camera.PresetIso, gtx.Now, cb)
				})
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(3)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return viewCubeBtn(gtx, th, &v.vcProj, &v.btnHover[5], projLbl, isOrtho, btnH, func() {
					if cb.OnToggleProjection != nil {
						cb.OnToggleProjection()
					}
				})
			}),
		)
		row2Off.Pop()

		return layout.Dimensions{Size: image.Pt(boxW, boxH)}
	})
}

func (v *ViewCube) triggerSnap(cam camera.State, preset camera.Preset, now time.Time, cb ViewCubeCallbacks) {
	v.Snap.Start(cam, preset, now)
	if cb.OnSnapPreset != nil {
		cb.OnSnapPreset(preset)
	}
}

func (v *ViewCube) triggerSnapOrFlip(cam camera.State, preset camera.Preset, now time.Time, cb ViewCubeCallbacks) {
	if CameraMatchesPreset(cam, preset) {
		preset = OppositePreset(preset)
	}
	v.triggerSnap(cam, preset, now, cb)
}

func (v *ViewCube) drawInteractiveCube(
	gtx layout.Context,
	th *theme.Theme,
	cam camera.State,
	boxW, boxH int,
	cb ViewCubeCallbacks,
) {
	var facesBuf [6]ProjectedFace
	faces, pts := projectViewCubeFacesInto(cam, boxW, boxH, &facesBuf)

	cubeArea := clip.Rect{Max: image.Pt(boxW, boxH)}.Push(gtx.Ops)
	event.Op(gtx.Ops, &v.cubeTag)
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &v.cubeTag,
			Kinds:  pointer.Move | pointer.Drag | pointer.Enter | pointer.Leave | pointer.Press | pointer.Release | pointer.Cancel,
		})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Enter, pointer.Move:
			changed := !v.pointerInside
			v.pointerInside = true
			v.hoverPos = pe.Position
			if changed {
				gtx.Execute(op.InvalidateCmd{})
			}
		case pointer.Leave, pointer.Cancel:
			changed := v.pointerInside || v.dragging
			v.pointerInside = false
			v.pressedFace = ""
			v.dragging = false
			if changed {
				gtx.Execute(op.InvalidateCmd{})
			}
		case pointer.Press:
			v.pointerInside = true
			v.hoverPos = pe.Position
			v.pressPos = pe.Position
			v.lastDragPos = pe.Position
			v.dragging = false
			if hit, ok := HitTestFace(faces, pe.Position); ok {
				v.pressedFace = hit.Name
			} else {
				v.pressedFace = ""
			}
		case pointer.Drag:
			v.hoverPos = pe.Position
			dx := float64(pe.Position.X - v.lastDragPos.X)
			dy := float64(pe.Position.Y - v.lastDragPos.Y)
			if !v.dragging && math.Hypot(float64(pe.Position.X-v.pressPos.X), float64(pe.Position.Y-v.pressPos.Y)) >= 4.0 {
				v.dragging = true
				v.pressedFace = ""
			}
			v.lastDragPos = pe.Position
			if v.dragging && cb.OnOrbit != nil && (dx != 0 || dy != 0) {
				cb.OnOrbit(-dx*0.012, dy*0.012)
				gtx.Execute(op.InvalidateCmd{})
			}
		case pointer.Release:
			wasDragging := v.dragging
			v.dragging = false
			if !wasDragging {
				if hit, ok := HitTestFace(faces, pe.Position); ok {
					if v.pressedFace == "" || v.pressedFace == hit.Name {
						v.triggerSnapOrFlip(cam, hit.Preset, gtx.Now, cb)
					}
				}
			}
			v.pressedFace = ""
		}
	}

	hoveredName := v.forcedHover
	if v.dragging {
		pointer.CursorGrabbing.Add(gtx.Ops)
	} else if v.pointerInside {
		if hit, ok := HitTestFace(faces, v.hoverPos); ok {
			hoveredName = hit.Name
			pointer.CursorPointer.Add(gtx.Ops)
		}
	}
	if hoveredName == "" {
		switch {
		case v.vcTop.Hovered():
			if CameraMatchesPreset(cam, camera.PresetTop) {
				hoveredName = "BOT"
			} else {
				hoveredName = "TOP"
			}
		case v.vcPort.Hovered():
			if CameraMatchesPreset(cam, camera.PresetLeft) {
				hoveredName = "STBD"
			} else {
				hoveredName = "PORT"
			}
		case v.vcFront.Hovered():
			hoveredName = "FRONT"
		case v.vcAft.Hovered():
			hoveredName = "AFT"
		}
	}

	var hoveredFace *ProjectedFace
	for i := range faces {
		f := &faces[i]
		var fp clip.Path
		fp.Begin(gtx.Ops)
		fp.MoveTo(f.Quad[0])
		fp.LineTo(f.Quad[1])
		fp.LineTo(f.Quad[2])
		fp.LineTo(f.Quad[3])
		fp.Close()

		var fill color.NRGBA
		if f.Name == hoveredName {
			fill = color.NRGBA{
				R: th.Pal.AccentPrimary.R,
				G: th.Pal.AccentPrimary.G,
				B: th.Pal.AccentPrimary.B,
				A: 85,
			}
			hoveredFace = f
		} else if th.Dark {
			fill = color.NRGBA{R: f.Tone, G: f.Tone + 2, B: f.Tone + 5, A: 0xD8}
		} else {
			tone := uint8(248 - int(f.Tone))
			fill = color.NRGBA{R: tone, G: tone - 2, B: tone - 4, A: 0xD8}
		}
		paint.FillShape(gtx.Ops, fill, clip.Outline{Path: fp.End()}.Op())
	}

	edges := [12][2]int{
		{0, 1}, {1, 2}, {2, 3}, {3, 0},
		{4, 5}, {5, 6}, {6, 7}, {7, 4},
		{0, 4}, {1, 5}, {2, 6}, {3, 7},
	}
	var wire clip.Path
	wire.Begin(gtx.Ops)
	for _, e := range edges {
		wire.MoveTo(pts[e[0]])
		wire.LineTo(pts[e[1]])
	}
	paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: wire.End(), Width: 1.1}.Op())

	// Render resting labels (TOP, FWD, PORT, STBD, AFT, BOT) front-to-back ONLY
	// when the face faces the camera cleanly (Depth >= 0.42), its projected width
	// fits the measured label + 6dp margin, and it neither violates minSepX/Y
	// (42dp x 18dp) nor overlaps any higher-depth drawn label rect.
	var drawnCentersBuf [6]f32.Point
	var drawnRectsBuf [6]image.Rectangle
	drawnCenters := drawnCentersBuf[:0]
	drawnRects := drawnRectsBuf[:0]
	minSepX := float32(gtx.Dp(unit.Dp(42)))
	minSepY := float32(gtx.Dp(unit.Dp(18)))
	padMarginX := gtx.Dp(unit.Dp(6))
	padMarginY := gtx.Dp(unit.Dp(2))
	gapPad := gtx.Dp(unit.Dp(6))

	if hoveredFace != nil {
		hlbl := viewCubeFaceLabel(hoveredFace.Name)
		hsz := v.measureFaceLabel(gtx, th, hlbl, true)
		hcx, hcy := int(math.Round(float64(hoveredFace.Center.X))), int(math.Round(float64(hoveredFace.Center.Y)))
		drawnCenters = append(drawnCenters, hoveredFace.Center)
		drawnRects = append(drawnRects, image.Rect(
			hcx-hsz.X/2-gapPad, hcy-hsz.Y/2-gapPad,
			hcx+(hsz.X+1)/2+gapPad, hcy+(hsz.Y+1)/2+gapPad,
		))
	}

	for i := len(faces) - 1; i >= 0; i-- {
		f := &faces[i]
		if hoveredFace != nil && f.Name == hoveredFace.Name {
			continue
		}
		if f.Depth < 0.48 {
			continue
		}
		lblTxt := viewCubeFaceLabel(f.Name)
		lblSz := v.measureFaceLabel(gtx, th, lblTxt, false)
		fBounds := quadBoundsRect(f.Quad, boxW, boxH)
		if fBounds.Dx() < lblSz.X+padMarginX || fBounds.Dy() < lblSz.Y+padMarginY {
			continue
		}
		cx, cy := int(math.Round(float64(f.Center.X))), int(math.Round(float64(f.Center.Y)))
		candRect := image.Rect(
			cx-lblSz.X/2-gapPad, cy-lblSz.Y/2-gapPad,
			cx+(lblSz.X+1)/2+gapPad, cy+(lblSz.Y+1)/2+gapPad,
		)
		collides := false
		for _, prev := range drawnCenters {
			if math.Abs(float64(f.Center.X-prev.X)) < float64(minSepX) &&
				math.Abs(float64(f.Center.Y-prev.Y)) < float64(minSepY) {
				collides = true
				break
			}
		}
		if !collides {
			for _, pr := range drawnRects {
				if candRect.Overlaps(pr) {
					collides = true
					break
				}
			}
		}
		if collides {
			continue
		}
		drawnCenters = append(drawnCenters, f.Center)
		drawnRects = append(drawnRects, candRect)
		fClip := clip.Rect(fBounds).Push(gtx.Ops)
		drawTextCenteredAt(gtx, th, lblTxt, cx, cy, 2, 2, boxW, boxH, th.Pal.TextSecondary, false)
		fClip.Pop()
	}

	if hoveredFace != nil {
		var hp clip.Path
		hp.Begin(gtx.Ops)
		hp.MoveTo(hoveredFace.Quad[0])
		hp.LineTo(hoveredFace.Quad[1])
		hp.LineTo(hoveredFace.Quad[2])
		hp.LineTo(hoveredFace.Quad[3])
		hp.Close()
		paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Stroke{Path: hp.End(), Width: 1.5}.Op())

		hBounds := quadBoundsRect(hoveredFace.Quad, boxW, boxH)
		hClip := clip.Rect(hBounds).Push(gtx.Ops)
		drawTextCenteredAt(gtx, th, viewCubeFaceLabel(hoveredFace.Name), int(math.Round(float64(hoveredFace.Center.X))), int(math.Round(float64(hoveredFace.Center.Y))), 2, 2, boxW, boxH, th.Pal.TextPrimary, true)
		hClip.Pop()
	}

	// Rotating XYZ orientation triad on right half of the ViewCube canvas.
	DrawTriad(gtx, th, cam, float32(boxW)*0.76, float32(boxH)*0.54, float32(min(boxW, boxH))*0.30, boxW, boxH)
	cubeArea.Pop()
}

// DrawTriad draws a live-rotating XYZ orientation triad centered at (cx, cy).
func DrawTriad(gtx layout.Context, th *theme.Theme, cam camera.State, cx, cy, scale float32, maxW, maxH int) {
	right, up, _ := cam.Basis()
	origin := f32.Pt(cx, cy)
	axes := [3]struct {
		dir   math3d.Vec3
		col   color.NRGBA
		label string
	}{
		{math3d.Vec3{X: 1}, th.Pal.AxisX, "X"},
		{math3d.Vec3{Y: 1}, th.Pal.AxisY, "Y"},
		{math3d.Vec3{Z: 1}, th.Pal.AxisZ, "Z"},
	}
	labelPad := float32(gtx.Dp(unit.Dp(7)))
	for _, ax := range axes {
		dx := float32(ax.dir.Dot(right)) * scale
		dy := -float32(ax.dir.Dot(up)) * scale
		tip := f32.Pt(cx+dx, cy+dy)
		var ap clip.Path
		ap.Begin(gtx.Ops)
		ap.MoveTo(origin)
		ap.LineTo(tip)
		paint.FillShape(gtx.Ops, ax.col, clip.Stroke{Path: ap.End(), Width: 2.0}.Op())
		lxPos, lyPos := tip.X, tip.Y
		if segLen := float32(math.Hypot(float64(dx), float64(dy))); segLen > 1 {
			lxPos += dx / segLen * labelPad
			lyPos += dy / segLen * labelPad
		}
		drawTextCenteredAt(gtx, th, ax.label, int(math.Round(float64(lxPos))), int(math.Round(float64(lyPos))), 2, 2, maxW, maxH, ax.col, true)
	}
}

func quadBoundsRect(q [4]f32.Point, maxW, maxH int) image.Rectangle {
	minX, maxX := q[0].X, q[0].X
	minY, maxY := q[0].Y, q[0].Y
	for i := 1; i < 4; i++ {
		if q[i].X < minX {
			minX = q[i].X
		}
		if q[i].X > maxX {
			maxX = q[i].X
		}
		if q[i].Y < minY {
			minY = q[i].Y
		}
		if q[i].Y > maxY {
			maxY = q[i].Y
		}
	}
	return image.Rect(
		clampInt(int(math.Floor(float64(minX))), 0, maxW),
		clampInt(int(math.Floor(float64(minY))), 0, maxH),
		clampInt(int(math.Ceil(float64(maxX))), 0, maxW),
		clampInt(int(math.Ceil(float64(maxY))), 0, maxH),
	)
}

func viewCubeBtn(
	gtx layout.Context,
	th *theme.Theme,
	clk *widget.Clickable,
	prevHover *bool,
	label string,
	active bool,
	h int,
	onClick func(),
) layout.Dimensions {
	if clk.Clicked(gtx) && onClick != nil {
		onClick()
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		w := gtx.Constraints.Max.X
		if w <= 0 {
			w = gtx.Dp(unit.Dp(48))
		}
		rect := image.Rect(0, 0, w, h)
		radDp := th.RadiusRow
		if radDp <= 0 {
			radDp = unit.Dp(8)
		}
		r := min(gtx.Dp(radDp), min(w, h)/2)
		rr := clip.UniformRRect(rect, r)
		cl := clip.Rect(rect).Push(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
		hovered := clk.Hovered()
		if prevHover != nil && *prevHover != hovered {
			*prevHover = hovered
			gtx.Execute(op.InvalidateCmd{})
		}
		var bg color.NRGBA
		if active {
			if th.Pal.BgActive.A > 0 {
				bg = th.Pal.BgActive
			} else {
				bg = th.Pal.BgSelection
			}
		} else if hovered {
			bg = th.Pal.BgHover
		}
		if bg.A > 0 {
			paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
		}
		cl.Pop()
		lbl := material.Body2(th.Mat, label)
		lbl.TextSize = overlayMinTextSp
		lbl.MaxLines = 1
		if active {
			lbl.Color = th.Pal.TextPrimary
			lbl.Font.Weight = font.SemiBold
		} else if hovered {
			lbl.Color = th.Pal.TextPrimary
			lbl.Font.Weight = font.Medium
		} else {
			lbl.Color = th.Pal.TextSecondary
			lbl.Font.Weight = font.Medium
		}
		cgtx := gtx
		cgtx.Constraints = layout.Exact(image.Pt(w, h))
		layout.Inset{Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
			return components.CenteredLabel(gtx, h, layout.Center, lbl)
		})
		return layout.Dimensions{Size: image.Pt(w, h)}
	})
}

func plateBackground(th *theme.Theme) color.NRGBA {
	bg := th.Pal.BgHeader
	bg.A = 0xEE
	return bg
}

func drawTextAt(gtx layout.Context, th *theme.Theme, txt string, x, y int, col color.NRGBA, bold bool) {
	st := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
	defer st.Pop()
	tgtx := gtx
	tgtx.Constraints.Min = image.Point{}
	lbl := material.Body2(th.Mat, txt)
	lbl.TextSize = overlayMinTextSp
	lbl.Color = col
	lbl.MaxLines = 1
	if bold {
		lbl.Font.Weight = font.SemiBold
	}
	lbl.Layout(tgtx)
}

func measureOverlayLabel(gtx layout.Context, th *theme.Theme, txt string, bold bool) image.Point {
	var scratch op.Ops
	tgtx := gtx
	tgtx.Ops = &scratch
	tgtx.Constraints.Min = image.Point{}
	lbl := material.Body2(th.Mat, txt)
	lbl.TextSize = overlayMinTextSp
	lbl.MaxLines = 1
	if bold {
		lbl.Font.Weight = font.SemiBold
	}
	return lbl.Layout(tgtx).Size
}

func drawTextCenteredAt(gtx layout.Context, th *theme.Theme, txt string, cx, cy, padX, padY, maxW, maxH int, col color.NRGBA, bold bool) {
	macro := op.Record(gtx.Ops)
	tgtx := gtx
	tgtx.Constraints.Min = image.Point{}
	lbl := material.Body2(th.Mat, txt)
	lbl.TextSize = overlayMinTextSp
	lbl.Color = col
	lbl.MaxLines = 1
	if bold {
		lbl.Font.Weight = font.SemiBold
	}
	dims := lbl.Layout(tgtx)
	call := macro.Stop()

	x := clampInt(cx-dims.Size.X/2, padX, max(padX, maxW-dims.Size.X-padX))
	y := clampInt(cy-dims.Size.Y/2, padY, max(padY, maxH-dims.Size.Y-padY))
	st := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	st.Pop()
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
