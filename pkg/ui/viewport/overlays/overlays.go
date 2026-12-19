package overlays

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/font"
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

// RulerState holds a 3D point-to-point measurement for the measurement ruler HUD.
type RulerState struct {
	Active bool
	HasA   bool
	HasB   bool
	PointA math3d.Vec3
	PointB math3d.Vec3
}

// Distance returns the Euclidean distance in meters between PointA and PointB.
func (r RulerState) Distance() float64 {
	if !r.HasA || !r.HasB {
		return 0
	}
	return r.PointB.Sub(r.PointA).Norm()
}

// SectionCutState holds the active 3D section-cut plane configuration.
type SectionCutState struct {
	Active      bool
	Axis        string  // "X", "Y", or "Z"
	OffsetM     float64 // Plane coordinate along Axis in meters
	OnDisable   func()
}

// GizmoReadout holds the active 3D transform gizmo mode readout.
type GizmoReadout struct {
	Active     bool
	Mode       string // "TRANSLATE", "ROTATE", "SCALE"
	Space      string // "WORLD", "LOCAL"
	SnapLabel  string // e.g. "0.05 m" or "15 deg"
	DeltaLabel string // live drag delta, e.g. "+15.0 deg", "+0.45 m", "x1.25"
}

// FrameStats holds real-time viewport rendering performance telemetry.
type FrameStats struct {
	Show        bool
	FPS         float64
	FrameTimeMs float64
	Backend     string
}

// OverlayState bundles all per-frame overlay inputs for OverlayHUD.Layout.
type OverlayState struct {
	Camera          camera.State
	ShowOriginTriad bool
	Ruler           RulerState
	SectionCut      SectionCutState
	Gizmo           GizmoReadout
	Stats           FrameStats
	ViewCubeCB      ViewCubeCallbacks
}

// OverlayHUD is the retained-state composite 3D viewport overlay controller.
type OverlayHUD struct {
	Cube      ViewCube
	secOffClk widget.Clickable
}

// NewOverlayHUD constructs a retained OverlayHUD.
func NewOverlayHUD() *OverlayHUD {
	return &OverlayHUD{}
}

// ProjectWorldToScreen projects a 3D CAD world coordinate onto viewport pixel
// coordinates. Returns ok=false when behind the camera or outside clip depth.
func ProjectWorldToScreen(cam camera.State, pt math3d.Vec3, physW, physH int) (f32.Point, bool) {
	if physW < 2 || physH < 2 {
		return f32.Point{}, false
	}
	aspect := float64(physW) / float64(physH)
	vp := cam.ViewProj(aspect)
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
	sx := float32((ndcX + 1.0) * 0.5 * float64(physW))
	sy := float32((1.0 - ndcY) * 0.5 * float64(physH))
	return f32.Pt(sx, sy), true
}

// Layout draws all enabled 3D viewport overlays inside a viewport of size (physW, physH).
func (h *OverlayHUD) Layout(gtx layout.Context, th *theme.Theme, st OverlayState, physW, physH int) layout.Dimensions {
	if th == nil || physW < 200 || physH < 160 {
		return layout.Dimensions{Size: image.Pt(physW, physH)}
	}

	if st.ShowOriginTriad {
		h.drawOriginTriad3D(gtx, th, st.Camera, physW, physH)
	}
	if st.SectionCut.Active {
		h.drawSectionCutHUD(gtx, th, st.Camera, st.SectionCut, physW, physH)
	}
	bottomLeftY := physH - gtx.Dp(unit.Dp(34))
	if st.Gizmo.Active {
		h.drawGizmoReadout(gtx, th, st.Gizmo, bottomLeftY)
		bottomLeftY -= gtx.Dp(unit.Dp(30))
	}
	if st.Ruler.Active {
		h.drawRulerHUD(gtx, th, st.Camera, st.Ruler, physW, physH, bottomLeftY)
	}
	if st.Stats.Show {
		h.drawFrameStats(gtx, th, st.Stats, physW, physH)
	}
	h.Cube.Layout(gtx, th, st.Camera, physW, physH, st.ViewCubeCB)

	return layout.Dimensions{Size: image.Pt(physW, physH)}
}

func (h *OverlayHUD) drawOriginTriad3D(gtx layout.Context, th *theme.Theme, cam camera.State, physW, physH int) {
	pOrig, okOrig := ProjectWorldToScreen(cam, math3d.Vec3{}, physW, physH)
	if !okOrig {
		return
	}
	axes := [3]struct {
		tip   math3d.Vec3
		col   color.NRGBA
		label string
	}{
		{math3d.Vec3{X: 1.5}, th.Pal.AxisX, "X"},
		{math3d.Vec3{Y: 1.5}, th.Pal.AxisY, "Y"},
		{math3d.Vec3{Z: 1.5}, th.Pal.AxisZ, "Z"},
	}
	for _, ax := range axes {
		pTip, ok := ProjectWorldToScreen(cam, ax.tip, physW, physH)
		if !ok {
			continue
		}
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(pOrig)
		p.LineTo(pTip)
		paint.FillShape(gtx.Ops, ax.col, clip.Stroke{Path: p.End(), Width: 1.5}.Op())
		lx := clampInt(int(pTip.X)+4, 4, physW-18)
		ly := clampInt(int(pTip.Y)-8, 4, physH-18)
		drawTextAt(gtx, th, ax.label, lx, ly, ax.col, true)
	}
	// Crisp 4px square origin reticle (no circular status dot).
	ox, oy := int(math.Round(float64(pOrig.X))), int(math.Round(float64(pOrig.Y)))
	paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Rect{Min: image.Pt(ox-2, oy-2), Max: image.Pt(ox+2, oy+2)}.Op())
}

func (h *OverlayHUD) drawRulerHUD(gtx layout.Context, th *theme.Theme, cam camera.State, r RulerState, physW, physH, promptY int) {
	if !r.HasA || !r.HasB {
		drawMachinedPlate(gtx, th, gtx.Dp(unit.Dp(10)), promptY, "RULER: Click two points to measure")
		return
	}
	pa, okA := ProjectWorldToScreen(cam, r.PointA, physW, physH)
	pb, okB := ProjectWorldToScreen(cam, r.PointB, physW, physH)
	if okA && okB {
		var lp clip.Path
		lp.Begin(gtx.Ops)
		lp.MoveTo(pa)
		lp.LineTo(pb)
		paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Stroke{Path: lp.End(), Width: 1.8}.Op())

		for _, pt := range []f32.Point{pa, pb} {
			px, py := int(math.Round(float64(pt.X))), int(math.Round(float64(pt.Y)))
			paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Min: image.Pt(px-3, py-3), Max: image.Pt(px+3, py+3)}.Op())
		}

		distStr := th.FormatLength(r.Distance())
		mx := clampInt(int((pa.X+pb.X)*0.5)-40, 8, max(8, physW-140))
		my := clampInt(int((pa.Y+pb.Y)*0.5)-22, 8, max(8, physH-32))
		drawMachinedPlate(gtx, th, mx, my, "DIST "+distStr)
	}
}

func (h *OverlayHUD) drawSectionCutHUD(gtx layout.Context, th *theme.Theme, cam camera.State, sc SectionCutState, physW, physH int) {
	axis := strings.ToUpper(strings.TrimSpace(sc.Axis))
	if axis == "" {
		axis = "X"
	}
	var p1, p2 math3d.Vec3
	switch axis {
	case "Y":
		p1 = math3d.Vec3{X: -4, Y: sc.OffsetM, Z: 0}
		p2 = math3d.Vec3{X: 4, Y: sc.OffsetM, Z: 0}
	case "Z":
		p1 = math3d.Vec3{X: -4, Y: 0, Z: sc.OffsetM}
		p2 = math3d.Vec3{X: 4, Y: 0, Z: sc.OffsetM}
	default:
		p1 = math3d.Vec3{X: sc.OffsetM, Y: -4, Z: 0}
		p2 = math3d.Vec3{X: sc.OffsetM, Y: 4, Z: 0}
	}
	if s1, ok1 := ProjectWorldToScreen(cam, p1, physW, physH); ok1 {
		if s2, ok2 := ProjectWorldToScreen(cam, p2, physW, physH); ok2 {
			var lp clip.Path
			lp.Begin(gtx.Ops)
			lp.MoveTo(s1)
			lp.LineTo(s2)
			paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Stroke{Path: lp.End(), Width: 1.4}.Op())
		}
	}

	barW := gtx.Dp(unit.Dp(210))
	barH := gtx.Dp(unit.Dp(26))
	ox := max(8, (physW-barW)/2)
	oy := gtx.Dp(unit.Dp(10))
	st := op.Offset(image.Pt(ox, oy)).Push(gtx.Ops)
	defer st.Pop()

	rect := image.Rect(0, 0, barW, barH)
	paint.FillShape(gtx.Ops, plateBackground(th), clip.Rect(rect).Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
	paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(2, barH)}.Op())

	bgtx := gtx
	bgtx.Constraints = layout.Exact(image.Pt(barW, barH))
	children := []layout.FlexChild{
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, fmt.Sprintf("SECTION %s = %s", axis, th.FormatLength(sc.OffsetM)))
			lbl.TextSize = overlayMinTextSp
			lbl.Font.Typeface = font.Typeface("monospace")
			lbl.Color = th.Pal.TextPrimary
			lbl.MaxLines = 1
			return components.CenteredLabel(gtx, barH, layout.W, lbl)
		}),
	}
	if sc.OnDisable != nil {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.ToolButton(gtx, th, &h.secOffClk, "Off", false, sc.OnDisable)
		}))
	}
	components.HRow(bgtx, barH, unit.Dp(8), children...)
}

func (h *OverlayHUD) drawGizmoReadout(gtx layout.Context, th *theme.Theme, gz GizmoReadout, plateY int) {
	mode := strings.ToUpper(strings.TrimSpace(gz.Mode))
	if mode == "" {
		mode = "TRANSLATE"
	}
	space := strings.ToUpper(strings.TrimSpace(gz.Space))
	if space == "" {
		space = "WORLD"
	}
	txt := fmt.Sprintf("GIZMO %s · %s", mode, space)
	if gz.SnapLabel != "" {
		txt += " · SNAP " + gz.SnapLabel
	}
	if gz.DeltaLabel != "" {
		txt += " · " + gz.DeltaLabel
	}
	drawMachinedPlate(gtx, th, gtx.Dp(unit.Dp(10)), plateY, txt)
}

func (h *OverlayHUD) drawFrameStats(gtx layout.Context, th *theme.Theme, st FrameStats, physW, physH int) {
	txt := fmt.Sprintf("%.1f FPS · %.2f ms", st.FPS, st.FrameTimeMs)
	if st.Backend != "" {
		txt += " · " + st.Backend
	}
	drawMachinedPlate(gtx, th, gtx.Dp(unit.Dp(10)), gtx.Dp(unit.Dp(10)), txt)
}

func drawMachinedPlate(gtx layout.Context, th *theme.Theme, x, y int, text string) {
	macro := op.Record(gtx.Ops)
	tgtx := gtx
	tgtx.Constraints.Min = image.Point{}
	dims := layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(tgtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Body2(th.Mat, text)
		lbl.TextSize = overlayMinTextSp
		lbl.Font.Typeface = font.Typeface("monospace")
		lbl.Color = th.Pal.TextPrimary
		lbl.MaxLines = 1
		return lbl.Layout(gtx)
	})
	call := macro.Stop()

	st := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
	defer st.Pop()
	rect := image.Rectangle{Max: dims.Size}
	rr := clip.UniformRRect(rect, gtx.Dp(unit.Dp(1)))
	paint.FillShape(gtx.Ops, plateBackground(th), rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
}
