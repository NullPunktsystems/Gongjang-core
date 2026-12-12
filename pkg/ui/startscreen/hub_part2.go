package startscreen

import (
	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"image"
	"image/color"
	"strings"
)

func (h *Hub) layoutNewProjectForm(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	for h.showPassBtn.Clicked(gtx) {
		h.showPassword = !h.showPassword
		if h.showPassword {
			h.passEd.Mask = 0
			h.confirmEd.Mask = 0
		} else {
			h.passEd.Mask = '•'
			h.confirmEd.Mask = '•'
		}
	}

	name := h.nameEd.Text()
	encryptOn := h.encryptCheck.Value
	pass := h.passEd.Text()
	confirm := h.confirmEd.Text()
	valErr := ValidateNewProject(name, encryptOn, pass, confirm)
	canCreate := !h.busy.Load() && valErr == nil

	submit := false
	for h.createBtn.Clicked(gtx) {
		submit = true
	}
	for {
		ev, ok := h.nameEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submit = true
		}
	}
	for {
		ev, ok := h.confirmEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submit = true
		}
	}
	if submit && canCreate && h.cfg.OnCreateProject != nil {
		req := CreateRequest{
			Name:       strings.TrimSpace(name),
			TemplateID: h.SelectedTemplateID(),
			Encrypt:    encryptOn,
			Password:   pass,
		}
		h.ClearSecrets()
		if err := h.cfg.OnCreateProject(req); err != nil {
			h.mu.Lock()
			h.createErr = err.Error()
			h.mu.Unlock()
		} else {
			h.mu.Lock()
			h.createErr = ""
			h.statusMsg = ""
			h.mu.Unlock()
		}
	}

	h.mu.Lock()
	createErr := h.createErr
	statusMsg := h.statusMsg
	tmplID := h.selectedTemplateID
	h.mu.Unlock()

	tmplTitle := "Blank"
	for _, c := range h.cfg.Templates {
		if c.ID == tmplID {
			tmplTitle = c.Title
			break
		}
	}

	showLbl := "Show"
	if h.showPassword {
		showLbl = "Hide"
	}
	btnLbl := "Create Project"
	if encryptOn {
		btnLbl = "Create Encrypted Vault"
	}

	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.DockHeader(gtx, th, "New Project", nil)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(12), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				form := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return formFieldLabel(gtx, th, "Project Name")
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return industrialInput(gtx, th, &h.nameEd, "e.g. baseline-rev1", 32)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						rowH := gtx.Dp(unit.Dp(24))
						return components.HRow(gtx, rowH, 0,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Body2(th.Mat, "Template")
								lbl.TextSize = unit.Sp(12)
								lbl.Color = th.Pal.TextSecondary
								return components.CenteredLabel(gtx, rowH, layout.W, lbl)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.Badge(gtx, th, tmplTitle, components.ToneNeutral)
							}),
						)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return industrialCheckbox(gtx, th, &h.encryptCheck, "Encrypt with AES-256-GCM vault")
					}),
				}

				if encryptOn {
					score, strengthLbl, strengthTone := PasswordStrength(pass)
					form = append(form,
						layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return industrialInput(gtx, th, &h.passEd, "Vault passphrase (8+ chars)", 32)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return industrialButton(gtx, th, &h.showPassBtn, showLbl, false, false, 32)
								}),
							)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return industrialInput(gtx, th, &h.confirmEd, "Confirm passphrase", 32)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layoutStrengthBar(gtx, th, score, strengthLbl, strengthTone)
						}),
					)
					if valErr != nil && strings.TrimSpace(name) != "" {
						form = append(form,
							layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return statusBanner(gtx, th, valErr.Error(), components.ToneCaution)
							}),
						)
					}
				}

				if createErr != "" {
					form = append(form,
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return statusBanner(gtx, th, createErr, components.ToneCritical)
						}),
					)
				} else if statusMsg != "" {
					form = append(form,
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return statusBanner(gtx, th, statusMsg, components.ToneAccent)
						}),
					)
				}

				form = append(form,
					layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						bgtx := gtx
						bgtx.Constraints.Min.X = gtx.Constraints.Max.X
						return industrialButton(bgtx, th, &h.createBtn, btnLbl, true, !canCreate, 34)
					}),
				)
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, form...)
			})
		}),
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (h *Hub) layoutStatusBar(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	barH := gtx.Dp(unit.Dp(24))
	totalW := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(totalW, barH)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(totalW, 1)}.Op())

	extLabel := "Vault: AES-256-GCM"
	if h.cfg.FileExt != "" {
		extLabel = "Format: " + h.cfg.FileExt
	}
	return components.HRow(gtx, barH, 0,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.StatusCell(gtx, th, h.cfg.AppName+" "+h.cfg.Subtitle, th.Pal.AccentPrimary)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.StatusCell(gtx, th, extLabel, color.NRGBA{})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 0)}
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.StatusCell(gtx, th, "Units: "+th.Units.String(), color.NRGBA{})
		}),
	)
}

func layoutRailItem(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, label, meta string, active bool, onClick func()) layout.Dimensions {
	for clk.Clicked(gtx) {
		if onClick != nil {
			onClick()
		}
	}
	h := gtx.Dp(unit.Dp(34))
	w := gtx.Constraints.Max.X
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		rect := image.Rect(0, 0, w, h)
		if active {
			paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(rect).Op())
			paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(3, h)}.Op())
		} else if clk.Hovered() {
			paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(rect).Op())
		}
		return components.HRow(gtx, h, unit.Dp(12),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, label)
				lbl.TextSize = unit.Sp(12.5)
				lbl.MaxLines = 1
				if active {
					lbl.Font.Weight = font.SemiBold
					lbl.Color = th.Pal.TextPrimary
				} else {
					lbl.Color = th.Pal.TextSecondary
				}
				return components.CenteredLabel(gtx, h, layout.W, lbl)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, meta)
				lbl.TextSize = unit.Sp(12)
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextMuted
				return components.CenteredLabel(gtx, h, layout.E, lbl)
			}),
		)
	})
}

func layoutProjectRow(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, idx int, entry ProjectEntry, selected bool) layout.Dimensions {
	rowH := gtx.Dp(unit.Dp(42))
	w := gtx.Constraints.Max.X
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg := th.Pal.BgPanel
		if idx%2 == 1 {
			bg = th.Pal.BgRowAlt
		}
		if selected {
			bg = th.Pal.BgSelection
		} else if clk.Hovered() {
			bg = th.Pal.BgHover
		}
		paint.FillShape(gtx.Ops, bg, clip.Rect{Max: image.Pt(w, rowH)}.Op())
		if selected {
			paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(2, rowH)}.Op())
		}
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, rowH-1), Max: image.Pt(w, rowH)}.Op())

		meta := FormatBytes(entry.SizeBytes)
		if !entry.Modified.IsZero() {
			meta = entry.Modified.Format("2006-01-02") + " · " + meta
		}
		cols := []layout.FlexChild{
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, entry.Name)
						lbl.TextSize = unit.Sp(13)
						lbl.Font.Weight = font.SemiBold
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextPrimary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, ShortenPath(entry.Path, 56))
						lbl.TextSize = unit.Sp(11.5)
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextMuted
						return lbl.Layout(gtx)
					}),
				)
			}),
		}
		if entry.Encrypted {
			cols = append(cols,
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.Badge(gtx, th, "VAULT", components.ToneAccent)
				}),
			)
		}
		cols = append(cols,
			layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, meta)
				lbl.TextSize = unit.Sp(11.5)
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextSecondary
				return components.CenteredLabel(gtx, rowH, layout.E, lbl)
			}),
		)
		return components.HRow(gtx, rowH, unit.Dp(12), cols...)
	})
}

func layoutTemplateCard(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, card TemplateCard, selected bool) layout.Dimensions {
	w := gtx.Constraints.Max.X
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		macro := op.Record(gtx.Ops)
		dims := layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(10), Bottom: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					hdrH := gtx.Dp(unit.Dp(20))
					cols := []layout.FlexChild{
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Body2(th.Mat, card.Title)
							lbl.TextSize = unit.Sp(13)
							lbl.Font.Weight = font.SemiBold
							lbl.MaxLines = 1
							lbl.Color = th.Pal.TextPrimary
							return components.CenteredLabel(gtx, hdrH, layout.W, lbl)
						}),
					}
					if card.Tag != "" {
						cols = append(cols, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.Badge(gtx, th, card.Tag, components.ToneNeutral)
						}))
					}
					return components.HRow(gtx, hdrH, 0, cols...)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, card.Description)
					lbl.TextSize = unit.Sp(12)
					lbl.Color = th.Pal.TextSecondary
					return lbl.Layout(gtx)
				}),
			)
		})
		call := macro.Stop()

		bg := th.Pal.BgPanel
		if selected {
			bg = th.Pal.BgSelection
		} else if clk.Hovered() {
			bg = th.Pal.BgHover
		}
		box := image.Rect(0, 0, w, dims.Size.Y)
		paint.FillShape(gtx.Ops, bg, clip.Rect(box).Op())
		if selected {
			paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(2, dims.Size.Y)}.Op())
		}
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, dims.Size.Y-1), Max: image.Pt(w, dims.Size.Y)}.Op())
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: box.Max}
	})
}

func formFieldLabel(gtx layout.Context, th *theme.Theme, text string) layout.Dimensions {
	lbl := material.Body2(th.Mat, text)
	lbl.TextSize = unit.Sp(12)
	lbl.Font.Weight = font.SemiBold
	lbl.MaxLines = 1
	lbl.Color = th.Pal.TextSecondary
	return lbl.Layout(gtx)
}

func industrialCheckbox(gtx layout.Context, th *theme.Theme, b *widget.Bool, label string) layout.Dimensions {
	rowH := gtx.Dp(unit.Dp(24))
	boxSz := gtx.Dp(unit.Dp(15))
	return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return components.HRow(gtx, rowH, 0,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				rect := image.Rect(0, 0, boxSz, boxSz)
				bg := th.Pal.BgCanvas
				border := th.Pal.BorderStrong
				if b.Value {
					bg = th.Pal.AccentPrimary
					border = th.Pal.AccentPrimary
				}
				rr := clip.UniformRRect(rect, gtx.Dp(unit.Dp(1)))
				paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
				paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
				if b.Value {
					s := float32(boxSz)
					var p clip.Path
					p.Begin(gtx.Ops)
					p.MoveTo(f32.Pt(s*0.20, s*0.52))
					p.LineTo(f32.Pt(s*0.42, s*0.74))
					p.LineTo(f32.Pt(s*0.82, s*0.26))
					paint.FillShape(gtx.Ops, th.Mat.ContrastFg, clip.Stroke{Path: p.End(), Width: 1.8}.Op())
				}
				return layout.Dimensions{Size: rect.Max}
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, label)
				lbl.TextSize = unit.Sp(12.5)
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextPrimary
				return components.CenteredLabel(gtx, rowH, layout.W, lbl)
			}),
		)
	})
}

func drawVHairline(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	sz := image.Pt(1, gtx.Constraints.Max.Y)
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: sz}.Op())
	return layout.Dimensions{Size: sz}
}

func drawHHairline(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	sz := image.Pt(gtx.Constraints.Max.X, 1)
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: sz}.Op())
	return layout.Dimensions{Size: sz}
}

func layoutEmptyRow(gtx layout.Context, th *theme.Theme, msg string) layout.Dimensions {
	w := gtx.Constraints.Max.X
	macro := op.Record(gtx.Ops)
	dims := layout.UniformInset(unit.Dp(14)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Body2(th.Mat, msg)
		lbl.TextSize = unit.Sp(12.5)
		lbl.Color = th.Pal.TextSecondary
		return lbl.Layout(gtx)
	})
	call := macro.Stop()
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(w, dims.Size.Y)}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: image.Pt(w, dims.Size.Y)}
}

func industrialInput(gtx layout.Context, th *theme.Theme, ed *widget.Editor, hint string, heightDp int) layout.Dimensions {
	h := gtx.Dp(unit.Dp(heightDp))
	w := gtx.Constraints.Max.X
	bg := th.Pal.BgCanvas
	border := th.Pal.BorderSubtle
	if gtx.Focused(ed) {
		border = th.Pal.AccentPrimary
	}
	rad := gtx.Dp(unit.Dp(2))
	rect := image.Rect(0, 0, w, h)
	rr := clip.UniformRRect(rect, rad)
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())

	egtx := gtx
	egtx.Constraints.Min = image.Pt(w, 0)
	egtx.Constraints.Max = image.Pt(w, h)
	cStack := clip.Rect(rect).Push(gtx.Ops)
	layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(egtx, func(gtx layout.Context) layout.Dimensions {
		return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			e := material.Editor(th.Mat, ed, hint)
			e.TextSize = unit.Sp(12.5)
			e.Color = th.Pal.TextPrimary
			e.HintColor = th.Pal.TextMuted
			return e.Layout(gtx)
		})
	})
	cStack.Pop()
	return layout.Dimensions{Size: rect.Max}
}

func industrialButton(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, label string, primary, disabled bool, heightDp int) layout.Dimensions {
	h := gtx.Dp(unit.Dp(heightDp))
	rad := gtx.Dp(unit.Dp(2))
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg := th.Pal.BgElevated
		fg := th.Pal.TextPrimary
		border := th.Pal.BorderStrong
		if primary {
			bg = th.Pal.AccentPrimary
			fg = th.Mat.ContrastFg
			border = th.Pal.AccentPrimary
		} else if clk.Hovered() && !disabled {
			bg = th.Pal.BgHover
		}
		if disabled {
			bg = th.Pal.BgPanel
			fg = th.Pal.TextMuted
			border = th.Pal.BorderSubtle
		}

		macro := op.Record(gtx.Ops)
		igtx := gtx
		igtx.Constraints.Min = image.Pt(gtx.Constraints.Min.X, 0)
		igtx.Constraints.Max.Y = h
		dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(igtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, label)
			lbl.TextSize = unit.Sp(12.5)
			lbl.Font.Weight = font.SemiBold
			lbl.MaxLines = 1
			lbl.Color = fg
			return components.CenteredLabel(gtx, h, layout.Center, lbl)
		})
		call := macro.Stop()

		w := max(dims.Size.X, gtx.Constraints.Min.X)
		rect := image.Rect(0, 0, w, h)
		rr := clip.UniformRRect(rect, rad)
		paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
		paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: rect.Max}
	})
}

func layoutStrengthBar(gtx layout.Context, th *theme.Theme, score int, label string, tone components.Tone) layout.Dimensions {
	_, fg := components.ToneColors(th, tone)
	barH := gtx.Dp(unit.Dp(5))
	rowH := gtx.Dp(unit.Dp(18))
	return components.HRow(gtx, rowH, 0,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			segs := make([]layout.FlexChild, 0, 4)
			for i := 1; i <= 4; i++ {
				segIdx := i
				rightPad := unit.Dp(4)
				if segIdx == 4 {
					rightPad = 0
				}
				segs = append(segs, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Right: rightPad}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						col := th.Pal.BorderSubtle
						if segIdx <= score {
							col = fg
						}
						w := max(gtx.Constraints.Max.X, 1)
						paint.FillShape(gtx.Ops, col, clip.Rect{Max: image.Pt(w, barH)}.Op())
						return layout.Dimensions{Size: image.Pt(w, barH)}
					})
				}))
			}
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, segs...)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, label)
			lbl.TextSize = unit.Sp(11.5)
			lbl.Font.Weight = font.SemiBold
			lbl.MaxLines = 1
			lbl.Color = fg
			return components.CenteredLabel(gtx, rowH, layout.E, lbl)
		}),
	)
}

func statusBanner(gtx layout.Context, th *theme.Theme, text string, tone components.Tone) layout.Dimensions {
	bg, borderCol, accent, fg := components.IndustrialToneStyle(th, tone)
	rad := gtx.Dp(unit.Dp(2))
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Body2(th.Mat, text)
		lbl.TextSize = unit.Sp(12)
		lbl.Font.Weight = font.Medium
		lbl.Color = fg
		return lbl.Layout(gtx)
	})
	call := macro.Stop()

	rect := image.Rect(0, 0, max(dims.Size.X, gtx.Constraints.Max.X), dims.Size.Y)
	rr := clip.UniformRRect(rect, rad)
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	if accent.A > 0 && rect.Dy() > 2 {
		barW := max(3, gtx.Dp(unit.Dp(3)))
		paint.FillShape(gtx.Ops, accent, clip.Rect{Min: image.Pt(1, 1), Max: image.Pt(1+barW, rect.Max.Y-1)}.Op())
	}
	paint.FillShape(gtx.Ops, borderCol, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: rect.Max}
}
