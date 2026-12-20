package components

import (
	"image"
	"strings"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// ConfirmModalOpts configures a centered industrial confirmation modal.
type ConfirmModalOpts struct {
	HeaderTitle  string
	BadgeLabel   string
	BadgeTone    Tone
	Title        string
	Body         string
	ErrorText    string
	ConfirmLabel string
	CancelLabel  string
	Destructive  bool
	Busy         bool
	WidthDp      int
}

// ConfirmModalAction reports the user action taken during a ConfirmModal frame.
type ConfirmModalAction uint8

const (
	ConfirmModalNone ConfirmModalAction = iota
	ConfirmModalConfirmed
	ConfirmModalCanceled
)

// ConfirmModal holds retained Gio interaction state for a reusable centered
// confirmation dialog with dimmed backdrop, Esc-to-dismiss, backdrop-click
// dismissal, and opaque click absorption on the modal card.
type ConfirmModal struct {
	backdropClk widget.Clickable
	cardTag     uint8
	cancelClk   widget.Clickable
	confirmClk  widget.Clickable
}

// Layout draws the centered confirmation modal over a dimmed backdrop and
// returns its dimensions along with any Confirm/Cancel action triggered this frame.
func (m *ConfirmModal) Layout(gtx layout.Context, th *theme.Theme, opts ConfirmModalOpts) (layout.Dimensions, ConfirmModalAction) {
	if m == nil || th == nil {
		return layout.Dimensions{}, ConfirmModalNone
	}

	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			return layout.Dimensions{}, ConfirmModalCanceled
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &m.cardTag,
			Kinds:  pointer.Press | pointer.Release,
		})
		if !ok {
			break
		}
		_ = ev
	}
	for m.backdropClk.Clicked(gtx) {
		return layout.Dimensions{}, ConfirmModalCanceled
	}
	for m.cancelClk.Clicked(gtx) {
		return layout.Dimensions{}, ConfirmModalCanceled
	}
	action := ConfirmModalNone
	for m.confirmClk.Clicked(gtx) {
		if !opts.Busy {
			action = ConfirmModalConfirmed
			gtx.Execute(op.InvalidateCmd{})
		}
	}

	headerTitle := strings.TrimSpace(opts.HeaderTitle)
	if headerTitle == "" {
		headerTitle = "Confirm Action"
	}
	cancelLbl := strings.TrimSpace(opts.CancelLabel)
	if cancelLbl == "" {
		cancelLbl = "Cancel"
	}
	confirmLbl := strings.TrimSpace(opts.ConfirmLabel)
	if confirmLbl == "" {
		confirmLbl = "Confirm"
	}
	widthDp := opts.WidthDp
	if widthDp <= 0 {
		widthDp = 460
	}
	confirmVariant := ButtonPrimary
	if opts.Destructive {
		confirmVariant = ButtonDanger
	}
	badgeTone := opts.BadgeTone
	if opts.Destructive && badgeTone == ToneNeutral && opts.BadgeLabel != "" {
		badgeTone = ToneCritical
	}

	scrim := withAlpha(th.Pal.BgCanvas, 0xA0)
	if !th.Dark {
		scrim = withAlpha(th.Pal.TextPrimary, 0x5A)
	}

	dims := layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return m.backdropClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Max
				paint.FillShape(gtx.Ops, scrim, clip.Rect{Max: sz}.Op())
				return layout.Dimensions{Size: sz}
			})
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			full := gtx.Constraints.Max
			maxW := max(gtx.Dp(unit.Dp(280)), full.X-gtx.Dp(unit.Dp(32)))
			modalW := min(gtx.Dp(unit.Dp(widthDp)), maxW)
			mgtx := gtx
			mgtx.Constraints.Min = image.Pt(modalW, 0)
			mgtx.Constraints.Max.X = modalW

			macro := op.Record(mgtx.Ops)
			cardDims := layout.Flex{Axis: layout.Vertical}.Layout(mgtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					var badgeFn layout.Widget
					if strings.TrimSpace(opts.BadgeLabel) != "" {
						badgeFn = func(gtx layout.Context) layout.Dimensions {
							return Badge(gtx, th, opts.BadgeLabel, badgeTone)
						}
					}
					return DockHeader(gtx, th, headerTitle, badgeFn)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{
						Left:   unit.Dp(18),
						Right:  unit.Dp(18),
						Top:    unit.Dp(14),
						Bottom: unit.Dp(16),
					}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						children := make([]layout.FlexChild, 0, 7)
						if strings.TrimSpace(opts.Title) != "" {
							children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Body1(th.Mat, opts.Title)
								lbl.TextSize = unit.Sp(14)
								lbl.Font.Weight = font.SemiBold
								lbl.Color = th.Pal.TextPrimary
								return lbl.Layout(gtx)
							}))
						}
						if strings.TrimSpace(opts.Body) != "" {
							if len(children) > 0 {
								children = append(children, layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout))
							}
							children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Body2(th.Mat, opts.Body)
								lbl.TextSize = unit.Sp(12.5)
								lbl.Color = th.Pal.TextSecondary
								return lbl.Layout(gtx)
							}))
						}
						if strings.TrimSpace(opts.ErrorText) != "" {
							children = append(children,
								layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layoutConfirmErrorBanner(gtx, th, opts.ErrorText)
								}),
							)
						}
						children = append(children,
							layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
										return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 0)}
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return Button(gtx, th, &m.cancelClk, cancelLbl, ButtonSecondary, ButtonStandard, false, nil)
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return Button(gtx, th, &m.confirmClk, confirmLbl, confirmVariant, ButtonStandard, false, nil, ButtonOpts{Disabled: opts.Busy})
									}),
								)
							}),
						)
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
					})
				}),
			)
			call := macro.Stop()
			box := image.Rect(0, 0, modalW, cardDims.Size.Y)
			modalPos := image.Pt(max(0, (full.X-modalW)/2), max(0, (full.Y-cardDims.Size.Y)/2))

			return GlassSurface(mgtx, th, GlassOpts{
				Radius:         th.RadiusCADPanel,
				Elevated:       true,
				UseStyle:       true,
				Style:          GlassStyleFrosted,
				NoBorder:       true,
				BackdropOffset: modalPos,
			}, func(gtx layout.Context) layout.Dimensions {
				cStack := clip.Rect(box).Push(gtx.Ops)
				event.Op(gtx.Ops, &m.cardTag)
				cStack.Pop()
				call.Add(gtx.Ops)
				return layout.Dimensions{Size: box.Max}
			})
		}),
	)
	return dims, action
}

func layoutConfirmErrorBanner(gtx layout.Context, th *theme.Theme, msg string) layout.Dimensions {
	bg, border, _, fg := IndustrialToneStyle(th, ToneCritical)
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(7), Bottom: unit.Dp(7)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Body2(th.Mat, msg)
		lbl.TextSize = unit.Sp(12)
		lbl.Color = fg
		return lbl.Layout(gtx)
	})
	call := macro.Stop()
	w := max(dims.Size.X, gtx.Constraints.Max.X)
	box := image.Rect(0, 0, w, dims.Size.Y)
	r := themeRadiusPx(gtx, th.RadiusInput, unit.Dp(8), w, dims.Size.Y)
	rr := clip.UniformRRect(box, r)
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: box.Max}
}
