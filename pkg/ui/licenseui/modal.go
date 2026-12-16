package licenseui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"strings"
	"sync"
	"time"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/filedialog"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

const privacyAssuranceCopy = "Zero usage telemetry · Zero cloud project storage · Air-gapped .nplic supported"

// ActivationModal renders the 2-view Sign-In / Start 14-Day Free Trial and
// manual Air-Gapped .nplic activation screen in Nullpunkt's industrial CAD theme.
type ActivationModal struct {
	cfg Config

	AllowFreeEvaluation bool
	OnContinueFree      func()

	mu           sync.Mutex
	open         bool
	blocking     bool
	manualView   bool
	signingIn    bool
	pickingFile  bool
	cancelSignIn context.CancelFunc
	feedback     string
	feedbackErr  bool

	backdropClk     widget.Clickable
	cardClk         widget.Clickable
	closeClk        widget.Clickable
	signInBtn       widget.Clickable
	cancelSignInBtn widget.Clickable
	continueFreeBtn widget.Clickable
	manualViewBtn   widget.Clickable
	backToSignInBtn widget.Clickable
	loadFileBtn     widget.Clickable
	importPathBtn   widget.Clickable
	importPasteBtn  widget.Clickable
	filePathEd      widget.Editor
	pasteEd         widget.Editor
	bodyList        widget.List
}

// NewActivationModal constructs an ActivationModal bound to cfg.
func NewActivationModal(cfg Config) *ActivationModal {
	m := &ActivationModal{
		cfg:                 cfg,
		AllowFreeEvaluation: cfg.AllowFreeEvaluation,
		OnContinueFree:      cfg.OnContinueFree,
		bodyList:            widget.List{List: layout.List{Axis: layout.Vertical}},
	}
	m.filePathEd.SingleLine = true
	return m
}

// Open displays the activation modal on the default Sign-In view.
func (m *ActivationModal) Open() {
	m.mu.Lock()
	m.open = true
	m.manualView = false
	m.mu.Unlock()
	m.filePathEd.SingleLine = true
	m.bodyList.Position = layout.Position{}
}

// Close hides the activation modal and cancels any in-flight browser sign-in.
func (m *ActivationModal) Close() {
	m.mu.Lock()
	m.open = false
	m.manualView = false
	cancel := m.cancelSignIn
	m.cancelSignIn = nil
	m.signingIn = false
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// IsOpen reports whether the activation modal is currently visible.
func (m *ActivationModal) IsOpen() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.open
}

// SetBlocking toggles whether the modal renders as an opaque non-dismissible
// startup login screen (true) or a dismissible overlay modal (false).
func (m *ActivationModal) SetBlocking(blocking bool) {
	m.mu.Lock()
	m.blocking = blocking
	m.mu.Unlock()
}

func (m *ActivationModal) setManualView(manual bool) {
	m.mu.Lock()
	m.manualView = manual
	m.feedback = ""
	m.feedbackErr = false
	m.mu.Unlock()
	m.bodyList.Position = layout.Position{}
}

func (m *ActivationModal) notifyInvalidate() {
	if m.cfg.OnInvalidate != nil {
		m.cfg.OnInvalidate()
	}
}

func (m *ActivationModal) stateSnapshot() (open, blocking, manualView, signingIn, pickingFile bool, feedback string, feedbackErr bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.open, m.blocking, m.manualView, m.signingIn, m.pickingFile, m.feedback, m.feedbackErr
}

func (m *ActivationModal) setFeedback(msg string, isErr bool) {
	m.mu.Lock()
	m.feedback = msg
	m.feedbackErr = isErr
	m.mu.Unlock()
}

func (m *ActivationModal) allowFreeEval() bool {
	return m.AllowFreeEvaluation || m.cfg.AllowFreeEvaluation
}

func (m *ActivationModal) continueFreeHandler() func() {
	if m.OnContinueFree != nil {
		return m.OnContinueFree
	}
	return m.cfg.OnContinueFree
}

func (m *ActivationModal) continueInFreeEvaluation() {
	m.Close()
	if cb := m.continueFreeHandler(); cb != nil {
		cb()
	}
}

func (m *ActivationModal) dismiss(allowFree bool) {
	if allowFree {
		m.continueInFreeEvaluation()
		return
	}
	m.Close()
}

func modalBackdropColor(th *theme.Theme, blocking bool) color.NRGBA {
	if blocking {
		return th.Pal.BgCanvas
	}
	if th.Dark {
		return withAlpha(th.Pal.BgCanvas, 0x96)
	}
	return withAlpha(th.Pal.TextPrimary, 0x5A)
}

// Layout draws the centered ActivationModal overlay (or opaque full-window
// login screen when blocking=true).
func (m *ActivationModal) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	open, blocking, manualView, signingIn, pickingFile, feedback, feedbackErr := m.stateSnapshot()
	if !open || th == nil {
		return layout.Dimensions{}
	}

	if signingIn || pickingFile {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(120 * time.Millisecond)})
	}

	allowFree := m.allowFreeEval()
	canDismiss := !blocking || allowFree

	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press && canDismiss {
			m.dismiss(allowFree)
			return layout.Dimensions{}
		}
	}

	if m.backdropClk.Clicked(gtx) && canDismiss {
		m.dismiss(allowFree)
		return layout.Dimensions{}
	}
	if m.closeClk.Clicked(gtx) && canDismiss {
		m.dismiss(allowFree)
		return layout.Dimensions{}
	}
	for m.cardClk.Clicked(gtx) {
	}

	scrim := modalBackdropColor(th, blocking)
	m.bodyList.Axis = layout.Vertical

	dims := layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return m.backdropClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Max
				paint.FillShape(gtx.Ops, scrim, clip.Rect{Max: sz}.Op())
				return layout.Dimensions{Size: sz}
			})
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				maxW := gtx.Dp(unit.Dp(700))
				margin := gtx.Dp(unit.Dp(32))
				if availW := gtx.Constraints.Max.X - margin; availW > 0 && availW < maxW {
					maxW = availW
				}
				cgtx := gtx
				cgtx.Constraints.Min = image.Pt(maxW, 0)
				cgtx.Constraints.Max.X = maxW
				if availH := gtx.Constraints.Max.Y - margin; availH > 0 {
					cgtx.Constraints.Max.Y = availH
				}
				return m.cardClk.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
					return m.layoutCard(gtx, th, blocking, allowFree, manualView, signingIn, pickingFile, feedback, feedbackErr)
				})
			})
		}),
	)

	// Re-check async flags after button clicks in layoutCard so starting OAuth
	// or a file picker on this frame immediately schedules redraws instead of
	// stalling until the next pointer event.
	_, _, _, nowSigningIn, nowPickingFile, _, _ := m.stateSnapshot()
	if (nowSigningIn || nowPickingFile) && !(signingIn || pickingFile) {
		gtx.Execute(op.InvalidateCmd{})
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(120 * time.Millisecond)})
	}
	return dims
}

func (m *ActivationModal) layoutCard(
	gtx layout.Context,
	th *theme.Theme,
	blocking, allowFree, manualView, signingIn, pickingFile bool,
	feedback string,
	feedbackErr bool,
) layout.Dimensions {
	st := currentStatus(m.cfg)
	radius := gtx.Dp(unit.Dp(2))

	macro := op.Record(gtx.Ops)
	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return m.layoutHeader(gtx, th, blocking, allowFree, manualView)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return m.bodyList.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
				return layout.UniformInset(unit.Dp(28)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					if manualView {
						return m.layoutManualView(gtx, th, pickingFile, feedback, feedbackErr)
					}
					return m.layoutSignInView(gtx, th, st, allowFree, signingIn, feedback, feedbackErr)
				})
			})
		}),
	)
	call := macro.Stop()

	rect := image.Rect(0, 0, max(dims.Size.X, gtx.Constraints.Min.X), dims.Size.Y)
	rr := clip.UniformRRect(rect, radius)
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: rect.Max}
}

func (m *ActivationModal) layoutHeader(gtx layout.Context, th *theme.Theme, blocking, allowFree, manualView bool) layout.Dimensions {
	h := gtx.Dp(unit.Dp(52))
	w := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, h)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, max(0, h-1)), Max: image.Pt(w, h)}.Op())

	title := "Sign In & Activation"
	if manualView {
		title = "Manual .nplic Activation"
	}
	if app := strings.TrimSpace(m.cfg.AppName); app != "" {
		title = app + " " + title
	}

	hgtx := gtx
	hgtx.Constraints = layout.Exact(image.Pt(w, h))
	return layout.Inset{Left: unit.Dp(24), Right: unit.Dp(16)}.Layout(hgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body1(th.Mat, title)
				lbl.TextSize = unit.Sp(16)
				lbl.Font.Weight = font.Bold
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextPrimary
				return components.CenteredLabel(gtx, h, layout.W, lbl)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if blocking && !allowFree {
					return layout.Dimensions{}
				}
				return components.Button(gtx, th, &m.closeClk, "Esc  Close", components.ButtonGhost, components.ButtonCompact, false, func() {
					m.dismiss(allowFree)
				})
			}),
		)
	})
}

func (m *ActivationModal) layoutSignInView(
	gtx layout.Context,
	th *theme.Theme,
	st license.Status,
	allowFree bool,
	signingIn bool,
	feedback string,
	feedbackErr bool,
) layout.Dimensions {
	signInLabel := "Sign in / Register"
	if signingIn {
		signInLabel = "Waiting for browser sign-in..."
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return m.layoutStatusSummary(gtx, th, st)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, privacyAssuranceCopy)
			lbl.TextSize = unit.Sp(13)
			lbl.Color = th.Pal.TextSecondary
			return lbl.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(22)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					bgtx := gtx
					bgtx.Constraints.Min.Y = gtx.Dp(unit.Dp(44))
					return components.Button(bgtx, th, &m.signInBtn, signInLabel, components.ButtonPrimary, components.ButtonStandard, false, func() {
						m.startSignIn()
					}, components.ButtonOpts{Disabled: signingIn})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !signingIn {
						return layout.Dimensions{}
					}
					return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						bgtx := gtx
						bgtx.Constraints.Min.Y = gtx.Dp(unit.Dp(44))
						return components.Button(bgtx, th, &m.cancelSignInBtn, "Cancel", components.ButtonSecondary, components.ButtonStandard, false, func() {
							m.cancelActiveSignIn()
						})
					})
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !allowFree {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				bgtx := gtx
				bgtx.Constraints.Min.X = gtx.Constraints.Max.X
				return components.Button(bgtx, th, &m.continueFreeBtn, "Continue in Free Evaluation", components.ButtonSecondary, components.ButtonStandard, false, func() {
					m.continueInFreeEvaluation()
				})
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return m.layoutFeedback(gtx, th, feedback, feedbackErr)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(18)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Divider(gtx, th)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.Button(gtx, th, &m.manualViewBtn, "Login manually", components.ButtonGhost, components.ButtonCompact, false, func() {
						m.setManualView(true)
					})
				}),
			)
		}),
	)
}

func (m *ActivationModal) layoutManualView(
	gtx layout.Context,
	th *theme.Theme,
	pickingFile bool,
	feedback string,
	feedbackErr bool,
) layout.Dimensions {
	fileLabel := "Load Air-Gapped .nplic File"
	if pickingFile {
		fileLabel = "Opening file picker..."
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, "Select a signed .nplic license file or paste its contents below. Zero network requests are made.")
			lbl.TextSize = unit.Sp(12)
			lbl.Color = th.Pal.TextSecondary
			return lbl.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Button(gtx, th, &m.loadFileBtn, fileLabel, components.ButtonPrimary, components.ButtonStandard, false, func() {
				m.startFilePicker()
			}, components.ButtonOpts{Disabled: pickingFile})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layoutEditorBox(gtx, th, &m.filePathEd, "/path/to/license.nplic", 0)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.Button(gtx, th, &m.importPathBtn, "Import Path", components.ButtonSecondary, components.ButtonStandard, false, func() {
						m.handleImportPath()
					})
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutEditorBox(gtx, th, &m.pasteEd, "Paste raw .nplic JSON or Base64 payload", gtx.Dp(unit.Dp(72)))
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Button(gtx, th, &m.importPasteBtn, "Verify & Install Pasted .nplic", components.ButtonSecondary, components.ButtonStandard, false, func() {
				m.handleImportBytes()
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return m.layoutFeedback(gtx, th, feedback, feedbackErr)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Divider(gtx, th)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.Button(gtx, th, &m.backToSignInBtn, "Back to Sign In", components.ButtonGhost, components.ButtonCompact, false, func() {
						m.setManualView(false)
					})
				}),
			)
		}),
	)
}

func (m *ActivationModal) layoutStatusSummary(gtx layout.Context, th *theme.Theme, st license.Status) layout.Dimensions {
	if isActiveStatusForConfig(m.cfg, st) {
		return m.layoutBannerBox(gtx, th, formatTierTitle(st), formatValidityLine(st, gtx.Now), components.ToneNominal)
	}
	headline := "Activate Your Workstation"
	tone := components.ToneCaution
	if st.Code == license.CodeExpired {
		headline = "Trial or Subscription Expired"
		tone = components.ToneCritical
	} else if st.Code != "" && st.Code != license.CodeNoLicense {
		headline = formatTierTitle(st)
		tone = components.ToneCritical
	}
	sub := formatValidityLine(st, gtx.Now)
	return m.layoutBannerBox(gtx, th, headline, sub, tone)
}

func (m *ActivationModal) layoutBannerBox(gtx layout.Context, th *theme.Theme, title, subtitle string, tone components.Tone) layout.Dimensions {
	_, border, accent, _ := components.IndustrialToneStyle(th, tone)
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: unit.Dp(14), Bottom: unit.Dp(14), Left: unit.Dp(16), Right: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, title)
				lbl.TextSize = unit.Sp(16)
				lbl.Font.Weight = font.SemiBold
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextPrimary
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, subtitle)
				lbl.TextSize = unit.Sp(13)
				lbl.Color = th.Pal.TextSecondary
				return lbl.Layout(gtx)
			}),
		)
	})
	call := macro.Stop()

	rect := image.Rect(0, 0, max(dims.Size.X, gtx.Constraints.Max.X), dims.Size.Y)
	rr := clip.UniformRRect(rect, gtx.Dp(unit.Dp(2)))
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	if accent.A > 0 {
		paint.FillShape(gtx.Ops, accent, clip.Rect{Max: image.Pt(2, dims.Size.Y)}.Op())
	}
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: rect.Max}
}

func (m *ActivationModal) layoutFeedback(gtx layout.Context, th *theme.Theme, msg string, isErr bool) layout.Dimensions {
	if strings.TrimSpace(msg) == "" {
		return layout.Dimensions{}
	}
	col := th.Pal.StatusNominal
	if isErr {
		col = th.Pal.StatusCritical
	}
	return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Body2(th.Mat, msg)
		lbl.TextSize = unit.Sp(12)
		lbl.Color = col
		return lbl.Layout(gtx)
	})
}

func (m *ActivationModal) startSignIn() {
	if m.cfg.OnSignIn == nil {
		m.setFeedback("Browser sign-in handler is not configured.", true)
		return
	}

	m.mu.Lock()
	if m.signingIn {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	m.signingIn = true
	m.cancelSignIn = cancel
	m.feedback = "Complete sign-in in your browser to activate."
	m.feedbackErr = false
	m.mu.Unlock()
	m.notifyInvalidate()

	go func() {
		defer cancel()
		defer m.notifyInvalidate()
		res, err := m.cfg.OnSignIn(ctx)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.signingIn = false
		m.cancelSignIn = nil
		if err != nil {
			if errors.Is(err, context.Canceled) {
				m.feedback = "Sign-in canceled."
				m.feedbackErr = false
				return
			}
			m.feedback = err.Error()
			m.feedbackErr = true
			return
		}
		if res != nil && isActiveStatusForConfig(m.cfg, res.Status) {
			m.feedback = fmt.Sprintf("Activated %s.", formatTierTitle(res.Status))
			m.feedbackErr = false
			m.open = false
			return
		}
		m.feedback = "Sign-in completed."
		m.feedbackErr = false
		m.open = false
	}()
}

func (m *ActivationModal) cancelActiveSignIn() {
	m.mu.Lock()
	cancel := m.cancelSignIn
	m.cancelSignIn = nil
	m.signingIn = false
	m.feedback = "Sign-in canceled."
	m.feedbackErr = false
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (m *ActivationModal) startFilePicker() {
	if m.cfg.OnImportFile == nil {
		m.setFeedback("Air-gapped file import handler is not configured.", true)
		return
	}

	m.mu.Lock()
	if m.pickingFile {
		m.mu.Unlock()
		return
	}
	m.pickingFile = true
	m.feedback = ""
	m.feedbackErr = false
	m.mu.Unlock()
	m.notifyInvalidate()

	go func() {
		defer m.notifyInvalidate()
		path, err := pickNplicFile()
		if err != nil {
			m.mu.Lock()
			m.pickingFile = false
			if errors.Is(err, filedialog.ErrCanceled) {
				m.mu.Unlock()
				return
			}
			if errors.Is(err, filedialog.ErrUnavailable) {
				m.manualView = true
				m.feedback = "No system file picker available. Enter a .nplic path or paste JSON below."
				m.feedbackErr = true
				m.mu.Unlock()
				return
			}
			m.feedback = err.Error()
			m.feedbackErr = true
			m.mu.Unlock()
			return
		}

		st, dest, importErr := m.cfg.OnImportFile(path)
		m.mu.Lock()
		m.pickingFile = false
		if importErr != nil {
			m.feedback = importErr.Error()
			m.feedbackErr = true
			m.mu.Unlock()
			return
		}
		m.feedback = fmt.Sprintf("Verified %s and saved to %s.", formatTierTitle(st), dest)
		m.feedbackErr = false
		if isActiveStatusForConfig(m.cfg, st) {
			m.open = false
			m.manualView = false
		}
		m.mu.Unlock()
	}()
}

func (m *ActivationModal) handleImportPath() {
	path := strings.TrimSpace(m.filePathEd.Text())
	if path == "" {
		m.setFeedback("Enter a .nplic file path before importing.", true)
		return
	}
	if m.cfg.OnImportFile == nil {
		m.setFeedback("Air-gapped file import handler is not configured.", true)
		return
	}
	st, dest, err := m.cfg.OnImportFile(path)
	if err != nil {
		m.setFeedback(err.Error(), true)
		return
	}
	m.mu.Lock()
	m.feedback = fmt.Sprintf("Verified %s and saved to %s.", formatTierTitle(st), dest)
	m.feedbackErr = false
	if isActiveStatusForConfig(m.cfg, st) {
		m.open = false
		m.manualView = false
	}
	m.mu.Unlock()
}

func (m *ActivationModal) handleImportBytes() {
	raw := strings.TrimSpace(m.pasteEd.Text())
	if raw == "" {
		m.setFeedback("Paste a .nplic JSON or Base64 payload before installing.", true)
		return
	}
	if m.cfg.OnImportBytes == nil {
		m.setFeedback("License installer is not configured.", true)
		return
	}
	st, dest, err := m.cfg.OnImportBytes([]byte(raw))
	if err != nil {
		m.setFeedback(err.Error(), true)
		return
	}
	m.mu.Lock()
	m.feedback = fmt.Sprintf("Verified %s and installed to %s.", formatTierTitle(st), dest)
	m.feedbackErr = false
	if isActiveStatusForConfig(m.cfg, st) {
		m.open = false
		m.manualView = false
	}
	m.mu.Unlock()
}
