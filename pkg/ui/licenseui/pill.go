package licenseui

import (
	"fmt"
	"image"
	"image/color"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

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
	heightDp         int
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

// SetHeightDp sets the pill height in dp (default 26 when dp <= 0).
func (p *StatusPill) SetHeightDp(dp int) {
	p.heightDp = dp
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

// ShouldShowInEditor reports whether StatusPill should be shown in the main
// Editor/Workbench top bar for st at timestamp now.
// Paid active states (PRO, ENTERPRISE, infinite PRO/ENTERPRISE, OFFLINE .NPLIC)
// return false so the editor stays uncluttered and emits zero idle redraws;
// FREE PLAN, active TRIAL (trial_pro/trial_ent), and actionable warning/degraded
// states (PAYMENT DUE / 72h grace, expired, revoked, invalid, clock-skew,
// corrupt) return true.
func ShouldShowInEditor(st license.Status, now time.Time) bool {
	return ShouldShowInEditorForApp(st, "", false, now)
}

// ShouldShowInEditorForApp reports whether StatusPill should be shown in the
// main Editor/Workbench top bar for st scoped to appID at timestamp now.
func ShouldShowInEditorForApp(st license.Status, appID string, inStandardBundle bool, now time.Time) bool {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	_, tone := pillPresentation(st, appID, inStandardBundle, now)
	return tone == pillToneWarning || tone == pillToneTrial
}

// ShouldShowInEditor reports whether this StatusPill should be rendered in the
// main Editor/Workbench top bar for st at timestamp now, honoring SetAppIdentity.
func (p *StatusPill) ShouldShowInEditor(st license.Status, now time.Time) bool {
	if p == nil {
		return ShouldShowInEditor(st, now)
	}
	return ShouldShowInEditorForApp(st, p.appID, p.inStandardBundle, now)
}

// LayoutInEditor draws the StatusPill in the Editor/Workbench top bar only when
// ShouldShowInEditor returns true. When hidden, it returns zero Dimensions
// immediately without laying out the pill, painting golden shimmer, or
// scheduling op.InvalidateCmd.
func (p *StatusPill) LayoutInEditor(gtx layout.Context, th *theme.Theme, st license.Status, now time.Time) (layout.Dimensions, bool) {
	if p == nil || th == nil {
		return layout.Dimensions{}, false
	}
	if !p.ShouldShowInEditor(st, now) {
		p.wasHovered = false
		return layout.Dimensions{}, false
	}
	return p.Layout(gtx, th, st, now)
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
			return "ENTERPRISE", pillToneActive
		}
		return "PRO", pillToneActive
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

func pillColors(th *theme.Theme, tone pillTone, hovered, pressed bool) (bg, border, fg color.NRGBA) {
	switch tone {
	case pillToneTrial, pillToneActive, pillToneOffline:
		bg = th.Pal.BgElevated
		border = th.Pal.BorderStrong
		fg = th.Pal.TextPrimary
	default:
		bg = withAlpha(th.Pal.StatusCaution, 32)
		border = th.Pal.StatusCaution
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
	return bg, border, fg
}

func goldenBadgeColors(th *theme.Theme) (bg, border, fg, shimmer color.NRGBA) {
	if th.Dark {
		return color.NRGBA{R: 0x3A, G: 0x2F, B: 0x1A, A: 0xB8},
			color.NRGBA{R: 0xE8, G: 0xC8, B: 0x7A, A: 0x48},
			color.NRGBA{R: 0xF5, G: 0xDF, B: 0xA2, A: 0xFF},
			color.NRGBA{R: 0xFF, G: 0xEF, B: 0xBC, A: 0x2E}
	}
	return color.NRGBA{R: 0xF8, G: 0xEE, B: 0xD2, A: 0xCC},
		color.NRGBA{R: 0xB8, G: 0x8C, B: 0x2A, A: 0x55},
		color.NRGBA{R: 0x6B, G: 0x4A, B: 0x04, A: 0xFF},
		color.NRGBA{R: 0xFF, G: 0xFD, B: 0xF5, A: 0x78}
}

func paintGoldenShimmer(gtx layout.Context, th *theme.Theme, rect image.Rectangle, rr clip.RRect, bg, border, shimmer color.NRGBA) {
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))

	if rect.Dx() > 0 && rect.Dy() > 0 {
		const cycle = 3200 * time.Millisecond
		var phase float32
		if !gtx.Now.IsZero() {
			phase = float32(gtx.Now.UnixNano()%int64(cycle)) / float32(cycle)
			if phase < 0 {
				phase += 1
			}
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(33 * time.Millisecond)})
		}

		w := float32(rect.Dx())
		h := float32(rect.Dy())
		slant := h * 0.45
		bandHalfW := max(float32(14), w*0.22)
		travel := w + slant + 2*bandHalfW
		center := -bandHalfW + phase*travel
		trans := color.NRGBA{R: shimmer.R, G: shimmer.G, B: shimmer.B, A: 0}

		clipStack := rr.Push(gtx.Ops)
		// Left half of diagonal specular band: transparent -> shimmer.
		{
			var lp clip.Path
			lp.Begin(gtx.Ops)
			lp.MoveTo(f32.Pt(center-bandHalfW+slant, 0))
			lp.LineTo(f32.Pt(center+slant, 0))
			lp.LineTo(f32.Pt(center, h))
			lp.LineTo(f32.Pt(center-bandHalfW, h))
			lp.Close()
			lStack := clip.Outline{Path: lp.End()}.Op().Push(gtx.Ops)
			paint.LinearGradientOp{
				Stop1:  f32.Pt(center-bandHalfW+slant*0.5, h*0.5),
				Color1: trans,
				Stop2:  f32.Pt(center+slant*0.5, h*0.5),
				Color2: shimmer,
			}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			lStack.Pop()
		}
		// Right half of diagonal specular band: shimmer -> transparent.
		{
			var rp clip.Path
			rp.Begin(gtx.Ops)
			rp.MoveTo(f32.Pt(center+slant, 0))
			rp.LineTo(f32.Pt(center+bandHalfW+slant, 0))
			rp.LineTo(f32.Pt(center+bandHalfW, h))
			rp.LineTo(f32.Pt(center, h))
			rp.Close()
			rStack := clip.Outline{Path: rp.End()}.Op().Push(gtx.Ops)
			paint.LinearGradientOp{
				Stop1:  f32.Pt(center+slant*0.5, h*0.5),
				Color1: shimmer,
				Stop2:  f32.Pt(center+bandHalfW+slant*0.5, h*0.5),
				Color2: trans,
			}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			rStack.Pop()
		}
		clipStack.Pop()
	}

	// Soft directional top-edge champagne specular rim (no harsh yellow box border).
	topClip := clip.Rect{Min: rect.Min, Max: image.Pt(rect.Max.X, rect.Min.Y+max(2, rect.Dy()/3))}.Push(gtx.Ops)
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	topClip.Pop()
}

// Layout draws the compact top-bar StatusPill (default 26dp, configurable via
// SetHeightDp) and reports whether it was clicked during this frame.
func (p *StatusPill) Layout(gtx layout.Context, th *theme.Theme, st license.Status, now time.Time) (layout.Dimensions, bool) {
	if th == nil {
		return layout.Dimensions{}, false
	}
	clicked := false
	for p.clk.Clicked(gtx) {
		clicked = true
	}

	label, tone := pillPresentation(st, p.appID, p.inStandardBundle, now)
	isGold := st.IsInfinite() && (p.appID == "" || st.AllowsApp(p.appID, p.inStandardBundle)) && !st.InPaymentGrace(now)
	hDp := p.heightDp
	if hDp <= 0 {
		hDp = 26
	}
	pillH := gtx.Dp(unit.Dp(hDp))
	radius := min(gtx.Dp(th.RadiusPill), pillH/2)

	dims := p.clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		p.clk.Update(gtx)
		hovered := p.clk.Hovered()
		pressed := p.clk.Pressed()
		if hovered != p.wasHovered {
			p.wasHovered = hovered
			gtx.Execute(op.InvalidateCmd{})
		}

		bg, border, fg := pillColors(th, tone, hovered, pressed)
		var shimmer color.NRGBA
		if isGold {
			gBg, gBorder, gFg, gShimmer := goldenBadgeColors(th)
			bg, border, fg, shimmer = gBg, gBorder, gFg, gShimmer
			if pressed {
				bg = withAlpha(gBorder, 90)
			} else if hovered {
				bg = withAlpha(gBorder, 64)
			}
		}

		macro := op.Record(gtx.Ops)
		bgtx := gtx
		bgtx.Constraints.Min = image.Point{}
		bgtx.Constraints.Max.Y = pillH
		inner := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(bgtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, label)
			lbl.TextSize = unit.Sp(12)
			lbl.Font.Weight = font.SemiBold
			lbl.MaxLines = 1
			lbl.Color = fg
			return components.CenteredLabel(gtx, pillH, layout.Center, lbl)
		})
		call := macro.Stop()

		w := max(inner.Size.X, gtx.Constraints.Min.X)
		if gtx.Constraints.Max.X > 0 && w > gtx.Constraints.Max.X {
			w = gtx.Constraints.Max.X
		}
		rect := image.Rect(0, 0, w, pillH)
		rr := clip.UniformRRect(rect, radius)
		if isGold {
			paintGoldenShimmer(gtx, th, rect, rr, bg, border, shimmer)
		} else {
			paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
			if tone == pillToneWarning {
				paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
			}
		}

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
