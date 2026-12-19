package startscreen

import (
	"image"
	"image/color"
	"strings"
	"sync"
	"weak"

	"github.com/NullPunktsystems/santokki/f32"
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

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func (h *Hub) layoutNewProjectCard(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	return industrialPanel(gtx, th, false, func(gtx layout.Context) layout.Dimensions {
		return h.inspectorList.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
			return h.layoutNewProjectForm(gtx, th)
		})
	})
}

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
	for h.templatePickerBtn.Clicked(gtx) {
		if h.ActiveSection() == SectionTemplates {
			h.SetActiveSection(SectionProjects)
		} else {
			h.SetActiveSection(SectionTemplates)
		}
	}

	name := h.nameEd.Text()
	encryptOn := h.encryptCheck.Value
	pass := h.passEd.Text()
	confirm := h.confirmEd.Text()
	valErr := ValidateNewProject(name, encryptOn, pass, confirm)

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
			if encryptOn && strings.TrimSpace(name) != "" && pass == "" {
				gtx.Execute(key.FocusCmd{Tag: &h.passEd})
			} else {
				submit = true
			}
		}
	}
	for {
		ev, ok := h.passEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			gtx.Execute(key.FocusCmd{Tag: &h.confirmEd})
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
	if submit && !h.busy.Load() {
		if valErr != nil {
			h.mu.Lock()
			h.createErr = valErr.Error()
			h.mu.Unlock()
			if strings.TrimSpace(name) == "" {
				gtx.Execute(key.FocusCmd{Tag: &h.nameEd})
			}
		} else if h.cfg.OnCreateProject != nil {
			req := CreateRequest{
				Name:       strings.TrimSpace(name),
				TemplateID: h.SelectedTemplateID(),
				Encrypt:    encryptOn,
				Password:   pass,
			}
			h.ClearSecrets()
			h.startAsyncCreate(req)
			gtx.Execute(op.InvalidateCmd{})
		}
	}

	h.mu.Lock()
	createErr := h.createErr
	statusMsg := h.statusMsg
	tmplID := h.selectedTemplateID
	h.mu.Unlock()

	tmplTitle := "Blank Workspace"
	tmplDesc := "Clean parametric canvas with default reference dimensions."
	for _, c := range h.cfg.Templates {
		if c.ID == tmplID {
			tmplTitle = c.Title
			if strings.TrimSpace(c.Description) != "" {
				tmplDesc = c.Description
			}
			break
		}
	}

	showLbl := "Show"
	if h.showPassword {
		showLbl = "Hide"
	}
	btnLbl := "Create Project"
	if h.busy.Load() {
		if encryptOn {
			btnLbl = "Sealing Vault..."
		} else {
			btnLbl = "Creating..."
		}
	} else if encryptOn {
		btnLbl = "Create Encrypted Vault"
	}

	barH := gtx.Dp(unit.Dp(46))
	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HRow(gtx, barH, unit.Dp(18),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, "New Project")
					lbl.TextSize = unit.Sp(14)
					lbl.Font.Weight = font.SemiBold
					lbl.MaxLines = 1
					lbl.Color = th.Pal.TextPrimary
					return components.CenteredLabel(gtx, barH, layout.W, lbl)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(18), Top: unit.Dp(6), Bottom: unit.Dp(20)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				form := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return formFieldLabel(gtx, th, "Project Name")
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return industrialInput(gtx, th, &h.nameEd, "e.g. baseline-rev1", 36)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return formFieldLabel(gtx, th, "Starting Template")
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return h.layoutTemplatePicker(gtx, th, tmplTitle, tmplDesc)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return h.layoutVaultBox(gtx, th, encryptOn, pass, showLbl, name, valErr)
					}),
				}

				if createErr != "" {
					form = append(form,
						layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return statusBanner(gtx, th, createErr, components.ToneCritical)
						}),
					)
				} else if statusMsg != "" {
					form = append(form,
						layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return statusBanner(gtx, th, statusMsg, components.ToneAccent)
						}),
					)
				}

				form = append(form,
					layout.Rigid(layout.Spacer{Height: unit.Dp(18)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						bgtx := gtx
						bgtx.Constraints.Min.X = gtx.Constraints.Max.X
						return industrialButton(bgtx, th, &h.createBtn, btnLbl, true, h.busy.Load(), 38)
					}),
				)
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, form...)
			})
		}),
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (h *Hub) layoutTemplatePicker(gtx layout.Context, th *theme.Theme, title, desc string) layout.Dimensions {
	browsing := h.ActiveSection() == SectionTemplates
	cue := "Browse"
	if browsing {
		cue = "Done"
	}

	return h.templatePickerBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hovered, _ := trackHover(gtx, &h.templatePickerBtn)
		macro := op.Record(gtx.Ops)
		dims := layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(10), Bottom: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					rowH := gtx.Dp(unit.Dp(20))
					return components.HRow(gtx, rowH, 0,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Body2(th.Mat, title)
							lbl.TextSize = unit.Sp(13)
							lbl.Font.Weight = font.SemiBold
							lbl.MaxLines = 1
							lbl.Color = th.Pal.TextPrimary
							return components.CenteredLabel(gtx, rowH, layout.W, lbl)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Body2(th.Mat, cue)
							lbl.TextSize = unit.Sp(12)
							lbl.Font.Weight = font.Medium
							lbl.MaxLines = 1
							if browsing {
								lbl.Color = th.Pal.AccentPrimary
							} else {
								lbl.Color = th.Pal.TextSecondary
							}
							return components.CenteredLabel(gtx, rowH, layout.E, lbl)
						}),
					)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, desc)
					lbl.TextSize = unit.Sp(12)
					lbl.MaxLines = 2
					lbl.Color = th.Pal.TextMuted
					return lbl.Layout(gtx)
				}),
			)
		})
		call := macro.Stop()

		bg := th.Pal.BgCardInset
		if browsing {
			bg = th.Pal.BgActive
		} else if hovered {
			bg = th.Pal.BgHover
		}
		box := image.Rect(0, 0, max(dims.Size.X, gtx.Constraints.Max.X), dims.Size.Y)
		rr := clip.UniformRRect(box, gtx.Dp(hubRowRadius))
		paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
		addPointerCursor(gtx, box)
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: box.Max}
	})
}

func (h *Hub) layoutVaultBox(gtx layout.Context, th *theme.Theme, encryptOn bool, pass, showLbl, name string, valErr error) layout.Dimensions {
	w := gtx.Constraints.Max.X
	rad := gtx.Dp(hubRowRadius)
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(10), Bottom: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		items := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return industrialCheckbox(gtx, th, &h.encryptCheck, "Encrypt with AES-256-GCM vault")
			}),
		}
		if encryptOn {
			score, strengthLbl, strengthTone := PasswordStrength(pass)
			items = append(items,
				layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return industrialInput(gtx, th, &h.passEd, "Vault passphrase (8+ chars)", 34)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return industrialButton(gtx, th, &h.showPassBtn, showLbl, false, false, 34)
						}),
					)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return industrialInput(gtx, th, &h.confirmEd, "Confirm passphrase", 34)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layoutStrengthBar(gtx, th, score, strengthLbl, strengthTone)
				}),
			)
			if valErr != nil && strings.TrimSpace(name) != "" {
				items = append(items,
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return statusBanner(gtx, th, valErr.Error(), components.ToneCaution)
					}),
				)
			}
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
	})
	call := macro.Stop()

	box := image.Rect(0, 0, w, dims.Size.Y)
	rr := clip.UniformRRect(box, rad)
	paint.FillShape(gtx.Ops, th.Pal.BgCardInset, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: box.Max}
}

func (h *Hub) layoutStatusBar(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	barH := gtx.Dp(unit.Dp(26))
	totalW := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(totalW, barH)}.Op())

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return drawHHairline(gtx, th)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HRow(gtx, barH, 0,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.StatusCell(gtx, th, h.cfg.AppName+" "+h.cfg.Subtitle, th.Pal.AccentPrimary)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 0)}
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.StatusCell(gtx, th, "Units: "+th.Units.String(), color.NRGBA{})
				}),
			)
		}),
	)
}

func layoutProjectRow(gtx layout.Context, th *theme.Theme, clk, moreClk *widget.Clickable, ptrTag *uint8, _ int, entry ProjectEntry, selected, showManage bool) layout.Dimensions {
	rowH := gtx.Dp(unit.Dp(58))
	w := gtx.Constraints.Max.X
	wDp := float32(w) / max(gtx.Metric.PxPerDp, 1)
	rowHovered, _ := trackHover(gtx, clk)
	moreHovered, _ := trackHover(gtx, moreClk)

	return layout.Stack{}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			insetX := gtx.Dp(unit.Dp(10))
			insetY := gtx.Dp(unit.Dp(3))
			cardRect := image.Rect(insetX, insetY, max(insetX+1, w-insetX), max(insetY+1, rowH-insetY))
			rr := clip.UniformRRect(cardRect, gtx.Dp(hubRowRadius))
			bg := th.Pal.BgCardInset
			if selected {
				bg = th.Pal.BgActive
			} else if rowHovered || moreHovered {
				bg = th.Pal.BgHover
			}
			paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
			borderCol := th.Pal.BorderSubtle
			if selected {
				borderCol = th.Pal.BorderStrong
			}
			paint.FillShape(gtx.Ops, borderCol, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())

			meta := FormatBytes(entry.SizeBytes)
			if !entry.Modified.IsZero() && wDp >= 400 {
				meta = entry.Modified.Format("2006-01-02") + " · " + meta
			}
			pathRunes := 58
			if wDp < 440 {
				pathRunes = 28
			} else if wDp < 580 {
				pathRunes = 40
			}

			cols := []layout.FlexChild{
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						addPointerCursor(gtx, image.Rect(0, 0, gtx.Constraints.Max.X, rowH))
						return layout.Inset{Left: unit.Dp(20), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return components.HRow(gtx, rowH, 0,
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
										layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											lbl := material.Body2(th.Mat, ShortenPath(entry.Path, pathRunes))
											lbl.TextSize = unit.Sp(11.5)
											lbl.MaxLines = 1
											lbl.Color = th.Pal.TextMuted
											return lbl.Layout(gtx)
										}),
									)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									if !entry.Encrypted {
										return layout.Dimensions{}
									}
									return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return components.Badge(gtx, th, "VAULT", components.ToneAccent)
									})
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := material.Body2(th.Mat, meta)
									lbl.TextSize = unit.Sp(11.5)
									lbl.MaxLines = 1
									lbl.Color = th.Pal.TextSecondary
									return components.CenteredLabel(gtx, rowH, layout.E, lbl)
								}),
							)
						})
					})
				}),
			}

			if showManage {
				cols = append(cols, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Right: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layoutRowMoreButton(gtx, th, moreClk, selected || rowHovered || moreHovered)
					})
				}))
			}

			return components.HRow(gtx, rowH, 0, cols...)
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			rect := clip.Rect{Max: image.Pt(w, rowH)}.Push(gtx.Ops)
			pass := pointer.PassOp{}.Push(gtx.Ops)
			event.Op(gtx.Ops, ptrTag)
			pass.Pop()
			rect.Pop()
			return layout.Dimensions{Size: image.Pt(w, rowH)}
		}),
	)
}

func layoutRowMoreButton(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, emphasized bool) layout.Dimensions {
	sz := gtx.Dp(unit.Dp(26))
	rad := gtx.Dp(hubControlRadius)
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hovered, _ := trackHover(gtx, clk)
		rect := image.Rect(0, 0, sz, sz)
		rr := clip.UniformRRect(rect, rad)
		if hovered {
			paint.FillShape(gtx.Ops, th.Pal.BgHover, rr.Op(gtx.Ops))
		} else if emphasized {
			paint.FillShape(gtx.Ops, th.Pal.BgControl, rr.Op(gtx.Ops))
		}
		addPointerCursor(gtx, rect)
		lbl := material.Body2(th.Mat, "···")
		lbl.TextSize = unit.Sp(13)
		lbl.Font.Weight = font.Bold
		lbl.MaxLines = 1
		if hovered || emphasized {
			lbl.Color = th.Pal.TextPrimary
		} else {
			lbl.Color = th.Pal.TextMuted
		}
		cgtx := gtx
		cgtx.Constraints.Min = image.Pt(sz, sz)
		cgtx.Constraints.Max = image.Pt(sz, sz)
		return components.CenteredLabel(cgtx, sz, layout.Center, lbl)
	})
}

func layoutContextMenuItem(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, label string, danger bool) layout.Dimensions {
	h := gtx.Dp(unit.Dp(32))
	w := gtx.Constraints.Max.X
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hovered, _ := trackHover(gtx, clk)
		rect := image.Rect(0, 0, w, h)
		if hovered {
			pad := gtx.Dp(unit.Dp(4))
			hRect := image.Rect(pad, gtx.Dp(unit.Dp(1)), max(pad+1, w-pad), max(2, h-gtx.Dp(unit.Dp(1))))
			rr := clip.UniformRRect(hRect, gtx.Dp(th.RadiusRow))
			paint.FillShape(gtx.Ops, th.Pal.BgHover, rr.Op(gtx.Ops))
		}
		addPointerCursor(gtx, rect)
		return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, label)
			lbl.TextSize = unit.Sp(12.5)
			lbl.Font.Weight = font.Medium
			lbl.MaxLines = 1
			if danger {
				lbl.Color = th.Pal.StatusCritical
			} else {
				lbl.Color = th.Pal.TextPrimary
			}
			return components.CenteredLabel(gtx, h, layout.W, lbl)
		})
	})
}

func layoutTemplateCard(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, card TemplateCard, selected bool) layout.Dimensions {
	w := gtx.Constraints.Max.X
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hovered, _ := trackHover(gtx, clk)
		macro := op.Record(gtx.Ops)
		dims := layout.Inset{Left: unit.Dp(26), Right: unit.Dp(26), Top: unit.Dp(16), Bottom: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					hdrH := gtx.Dp(unit.Dp(22))
					cols := []layout.FlexChild{
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Body2(th.Mat, card.Title)
							lbl.TextSize = unit.Sp(13.5)
							lbl.Font.Weight = font.SemiBold
							lbl.MaxLines = 1
							lbl.Color = th.Pal.TextPrimary
							return components.CenteredLabel(gtx, hdrH, layout.W, lbl)
						}),
					}
					if selected {
						cols = append(cols,
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Body2(th.Mat, "SELECTED")
								lbl.TextSize = unit.Sp(11)
								lbl.Font.Weight = font.SemiBold
								lbl.MaxLines = 1
								lbl.Color = th.Pal.AccentPrimary
								return components.CenteredLabel(gtx, hdrH, layout.E, lbl)
							}),
						)
					}
					if card.Tag != "" {
						cols = append(cols,
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.Badge(gtx, th, card.Tag, components.ToneNeutral)
							}),
						)
					}
					return components.HRow(gtx, hdrH, 0, cols...)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, card.Description)
					lbl.TextSize = unit.Sp(12.5)
					lbl.Color = th.Pal.TextSecondary
					return lbl.Layout(gtx)
				}),
			)
		})
		call := macro.Stop()

		box := image.Rect(0, 0, w, dims.Size.Y)
		padX := gtx.Dp(unit.Dp(10))
		padY := gtx.Dp(unit.Dp(3))
		cardRect := image.Rect(padX, padY, max(padX+1, w-padX), max(padY+1, dims.Size.Y-padY))
		rr := clip.UniformRRect(cardRect, gtx.Dp(hubRowRadius))
		if selected {
			paint.FillShape(gtx.Ops, th.Pal.BgActive, rr.Op(gtx.Ops))
		} else if hovered {
			paint.FillShape(gtx.Ops, th.Pal.BgHover, rr.Op(gtx.Ops))
		} else {
			paint.FillShape(gtx.Ops, th.Pal.BgCardInset, rr.Op(gtx.Ops))
		}
		borderCol := th.Pal.BorderSubtle
		if selected {
			borderCol = th.Pal.AccentPrimary
		}
		paint.FillShape(gtx.Ops, borderCol, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
		addPointerCursor(gtx, box)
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
	boxSz := gtx.Dp(unit.Dp(16))
	return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hovered := trackBoolHover(gtx, b)
		dims := components.HRow(gtx, rowH, 0,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				rect := image.Rect(0, 0, boxSz, boxSz)
				bg := th.Pal.BgControl
				if b.Value {
					bg = th.Pal.AccentPrimary
				} else if hovered {
					bg = th.Pal.BgHover
				}
				rr := clip.UniformRRect(rect, gtx.Dp(unit.Dp(4)))
				paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
				if b.Value {
					s := float32(boxSz)
					var p clip.Path
					p.Begin(gtx.Ops)
					p.MoveTo(f32.Pt(s*0.20, s*0.52))
					p.LineTo(f32.Pt(s*0.42, s*0.74))
					p.LineTo(f32.Pt(s*0.82, s*0.26))
					paint.FillShape(gtx.Ops, th.Pal.TextPrimary, clip.Stroke{Path: p.End(), Width: 1.8}.Op())
				}
				return layout.Dimensions{Size: rect.Max}
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, label)
				lbl.TextSize = unit.Sp(12.5)
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextPrimary
				return components.CenteredLabel(gtx, rowH, layout.W, lbl)
			}),
		)
		addPointerCursor(gtx, image.Rect(0, 0, dims.Size.X, dims.Size.Y))
		return dims
	})
}

func drawHHairline(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	sz := image.Pt(gtx.Constraints.Max.X, 1)
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: sz}.Op())
	return layout.Dimensions{Size: sz}
}

func layoutEmptyState(gtx layout.Context, th *theme.Theme, title, subtitle string) layout.Dimensions {
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: unit.Dp(24), Right: unit.Dp(24), Top: unit.Dp(32), Bottom: unit.Dp(32)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, title)
					lbl.TextSize = unit.Sp(14.5)
					lbl.Font.Weight = font.SemiBold
					lbl.Color = th.Pal.TextPrimary
					return lbl.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, subtitle)
					lbl.TextSize = unit.Sp(12.5)
					lbl.Color = th.Pal.TextSecondary
					return lbl.Layout(gtx)
				}),
			)
		})
	})
}

func pillInput(gtx layout.Context, th *theme.Theme, ed *widget.Editor, hint string, heightDp int) layout.Dimensions {
	return roundedInput(gtx, th, ed, hint, heightDp, hubControlRadius)
}

func industrialInput(gtx layout.Context, th *theme.Theme, ed *widget.Editor, hint string, heightDp int) layout.Dimensions {
	return roundedInput(gtx, th, ed, hint, heightDp, hubControlRadius)
}

func roundedInput(gtx layout.Context, th *theme.Theme, ed *widget.Editor, hint string, heightDp int, radius unit.Dp) layout.Dimensions {
	h := gtx.Dp(unit.Dp(heightDp))
	w := gtx.Constraints.Max.X
	bg := th.Pal.BgControl
	rad := min(gtx.Dp(radius), h/2)
	rect := image.Rect(0, 0, w, h)
	rr := clip.UniformRRect(rect, rad)
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	border := th.Pal.BorderSubtle
	if gtx.Focused(ed) {
		border = th.Pal.BorderStrong
	}
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())

	egtx := gtx
	egtx.Constraints.Min = image.Pt(w, h)
	egtx.Constraints.Max = image.Pt(w, h)
	cStack := rr.Push(gtx.Ops)
	layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(egtx, func(gtx layout.Context) layout.Dimensions {
		return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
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
	rad := gtx.Dp(hubControlRadius)
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hovered, pressed := trackHover(gtx, clk)
		bg := th.Pal.BgControl
		fg := th.Pal.TextPrimary
		if primary {
			bg = th.Pal.AccentPrimary
			fg = th.Mat.ContrastFg
		} else if pressed && !disabled {
			bg = th.Pal.BgActive
		} else if hovered && !disabled {
			bg = th.Pal.BgHover
		}
		if disabled {
			bg = th.Pal.BgCardInset
			fg = th.Pal.TextMuted
		}

		macro := op.Record(gtx.Ops)
		igtx := gtx
		igtx.Constraints.Min = image.Pt(gtx.Constraints.Min.X, 0)
		igtx.Constraints.Max.Y = h
		dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(igtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, label)
			lbl.TextSize = unit.Sp(12)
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
		if !primary {
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
		}
		if !disabled {
			addPointerCursor(gtx, rect)
		}
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: rect.Max}
	})
}

var (
	hoverTrackMu     sync.Mutex
	hoverActive      = map[weak.Pointer[widget.Clickable]]struct{}{}
	hoverBoolActive  = map[weak.Pointer[widget.Bool]]struct{}{}
)

func trackHover(gtx layout.Context, clk *widget.Clickable) (hovered, pressed bool) {
	if clk == nil {
		return false, false
	}
	clk.Update(gtx)
	hovered = clk.Hovered()
	pressed = clk.Pressed()

	wp := weak.Make(clk)
	changed := false

	hoverTrackMu.Lock()
	if hovered {
		if _, ok := hoverActive[wp]; !ok {
			hoverActive[wp] = struct{}{}
			changed = true
			if len(hoverActive) > 64 {
				for k := range hoverActive {
					if k.Value() == nil {
						delete(hoverActive, k)
					}
				}
			}
		}
	} else {
		if _, ok := hoverActive[wp]; ok {
			delete(hoverActive, wp)
			changed = true
		}
	}
	hoverTrackMu.Unlock()

	if changed {
		gtx.Execute(op.InvalidateCmd{})
	}
	return hovered, pressed
}

func trackBoolHover(gtx layout.Context, b *widget.Bool) bool {
	if b == nil {
		return false
	}
	b.Update(gtx)
	hovered := b.Hovered()

	wp := weak.Make(b)
	changed := false

	hoverTrackMu.Lock()
	if hovered {
		if _, ok := hoverBoolActive[wp]; !ok {
			hoverBoolActive[wp] = struct{}{}
			changed = true
			if len(hoverBoolActive) > 64 {
				for k := range hoverBoolActive {
					if k.Value() == nil {
						delete(hoverBoolActive, k)
					}
				}
			}
		}
	} else {
		if _, ok := hoverBoolActive[wp]; ok {
			delete(hoverBoolActive, wp)
			changed = true
		}
	}
	hoverTrackMu.Unlock()

	if changed {
		gtx.Execute(op.InvalidateCmd{})
	}
	return hovered
}

func addPointerCursor(gtx layout.Context, rect image.Rectangle) {
	if rect.Empty() {
		return
	}
	st := clip.Rect(rect).Push(gtx.Ops)
	pointer.CursorPointer.Add(gtx.Ops)
	st.Pop()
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
						rr := clip.UniformRRect(image.Rect(0, 0, w, barH), barH/2)
						paint.FillShape(gtx.Ops, col, rr.Op(gtx.Ops))
						return layout.Dimensions{Size: image.Pt(w, barH)}
					})
				}))
			}
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, segs...)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, label)
			lbl.TextSize = unit.Sp(12)
			lbl.Font.Weight = font.SemiBold
			lbl.MaxLines = 1
			lbl.Color = fg
			return components.CenteredLabel(gtx, rowH, layout.E, lbl)
		}),
	)
}

func statusBanner(gtx layout.Context, th *theme.Theme, text string, tone components.Tone) layout.Dimensions {
	bg, _, _, fg := components.IndustrialToneStyle(th, tone)
	rad := gtx.Dp(hubControlRadius)
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(7), Bottom: unit.Dp(7)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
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
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: rect.Max}
}
