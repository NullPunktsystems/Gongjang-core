package startscreen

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

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func (h *Hub) layoutRenameStrip(gtx layout.Context, th *theme.Theme, target ProjectEntry, errMsg string) layout.Dimensions {
	h.mu.Lock()
	needFocus := h.renameNeedFocus
	h.renameNeedFocus = false
	h.mu.Unlock()
	if needFocus {
		gtx.Execute(key.FocusCmd{Tag: &h.renameEd})
	}

	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			h.CloseRenamePrompt()
			return layout.Dimensions{}
		}
	}
	for h.renameCancelBtn.Clicked(gtx) {
		h.CloseRenamePrompt()
		return layout.Dimensions{}
	}

	submit := false
	for h.renameSaveBtn.Clicked(gtx) {
		submit = true
	}
	for {
		ev, ok := h.renameEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submit = true
		}
	}
	if submit && !h.busy.Load() {
		newName := strings.TrimSpace(h.renameEd.Text())
		if newName == "" {
			h.mu.Lock()
			h.renameErr = "Enter a new project name."
			h.mu.Unlock()
		} else if h.cfg.OnRenameProject != nil {
			if err := h.cfg.OnRenameProject(target, newName); err != nil {
				h.mu.Lock()
				h.renameErr = err.Error()
				h.mu.Unlock()
			} else {
				h.CloseRenamePrompt()
				if h.cfg.OnRefresh != nil {
					h.SetProjects(h.cfg.OnRefresh())
				}
				return layout.Dimensions{}
			}
		} else {
			h.CloseRenamePrompt()
			return layout.Dimensions{}
		}
	}

	w := gtx.Constraints.Max.X
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Top: unit.Dp(12), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, "Rename Project: "+target.Name)
				lbl.TextSize = unit.Sp(12.5)
				lbl.Font.Weight = font.SemiBold
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextPrimary
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return industrialInput(gtx, th, &h.renameEd, "New project name", 34)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return industrialButton(gtx, th, &h.renameSaveBtn, "Save", false, h.busy.Load(), 34)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return industrialButton(gtx, th, &h.renameCancelBtn, "Cancel", false, false, 34)
					}),
				)
			}),
		}
		if errMsg != "" {
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return statusBanner(gtx, th, errMsg, components.ToneCritical)
				}),
			)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
	call := macro.Stop()
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, dims.Size.Y)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(max(3, gtx.Dp(unit.Dp(3))), dims.Size.Y)}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: image.Pt(w, dims.Size.Y)}
}

func (h *Hub) layoutDeleteModal(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	h.mu.Lock()
	var target *ProjectEntry
	if h.deleteTarget != nil {
		cp := *h.deleteTarget
		target = &cp
	}
	errMsg := h.deleteErr
	h.mu.Unlock()
	if target == nil {
		return layout.Dimensions{}
	}

	dims, action := h.deleteModal.Layout(gtx, th, components.ConfirmModalOpts{
		HeaderTitle:  "Confirm Permanent Delete",
		BadgeLabel:   "PERMANENT",
		BadgeTone:    components.ToneCritical,
		Title:        "Delete \"" + target.Name + "\" permanently?",
		Body:         "This removes " + ShortenPath(target.Path, 52) + " from disk and cannot be undone.",
		ErrorText:    errMsg,
		ConfirmLabel: "Delete",
		CancelLabel:  "Cancel",
		Destructive:  true,
		Busy:         h.busy.Load(),
	})
	switch action {
	case components.ConfirmModalCanceled:
		h.CloseDeletePrompt()
		return layout.Dimensions{}
	case components.ConfirmModalConfirmed:
		if !h.busy.Load() {
			if h.cfg.OnDeleteProject != nil {
				if err := h.cfg.OnDeleteProject(*target); err != nil {
					h.mu.Lock()
					h.deleteErr = err.Error()
					h.mu.Unlock()
				} else {
					h.CloseDeletePrompt()
					if h.cfg.OnRefresh != nil {
						h.SetProjects(h.cfg.OnRefresh())
					}
					return layout.Dimensions{}
				}
			} else {
				h.CloseDeletePrompt()
				return layout.Dimensions{}
			}
		}
	}
	return dims
}

func (h *Hub) layoutUnlockStrip(gtx layout.Context, th *theme.Theme, target ProjectEntry, errMsg string) layout.Dimensions {
	h.mu.Lock()
	needFocus := h.unlockNeedFocus
	h.unlockNeedFocus = false
	unlockStatus := h.unlockStatus
	h.mu.Unlock()
	if needFocus {
		gtx.Execute(key.FocusCmd{Tag: &h.unlockPassEd})
	}

	busy := h.busy.Load()
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press && !busy {
			h.CloseUnlockPrompt()
			return layout.Dimensions{}
		}
	}
	for h.cancelUnlockBtn.Clicked(gtx) {
		if !busy {
			h.CloseUnlockPrompt()
			return layout.Dimensions{}
		}
	}
	for h.showUnlockPassBtn.Clicked(gtx) {
		h.showUnlockPassword = !h.showUnlockPassword
		if h.showUnlockPassword {
			h.unlockPassEd.Mask = 0
		} else {
			h.unlockPassEd.Mask = '•'
		}
	}
	submit := false
	for h.unlockBtn.Clicked(gtx) {
		submit = true
	}
	for {
		ev, ok := h.unlockPassEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submit = true
		}
	}
	if submit && !busy {
		pw := h.unlockPassEd.Text()
		h.unlockPassEd.SetText("")
		if strings.TrimSpace(pw) == "" {
			h.mu.Lock()
			h.unlockErr = "Enter the vault passphrase."
			errMsg = h.unlockErr
			h.mu.Unlock()
			gtx.Execute(key.FocusCmd{Tag: &h.unlockPassEd})
		} else if h.cfg.OnUnlock != nil {
			h.startAsyncUnlock(target, pw)
			busy = true
			gtx.Execute(op.InvalidateCmd{})
		}
	}

	showLbl := "Show"
	if h.showUnlockPassword {
		showLbl = "Hide"
	}
	unlockLbl := "Unlock"
	if busy {
		unlockLbl = "Unlocking..."
	}
	w := gtx.Constraints.Max.X
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Top: unit.Dp(12), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				rowH := gtx.Dp(unit.Dp(22))
				return components.HRow(gtx, rowH, 0,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, "Unlock Vault: "+target.Name)
						lbl.TextSize = unit.Sp(12.5)
						lbl.Font.Weight = font.SemiBold
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextPrimary
						return components.CenteredLabel(gtx, rowH, layout.W, lbl)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Badge(gtx, th, "AES-256-GCM", components.ToneAccent)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return industrialInput(gtx, th, &h.unlockPassEd, "Vault passphrase", 34)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return industrialButton(gtx, th, &h.showUnlockPassBtn, showLbl, false, false, 34)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return industrialButton(gtx, th, &h.unlockBtn, unlockLbl, false, busy, 34)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return industrialButton(gtx, th, &h.cancelUnlockBtn, "Cancel", false, busy, 34)
					}),
				)
			}),
		}
		if errMsg != "" {
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return statusBanner(gtx, th, errMsg, components.ToneCritical)
				}),
			)
		} else if unlockStatus != "" {
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return statusBanner(gtx, th, unlockStatus, components.ToneAccent)
				}),
			)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
	call := macro.Stop()
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, dims.Size.Y)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(max(3, gtx.Dp(unit.Dp(3))), dims.Size.Y)}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: image.Pt(w, dims.Size.Y)}
}

func (h *Hub) layoutContextMenuOverlay(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	h.mu.Lock()
	var target *ProjectEntry
	if h.ctxMenuTarget != nil {
		cp := *h.ctxMenuTarget
		target = &cp
	}
	pos := h.ctxMenuPos
	h.mu.Unlock()
	if target == nil {
		return layout.Dimensions{}
	}

	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			h.CloseContextMenu()
			return layout.Dimensions{}
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &h.ctxCardTag,
			Kinds:  pointer.Press,
		})
		if !ok {
			break
		}
		_ = ev
	}
	for h.ctxOpenBtn.Clicked(gtx) {
		h.CloseContextMenu()
		h.handleProjectClick(*target)
		return layout.Dimensions{}
	}
	for h.ctxRenameBtn.Clicked(gtx) {
		h.OpenRenamePrompt(*target)
		return layout.Dimensions{}
	}
	for h.ctxDuplicateBtn.Clicked(gtx) {
		h.CloseContextMenu()
		if h.cfg.OnDuplicateProject != nil {
			if err := h.cfg.OnDuplicateProject(*target); err != nil {
				h.mu.Lock()
				h.actionErr = err.Error()
				h.mu.Unlock()
			} else if h.cfg.OnRefresh != nil {
				h.SetProjects(h.cfg.OnRefresh())
			}
		}
		return layout.Dimensions{}
	}
	for h.ctxRevealBtn.Clicked(gtx) {
		h.CloseContextMenu()
		if h.cfg.OnRevealProject != nil {
			if err := h.cfg.OnRevealProject(*target); err != nil {
				h.mu.Lock()
				h.actionErr = err.Error()
				h.mu.Unlock()
			}
		}
		return layout.Dimensions{}
	}
	for h.ctxDeleteBtn.Clicked(gtx) {
		h.OpenDeletePrompt(*target)
		return layout.Dimensions{}
	}

	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			rect := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
			pass := pointer.PassOp{}.Push(gtx.Ops)
			event.Op(gtx.Ops, &h.ctxOutsideTag)
			pass.Pop()
			rect.Pop()
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			menuW := gtx.Dp(unit.Dp(196))
			mgtx := gtx
			mgtx.Constraints.Min = image.Pt(menuW, 0)
			mgtx.Constraints.Max = image.Pt(menuW, gtx.Constraints.Max.Y)

			openLbl := "Open Project"
			if target.Encrypted {
				openLbl = "Unlock & Open..."
			}

			items := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layoutContextMenuItem(gtx, th, &h.ctxOpenBtn, openLbl, false)
				}),
			}
			if h.cfg.OnRenameProject != nil {
				items = append(items, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layoutContextMenuItem(gtx, th, &h.ctxRenameBtn, "Rename...", false)
				}))
			}
			if h.cfg.OnDuplicateProject != nil {
				items = append(items, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layoutContextMenuItem(gtx, th, &h.ctxDuplicateBtn, "Duplicate", false)
				}))
			}
			if h.cfg.OnRevealProject != nil {
				items = append(items, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layoutContextMenuItem(gtx, th, &h.ctxRevealBtn, "Open Folder", false)
				}))
			}
			if h.cfg.OnDeleteProject != nil {
				items = append(items,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return drawHHairline(gtx, th)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layoutContextMenuItem(gtx, th, &h.ctxDeleteBtn, "Delete...", true)
					}),
				)
			}

			macro := op.Record(mgtx.Ops)
			dims := layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(mgtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
			})
			call := macro.Stop()

			margin := gtx.Dp(unit.Dp(8))
			mx := max(margin, min(pos.X, gtx.Constraints.Max.X-menuW-margin))
			my := max(margin, min(pos.Y, gtx.Constraints.Max.Y-dims.Size.Y-margin))

			off := op.Offset(image.Pt(mx, my)).Push(gtx.Ops)
			box := image.Rect(0, 0, menuW, dims.Size.Y)
			cgtx := gtx
			cgtx.Constraints = layout.Exact(box.Max)
			components.GlassSurface(cgtx, th, components.GlassOpts{
				Radius:   th.RadiusDock,
				Elevated: true,
			}, func(gtx layout.Context) layout.Dimensions {
				cStack := clip.Rect(box).Push(gtx.Ops)
				event.Op(gtx.Ops, &h.ctxCardTag)
				cStack.Pop()
				call.Add(gtx.Ops)
				return layout.Dimensions{Size: box.Max}
			})
			off.Pop()
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
	)
}
