package components

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// LicenseModalConfig wires a host desktop application's offline .nplic
// installer, disk verifier, and explicit Pro Token Refresh handler into the
// shared Industrial CAD LicenseModal.
type LicenseModalConfig struct {
	AppName         string
	DefaultAPIURL   string
	FeaturesSummary func(license.Status) string
	Status          func() license.Status
	FlagPath        func() string
	OnReloadDisk    func() license.Status
	OnImportBytes   func([]byte) (license.Status, string, error)
	OnImportFile    func(string) (license.Status, string, error)
	OnManualRefresh func(context.Context, string, string) (*license.RefreshResult, error)
}

// LicenseModal renders a compact 620x520 unified offline + online license
// activation and verification overlay shared across Nullpunkt desktop apps.
type LicenseModal struct {
	cfg  LicenseModalConfig
	open bool

	backdropClk widget.Clickable
	cardClk     widget.Clickable
	closeClk    widget.Clickable
	tabClicks   [2]widget.Clickable
	activeTab   int // 0 = Offline .nplic, 1 = Pro Token Refresh

	filePathEd  widget.Editor
	importBtn   widget.Clickable
	pasteEd     widget.Editor
	installBtn  widget.Clickable
	reloadBtn   widget.Clickable
	tokenEd     widget.Editor
	apiURLEd    widget.Editor
	refreshBtn  widget.Clickable
	reloadBtn2  widget.Clickable

	mu         sync.Mutex
	refreshing bool
	feedback   string
	feedbackEr bool
}

// NewLicenseModal constructs a LicenseModal configured with cfg.
func NewLicenseModal(cfg LicenseModalConfig) *LicenseModal {
	m := &LicenseModal{cfg: cfg}
	m.filePathEd.SingleLine = true
	m.tokenEd.SingleLine = true
	m.apiURLEd.SingleLine = true
	if strings.TrimSpace(cfg.DefaultAPIURL) != "" {
		m.apiURLEd.SetText(strings.TrimSpace(cfg.DefaultAPIURL))
	}
	return m
}

// Open displays the license modal.
func (m *LicenseModal) Open() {
	m.open = true
	m.filePathEd.SingleLine = true
	m.tokenEd.SingleLine = true
	m.apiURLEd.SingleLine = true
	if strings.TrimSpace(m.apiURLEd.Text()) == "" && strings.TrimSpace(m.cfg.DefaultAPIURL) != "" {
		m.apiURLEd.SetText(strings.TrimSpace(m.cfg.DefaultAPIURL))
	}
}

// Close hides the license modal.
func (m *LicenseModal) Close() {
	m.open = false
}

// Toggle switches the modal between open and closed states.
func (m *LicenseModal) Toggle() {
	if m.open {
		m.Close()
	} else {
		m.Open()
	}
}

// IsOpen reports whether the modal is currently open.
func (m *LicenseModal) IsOpen() bool {
	return m.open
}

func (m *LicenseModal) setFeedback(msg string, isErr bool) {
	m.mu.Lock()
	m.feedback = msg
	m.feedbackEr = isErr
	m.mu.Unlock()
}

func (m *LicenseModal) feedbackState() (msg string, isErr bool, busy bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.feedback, m.feedbackEr, m.refreshing
}

// Layout draws the centered 620x520 LicenseModal overlay when open.
func (m *LicenseModal) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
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
				maxH := gtx.Dp(unit.Dp(520))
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

func (m *LicenseModal) layoutCard(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	sz := gtx.Constraints.Max
	rr := clip.UniformRRect(image.Rect(0, 0, sz.X, sz.Y), gtx.Dp(unit.Dp(2)))
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())

	var st license.Status
	if m.cfg.Status != nil {
		st = m.cfg.Status()
	} else {
		st = license.Status{Code: license.CodeNoLicense}
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return m.layoutHeader(gtx, th)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.layoutStatusBanner(gtx, th, st)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						clicks := []*widget.Clickable{&m.tabClicks[0], &m.tabClicks[1]}
						labels := []string{"Offline .nplic", "Pro Token Refresh"}
						active := []bool{m.activeTab == 0, m.activeTab == 1}
						return SegmentedStrip(gtx, th, clicks, labels, active, gtx.Dp(unit.Dp(26)), func(idx int) {
							m.activeTab = idx
						})
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						if m.activeTab == 1 {
							return m.layoutTokenTab(gtx, th)
						}
						return m.layoutOfflineTab(gtx, th)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.layoutFeedback(gtx, th)
					}),
				)
			})
		}),
	)
}

func (m *LicenseModal) layoutHeader(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	h := gtx.Dp(unit.Dp(34))
	w := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, h)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, max(0, h-1)), Max: image.Pt(w, h)}.Op())

	title := "License Activation"
	if app := strings.TrimSpace(m.cfg.AppName); app != "" {
		title = app + " License"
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
						paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect{Max: image.Pt(innerDims.Size.X, max(0, innerDims.Size.Y-1))}.Op())
					}
					innerCall.Add(gtx.Ops)
					return innerDims
				})
			}),
		)
	})
}

func (m *LicenseModal) layoutStatusBanner(gtx layout.Context, th *theme.Theme, st license.Status) layout.Dimensions {
	badgeLbl, sev := license.FormatEditionBadge(st)
	headline, hint := licenseStatusCopy(st)

	bg := th.Pal.BgHeader
	border := th.Pal.BorderSubtle
	accentBar := color.NRGBA{}
	titleCol := th.Pal.TextPrimary
	badgeTone := ToneNeutral

	switch sev {
	case "warn":
		border = th.Pal.StatusCaution
		accentBar = th.Pal.StatusCaution
		titleCol = th.Pal.StatusCaution
		badgeTone = ToneCaution
	case "critical":
		border = th.Pal.StatusCritical
		accentBar = th.Pal.StatusCritical
		titleCol = th.Pal.StatusCritical
		badgeTone = ToneCritical
	}

	details := licenseDetailLine(st, m.cfg.FlagPath)
	features := ""
	if m.cfg.FeaturesSummary != nil {
		features = strings.TrimSpace(m.cfg.FeaturesSummary(st))
	}

	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th.Mat, headline)
						l.TextSize = unit.Sp(13)
						l.Font.Weight = font.Bold
						l.MaxLines = 1
						l.Color = titleCol
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return Badge(gtx, th, badgeLbl, badgeTone)
					}),
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if hint == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(th.Mat, hint)
					l.TextSize = unit.Sp(12)
					l.Color = th.Pal.TextSecondary
					return l.Layout(gtx)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if details == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(th.Mat, details)
					l.TextSize = unit.Sp(12)
					l.Font.Typeface = font.Typeface("monospace")
					l.MaxLines = 1
					l.Color = th.Pal.TextMuted
					return l.Layout(gtx)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if features == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(th.Mat, features)
					l.TextSize = unit.Sp(12)
					l.Color = th.Pal.TextSecondary
					return l.Layout(gtx)
				})
			}),
		)
	})
	call := macro.Stop()

	w := max(dims.Size.X, gtx.Constraints.Max.X)
	rect := image.Rect(0, 0, w, dims.Size.Y)
	rr := clip.UniformRRect(rect, gtx.Dp(unit.Dp(2)))
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	if accentBar.A > 0 {
		paint.FillShape(gtx.Ops, accentBar, clip.Rect{Max: image.Pt(2, dims.Size.Y)}.Op())
	}
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: rect.Max}
}

func (m *LicenseModal) layoutOfflineTab(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layoutEditorBox(gtx, th, &m.filePathEd, "Path to .nplic file (e.g. ~/Downloads/license.nplic)", 0)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return ActionButton(gtx, th, &m.importBtn, "Import File", false, color.NRGBA{}, func() {
						m.handleImportFile()
					})
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Body2(th.Mat, "Or paste raw .nplic JSON or Base64 text below:")
			l.TextSize = unit.Sp(12)
			l.Color = th.Pal.TextSecondary
			return l.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layoutEditorBox(gtx, th, &m.pasteEd, `{"kid":"pro-online-2026-v1","payload_b64":"...","sig_b64":"..."}`, gtx.Dp(unit.Dp(110)))
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return ActionButton(gtx, th, &m.installBtn, "Verify & Install .nplic", true, color.NRGBA{}, func() {
						m.handleImportBytes()
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return ActionButton(gtx, th, &m.reloadBtn, "Re-Verify Disk", false, color.NRGBA{}, func() {
						m.handleReloadDisk()
					})
				}),
			)
		}),
	)
}

func (m *LicenseModal) layoutTokenTab(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	_, _, busy := m.feedbackState()
	refreshLabel := "Refresh License"
	if busy {
		refreshLabel = "Refreshing..."
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Body2(th.Mat, "Runs one explicit HTTPS refresh request to fetch a signed .nplic file. Zero background network traffic.")
			l.TextSize = unit.Sp(12)
			l.Color = th.Pal.TextSecondary
			return l.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Body2(th.Mat, "Pro Refresh Token")
			l.TextSize = unit.Sp(12)
			l.Font.Weight = font.SemiBold
			l.Color = th.Pal.TextPrimary
			return l.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutEditorBox(gtx, th, &m.tokenEd, "NP-PRO-...", 0)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Body2(th.Mat, "License API URL")
			l.TextSize = unit.Sp(12)
			l.Font.Weight = font.SemiBold
			l.Color = th.Pal.TextPrimary
			return l.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutEditorBox(gtx, th, &m.apiURLEd, "https://api.nullpunkt.dev", 0)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return ActionButton(gtx, th, &m.refreshBtn, refreshLabel, true, color.NRGBA{}, func() {
						m.handleManualRefresh()
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return ActionButton(gtx, th, &m.reloadBtn2, "Re-Verify Disk", false, color.NRGBA{}, func() {
						m.handleReloadDisk()
					})
				}),
			)
		}),
	)
}

func (m *LicenseModal) layoutFeedback(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	msg, isErr, _ := m.feedbackState()
	if strings.TrimSpace(msg) == "" {
		return layout.Dimensions{}
	}
	col := th.Pal.TextSecondary
	if isErr {
		col = th.Pal.StatusCritical
	}
	return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		l := material.Body2(th.Mat, msg)
		l.TextSize = unit.Sp(12)
		l.Color = col
		return l.Layout(gtx)
	})
}

func (m *LicenseModal) handleImportFile() {
	path := strings.TrimSpace(m.filePathEd.Text())
	if path == "" {
		m.setFeedback("Enter a .nplic file path before importing.", true)
		return
	}
	if m.cfg.OnImportFile == nil {
		m.setFeedback("File import handler is not configured.", true)
		return
	}
	st, dest, err := m.cfg.OnImportFile(path)
	if err != nil {
		m.setFeedback(err.Error(), true)
		return
	}
	lbl, _ := license.FormatEditionBadge(st)
	m.setFeedback(fmt.Sprintf("Verified %s license and saved to %s.", lbl, dest), false)
}

func (m *LicenseModal) handleImportBytes() {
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
	lbl, _ := license.FormatEditionBadge(st)
	m.setFeedback(fmt.Sprintf("Verified %s license and installed to %s.", lbl, dest), false)
}

func (m *LicenseModal) handleReloadDisk() {
	if m.cfg.OnReloadDisk == nil {
		m.setFeedback("Disk re-verification handler is not configured.", true)
		return
	}
	st := m.cfg.OnReloadDisk()
	lbl, sev := license.FormatEditionBadge(st)
	if sev == "critical" || sev == "warn" {
		m.setFeedback(fmt.Sprintf("Disk check: %s (%s)", lbl, st.Message), true)
		return
	}
	m.setFeedback(fmt.Sprintf("Disk check complete: %s.", lbl), false)
}

func (m *LicenseModal) handleManualRefresh() {
	if m.cfg.OnManualRefresh == nil {
		m.setFeedback("Manual token refresh handler is not configured.", true)
		return
	}
	token := strings.TrimSpace(m.tokenEd.Text())
	if token == "" {
		m.setFeedback("Enter your NP-PRO refresh token.", true)
		return
	}
	apiURL := strings.TrimSpace(m.apiURLEd.Text())
	if apiURL == "" {
		apiURL = strings.TrimSpace(m.cfg.DefaultAPIURL)
	}

	m.mu.Lock()
	if m.refreshing {
		m.mu.Unlock()
		return
	}
	m.refreshing = true
	m.feedback = "Refreshing signed .nplic license..."
	m.feedbackEr = false
	m.mu.Unlock()

	go func(tok, url string) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := m.cfg.OnManualRefresh(ctx, url, tok)
		m.mu.Lock()
		m.refreshing = false
		if err != nil {
			m.feedback = err.Error()
			m.feedbackEr = true
		} else if res != nil {
			lbl, _ := license.FormatEditionBadge(res.Status)
			m.feedback = fmt.Sprintf("Refreshed %s license to %s.", lbl, res.DestPath)
			m.feedbackEr = false
		} else {
			m.feedback = "License refresh completed."
			m.feedbackEr = false
		}
		m.mu.Unlock()
	}(token, apiURL)
}

func layoutEditorBox(gtx layout.Context, th *theme.Theme, ed *widget.Editor, hint string, minH int) layout.Dimensions {
	e := material.Editor(th.Mat, ed, hint)
	e.Color = th.Pal.TextPrimary
	e.HintColor = th.Pal.TextMuted
	e.TextSize = unit.Sp(12)
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			if minH > 0 && sz.Y < minH {
				sz.Y = minH
			}
			r := clip.UniformRRect(image.Rectangle{Max: sz}, gtx.Dp(unit.Dp(2)))
			paint.FillShape(gtx.Ops, th.Pal.BgCanvas, r.Op(gtx.Ops))
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: r.Path(gtx.Ops), Width: 1}.Op())
			return layout.Dimensions{Size: sz}
		},
		func(gtx layout.Context) layout.Dimensions {
			if minH > 0 {
				gtx.Constraints.Min.Y = minH
			}
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, e.Layout)
		},
	)
}

func licenseStatusCopy(st license.Status) (headline, hint string) {
	switch st.Code {
	case license.CodeOK:
		if st.Payload != nil {
			switch st.Payload.Tier {
			case license.TierPro:
				if st.PerpetualFallback {
					return "PRO · PERPETUAL FALLBACK", "Subscription expired. Unlocked perpetually for this build date."
				}
				return "PRO", "All commercial workstation features are unlocked."
			case license.TierEvalEnt:
				return "ENTERPRISE 30-DAY TRIAL", "Full 30-day air-gapped enterprise trial unlocked (internal evaluation only, no commercial fabrication)."
			case license.TierEnterprise:
				return "ENTERPRISE", "Full commercial and collaboration server capabilities are unlocked."
			}
		}
		return "LICENSE ACTIVE", "Verified offline Ed25519 license is active."
	case license.CodeNoLicense, "":
		return "PUBLIC FREE EVALUATION", "Core CAD and physics solvers are unlocked. Import a .nplic file or refresh a Pro token to unlock commercial tools."
	case license.CodeExpired:
		return "LICENSE EXPIRED", "Renew your subscription or refresh your Pro token, then install the updated .nplic file."
	case license.CodeBuildNewerThanPerpetual:
		return "PERPETUAL BUILD CUTOFF EXCEEDED", "This binary build is newer than your perpetual fallback date. Use an earlier build or renew your license."
	case license.CodeClockBeforeBuild:
		return "SYSTEM CLOCK BEFORE BUILD DATE", "Check your system clock and timezone, then click Re-Verify Disk."
	case license.CodeRevoked:
		return "LICENSE REVOKED", "This license ID has been revoked. Import a replacement .nplic file to reactivate."
	case license.CodeBadSignature:
		return "INVALID LICENSE SIGNATURE", "Ed25519 signature verification failed. Re-download your .nplic file and import it again."
	case license.CodeKeyScopeViolation:
		return "KEY SCOPE VIOLATION", "The signing key is not authorized for this license tier or duration. Import an authentic .nplic file."
	default:
		return "CORRUPT LICENSE FILE", "Could not parse the .nplic file. Re-download or paste a valid .nplic payload."
	}
}

func licenseDetailLine(st license.Status, flagPathFn func() string) string {
	var parts []string
	if st.Payload != nil {
		if st.Payload.LicenseID != "" {
			parts = append(parts, "ID: "+st.Payload.LicenseID)
		}
		if st.Payload.Seats > 0 {
			parts = append(parts, fmt.Sprintf("Seats: %d", st.Payload.Seats))
		}
		if st.Payload.ValidUntil != "" {
			parts = append(parts, "Valid Until: "+st.Payload.ValidUntil)
		}
	}
	src := strings.TrimSpace(st.Source)
	if src == "" && flagPathFn != nil {
		src = strings.TrimSpace(flagPathFn())
	}
	if src != "" {
		parts = append(parts, "Path: "+src)
	}
	return strings.Join(parts, " · ")
}
