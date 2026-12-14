package licenseui

import (
	"fmt"
	"image"
	"image/color"
	"time"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

type pillTone uint8

const (
	pillToneWarning pillTone = iota
	pillToneTrial
	pillToneActive
	pillToneOffline
)

// StatusPill renders the compact top-bar license status pill:
//   - "PAYMENT DUE · <N>d" during 3-day payment overstretch grace
//   - "TRIAL · <N>d left" for active trial_pro / trial_ent
//   - "PRO" for active account-backed pro
//   - "ENTERPRISE" for active account-backed enterprise
//   - "OFFLINE .NPLIC" for valid air-gapped static .nplic with no AccountID/OrgID
//   - "FREE PLAN" strictly when on the free/unlicensed plan (never on paid, trial, offline, or grace)
type StatusPill struct {
	clk              widget.Clickable
	wasHovered       bool
	appID            string
	inStandardBundle bool
}

// NewStatusPill constructs a reusable StatusPill with retained click state.
func NewStatusPill() *StatusPill {
	return &StatusPill{}
}

// SetAppIdentity configures optional AppID scoping so licenses lacking this app
// render as FREE PLAN rather than active.
func (p *StatusPill) SetAppIdentity(appID string, inStandardBundle bool) {
	p.appID = appID
	p.inStandardBundle = inStandardBundle
}

// FormatPillLabel returns the exact top-bar pill text for st at timestamp now.
func FormatPillLabel(st license.Status, now time.Time) string {
	label, _ := pillPresentation(st, "", false, now)
	return label
}

// FormatPillLabelForApp returns the top-bar pill text for st scoped to appID.
func FormatPillLabelForApp(st license.Status, appID string, inStandardBundle bool, now time.Time) string {
	label, _ := pillPresentation(st, appID, inStandardBundle, now)
	return label
}

func pillPresentation(st license.Status, appID string, inStandardBundle bool, now time.Time) (string, pillTone) {
	active := isActiveStatus(st)
	if appID != "" {
		active = st.AllowsApp(appID, inStandardBundle)
	}
	if !active {
		return "FREE PLAN", pillToneWarning
	}
	if st.InPaymentGrace(now) {
		return fmt.Sprintf("PAYMENT DUE · %dd", st.GraceRemainingDays(now)), pillToneWarning
	}
	if st.IsInfinite() {
		if st.Payload.Tier == license.TierEnterprise {
			return "ENTERPRISE · ∞", pillToneActive
		}
		return "PRO · ∞", pillToneActive
	}
	switch st.Payload.Tier {
	case license.TierTrialPro, license.TierTrialEnt:
		return fmt.Sprintf("TRIAL · %dd left", st.RemainingDays(now)), pillToneTrial
	}
	if !st.IsAccountBacked() {
		return "OFFLINE .NPLIC", pillToneOffline
	}
	switch st.Payload.Tier {
	case license.TierEnterprise:
		return "ENTERPRISE", pillToneActive
	case license.TierPro:
		return "PRO", pillToneActive
	default:
		if st.IsTrial() {
			return fmt.Sprintf("TRIAL · %dd left", st.RemainingDays(now)), pillToneTrial
		}
		return "PRO", pillToneActive
	}
}

func pillColors(th *theme.Theme, tone pillTone, hovered, pressed bool) (bg, border, dot, fg color.NRGBA) {
	switch tone {
	case pillToneTrial:
		bg = withAlpha(th.Pal.StatusNominal, 34)
		border = th.Pal.StatusNominal
		dot = th.Pal.StatusNominal
		fg = th.Pal.TextPrimary
		if !th.Dark {
			bg = withAlpha(th.Pal.StatusNominal, 24)
		}
	case pillToneActive:
		bg = withAlpha(th.Pal.StatusNominal, 42)
		border = th.Pal.StatusNominal
		dot = th.Pal.StatusNominal
		fg = th.Pal.TextPrimary
		if !th.Dark {
			bg = withAlpha(th.Pal.StatusNominal, 28)
		}
	case pillToneOffline:
		bg = th.Pal.BgElevated
		border = th.Pal.StatusNominal
		dot = th.Pal.StatusNominal
		fg = th.Pal.TextPrimary
	default:
		bg = withAlpha(th.Pal.StatusCaution, 32)
		border = th.Pal.StatusCaution
		dot = th.Pal.StatusCaution
		fg = th.Pal.TextPrimary
		if !th.Dark {
			bg = withAlpha(th.Pal.StatusCaution, 24)
		}
	}
	if pressed {
		bg = th.Pal.BgSelection
	} else if hovered {
		bg = th.Pal.BgHover
	}
	return bg, border, dot, fg
}

// Layout draws the compact 22dp top-bar StatusPill and reports whether it was
// clicked during this frame.
func (p *StatusPill) Layout(gtx layout.Context, th *theme.Theme, st license.Status, now time.Time) (layout.Dimensions, bool) {
	if th == nil {
		return layout.Dimensions{}, false
	}
	clicked := false
	for p.clk.Clicked(gtx) {
		clicked = true
	}

	label, tone := pillPresentation(st, p.appID, p.inStandardBundle, now)
	pillH := gtx.Dp(unit.Dp(22))
	radius := gtx.Dp(unit.Dp(2))
	dotSz := gtx.Dp(unit.Dp(6))

	dims := p.clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		p.clk.Update(gtx)
		hovered := p.clk.Hovered()
		pressed := p.clk.Pressed()
		if hovered != p.wasHovered {
			p.wasHovered = hovered
			gtx.Execute(op.InvalidateCmd{})
		}

		bg, border, dotCol, fg := pillColors(th, tone, hovered, pressed)

		macro := op.Record(gtx.Ops)
		bgtx := gtx
		bgtx.Constraints.Min = image.Point{}
		bgtx.Constraints.Max.Y = pillH
		inner := layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(bgtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					yOff := max(0, (pillH-dotSz)/2)
					stOp := op.Offset(image.Pt(0, yOff)).Push(gtx.Ops)
					dotRect := image.Rect(0, 0, dotSz, dotSz)
					rr := clip.UniformRRect(dotRect, dotSz/2)
					paint.FillShape(gtx.Ops, dotCol, rr.Op(gtx.Ops))
					stOp.Pop()
					return layout.Dimensions{Size: image.Pt(dotSz, pillH)}
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, label)
					lbl.TextSize = unit.Sp(12)
					lbl.Font.Weight = font.SemiBold
					lbl.MaxLines = 1
					lbl.Color = fg
					return components.CenteredLabel(gtx, pillH, layout.W, lbl)
				}),
			)
		})
		call := macro.Stop()

		w := max(inner.Size.X, gtx.Constraints.Min.X)
		if gtx.Constraints.Max.X > 0 && w > gtx.Constraints.Max.X {
			w = gtx.Constraints.Max.X
		}
		rect := image.Rect(0, 0, w, pillH)
		rr := clip.UniformRRect(rect, radius)
		paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
		paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())

		cursorClip := clip.Rect(rect).Push(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
		cursorClip.Pop()

		cl := clip.Rect(rect).Push(gtx.Ops)
		call.Add(gtx.Ops)
		cl.Pop()

		return layout.Dimensions{Size: rect.Max}
	})
	return dims, clicked
}
