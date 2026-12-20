package components

import (
	"image"

	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// TooltipPlacement controls where a hover tooltip appears relative to its target.
type TooltipPlacement uint8

const (
	TooltipBelow TooltipPlacement = iota
	TooltipAbove
	TooltipRight
)

// TooltipOpts configures optional HoverTooltip placement and sizing.
type TooltipOpts struct {
	Placement  TooltipPlacement
	MaxWidthDp unit.Dp // defaults to 240dp when <= 0
}

// TooltipState retains hover state and a pre-allocated event filter for a
// zero-alloc-idle hover tooltip.
type TooltipState struct {
	hovered bool
	inited  bool
	filter  [1]event.Filter
}

// Hovered reports whether the pointer is currently inside the tooltip target.
func (s *TooltipState) Hovered() bool {
	return s != nil && s.hovered
}

// HoverTooltip wraps child with a zero-alloc-idle industrial hover tooltip
// (Precision Dark & Technical Daylight tokens, 2dp sharp radius, >=12sp text).
// Pointer events pass through via pointer.PassOp so child clickables remain
// fully interactive.
func HoverTooltip(
	gtx layout.Context,
	th *theme.Theme,
	state *TooltipState,
	text string,
	child layout.Widget,
	opts ...TooltipOpts,
) layout.Dimensions {
	if child == nil {
		return layout.Dimensions{}
	}
	dims := child(gtx)
	if state == nil || text == "" || dims.Size.X <= 0 || dims.Size.Y <= 0 {
		return dims
	}

	if !state.inited {
		state.filter[0] = pointer.Filter{
			Target: state,
			Kinds:  pointer.Enter | pointer.Leave | pointer.Cancel,
		}
		state.inited = true
	}

	prev := state.hovered
	for {
		ev, ok := gtx.Event(state.filter[:]...)
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Enter:
			state.hovered = true
		case pointer.Leave, pointer.Cancel:
			state.hovered = false
		}
	}
	if state.hovered != prev {
		gtx.Execute(op.InvalidateCmd{})
	}

	pass := pointer.PassOp{}.Push(gtx.Ops)
	area := clip.Rect(image.Rectangle{Max: dims.Size}).Push(gtx.Ops)
	event.Op(gtx.Ops, state)
	area.Pop()
	pass.Pop()

	if state.hovered && th != nil {
		var opt TooltipOpts
		if len(opts) > 0 {
			opt = opts[0]
		}
		deferTooltipOverlay(gtx, th, dims.Size, text, opt)
	}
	return dims
}

// HoverTooltipClickable wraps child and shows a deferred industrial hover
// tooltip whenever clk.Hovered() is true, incurring zero allocations when idle.
func HoverTooltipClickable(
	gtx layout.Context,
	th *theme.Theme,
	clk *widget.Clickable,
	text string,
	child layout.Widget,
	opts ...TooltipOpts,
) layout.Dimensions {
	if child == nil {
		return layout.Dimensions{}
	}
	dims := child(gtx)
	if clk == nil || !clk.Hovered() || text == "" || th == nil || dims.Size.X <= 0 || dims.Size.Y <= 0 {
		return dims
	}
	var opt TooltipOpts
	if len(opts) > 0 {
		opt = opts[0]
	}
	deferTooltipOverlay(gtx, th, dims.Size, text, opt)
	return dims
}

func deferTooltipOverlay(
	gtx layout.Context,
	th *theme.Theme,
	targetSize image.Point,
	text string,
	opt TooltipOpts,
) {
	if th == nil {
		return
	}
	maxW := gtx.Dp(unit.Dp(240))
	if opt.MaxWidthDp > 0 {
		maxW = gtx.Dp(opt.MaxWidthDp)
	}
	gap := gtx.Dp(unit.Dp(6))
	padX := gtx.Dp(unit.Dp(10))
	padY := gtx.Dp(unit.Dp(5))
	radius := gtx.Dp(unit.Dp(10))
	if th.RadiusCADControl > 0 {
		radius = gtx.Dp(th.RadiusCADControl)
	}

	m := op.Record(gtx.Ops)

	// Measure and record the tooltip label inside maxW.
	lblMacro := op.Record(gtx.Ops)
	lgtx := gtx
	lgtx.Constraints.Min = image.Point{}
	lgtx.Constraints.Max = image.Pt(max(1, maxW-padX*2), gtx.Dp(unit.Dp(120)))
	lbl := Label(th, text)
	lbl.TextSize = unit.Sp(12)
	lbl.Color = th.Pal.TextPrimary
	lbl.MaxLines = 3
	lblDims := lbl.Layout(lgtx, th)
	lblCall := lblMacro.Stop()

	boxW := lblDims.Size.X + padX*2
	boxH := lblDims.Size.Y + padY*2

	var off image.Point
	switch opt.Placement {
	case TooltipAbove:
		off = image.Pt(0, -(boxH + gap))
	case TooltipRight:
		off = image.Pt(targetSize.X+gap, max(0, (targetSize.Y-boxH)/2))
	default: // TooltipBelow
		off = image.Pt(0, targetSize.Y+gap)
	}

	st := op.Offset(off).Push(gtx.Ops)
	rect := image.Rect(0, 0, boxW, boxH)
	rr := clip.UniformRRect(rect, radius)
	paint.FillShape(gtx.Ops, th.Pal.BgElevated, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	txtOff := op.Offset(image.Pt(padX, padY)).Push(gtx.Ops)
	lblCall.Add(gtx.Ops)
	txtOff.Pop()
	st.Pop()

	op.Defer(gtx.Ops, m.Stop())
}
