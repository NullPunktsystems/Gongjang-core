package tutorials

import (
	"fmt"
	"image"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// Layout renders the compact guided onboarding banner.
// HARD INVARIANT: When Dismissed == true or Active == false, returns zero layout.Dimensions{}
// immediately with 0 allocations and 0 redraw scheduling.
func (p *Panel[S]) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if p == nil || p.Dismissed || !p.Active || th == nil {
		return layout.Dimensions{}
	}

	p.Sync()
	scIdx := p.scenarioIndex(p.ActiveScenario)
	if scIdx < 0 {
		return layout.Dimensions{}
	}
	sc := p.scenarios[scIdx]
	totalSteps := len(sc.Steps)
	done := p.completedScenarios[sc.ID] || p.StepIndex >= totalSteps

	stepLabel := fmt.Sprintf("COMPLETE %d/%d", totalSteps, totalSteps)
	stepTitle := sc.Title + " Ready"
	stepHint := "All guided verification checks passed. Switch scenarios, reset, or dismiss."
	ctaLabel := "Done"
	if !done && totalSteps > 0 {
		cur := sc.Steps[p.StepIndex]
		stepLabel = fmt.Sprintf("STEP %d/%d", p.StepIndex+1, totalSteps)
		stepTitle = cur.Title
		stepHint = cur.Instruction
		ctaLabel = "Apply Step"
	}

	w := gtx.Constraints.Max.X
	topH := gtx.Dp(unit.Dp(30))
	botH := gtx.Dp(unit.Dp(34))
	totalH := topH + 1 + botH + 1

	paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(w, totalH)}.Op())

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, topH)}.Op())
			return components.HRow(gtx, topH, unit.Dp(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := components.Label(th, p.cfg.HeaderLabel)
					lbl.TextSize = unit.Sp(12)
					lbl.Font.Weight = font.SemiBold
					lbl.Color = th.Pal.TextMuted
					lbl.MaxLines = 1
					return components.CenteredText(gtx, th, topH, layout.W, lbl)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return p.scenarioList.Layout(gtx, len(p.scenarios), func(gtx layout.Context, idx int) layout.Dimensions {
						return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return p.layoutScenarioButton(gtx, th, idx)
						})
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.Badge(gtx, th, stepLabel, components.ToneNeutral)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.Button(gtx, th, &p.dismissClk, "Dismiss", components.ButtonGhost, components.ButtonCompact, false, func() {
						p.Dismiss()
					})
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			sz := image.Pt(w, 1)
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: sz}.Op())
			return layout.Dimensions{Size: sz}
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HRow(gtx, botH, unit.Dp(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := components.Label(th, stepTitle+":")
					lbl.TextSize = unit.Sp(12)
					lbl.Font.Weight = font.SemiBold
					lbl.Color = th.Pal.TextPrimary
					lbl.MaxLines = 1
					return components.CenteredText(gtx, th, botH, layout.W, lbl)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					lbl := components.Label(th, stepHint)
					lbl.TextSize = unit.Sp(12)
					lbl.Color = th.Pal.TextSecondary
					lbl.MaxLines = 1
					return components.CenteredText(gtx, th, botH, layout.W, lbl)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.Button(gtx, th, &p.resetClk, "Reset", components.ButtonSecondary, components.ButtonCompact, false, func() {
						p.ResetScenario()
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.Button(gtx, th, &p.applyClk, ctaLabel, components.ButtonPrimary, components.ButtonCompact, false, func() {
						if done {
							p.Dismiss()
							return
						}
						_ = p.ApplyCurrentStep()
					})
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			sz := image.Pt(w, 1)
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: sz}.Op())
			return layout.Dimensions{Size: sz}
		}),
	)
}

func (p *Panel[S]) layoutScenarioButton(gtx layout.Context, th *theme.Theme, idx int) layout.Dimensions {
	if idx < 0 || idx >= len(p.scenarios) || idx >= len(p.scenarioClks) {
		return layout.Dimensions{}
	}
	sc := p.scenarios[idx]
	active := p.ActiveScenario == sc.ID
	label := sc.Title
	if p.completedScenarios[sc.ID] {
		label += " [OK]"
	}
	return components.Button(gtx, th, &p.scenarioClks[idx], label, components.ButtonSecondary, components.ButtonCompact, active, func() {
		p.SelectScenario(sc.ID)
	})
}

// LayoutSpotlightOverlay highlights targetRect with a crisp 2dp accent border and an
// optional compact callout badge anchored below/above targetRect.
func LayoutSpotlightOverlay(gtx layout.Context, th *theme.Theme, targetRect image.Rectangle, caption string) layout.Dimensions {
	if th == nil || targetRect.Empty() {
		return layout.Dimensions{}
	}
	maxPt := gtx.Constraints.Max
	clamped := targetRect.Intersect(image.Rectangle{Max: maxPt})
	if clamped.Empty() {
		return layout.Dimensions{}
	}

	bw := gtx.Dp(unit.Dp(2))
	if bw < 1 {
		bw = 1
	}
	// Draw 4 border edges around the spotlight target without obscuring its interior.
	paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Min: clamped.Min, Max: image.Pt(clamped.Max.X, clamped.Min.Y+bw)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Min: image.Pt(clamped.Min.X, clamped.Max.Y-bw), Max: clamped.Max}.Op())
	paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Min: clamped.Min, Max: image.Pt(clamped.Min.X+bw, clamped.Max.Y)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Min: image.Pt(clamped.Max.X-bw, clamped.Min.Y), Max: clamped.Max}.Op())

	if caption != "" {
		pad := gtx.Dp(unit.Dp(6))
		badgeH := gtx.Dp(unit.Dp(26))
		y := clamped.Max.Y + pad
		if y+badgeH > maxPt.Y && clamped.Min.Y-pad-badgeH >= 0 {
			y = clamped.Min.Y - pad - badgeH
		}
		x := clamped.Min.X
		if x < 0 {
			x = 0
		}
		stack := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		cgtx := gtx
		cgtx.Constraints.Min = image.Point{}
		cgtx.Constraints.Max.Y = badgeH
		components.Badge(cgtx, th, caption, components.ToneAccent)
		stack.Pop()
	}
	return layout.Dimensions{Size: maxPt}
}
