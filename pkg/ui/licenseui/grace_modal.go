package licenseui

import (
	"fmt"
	"image"
	"strings"
	"sync"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// PaymentGraceModal renders the dismissible startup popup shown when a paid
// subscription is inside its 3-day payment overstretch grace period.
type PaymentGraceModal struct {
	cfg Config

	mu          sync.Mutex
	open        bool
	feedback    string
	feedbackErr bool

	backdropClk widget.Clickable
	cardClk     widget.Clickable
	closeClk    widget.Clickable
	updateBtn   widget.Clickable
	continueBtn widget.Clickable
}

// NewPaymentGraceModal constructs a PaymentGraceModal bound to cfg.
func NewPaymentGraceModal(cfg Config) *PaymentGraceModal {
	return &PaymentGraceModal{cfg: cfg}
}

// Open displays the payment grace popup.
func (m *PaymentGraceModal) Open() {
	m.mu.Lock()
	m.open = true
	m.feedback = ""
	m.feedbackErr = false
	m.mu.Unlock()
}

// Close hides the payment grace popup.
func (m *PaymentGraceModal) Close() {
	m.mu.Lock()
	m.open = false
	m.mu.Unlock()
}

// IsOpen reports whether the payment grace popup is currently visible.
func (m *PaymentGraceModal) IsOpen() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.open
}

func (m *PaymentGraceModal) stateSnapshot() (open bool, feedback string, feedbackErr bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.open, m.feedback, m.feedbackErr
}

func (m *PaymentGraceModal) setFeedback(msg string, isErr bool) {
	m.mu.Lock()
	m.feedback = msg
	m.feedbackErr = isErr
	m.mu.Unlock()
}

func formatGraceDayCount(days int) (title, body string) {
	if days < 1 {
		days = 1
	}
	unitWord := "Days"
	lowerWord := "days"
	if days == 1 {
		unitWord = "Day"
		lowerWord = "day"
	}
	title = fmt.Sprintf("Payment Overdue: %d %s Remaining", days, unitWord)
	body = fmt.Sprintf(
		"Your latest subscription payment could not be processed. Your workstation remains fully unlocked for %d more %s while you update your payment details.",
		days,
		lowerWord,
	)
	return title, body
}

// Layout draws the centered dismissible PaymentGraceModal overlay when open.
func (m *PaymentGraceModal) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	open, feedback, feedbackErr := m.stateSnapshot()
	if !open || th == nil {
		return layout.Dimensions{}
	}

	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			m.Close()
			return layout.Dimensions{}
		}
	}

	if m.backdropClk.Clicked(gtx) || m.closeClk.Clicked(gtx) {
		m.Close()
		return layout.Dimensions{}
	}
	for m.cardClk.Clicked(gtx) {
	}

	scrim := modalBackdropColor(th, false)
	st := currentStatus(m.cfg)
	title, body := formatGraceDayCount(st.GraceRemainingDays(gtx.Now))

	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return m.backdropClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Max
				paint.FillShape(gtx.Ops, scrim, clip.Rect{Max: sz}.Op())
				return layout.Dimensions{Size: sz}
			})
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				maxW := gtx.Dp(unit.Dp(580))
				margin := gtx.Dp(unit.Dp(24))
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
					return m.layoutCard(gtx, th, title, body, feedback, feedbackErr)
				})
			})
		}),
	)
}

func (m *PaymentGraceModal) layoutCard(
	gtx layout.Context,
	th *theme.Theme,
	title, body, feedback string,
	feedbackErr bool,
) layout.Dimensions {
	radius := gtx.Dp(unit.Dp(2))

	macro := op.Record(gtx.Ops)
	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return m.layoutHeader(gtx, th, title)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(16)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, body)
						lbl.TextSize = unit.Sp(12)
						lbl.Color = th.Pal.TextPrimary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return components.Button(gtx, th, &m.updateBtn, "Update Payment Method", components.ButtonPrimary, components.ButtonStandard, false, func() {
									m.handleUpdatePayment()
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.Button(gtx, th, &m.continueBtn, "Continue Working", components.ButtonSecondary, components.ButtonStandard, false, func() {
									m.Close()
								})
							}),
						)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if strings.TrimSpace(feedback) == "" {
							return layout.Dimensions{}
						}
						col := th.Pal.StatusNominal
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
		}),
	)
	call := macro.Stop()

	rect := image.Rect(0, 0, max(dims.Size.X, gtx.Constraints.Min.X), dims.Size.Y)
	rr := clip.UniformRRect(rect, radius)
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, th.Pal.StatusCaution, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: rect.Max}
}

func (m *PaymentGraceModal) layoutHeader(gtx layout.Context, th *theme.Theme, title string) layout.Dimensions {
	h := gtx.Dp(unit.Dp(36))
	w := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, h)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.StatusCaution, clip.Rect{Max: image.Pt(3, h)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, max(0, h-1)), Max: image.Pt(w, h)}.Op())

	hgtx := gtx
	hgtx.Constraints = layout.Exact(image.Pt(w, h))
	return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(10)}.Layout(hgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body1(th.Mat, title)
				lbl.TextSize = unit.Sp(13)
				lbl.Font.Weight = font.Bold
				lbl.MaxLines = 1
				lbl.Color = th.Pal.StatusCaution
				return components.CenteredLabel(gtx, h, layout.W, lbl)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.Button(gtx, th, &m.closeClk, "Esc  Close", components.ButtonGhost, components.ButtonCompact, false, func() {
					m.Close()
				})
			}),
		)
	})
}

func (m *PaymentGraceModal) handleUpdatePayment() {
	target := strings.TrimSpace(m.cfg.UpdatePaymentURL)
	if target == "" {
		target = strings.TrimSpace(m.cfg.PortalAccountURL)
	}
	if target == "" {
		m.setFeedback("Payment portal URL is not configured.", true)
		return
	}
	openFn := m.cfg.OnOpenURL
	if openFn == nil {
		openFn = openBrowserURL
	}
	if err := openFn(target); err != nil {
		m.setFeedback(err.Error(), true)
		return
	}
	m.setFeedback("Opened payment portal in browser.", false)
}
