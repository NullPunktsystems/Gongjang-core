package components

import (
	"image"
	"image/color"
	"math"
	"sync/atomic"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/text"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

const minTextSizeSp = unit.Sp(12)

var anyTextInputFocused atomic.Bool

// ResetTextInputFocus clears the per-frame text-input focus flag at the start
// of a layout pass.
func ResetTextInputFocus() {
	anyTextInputFocused.Store(false)
}

// TrackEditorFocus reports whether ed currently holds keyboard focus and marks
// the per-frame focus tracker when true.
func TrackEditorFocus(gtx layout.Context, ed *widget.Editor) bool {
	focused := ed != nil && gtx.Focused(ed)
	if focused {
		anyTextInputFocused.Store(true)
	}
	return focused
}

// AnyTextInputFocused reports whether any tracked widget.Editor was focused
// during the current or most recent layout pass.
func AnyTextInputFocused() bool {
	return anyTextInputFocused.Load()
}

// LabelStyle configures a pure-widget industrial text label rendered via
// widget.Label and th.Mat.Shaper without importing gioui.org/widget/material.
type LabelStyle struct {
	Text      string
	Color     color.NRGBA
	TextSize  unit.Sp
	Font      font.Font
	Alignment text.Alignment
	MaxLines  int
}

// Label constructs a LabelStyle using theme defaults and the 12sp floor.
func Label(th *theme.Theme, txt string) LabelStyle {
	var col color.NRGBA
	if th != nil {
		col = th.Pal.TextPrimary
	}
	return LabelStyle{
		Text:     txt,
		Color:    col,
		TextSize: minTextSizeSp,
	}
}

// Layout shapes and paints the label using th.Mat.Shaper, enforcing >= 12sp.
func (l LabelStyle) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if th == nil || th.Mat == nil || th.Mat.Shaper == nil {
		return layout.Dimensions{}
	}
	sz := l.TextSize
	if sz < minTextSizeSp {
		sz = minTextSizeSp
	}
	col := l.Color
	if col.A == 0 {
		col = th.Pal.TextPrimary
	}

	macro := op.Record(gtx.Ops)
	paint.ColorOp{Color: col}.Add(gtx.Ops)
	textMat := macro.Stop()

	wl := widget.Label{
		Alignment: l.Alignment,
		MaxLines:  l.MaxLines,
	}
	return wl.Layout(gtx, th.Mat.Shaper, l.Font, sz, l.Text, textMat)
}

// CenteredText lays out lbl with relaxed Min constraints and optically centers
// the cap-height/baseline band vertically inside height h.
func CenteredText(gtx layout.Context, th *theme.Theme, h int, alignX layout.Direction, lbl LabelStyle) layout.Dimensions {
	if h <= 0 {
		h = gtx.Constraints.Max.Y
	}
	macro := op.Record(gtx.Ops)
	mgtx := gtx
	mgtx.Constraints.Min = image.Point{}
	if h > 0 && (mgtx.Constraints.Max.Y == 0 || mgtx.Constraints.Max.Y > h) {
		mgtx.Constraints.Max.Y = h
	}
	dims := lbl.Layout(mgtx, th)
	call := macro.Stop()

	if h < dims.Size.Y {
		h = dims.Size.Y
	}
	w := max(dims.Size.X, gtx.Constraints.Min.X)

	var offX int
	switch alignX {
	case layout.Center, layout.N, layout.S:
		if w > dims.Size.X {
			offX = (w - dims.Size.X) / 2
		}
	case layout.E, layout.NE, layout.SE:
		if w > dims.Size.X {
			offX = w - dims.Size.X
		}
	}

	ascent := dims.Size.Y - dims.Baseline
	var offY int
	if ascent > 0 {
		visualCenter := float64(ascent) * 0.61
		offY = int(math.Round(float64(h)/2.0 - visualCenter))
	} else {
		offY = (h - dims.Size.Y) / 2
	}
	if offY < 0 {
		offY = 0
	}

	st := op.Offset(image.Pt(offX, offY)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	st.Pop()

	return layout.Dimensions{
		Size:     image.Pt(w, h),
		Baseline: max(0, h-(offY+ascent)),
	}
}

// TextInputOpts configures TextInput typography and dimensions.
type TextInputOpts struct {
	TextSize  unit.Sp
	Font      font.Font
	HeightDp  unit.Dp
	Monospace bool
}

// TextInput renders a recessed machined text input backed directly by
// widget.Editor and th.Mat.Shaper (1-2dp corner radius, 1px BorderStrong /
// AccentPrimary focus ring, >=12sp text floor).
func TextInput(gtx layout.Context, th *theme.Theme, ed *widget.Editor, hint string, opts ...TextInputOpts) layout.Dimensions {
	if th == nil || th.Mat == nil || th.Mat.Shaper == nil {
		return layout.Dimensions{}
	}
	var opt TextInputOpts
	if len(opts) > 0 {
		opt = opts[0]
	}
	sz := opt.TextSize
	if sz < minTextSizeSp {
		sz = minTextSizeSp
	}
	fnt := opt.Font
	if opt.Monospace {
		fnt.Typeface = font.Typeface("monospace")
	}
	minH := gtx.Dp(unit.Dp(26))
	if opt.HeightDp > 0 {
		minH = gtx.Dp(opt.HeightDp)
	}

	focused := TrackEditorFocus(gtx, ed)
	borderCol := th.Pal.BorderStrong
	if focused {
		borderCol = th.Pal.AccentPrimary
	}

	padX := unit.Dp(8)
	padY := unit.Dp(4)
	r := gtx.Dp(unit.Dp(2))

	macro := op.Record(gtx.Ops)
	igtx := gtx
	igtx.Constraints.Min.Y = 0
	dims := layout.Inset{Left: padX, Right: padX, Top: padY, Bottom: padY}.Layout(igtx, func(gtx layout.Context) layout.Dimensions {
		if ed == nil {
			lbl := Label(th, hint)
			lbl.Color = th.Pal.TextMuted
			lbl.TextSize = sz
			lbl.Font = fnt
			lbl.MaxLines = 1
			return lbl.Layout(gtx, th)
		}

		textMacro := op.Record(gtx.Ops)
		paint.ColorOp{Color: th.Pal.TextPrimary}.Add(gtx.Ops)
		textMat := textMacro.Stop()

		selMacro := op.Record(gtx.Ops)
		paint.ColorOp{Color: th.Pal.BgSelection}.Add(gtx.Ops)
		selMat := selMacro.Stop()

		edDims := ed.Layout(gtx, th.Mat.Shaper, fnt, sz, textMat, selMat)
		if ed.Len() == 0 && hint != "" {
			hl := Label(th, hint)
			hl.Color = th.Pal.TextMuted
			hl.TextSize = sz
			hl.Font = fnt
			hl.MaxLines = 1
			hl.Layout(gtx, th)
		}
		return edDims
	})
	call := macro.Stop()

	boxW := max(dims.Size.X, gtx.Constraints.Min.X)
	if gtx.Constraints.Max.X > 0 && boxW > gtx.Constraints.Max.X {
		boxW = gtx.Constraints.Max.X
	}
	boxH := max(minH, dims.Size.Y)
	if gtx.Constraints.Max.Y > 0 && boxH > gtx.Constraints.Max.Y {
		boxH = gtx.Constraints.Max.Y
	}
	rect := image.Rect(0, 0, boxW, boxH)
	rr := clip.UniformRRect(rect, r)
	paint.FillShape(gtx.Ops, th.Pal.BgElevated, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, borderCol, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())

	cl := clip.Rect(rect).Push(gtx.Ops)
	offY := max(0, (boxH-dims.Size.Y)/2)
	st := op.Offset(image.Pt(0, offY)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	st.Pop()
	cl.Pop()

	return layout.Dimensions{Size: rect.Max}
}

// ScrollList renders a virtualized scrollable list backed directly by
// widget.List with a crisp 4dp machined scrollbar indicator on overflow.
func ScrollList(gtx layout.Context, th *theme.Theme, list *widget.List, count int, elem layout.ListElement) layout.Dimensions {
	if list == nil || elem == nil {
		return layout.Dimensions{}
	}
	dims := list.Layout(gtx, count, elem)
	if th == nil || count <= 0 || dims.Size.X <= 0 || dims.Size.Y <= 0 {
		return dims
	}

	pos := list.Position
	if pos.BeforeEnd || pos.First > 0 || pos.Offset > 0 {
		barW := max(4, gtx.Dp(unit.Dp(4)))
		minThumb := max(16, gtx.Dp(unit.Dp(16)))
		if list.Axis == layout.Vertical && dims.Size.Y > minThumb {
			vis := max(1, pos.Count)
			frac := float32(vis) / float32(max(count, vis))
			if frac > 1 {
				frac = 1
			}
			thumbH := max(minThumb, int(float32(dims.Size.Y)*frac))
			maxTravel := max(0, dims.Size.Y-thumbH)
			scrollFrac := float32(pos.First) / float32(max(1, count-vis))
			if scrollFrac < 0 {
				scrollFrac = 0
			} else if scrollFrac > 1 {
				scrollFrac = 1
			}
			thumbY := int(float32(maxTravel) * scrollFrac)
			barRect := image.Rect(max(0, dims.Size.X-barW), thumbY, dims.Size.X, min(dims.Size.Y, thumbY+thumbH))
			paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Rect(barRect).Op())
		} else if list.Axis == layout.Horizontal && dims.Size.X > minThumb {
			vis := max(1, pos.Count)
			frac := float32(vis) / float32(max(count, vis))
			if frac > 1 {
				frac = 1
			}
			thumbW := max(minThumb, int(float32(dims.Size.X)*frac))
			maxTravel := max(0, dims.Size.X-thumbW)
			scrollFrac := float32(pos.First) / float32(max(1, count-vis))
			if scrollFrac < 0 {
				scrollFrac = 0
			} else if scrollFrac > 1 {
				scrollFrac = 1
			}
			thumbX := int(float32(maxTravel) * scrollFrac)
			barRect := image.Rect(thumbX, max(0, dims.Size.Y-barW), min(dims.Size.X, thumbX+thumbW), dims.Size.Y)
			paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Rect(barRect).Op())
		}
	}
	return dims
}
