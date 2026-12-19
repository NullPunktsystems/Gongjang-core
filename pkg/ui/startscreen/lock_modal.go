package startscreen

import (
	"image/color"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/NullPunktsystems/santokki/io/key"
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

// OpenLockModal opens the encrypted vault lock / passphrase-change modal for entry.
func (h *Hub) OpenLockModal(entry ProjectEntry, alreadyEncrypted bool) {
	h.modalPassEd.SetText("")
	h.modalConfirmEd.SetText("")
	h.mu.Lock()
	h.lockModalOpen = true
	h.lockTarget = entry
	h.lockIsEncrypted = alreadyEncrypted
	h.lockNeedFocus = true
	h.modalErr = ""
	h.mu.Unlock()
}

// CloseLockModal dismisses the lock modal and immediately wipes its passphrase editors.
func (h *Hub) CloseLockModal() {
	h.modalPassEd.SetText("")
	h.modalConfirmEd.SetText("")
	h.mu.Lock()
	h.lockModalOpen = false
	h.lockNeedFocus = false
	h.modalErr = ""
	h.mu.Unlock()
}

// IsLockModalOpen reports whether the vault lock modal overlay is currently visible.
func (h *Hub) IsLockModalOpen() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lockModalOpen
}

// LayoutLockModal renders the centered encrypted vault Lock / Change Passphrase
// modal overlay. Returns zero Dimensions when closed.
func (h *Hub) LayoutLockModal(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	h.mu.Lock()
	open := h.lockModalOpen
	target := h.lockTarget
	isEnc := h.lockIsEncrypted
	modalErr := h.modalErr
	needFocus := h.lockNeedFocus
	h.lockNeedFocus = false
	h.mu.Unlock()
	if !open {
		return layout.Dimensions{}
	}

	busy := h.busy.Load()
	if busy {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(50 * time.Millisecond)})
	}
	if needFocus {
		gtx.Execute(key.FocusCmd{Tag: &h.modalPassEd})
	}

	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press && !busy {
			h.CloseLockModal()
			return layout.Dimensions{}
		}
	}
	for h.modalBackdropBtn.Clicked(gtx) {
		if !busy {
			h.CloseLockModal()
			return layout.Dimensions{}
		}
	}
	for h.modalCancelBtn.Clicked(gtx) {
		if !busy {
			h.CloseLockModal()
			return layout.Dimensions{}
		}
	}
	for h.showModalPassBtn.Clicked(gtx) {
		h.showModalPassword = !h.showModalPassword
		if h.showModalPassword {
			h.modalPassEd.Mask = 0
			h.modalConfirmEd.Mask = 0
		} else {
			h.modalPassEd.Mask = '•'
			h.modalConfirmEd.Mask = '•'
		}
	}

	for {
		ev, ok := h.modalPassEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			gtx.Execute(key.FocusCmd{Tag: &h.modalConfirmEd})
		}
	}

	pass := h.modalPassEd.Text()
	confirm := h.modalConfirmEd.Text()
	valWarn := validateLockPassphrase(pass, confirm)
	canApply := !busy &&
		utf8.RuneCountInString(pass) >= MinPasswordLen &&
		pass == confirm

	submit := false
	for h.modalApplyBtn.Clicked(gtx) {
		submit = true
	}
	for {
		ev, ok := h.modalConfirmEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submit = true
		}
	}
	if submit && !busy {
		if !canApply {
			if utf8.RuneCountInString(pass) < MinPasswordLen {
				h.mu.Lock()
				h.modalErr = ErrPasswordShort.Error()
				modalErr = h.modalErr
				h.mu.Unlock()
				gtx.Execute(key.FocusCmd{Tag: &h.modalPassEd})
			} else if pass != confirm {
				h.mu.Lock()
				h.modalErr = ErrPasswordMismatch.Error()
				modalErr = h.modalErr
				h.mu.Unlock()
				gtx.Execute(key.FocusCmd{Tag: &h.modalConfirmEd})
			}
		} else {
			pw := pass
			h.modalPassEd.SetText("")
			h.modalConfirmEd.SetText("")
			if h.cfg.OnLock != nil {
				h.startAsyncLock(target, pw)
				gtx.Execute(op.InvalidateCmd{})
			} else {
				h.CloseLockModal()
				return layout.Dimensions{}
			}
		}
	}

	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return h.modalBackdropBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				paint.FillShape(gtx.Ops, color.NRGBA{R: 0, G: 0, B: 0, A: 145}, clip.Rect{Max: gtx.Constraints.Max}.Op())
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			maxW := max(gtx.Dp(unit.Dp(260)), gtx.Constraints.Max.X-gtx.Dp(unit.Dp(32)))
			modalW := min(gtx.Dp(unit.Dp(440)), maxW)
			mgtx := gtx
			mgtx.Constraints.Min.X = modalW
			mgtx.Constraints.Max.X = modalW

			title := "Lock & Encrypt Project"
			if isEnc {
				title = "Change Vault Passphrase"
			}
			if strings.TrimSpace(target.Name) != "" {
				title += " — " + target.Name
			}
			showLbl := "Show"
			if h.showModalPassword {
				showLbl = "Hide"
			}
			score, strengthLbl, strengthTone := PasswordStrength(pass)
			applyLbl := "Apply & Seal Vault"
			if h.busy.Load() {
				applyLbl = "Sealing Vault..."
			}

			return components.GlassSurface(mgtx, th, components.GlassOpts{
				Radius:   th.RadiusCard,
				Elevated: true,
			}, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.DockHeader(gtx, th, title, func(gtx layout.Context) layout.Dimensions {
							return components.Badge(gtx, th, "AES-256-GCM", components.ToneAccent)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Top: unit.Dp(14), Bottom: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							children := []layout.FlexChild{
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
										layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
											return industrialInput(gtx, th, &h.modalPassEd, "New vault passphrase (8+ chars)", 32)
										}),
										layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return industrialButton(gtx, th, &h.showModalPassBtn, showLbl, false, false, 32)
										}),
									)
								}),
								layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return industrialInput(gtx, th, &h.modalConfirmEd, "Confirm new passphrase", 32)
								}),
								layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layoutStrengthBar(gtx, th, score, strengthLbl, strengthTone)
								}),
								layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := material.Body2(th.Mat, "Re-seals with fresh 32-byte salt and 12-byte nonce (AES-256-GCM, PBKDF2-SHA512 600k).")
									lbl.TextSize = unit.Sp(12)
									lbl.Color = th.Pal.TextSecondary
									return lbl.Layout(gtx)
								}),
							}
							if modalErr != "" {
								children = append(children,
									layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return statusBanner(gtx, th, modalErr, components.ToneCritical)
									}),
								)
							} else if valWarn != nil {
								children = append(children,
									layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return statusBanner(gtx, th, valWarn.Error(), components.ToneCaution)
									}),
								)
							}
							children = append(children,
								layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return industrialButton(gtx, th, &h.modalApplyBtn, applyLbl, true, !canApply, 32)
										}),
										layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return industrialButton(gtx, th, &h.modalCancelBtn, "Cancel", false, h.busy.Load(), 32)
										}),
									)
								}),
							)
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
						})
					}),
				)
			})
		}),
	)
}
