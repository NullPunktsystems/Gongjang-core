package components

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"net/http"
	"runtime"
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

	"github.com/NullPunktsystems/Gongjang-core/pkg/bugreport"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// BugReportModalConfig wires a host Nullpunkt desktop app into the shared
// Industrial CAD BugReportModal.
type BugReportModalConfig struct {
	AppName            string
	Product            string // aperture | trace | core | server | web
	AppVersion         string
	DefaultAPIURL      string
	HTTPClient         *http.Client
	LicenseTier        func() string
	CollectDiagnostics func() string
	OnSubmitted        func(res *bugreport.Response)
}

// BugReportModal renders a centered 620x540 privacy-preserving bug report
// overlay with client-side secret scrubbing and explicit submission.
type BugReportModal struct {
	cfg  BugReportModalConfig
	open bool

	backdropClk widget.Clickable
	cardClk     widget.Clickable
	closeClk    widget.Clickable

	sevClicks [4]widget.Clickable
	sevIdx    int // 0=bug, 1=crash, 2=ui, 3=feature

	titleEd    widget.Editor
	descEd     widget.Editor
	stepsEd    widget.Editor
	diagCheck  widget.Bool // Default false for zero-surprise privacy
	submitBtn  widget.Clickable
	cancelBtn  widget.Clickable

	mu         sync.Mutex
	submitting bool
	feedback   string
	feedbackEr bool
}

var bugReportSeverities = [4]struct {
	id    string
	label string
}{
	{"bug", "Bug"},
	{"crash", "Crash"},
	{"ui", "UI"},
	{"feature", "Feature"},
}

// NewBugReportModal constructs a BugReportModal configured with cfg.
func NewBugReportModal(cfg BugReportModalConfig) *BugReportModal {
	m := &BugReportModal{cfg: cfg}
	m.titleEd.SingleLine = true
	return m
}

// Open displays the bug report modal.
func (m *BugReportModal) Open() {
	m.open = true
	m.titleEd.SingleLine = true
}

// Close hides the bug report modal.
func (m *BugReportModal) Close() {
	m.open = false
}

// Toggle switches the modal between open and closed states.
func (m *BugReportModal) Toggle() {
	if m.open {
		m.Close()
	} else {
		m.Open()
	}
}

// IsOpen reports whether the modal is currently open.
func (m *BugReportModal) IsOpen() bool {
	return m.open
}

func (m *BugReportModal) setFeedback(msg string, isErr bool) {
	m.mu.Lock()
	m.feedback = msg
	m.feedbackEr = isErr
	m.mu.Unlock()
}

func (m *BugReportModal) feedbackState() (msg string, isErr bool, busy bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.feedback, m.feedbackEr, m.submitting
}

// Layout draws the centered 620x540 BugReportModal overlay when open.
func (m *BugReportModal) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if !m.open || th == nil {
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
	// Absorb clicks inside the dialog card so they never bubble to backdropClk.
	for m.cardClk.Clicked(gtx) {
	}

	scrim := color.NRGBA{R: 0x0A, G: 0x0B, B: 0x0D, A: 0x96}
	if !th.Dark {
		scrim = color.NRGBA{R: 0x11, G: 0x13, B: 0x15, A: 0x5A}
	}

	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return m.backdropClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Max
				paint.FillShape(gtx.Ops, scrim, clip.Rect{Max: sz}.Op())
				return layout.Dimensions{Size: sz}
			})
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				maxW := gtx.Dp(unit.Dp(620))
				maxH := gtx.Dp(unit.Dp(540))
				margin := gtx.Dp(unit.Dp(24))
				if availW := gtx.Constraints.Max.X - margin; availW > 0 && availW < maxW {
					maxW = availW
				}
				if availH := gtx.Constraints.Max.Y - margin; availH > 0 && availH < maxH {
					maxH = availH
				}
				cgtx := gtx
				cgtx.Constraints = layout.Exact(image.Pt(maxW, maxH))
				return m.cardClk.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
					return m.layoutCard(gtx, th)
				})
			})
		}),
	)
}

func (m *BugReportModal) layoutCard(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	sz := gtx.Constraints.Max
	rr := clip.UniformRRect(image.Rect(0, 0, sz.X, sz.Y), gtx.Dp(unit.Dp(2)))
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())

	_, _, busy := m.feedbackState()
	submitLabel := "Submit Bug Report"
	if busy {
		submitLabel = "Submitting..."
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return m.layoutHeader(gtx, th)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th.Mat, "No account or email required. Tokens, license signatures, and home usernames are scrubbed automatically.")
						l.TextSize = unit.Sp(12)
						l.Color = th.Pal.TextSecondary
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						clicks := []*widget.Clickable{&m.sevClicks[0], &m.sevClicks[1], &m.sevClicks[2], &m.sevClicks[3]}
						labels := []string{
							bugReportSeverities[0].label,
							bugReportSeverities[1].label,
							bugReportSeverities[2].label,
							bugReportSeverities[3].label,
						}
						active := []bool{m.sevIdx == 0, m.sevIdx == 1, m.sevIdx == 2, m.sevIdx == 3}
						return SegmentedStrip(gtx, th, clicks, labels, active, gtx.Dp(unit.Dp(26)), func(idx int) {
							m.sevIdx = idx
						})
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.layoutFieldLabel(gtx, th, "Title")
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layoutEditorBox(gtx, th, &m.titleEd, "Short summary (5 to 160 characters)", 0)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.layoutFieldLabel(gtx, th, "Description")
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layoutEditorBox(gtx, th, &m.descEd, "What happened and what you expected (10 to 8000 characters)", gtx.Dp(unit.Dp(84)))
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.layoutFieldLabel(gtx, th, "Steps to Reproduce (Optional)")
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layoutEditorBox(gtx, th, &m.stepsEd, "1. Open project  2. Click action  3. Observe result", gtx.Dp(unit.Dp(62)))
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						cb := material.CheckBox(th.Mat, &m.diagCheck, "Include sanitized system info & recent logs")
						cb.Size = unit.Dp(16)
						cb.TextSize = unit.Sp(12)
						cb.Color = th.Pal.TextPrimary
						cb.IconColor = th.Pal.TextPrimary
						return cb.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return ActionButton(gtx, th, &m.submitBtn, submitLabel, true, color.NRGBA{}, func() {
									m.handleSubmit()
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return ActionButton(gtx, th, &m.cancelBtn, "Close", false, color.NRGBA{}, func() {
									m.Close()
								})
							}),
						)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.layoutFeedback(gtx, th)
					}),
				)
			})
		}),
	)
}

func (m *BugReportModal) layoutHeader(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	h := gtx.Dp(unit.Dp(34))
	w := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, h)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, max(0, h-1)), Max: image.Pt(w, h)}.Op())

	title := "Report a Bug"
	if app := strings.TrimSpace(m.cfg.AppName); app != "" {
		title = "Report a Bug: " + app
	}

	hgtx := gtx
	hgtx.Constraints = layout.Exact(image.Pt(w, h))
	return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(8)}.Layout(hgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body1(th.Mat, title)
				lbl.TextSize = unit.Sp(13)
				lbl.Font.Weight = font.Bold
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextPrimary
				return CenteredLabel(gtx, h, layout.W, lbl)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.closeClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					innerMacro := op.Record(gtx.Ops)
					innerDims := layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, "Esc  Close")
						lbl.TextSize = unit.Sp(12)
						lbl.MaxLines = 1
						if m.closeClk.Hovered() {
							lbl.Color = th.Pal.TextPrimary
						} else {
							lbl.Color = th.Pal.TextSecondary
						}
						return CenteredLabel(gtx, h, layout.Center, lbl)
					})
					innerCall := innerMacro.Stop()
					if m.closeClk.Hovered() {
						paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect{Max: innerDims.Size}.Op())
					}
					innerCall.Add(gtx.Ops)
					return innerDims
				})
			}),
		)
	})
}

func (m *BugReportModal) layoutFieldLabel(gtx layout.Context, th *theme.Theme, text string) layout.Dimensions {
	l := material.Body2(th.Mat, text)
	l.TextSize = unit.Sp(12)
	l.Font.Weight = font.SemiBold
	l.Color = th.Pal.TextPrimary
	return l.Layout(gtx)
}

func (m *BugReportModal) layoutFeedback(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	msg, isErr, _ := m.feedbackState()
	if strings.TrimSpace(msg) == "" {
		return layout.Dimensions{}
	}
	col := th.Pal.TextPrimary
	border := th.Pal.BorderSubtle
	if isErr {
		col = th.Pal.StatusCritical
		border = th.Pal.StatusCritical
	}
	return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		macro := op.Record(gtx.Ops)
		dims := layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := material.Body2(th.Mat, msg)
			l.TextSize = unit.Sp(12)
			l.Color = col
			return l.Layout(gtx)
		})
		call := macro.Stop()
		w := max(dims.Size.X, gtx.Constraints.Max.X)
		rr := clip.UniformRRect(image.Rect(0, 0, w, dims.Size.Y), gtx.Dp(unit.Dp(2)))
		paint.FillShape(gtx.Ops, th.Pal.BgHeader, rr.Op(gtx.Ops))
		paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: image.Pt(w, dims.Size.Y)}
	})
}

func (m *BugReportModal) handleSubmit() {
	sev := bugReportSeverities[0].id
	if m.sevIdx >= 0 && m.sevIdx < len(bugReportSeverities) {
		sev = bugReportSeverities[m.sevIdx].id
	}
	prod := strings.TrimSpace(m.cfg.Product)
	if prod == "" {
		prod = "core"
	}

	req := bugreport.Request{
		Product:     prod,
		Severity:    sev,
		Source:      "app",
		Title:       m.titleEd.Text(),
		Description: m.descEd.Text(),
		Steps:       m.stepsEd.Text(),
		AppVersion:  m.cfg.AppVersion,
	}
	if m.diagCheck.Value {
		req.OSArch = runtime.GOOS + "/" + runtime.GOARCH
		if m.cfg.LicenseTier != nil {
			req.LicenseTier = m.cfg.LicenseTier()
		}
		if m.cfg.CollectDiagnostics != nil {
			req.Diagnostics = m.cfg.CollectDiagnostics()
		}
	}

	clean := bugreport.SanitizeRequest(req)
	if err := bugreport.Validate(clean); err != nil {
		m.setFeedback(err.Error(), true)
		return
	}

	m.mu.Lock()
	if m.submitting {
		m.mu.Unlock()
		return
	}
	m.submitting = true
	m.feedback = "Submitting sanitized bug report..."
	m.feedbackEr = false
	m.mu.Unlock()

	apiURL := strings.TrimSpace(m.cfg.DefaultAPIURL)
	client := m.cfg.HTTPClient
	onSubmitted := m.cfg.OnSubmitted

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := bugreport.Submit(ctx, client, apiURL, clean)
		m.mu.Lock()
		m.submitting = false
		if err != nil {
			m.feedback = err.Error()
			m.feedbackEr = true
		} else if res != nil {
			if res.IssueNumber > 0 && res.Repo != "" {
				m.feedback = fmt.Sprintf("Submitted %s · GitHub Issue %s#%d", res.ReportID, res.Repo, res.IssueNumber)
			} else {
				m.feedback = fmt.Sprintf("Submitted %s (%s)", res.ReportID, res.Status)
			}
			m.feedbackEr = false
		}
		m.mu.Unlock()
		if err == nil && res != nil && onSubmitted != nil {
			onSubmitted(res)
		}
	}()
}
