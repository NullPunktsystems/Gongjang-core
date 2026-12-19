package studio

import (
	"fmt"
	"image"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func centeredLabel(gtx layout.Context, th *theme.Theme, rowH int, dir layout.Direction, lbl components.LabelStyle) layout.Dimensions {
	if rowH <= 0 {
		return lbl.Layout(gtx, th)
	}
	cgtx := gtx
	cgtx.Constraints.Min.Y = rowH
	cgtx.Constraints.Max.Y = rowH
	return dir.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
		return lbl.Layout(gtx, th)
	})
}

func (p *Panel) layoutInlineCyclesOverlay(gtx layout.Context, th *theme.Theme, physW, physH int) {
	snap := p.host.CyclesSnapshot()
	w, h := p.Resolution()
	spp := p.Samples()

	scrim := th.Pal.BgCanvas
	scrim.A = 185
	paint.FillShape(gtx.Ops, scrim, clip.Rect{Max: image.Pt(physW, physH)}.Op())

	pad := gtx.Dp(unit.Dp(20))
	cardW := min(max(280, physW-2*pad), gtx.Dp(unit.Dp(960)))
	cardH := min(max(180, physH-2*pad), gtx.Dp(unit.Dp(620)))
	ox := (physW - cardW) / 2
	oy := (physH - cardH) / 2

	off := op.Offset(image.Pt(ox, oy)).Push(gtx.Ops)
	defer off.Pop()

	presets := p.host.LightingPresets()
	if presets[0].ID == "" {
		presets = DefaultLightingPresets()
	}

	cgtx := gtx
	cgtx.Constraints = layout.Exact(image.Pt(cardW, cardH))
	components.GlassSurface(cgtx, th, components.GlassOpts{
		Radius:   th.RadiusCard,
		NoShadow: false,
		Padding:  layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(10), Bottom: unit.Dp(10)},
	}, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				children := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := components.Label(th, fmt.Sprintf("Cycles Studio · %dx%d · %d spp", w, h, spp))
						lbl.TextSize = unit.Sp(13)
						lbl.Font.Weight = font.SemiBold
						lbl.Color = th.Pal.TextPrimary
						lbl.MaxLines = 1
						return lbl.Layout(gtx, th)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{} }),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if snap.Running {
							return components.Button(gtx, th, &p.ovCancel, "Cancel", components.ButtonSecondary, components.ButtonCompact, false, func() {
								p.CancelCyclesRender()
							})
						}
						return components.Button(gtx, th, &p.ovRerender, "Re-render", components.ButtonPrimary, components.ButtonCompact, false, func() {
							p.StartCyclesRender()
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Button(gtx, th, &p.ovClose, "Close", components.ButtonGhost, components.ButtonCompact, false, func() {
							p.host.CloseCyclesOverlay()
						})
					}),
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				presetIdx := 0
				for i, pr := range presets {
					if snap.PresetID == pr.ID {
						presetIdx = i
						break
					}
				}
				return components.SegmentedControl(gtx, th,
					[]string{presets[0].Label, presets[1].Label, presets[2].Label, presets[3].Label},
					presetIdx,
					p.ovPresets[:],
					components.SegmentedOpts{HeightDp: unit.Dp(22)},
					func(idx int) {
						if idx >= 0 && idx < len(presets) {
							p.SetPresetID(presets[idx].ID)
							p.StartCyclesRender()
						}
					},
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Max
				paint.FillShape(gtx.Ops, th.Pal.BgCanvas, clip.Rect{Max: sz}.Op())
				if snap.Preview != nil {
					if p.ovImgPtr != snap.Preview {
						p.ovImgPtr = snap.Preview
						p.ovImgOp = paint.NewImageOp(snap.Preview)
					}
					ib := snap.Preview.Bounds()
					if ib.Dx() > 0 && ib.Dy() > 0 && sz.X > 0 && sz.Y > 0 {
						sc := min(float32(sz.X)/float32(ib.Dx()), float32(sz.Y)/float32(ib.Dy()))
						dx := (float32(sz.X) - float32(ib.Dx())*sc) * 0.5
						dy := (float32(sz.Y) - float32(ib.Dy())*sc) * 0.5
						imgClip := clip.Rect{Max: sz}.Push(gtx.Ops)
						tr := op.Affine(f32.Affine2D{}.Scale(f32.Point{}, f32.Pt(sc, sc)).Offset(f32.Pt(dx, dy))).Push(gtx.Ops)
						p.ovImgOp.Add(gtx.Ops)
						paint.PaintOp{}.Add(gtx.Ops)
						tr.Pop()
						imgClip.Pop()
					}
				} else {
					msg := snap.Status
					if snap.Err != "" {
						msg = snap.Err
					} else if msg == "" {
						msg = "Ready to render with Blender Cycles"
					}
					layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := components.Label(th, msg)
						lbl.TextSize = unit.Sp(13)
						lbl.Color = th.Pal.TextSecondary
						return lbl.Layout(gtx, th)
					})
				}
				return layout.Dimensions{Size: sz}
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				foot := snap.Status
				col := th.Pal.TextSecondary
				if snap.Err != "" {
					foot = snap.Err
					col = th.Pal.StatusCritical
				}
				lbl := components.Label(th, foot)
				lbl.TextSize = unit.Sp(12)
				lbl.Font.Typeface = font.Typeface("monospace")
				lbl.Color = col
				lbl.MaxLines = 1
				return lbl.Layout(gtx, th)
			}),
		)
	})
}
