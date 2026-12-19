package licenseui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/filedialog"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// AccountPopover renders the compact Account & License details popover opened
// when clicking an active top-bar StatusPill.
type AccountPopover struct {
	cfg Config

	mu          sync.Mutex
	open        bool
	refreshing  bool
	pickingFile bool
	feedback    string
	feedbackErr bool

	topOffsetDp    int
	outsideTag     uint8
	cardClk        widget.Clickable
	refreshBtn     widget.Clickable
	manageBtn      widget.Clickable
	loadOfflineBtn widget.Clickable
	signOutBtn     widget.Clickable
}

// NewAccountPopover constructs an AccountPopover bound to cfg.
func NewAccountPopover(cfg Config) *AccountPopover {
	return &AccountPopover{cfg: cfg}
}

// SetTopOffsetDp configures the vertical top anchor offset in dp (default 38 when dp <= 0).
func (p *AccountPopover) SetTopOffsetDp(dp int) {
	p.topOffsetDp = dp
}

// Open displays the account popover.
func (p *AccountPopover) Open() {
	p.mu.Lock()
	p.open = true
	p.mu.Unlock()
}

// Close hides the account popover.
func (p *AccountPopover) Close() {
	p.mu.Lock()
	p.open = false
	p.mu.Unlock()
}

// Toggle switches the account popover between open and closed states.
func (p *AccountPopover) Toggle() {
	p.mu.Lock()
	p.open = !p.open
	p.mu.Unlock()
}

// IsOpen reports whether the account popover is currently visible.
func (p *AccountPopover) IsOpen() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.open
}

func (p *AccountPopover) stateSnapshot() (open, refreshing, pickingFile bool, feedback string, feedbackErr bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.open, p.refreshing, p.pickingFile, p.feedback, p.feedbackErr
}

func (p *AccountPopover) setFeedback(msg string, isErr bool) {
	p.mu.Lock()
	p.feedback = msg
	p.feedbackErr = isErr
	p.mu.Unlock()
}

func (p *AccountPopover) notifyInvalidate() {
	if p.cfg.OnInvalidate != nil {
		p.cfg.OnInvalidate()
	}
}

// Layout draws the top-right anchored AccountPopover when open.
func (p *AccountPopover) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	open, refreshing, pickingFile, feedback, feedbackErr := p.stateSnapshot()
	if !open || th == nil {
		return layout.Dimensions{}
	}

	if refreshing || pickingFile {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(120 * time.Millisecond)})
	}

	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			p.Close()
			return layout.Dimensions{}
		}
	}

	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &p.outsideTag,
			Kinds:  pointer.Press,
		})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok && pe.Kind == pointer.Press {
			p.Close()
			return layout.Dimensions{}
		}
	}
	for p.cardClk.Clicked(gtx) {
	}

	topOff := p.topOffsetDp
	if topOff <= 0 {
		topOff = 38
	}

	dims := layout.Stack{Alignment: layout.NE}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			rect := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
			pass := pointer.PassOp{}.Push(gtx.Ops)
			event.Op(gtx.Ops, &p.outsideTag)
			pass.Pop()
			rect.Pop()
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(topOff), Right: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				maxW := gtx.Dp(unit.Dp(320))
				if availW := gtx.Constraints.Max.X - gtx.Dp(unit.Dp(24)); availW > 0 && availW < maxW {
					maxW = availW
				}
				cgtx := gtx
				cgtx.Constraints.Min = image.Pt(maxW, 0)
				cgtx.Constraints.Max.X = maxW
				return p.cardClk.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
					return p.layoutCard(gtx, th, refreshing, pickingFile, feedback, feedbackErr)
				})
			})
		}),
	)

	_, nowRefreshing, nowPickingFile, _, _ := p.stateSnapshot()
	if (nowRefreshing || nowPickingFile) && !(refreshing || pickingFile) {
		gtx.Execute(op.InvalidateCmd{})
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(120 * time.Millisecond)})
	}
	return dims
}

func (p *AccountPopover) layoutCard(
	gtx layout.Context,
	th *theme.Theme,
	refreshing, pickingFile bool,
	feedback string,
	feedbackErr bool,
) layout.Dimensions {
	st := currentStatus(p.cfg)
	badgeLabel := FormatPillLabelForApp(st, p.cfg.AppID, p.cfg.InStandardBundle, gtx.Now)
	badgeTone := components.ToneNominal
	if !isActiveStatusForConfig(p.cfg, st) || st.InPaymentGrace(gtx.Now) {
		badgeTone = components.ToneCaution
	}

	refreshLabel := "Refresh License"
	if refreshing {
		refreshLabel = "Refreshing..."
	} else if !st.IsAccountBacked() && !hasDesktopAuth(p.cfg) {
		refreshLabel = "Reload .nplic from Disk"
	}

	loadLabel := "Load Air-Gapped .nplic"
	if pickingFile {
		loadLabel = "Opening file picker..."
	}

	showManage := strings.TrimSpace(p.cfg.PortalAccountURL) != "" || strings.TrimSpace(p.cfg.PortalSeatsURL) != ""
	showSignOut := hasDesktopAuth(p.cfg)

	return components.GlassSurface(gtx, th, components.GlassOpts{
		Radius:   th.RadiusDock,
		Elevated: true,
	}, func(gtx layout.Context) layout.Dimensions {
		return layout.UniformInset(unit.Dp(16)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Body2(th.Mat, "Account & License")
							lbl.TextSize = unit.Sp(13.5)
							lbl.Font.Weight = font.Bold
							lbl.MaxLines = 1
							lbl.Color = th.Pal.TextPrimary
							return lbl.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if st.IsInfinite() && isActiveStatusForConfig(p.cfg, st) && !st.InPaymentGrace(gtx.Now) {
								return layoutGoldenPopoverBadge(gtx, th, badgeLabel)
							}
							return components.Badge(gtx, th, badgeLabel, badgeTone)
						}),
					)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.TonalCard(gtx, th, layout.UniformInset(unit.Dp(12)), func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layoutMetaRow(gtx, th, "Tier", formatTierTitle(st))
							}),
							layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layoutMetaRow(gtx, th, "Validity", formatValidityLine(st, gtx.Now))
							}),
							layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layoutMetaRow(gtx, th, "Mode", formatModeLabel(st))
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if st.Payload == nil || (st.Payload.AccountID == "" && st.Payload.OrgID == "") {
									return layout.Dimensions{}
								}
								idVal := st.Payload.AccountID
								idKey := "Account"
								if st.Payload.OrgID != "" {
									idKey = "Org"
									idVal = st.Payload.OrgID
								}
								return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return layoutMetaRow(gtx, th, idKey, idVal)
								})
							}),
						)
					})
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					bgtx := gtx
					bgtx.Constraints.Min.Y = gtx.Dp(unit.Dp(34))
					return components.Button(bgtx, th, &p.refreshBtn, refreshLabel, components.ButtonSecondary, components.ButtonStandard, false, func() {
						p.handleRefresh(st)
					}, components.ButtonOpts{Disabled: refreshing})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !showManage {
						return layout.Dimensions{}
					}
					return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						bgtx := gtx
						bgtx.Constraints.Min.Y = gtx.Dp(unit.Dp(34))
						return components.Button(bgtx, th, &p.manageBtn, "Manage Account & Seats", components.ButtonSecondary, components.ButtonStandard, false, func() {
							p.handleManagePortal(st)
						})
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						bgtx := gtx
						bgtx.Constraints.Min.Y = gtx.Dp(unit.Dp(34))
						return components.Button(bgtx, th, &p.loadOfflineBtn, loadLabel, components.ButtonSecondary, components.ButtonStandard, false, func() {
							p.handleLoadOffline()
						}, components.ButtonOpts{Disabled: pickingFile})
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !showSignOut {
						return layout.Dimensions{}
					}
					return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						bgtx := gtx
						bgtx.Constraints.Min.Y = gtx.Dp(unit.Dp(34))
						return components.Button(bgtx, th, &p.signOutBtn, "Sign Out", components.ButtonDanger, components.ButtonStandard, false, func() {
							p.handleSignOut()
						})
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if strings.TrimSpace(feedback) == "" {
						return layout.Dimensions{}
					}
					col := th.Pal.TextSecondary
					if feedbackErr {
						col = th.Pal.StatusCritical
					}
					return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, feedback)
						lbl.TextSize = unit.Sp(12)
						lbl.Color = col
						return lbl.Layout(gtx)
					})
				}),
			)
		})
	})
}

func layoutGoldenPopoverBadge(gtx layout.Context, th *theme.Theme, text string) layout.Dimensions {
	bg, border, fg, shimmer := goldenBadgeColors(th)
	h := gtx.Dp(unit.Dp(18))

	macro := op.Record(gtx.Ops)
	bgtx := gtx
	bgtx.Constraints.Min = image.Point{}
	dims := layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(bgtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Body2(th.Mat, text)
		lbl.TextSize = unit.Sp(12)
		lbl.Font.Weight = font.SemiBold
		lbl.MaxLines = 1
		lbl.Color = fg
		return components.CenteredLabel(gtx, h, layout.Center, lbl)
	})
	call := macro.Stop()

	rect := image.Rect(0, 0, dims.Size.X, dims.Size.Y)
	rr := clip.UniformRRect(rect, min(gtx.Dp(th.RadiusPill), h/2))
	paintGoldenShimmer(gtx, th, rect, rr, bg, border, shimmer)
	call.Add(gtx.Ops)
	return dims
}

func layoutMetaRow(gtx layout.Context, th *theme.Theme, label, value string) layout.Dimensions {
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Start}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Dp(unit.Dp(64))
			lbl := material.Body2(th.Mat, label)
			lbl.TextSize = unit.Sp(12)
			lbl.Color = th.Pal.TextMuted
			lbl.MaxLines = 1
			return lbl.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, value)
			lbl.TextSize = unit.Sp(12)
			lbl.Color = th.Pal.TextPrimary
			return lbl.Layout(gtx)
		}),
	)
}

func (p *AccountPopover) handleRefresh(st license.Status) {
	// Never make network calls for air-gapped static .nplic files.
	if !st.IsAccountBacked() && !hasDesktopAuth(p.cfg) {
		if p.cfg.OnReloadDisk == nil {
			p.setFeedback("Disk reload handler is not configured.", true)
			return
		}
		reloaded := p.cfg.OnReloadDisk()
		if isActiveStatus(reloaded) {
			p.setFeedback("Reloaded air-gapped .nplic from disk.", false)
			return
		}
		p.setFeedback("Disk license check failed: "+formatTierTitle(reloaded), true)
		return
	}

	if p.cfg.OnRefresh == nil {
		p.setFeedback("Account refresh handler is not configured.", true)
		return
	}

	p.mu.Lock()
	if p.refreshing {
		p.mu.Unlock()
		return
	}
	p.refreshing = true
	p.feedback = "Refreshing license..."
	p.feedbackErr = false
	p.mu.Unlock()
	p.notifyInvalidate()

	go func() {
		defer p.notifyInvalidate()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := p.cfg.OnRefresh(ctx)
		p.mu.Lock()
		p.refreshing = false
		if err != nil {
			p.feedback = err.Error()
			p.feedbackErr = true
		} else if res != nil && isActiveStatus(res.Status) {
			p.feedback = fmt.Sprintf("Refreshed %s license.", formatTierTitle(res.Status))
			p.feedbackErr = false
		} else {
			p.feedback = "License refresh completed."
			p.feedbackErr = false
		}
		p.mu.Unlock()
	}()
}

func (p *AccountPopover) handleManagePortal(st license.Status) {
	target := strings.TrimSpace(p.cfg.PortalAccountURL)
	if st.Payload != nil && (st.Payload.Tier == license.TierEnterprise || st.Payload.Tier == license.TierTrialEnt) {
		if seatsURL := strings.TrimSpace(p.cfg.PortalSeatsURL); seatsURL != "" {
			target = seatsURL
		}
	}
	if target == "" {
		target = strings.TrimSpace(p.cfg.PortalSeatsURL)
	}
	if target == "" {
		p.setFeedback("Portal URL is not configured.", true)
		return
	}
	openFn := p.cfg.OnOpenURL
	if openFn == nil {
		openFn = openBrowserURL
	}
	if err := openFn(target); err != nil {
		p.setFeedback(err.Error(), true)
		return
	}
	p.setFeedback("Opened account portal in browser.", false)
}

func (p *AccountPopover) handleLoadOffline() {
	if p.cfg.OnImportFile == nil {
		p.setFeedback("Air-gapped file import handler is not configured.", true)
		return
	}

	p.mu.Lock()
	if p.pickingFile {
		p.mu.Unlock()
		return
	}
	p.pickingFile = true
	p.feedback = ""
	p.feedbackErr = false
	p.mu.Unlock()
	p.notifyInvalidate()

	go func() {
		defer p.notifyInvalidate()
		path, err := pickNplicFile()
		if err != nil {
			p.mu.Lock()
			p.pickingFile = false
			if !errors.Is(err, filedialog.ErrCanceled) {
				p.feedback = err.Error()
				p.feedbackErr = true
			}
			p.mu.Unlock()
			return
		}
		st, dest, importErr := p.cfg.OnImportFile(path)
		p.mu.Lock()
		p.pickingFile = false
		if importErr != nil {
			p.feedback = importErr.Error()
			p.feedbackErr = true
			p.mu.Unlock()
			return
		}
		p.feedback = fmt.Sprintf("Loaded %s (%s).", formatTierTitle(st), dest)
		p.feedbackErr = false
		p.mu.Unlock()
	}()
}

func (p *AccountPopover) handleSignOut() {
	if p.cfg.OnSignOut == nil {
		p.setFeedback("Sign-out handler is not configured.", true)
		return
	}
	if err := p.cfg.OnSignOut(); err != nil {
		p.setFeedback(err.Error(), true)
		return
	}
	if p.cfg.OnReloadDisk != nil {
		p.cfg.OnReloadDisk()
	}
	p.setFeedback("Signed out.", false)
	p.Close()
}
