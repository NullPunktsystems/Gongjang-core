package viewport

import (
	"image"
	"image/color"
	"sort"
	"strings"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// ViewCubeFace is one front-facing cube face projected into local ViewCube pixels.
type ViewCubeFace struct {
	Name   string
	Preset camera.Preset
	Quad   [4]f32.Point
	Center f32.Point
	Depth  float64 // > 0; larger faces point more directly at the viewer
	Tone   uint8
}

// DefaultViewCubeLabels names the six faces after the camera presets they snap to.
var DefaultViewCubeLabels = map[camera.Preset]string{
	camera.PresetTop:    "TOP",
	camera.PresetBottom: "BOTTOM",
	camera.PresetLeft:   "LEFT",
	camera.PresetRight:  "RIGHT",
	camera.PresetFront:  "FRONT",
	camera.PresetRear:   "REAR",
}

type cubeFaceSpec struct {
	preset camera.Preset
	idx    [4]int
	normal math3d.Vec3
	tone   uint8
}

var cubeFaceSpecs = [6]cubeFaceSpec{
	{camera.PresetTop, [4]int{4, 5, 6, 7}, math3d.Vec3{Z: 1}, 0x36},
	{camera.PresetBottom, [4]int{0, 3, 2, 1}, math3d.Vec3{Z: -1}, 0x1E},
	{camera.PresetLeft, [4]int{0, 1, 5, 4}, math3d.Vec3{Y: -1}, 0x2A},
	{camera.PresetRight, [4]int{2, 3, 7, 6}, math3d.Vec3{Y: 1}, 0x26},
	{camera.PresetFront, [4]int{0, 4, 7, 3}, math3d.Vec3{X: -1}, 0x30},
	{camera.PresetRear, [4]int{1, 2, 6, 5}, math3d.Vec3{X: 1}, 0x22},
}

var cubeEdges = [12][2]int{
	{0, 1}, {1, 2}, {2, 3}, {3, 0},
	{4, 5}, {5, 6}, {6, 7}, {7, 4},
	{0, 4}, {1, 5}, {2, 6}, {3, 7},
}

// ProjectViewCubeFaces projects the unit cube with the live camera basis into a
// boxW x boxH canvas (cube on the left 2/3, triad on the right), keeps faces
// facing the viewer, and sorts them back-to-front. labels may be nil.
func ProjectViewCubeFaces(cam camera.State, boxW, boxH int, labels map[camera.Preset]string) ([]ViewCubeFace, [8]f32.Point) {
	if labels == nil {
		labels = DefaultViewCubeLabels
	}
	right, up, fwd := cam.Basis()
	cubeCX := float32(boxW) * 0.34
	cubeCY := float32(boxH) * 0.52
	cubeScale := float32(min(boxW, boxH)) * 0.27

	var pts [8]f32.Point
	for i := range 8 {
		v := math3d.Vec3{X: -1, Y: -1, Z: -1}
		if i == 1 || i == 2 || i == 5 || i == 6 {
			v.X = 1
		}
		if i == 2 || i == 3 || i == 6 || i == 7 {
			v.Y = 1
		}
		if i >= 4 {
			v.Z = 1
		}
		pts[i] = f32.Pt(cubeCX+float32(v.Dot(right))*cubeScale, cubeCY-float32(v.Dot(up))*cubeScale)
	}

	visible := make([]ViewCubeFace, 0, 3)
	for _, sp := range cubeFaceSpecs {
		// fwd points into the scene, so -fwd points toward the viewer.
		depth := -sp.normal.Dot(fwd)
		if depth <= 0.02 {
			continue
		}
		q := [4]f32.Point{pts[sp.idx[0]], pts[sp.idx[1]], pts[sp.idx[2]], pts[sp.idx[3]]}
		visible = append(visible, ViewCubeFace{
			Name:   labels[sp.preset],
			Preset: sp.preset,
			Quad:   q,
			Center: f32.Pt((q[0].X+q[1].X+q[2].X+q[3].X)*0.25, (q[0].Y+q[1].Y+q[2].Y+q[3].Y)*0.25),
			Depth:  depth,
			Tone:   sp.tone,
		})
	}
	sort.Slice(visible, func(i, j int) bool { return visible[i].Depth < visible[j].Depth })
	return visible, pts
}

// HitTestViewCubeFace returns the front-most projected face containing pt.
func HitTestViewCubeFace(faces []ViewCubeFace, pt f32.Point) (ViewCubeFace, bool) {
	for i := len(faces) - 1; i >= 0; i-- {
		if PointInConvexQuad(pt, faces[i].Quad) {
			return faces[i], true
		}
	}
	return ViewCubeFace{}, false
}

// ViewCubeState retains pointer state for one ViewCube. Its zero value is ready to use.
type ViewCubeState struct {
	// Labels overrides face names (e.g. PORT/STBD/AFT for aerospace frames).
	Labels map[camera.Preset]string
	// ForcedHover highlights the named face regardless of the pointer (external
	// preset buttons, visual QA).
	ForcedHover string

	inside   bool
	hoverPos f32.Point
	pressed  camera.Preset
	hovered  string
}

// HoveredFace returns the face name highlighted in the last frame, or "".
func (s *ViewCubeState) HoveredFace() string {
	return s.hovered
}

// update drains pointer events against faces and returns the preset clicked
// (press and release on the same face) this frame.
func (s *ViewCubeState) update(gtx layout.Context, faces []ViewCubeFace) (camera.Preset, bool) {
	var snapped camera.Preset
	clicked := false
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: s,
			Kinds:  pointer.Move | pointer.Enter | pointer.Leave | pointer.Press | pointer.Release | pointer.Cancel,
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
			s.inside = true
			s.hoverPos = pe.Position
		case pointer.Leave, pointer.Cancel:
			s.inside = false
			s.pressed = ""
		case pointer.Press:
			s.inside = true
			s.hoverPos = pe.Position
			s.pressed = ""
			if hit, ok := HitTestViewCubeFace(faces, pe.Position); ok {
				s.pressed = hit.Preset
			}
		case pointer.Release:
			if hit, ok := HitTestViewCubeFace(faces, pe.Position); ok && (s.pressed == "" || s.pressed == hit.Preset) {
				snapped, clicked = hit.Preset, true
			}
			s.pressed = ""
		}
	}
	return snapped, clicked
}

// DrawViewCube renders an interactive ViewCube plate filling gtx.Constraints.Max:
// a live-rotating cube with hover highlight and face label on the left and an
// X/Y/Z triad on the right. Clicking a face calls onSnap with its preset.
// The plate swallows pointer input so clicks never reach the viewport behind it.
func DrawViewCube(gtx layout.Context, th *theme.Theme, st *ViewCubeState, cam camera.State, onSnap func(camera.Preset)) layout.Dimensions {
	size := gtx.Constraints.Max
	if size.X < 24 || size.Y < 24 || st == nil {
		return layout.Dimensions{Size: size}
	}
	pal := NewCadOverlayPalette(th)
	bounds := image.Rectangle{Max: size}
	paint.FillShape(gtx.Ops, pal.PlateBg, clip.Rect(bounds).Op())
	paint.FillShape(gtx.Ops, pal.PlateBorder, clip.Stroke{Path: clip.Rect(bounds).Path(), Width: 1}.Op())

	faces, pts := ProjectViewCubeFaces(cam, size.X, size.Y, st.Labels)

	area := clip.Rect(bounds).Push(gtx.Ops)
	event.Op(gtx.Ops, st)
	if preset, ok := st.update(gtx, faces); ok && onSnap != nil {
		onSnap(preset)
	}

	st.hovered = strings.TrimSpace(st.ForcedHover)
	if st.inside {
		if hit, ok := HitTestViewCubeFace(faces, st.hoverPos); ok {
			st.hovered = hit.Name
			pointer.CursorPointer.Add(gtx.Ops)
		}
	}

	var hoveredFace *ViewCubeFace
	for i := range faces {
		f := &faces[i]
		var fill color.NRGBA
		switch {
		case st.hovered != "" && strings.EqualFold(f.Name, st.hovered):
			fill = th.Pal.AccentPrimary
			fill.A = 85
			hoveredFace = f
		case th.Dark:
			fill = color.NRGBA{R: f.Tone, G: f.Tone + 3, B: f.Tone + 7, A: 0xD8}
		default:
			v := uint8(248 - int(f.Tone))
			fill = color.NRGBA{R: v, G: v - 2, B: v - 5, A: 0xD8}
		}
		fillQuad(gtx.Ops, f.Quad, fill)
	}

	var wire clip.Path
	wire.Begin(gtx.Ops)
	for _, e := range cubeEdges {
		wire.MoveTo(pts[e[0]])
		wire.LineTo(pts[e[1]])
	}
	paint.FillShape(gtx.Ops, pal.PlateBorder, clip.Stroke{Path: wire.End(), Width: 1.1}.Op())

	inner := bounds.Inset(2)
	if hoveredFace != nil {
		strokeQuad(gtx.Ops, hoveredFace.Quad, th.Pal.AccentPrimary, 1.5)
		drawLabelCenteredAt(gtx, th, hoveredFace.Name, hoveredFace.Center, font.SemiBold, th.Pal.TextPrimary, inner)
	}

	drawTriad(gtx, th, cam, pal, size, inner)
	area.Pop()
	return layout.Dimensions{Size: size}
}

// drawTriad draws the live-rotating X/Y/Z orientation triad on the right third.
func drawTriad(gtx layout.Context, th *theme.Theme, cam camera.State, pal CadOverlayPalette, size image.Point, labelBounds image.Rectangle) {
	right, up, _ := cam.Basis()
	origin := f32.Pt(float32(size.X)*0.76, float32(size.Y)*0.54)
	scale := float32(min(size.X, size.Y)) * 0.30
	axes := [3]struct {
		dir   math3d.Vec3
		col   color.NRGBA
		label string
	}{
		{math3d.Vec3{X: 1}, pal.Crimson, "X"},
		{math3d.Vec3{Y: 1}, pal.Amber, "Y"},
		{math3d.Vec3{Z: 1}, pal.SteelBlue, "Z"},
	}
	for _, ax := range axes {
		tip := f32.Pt(origin.X+float32(ax.dir.Dot(right))*scale, origin.Y-float32(ax.dir.Dot(up))*scale)
		strokeLine(gtx.Ops, origin, tip, ax.col, 2.0)
		// Push the label slightly past the tip along the axis direction.
		dx, dy := tip.X-origin.X, tip.Y-origin.Y
		lp := f32.Pt(tip.X+dx*0.18, tip.Y+dy*0.18)
		drawLabelCenteredAt(gtx, th, ax.label, lp, font.SemiBold, ax.col, labelBounds)
	}
}
