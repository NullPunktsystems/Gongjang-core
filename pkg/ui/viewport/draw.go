package viewport

import (
	"image"
	"image/color"
	"math"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func strokeLine(ops *op.Ops, a, b f32.Point, col color.NRGBA, width float32) {
	var p clip.Path
	p.Begin(ops)
	p.MoveTo(a)
	p.LineTo(b)
	paint.FillShape(ops, col, clip.Stroke{Path: p.End(), Width: width}.Op())
}

func quadPath(ops *op.Ops, q [4]f32.Point) clip.PathSpec {
	var p clip.Path
	p.Begin(ops)
	p.MoveTo(q[0])
	p.LineTo(q[1])
	p.LineTo(q[2])
	p.LineTo(q[3])
	p.Close()
	return p.End()
}

func fillQuad(ops *op.Ops, q [4]f32.Point, col color.NRGBA) {
	paint.FillShape(ops, col, clip.Outline{Path: quadPath(ops, q)}.Op())
}

func strokeQuad(ops *op.Ops, q [4]f32.Point, col color.NRGBA, width float32) {
	paint.FillShape(ops, col, clip.Stroke{Path: quadPath(ops, q), Width: width}.Op())
}

func circlePath(ops *op.Ops, center f32.Point, radius float32, segs int, closed bool) clip.PathSpec {
	var p clip.Path
	p.Begin(ops)
	for i := 0; i <= segs; i++ {
		ang := float64(i) * 2.0 * math.Pi / float64(segs)
		pt := f32.Pt(center.X+radius*float32(math.Cos(ang)), center.Y+radius*float32(math.Sin(ang)))
		if i == 0 {
			p.MoveTo(pt)
		} else {
			p.LineTo(pt)
		}
	}
	if closed {
		p.Close()
	}
	return p.End()
}

func drawFilledCircle(ops *op.Ops, center f32.Point, radius float32, col color.NRGBA) {
	paint.FillShape(ops, col, clip.Outline{Path: circlePath(ops, center, radius, 18, true)}.Op())
}

func drawCircleStroke(ops *op.Ops, center f32.Point, radius float32, col color.NRGBA, width float32) {
	paint.FillShape(ops, col, clip.Stroke{Path: circlePath(ops, center, radius, 20, false), Width: width}.Op())
}

// drawProjected3DRing strokes the world-space circle center + r(u cosθ + v sinθ).
func drawProjected3DRing(ops *op.Ops, cam camera.State, center, u, v math3d.Vec3, radius float64, col color.NRGBA, width float32, w, h int) {
	const segs = 40
	var path clip.Path
	path.Begin(ops)
	started := false
	for i := 0; i <= segs; i++ {
		ang := float64(i) * 2.0 * math.Pi / segs
		pt3 := center.Add(u.Scale(radius * math.Cos(ang))).Add(v.Scale(radius * math.Sin(ang)))
		spt, ok := ProjectWorldToScreen(cam, pt3, w, h)
		if !ok {
			started = false
			continue
		}
		if !started {
			path.MoveTo(spt)
			started = true
		} else {
			path.LineTo(spt)
		}
	}
	paint.FillShape(ops, col, clip.Stroke{Path: path.End(), Width: width}.Op())
}

// drawBoldArrow draws a haloed shaft from p0 to p1 capped by a solid cone, or by
// a square block when cubeCap is set (scale handles).
func drawBoldArrow(ops *op.Ops, p0, p1 f32.Point, col, haloCol color.NRGBA, strokeW, haloW float32, cubeCap, highlighted bool) {
	dx, dy := p1.X-p0.X, p1.Y-p0.Y
	dist := float32(math.Hypot(float64(dx), float64(dy)))
	if dist < 4 {
		return
	}
	nx, ny := dx/dist, dy/dist
	px, py := -ny, nx

	headLen, headHalfW := float32(18.0), float32(6.0)
	if highlighted {
		headLen, headHalfW = 20.0, 7.0
	}

	// End the shaft inside the arrowhead base so the stroke never pokes through the tip.
	shaftEnd := p1
	if !cubeCap && dist > headLen {
		shaftEnd = f32.Pt(p1.X-nx*(headLen-2), p1.Y-ny*(headLen-2))
	}
	strokeLine(ops, p0, shaftEnd, haloCol, haloW)
	strokeLine(ops, p0, shaftEnd, col, strokeW)

	if cubeCap {
		s := 6
		if highlighted {
			s = 7
		}
		cx, cy := int(p1.X), int(p1.Y)
		paint.FillShape(ops, haloCol, clip.Rect(image.Rect(cx-s-1, cy-s-1, cx+s+1, cy+s+1)).Op())
		paint.FillShape(ops, col, clip.Rect(image.Rect(cx-s, cy-s, cx+s, cy+s)).Op())
		return
	}

	baseX, baseY := p1.X-nx*headLen, p1.Y-ny*headLen
	pL := f32.Pt(baseX+px*headHalfW, baseY+py*headHalfW)
	pR := f32.Pt(baseX-px*headHalfW, baseY-py*headHalfW)

	var outline clip.Path
	outline.Begin(ops)
	outline.MoveTo(p1)
	outline.LineTo(pL)
	outline.LineTo(pR)
	outline.Close()
	paint.FillShape(ops, haloCol, clip.Stroke{Path: outline.End(), Width: 2.0}.Op())

	var head clip.Path
	head.Begin(ops)
	head.MoveTo(p1)
	head.LineTo(pL)
	head.LineTo(pR)
	head.Close()
	paint.FillShape(ops, col, clip.Outline{Path: head.End()}.Op())
}

// recordLabel lays out a single-line label off-screen and returns its macro and size.
func recordLabel(gtx layout.Context, th *theme.Theme, s string, size unit.Sp, weight font.Weight, col color.NRGBA, maxSize image.Point) (op.CallOp, layout.Dimensions) {
	macro := op.Record(gtx.Ops)
	mgtx := gtx
	mgtx.Constraints.Min = image.Point{}
	mgtx.Constraints.Max = maxSize
	lbl := components.Label(th, s)
	lbl.TextSize = size
	lbl.Font.Weight = weight
	lbl.Color = col
	lbl.MaxLines = 1
	dims := lbl.Layout(mgtx, th)
	return macro.Stop(), dims
}

// drawLabelCenteredAt draws s with its visual center at center, clamped inside bounds.
func drawLabelCenteredAt(gtx layout.Context, th *theme.Theme, s string, center f32.Point, weight font.Weight, col color.NRGBA, bounds image.Rectangle) {
	call, dims := recordLabel(gtx, th, s, unit.Sp(12), weight, col, image.Pt(max(1, bounds.Dx()), 24))
	lx := int(math.Round(float64(center.X))) - dims.Size.X/2
	ly := int(math.Round(float64(center.Y))) - dims.Size.Y/2
	if !bounds.Empty() {
		lx = clampInt(lx, bounds.Min.X, max(bounds.Min.X, bounds.Max.X-dims.Size.X))
		ly = clampInt(ly, bounds.Min.Y, max(bounds.Min.Y, bounds.Max.Y-dims.Size.Y))
	}
	off := op.Offset(image.Pt(lx, ly)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
}

func clampInt(v, lo, hi int) int {
	return max(lo, min(v, hi))
}
