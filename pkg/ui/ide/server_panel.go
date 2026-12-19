package ide

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/server"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"github.com/NullPunktsystems/Gongjang-core/pkg/vault"
)

// ServerTab selects the active sub-view inside ServerPanel.
type ServerTab int

const (
	ServerTabSync ServerTab = iota
	ServerTabVault
	ServerTabCompute
)

// ServerPanelData supplies per-frame server, zero-knowledge vault, and remote
// compute state plus callbacks to ServerPanel.
type ServerPanelData struct {
	Connected      bool
	ServerURL      string
	Health         *server.HealthResponse
	ActiveProject  *server.ProjectSummary
	Collaborators  []server.Presence
	VaultUnlocked  bool
	Vaults         []server.BlindVaultSummary
	ComputeDomains []server.ComputeDomain
	ComputeJobs    []server.ComputeJobRecord

	OnSyncNow        func()
	OnLockVault      func()
	OnUnlockVault    func(passphrase string)
	OnRunCompute     func(domain server.ComputeDomain)
	OnRefreshJobs    func()
}

// ServerPanel is a unified Cloud Sync, Zero-Knowledge Vault Lock, and Remote
// Compute Job panel wired to pkg/server and pkg/vault.
type ServerPanel struct {
	ActiveTab ServerTab

	tabClicks  [3]widget.Clickable
	syncClk    widget.Clickable
	vaultClk   widget.Clickable
	refreshClk widget.Clickable
	passEditor widget.Editor
	list       widget.List
	domainClks map[server.ComputeDomain]*widget.Clickable
}

// NewServerPanel constructs a retained ServerPanel.
func NewServerPanel() *ServerPanel {
	p := &ServerPanel{
		list:       widget.List{List: layout.List{Axis: layout.Vertical}},
		domainClks: make(map[server.ComputeDomain]*widget.Clickable),
	}
	p.passEditor.SingleLine = true
	p.passEditor.Submit = true
	p.passEditor.Mask = '*'
	return p
}

func (p *ServerPanel) domainClick(d server.ComputeDomain) *widget.Clickable {
	if p.domainClks == nil {
		p.domainClks = make(map[server.ComputeDomain]*widget.Clickable)
	}
	c, ok := p.domainClks[d]
	if !ok {
		c = &widget.Clickable{}
		p.domainClks[d] = c
	}
	return c
}

// Layout draws the Cloud Sync / Vault Lock / Remote Compute panel.
func (p *ServerPanel) Layout(gtx layout.Context, th *theme.Theme, data ServerPanelData) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	p.list.Axis = layout.Vertical

	labels := [3]string{
		"Cloud Sync",
		fmt.Sprintf("Vault (%d)", len(data.Vaults)),
		fmt.Sprintf("Compute (%d)", len(data.ComputeJobs)),
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.layoutHeader(gtx, th, data, labels)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			switch p.ActiveTab {
			case ServerTabVault:
				return p.layoutVaultTab(gtx, th, data)
			case ServerTabCompute:
				return p.layoutComputeTab(gtx, th, data)
			default:
				return p.layoutSyncTab(gtx, th, data)
			}
		}),
	)
}

func (p *ServerPanel) layoutHeader(gtx layout.Context, th *theme.Theme, data ServerPanelData, labels [3]string) layout.Dimensions {
	connText := "OFFLINE"
	connCol := th.Pal.TextMuted
	if data.Connected {
		connText = "CONNECTED"
		connCol = th.Pal.TextPrimary
		if data.Health != nil && data.Health.Mode != "" {
			connText = strings.ToUpper(data.Health.Mode)
		}
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			h := gtx.Dp(unit.Dp(26))
			w := gtx.Constraints.Max.X
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(w, h)}.Op())
			urlTxt := data.ServerURL
			if urlTxt == "" {
				urlTxt = "127.0.0.1 (integrated)"
			}
			return components.HRow(gtx, h, unit.Dp(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(th.Mat, connText)
					l.TextSize = ideMinTextSp
					l.Font.Typeface = font.Typeface("monospace")
					l.Font.Weight = font.Bold
					l.Color = connCol
					l.MaxLines = 1
					return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return components.CenteredLabel(gtx, h, layout.W, l)
					})
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(th.Mat, urlTxt)
					l.TextSize = ideMinTextSp
					l.Font.Typeface = font.Typeface("monospace")
					l.Color = th.Pal.TextMuted
					l.MaxLines = 1
					return components.CenteredLabel(gtx, h, layout.W, l)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			h := gtx.Dp(unit.Dp(26))
			w := gtx.Constraints.Max.X
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(w, h)}.Op())
			children := make([]layout.FlexChild, 0, 3)
			for i := 0; i < 3; i++ {
				idx := ServerTab(i)
				lbl := labels[i]
				active := p.ActiveTab == idx
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return components.ToolButton(gtx, th, &p.tabClicks[i], lbl, active, func() {
							p.ActiveTab = idx
						})
					})
				}))
			}
			return components.HRow(gtx, h, unit.Dp(6), children...)
		}),
	)
}

func (p *ServerPanel) layoutSyncTab(gtx layout.Context, th *theme.Theme, data ServerPanelData) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			barH := gtx.Dp(unit.Dp(34))
			w := gtx.Constraints.Max.X
			paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(w, barH)}.Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, barH-1), Max: image.Pt(w, barH)}.Op())
			projTxt := "No active remote project"
			if data.ActiveProject != nil {
				projTxt = fmt.Sprintf("%s  (%s)", data.ActiveProject.Name, data.ActiveProject.Revision)
			}
			children := []layout.FlexChild{
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(th.Mat, projTxt)
					l.TextSize = ideMinTextSp
					l.Color = th.Pal.TextPrimary
					l.MaxLines = 1
					return components.CenteredLabel(gtx, barH, layout.W, l)
				}),
			}
			if data.OnSyncNow != nil {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ActionButton(gtx, th, &p.syncClk, "Sync Now", true, color.NRGBA{}, data.OnSyncNow)
				}))
			}
			return components.HRow(gtx, barH, unit.Dp(8), children...)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(data.Collaborators) == 0 {
				return emptyPanelHint(gtx, th, "No other collaborators connected in this room.")
			}
			return material.List(th.Mat, &p.list).Layout(gtx, len(data.Collaborators), func(gtx layout.Context, idx int) layout.Dimensions {
				pr := data.Collaborators[idx]
				rowH := gtx.Dp(unit.Dp(25))
				w := gtx.Constraints.Max.X
				paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, rowH-1), Max: image.Pt(w, rowH)}.Op())
				return components.HRow(gtx, rowH, unit.Dp(8),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th.Mat, pr.DisplayName)
						l.TextSize = ideMinTextSp
						l.Font.Weight = font.SemiBold
						l.Color = th.Pal.TextPrimary
						l.MaxLines = 1
						return components.CenteredLabel(gtx, rowH, layout.W, l)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						meta := pr.ActiveMode
						if pr.SelectedComp != "" {
							meta += " · " + pr.SelectedComp
						}
						l := material.Body2(th.Mat, meta)
						l.TextSize = ideMinTextSp
						l.Font.Typeface = font.Typeface("monospace")
						l.Color = th.Pal.TextMuted
						l.MaxLines = 1
						return components.CenteredLabel(gtx, rowH, layout.E, l)
					}),
				)
			})
		}),
	)
}

func (p *ServerPanel) layoutVaultTab(gtx layout.Context, th *theme.Theme, data ServerPanelData) layout.Dimensions {
	submitUnlock := func() {
		if data.OnUnlockVault == nil {
			return
		}
		pw := p.passEditor.Text()
		p.passEditor.SetText("")
		if pw != "" {
			data.OnUnlockVault(pw)
		}
	}
	for {
		ev, ok := p.passEditor.Update(gtx)
		if !ok {
			break
		}
		if _, sub := ev.(widget.SubmitEvent); sub {
			submitUnlock()
		}
	}

	statusLine := fmt.Sprintf("AES-256-GCM · PBKDF2-SHA512 (%dk iter)", vault.DefaultIterations/1000)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			barH := gtx.Dp(unit.Dp(34))
			w := gtx.Constraints.Max.X
			paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(w, barH)}.Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, barH-1), Max: image.Pt(w, barH)}.Op())

			if data.VaultUnlocked {
				children := []layout.FlexChild{
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th.Mat, "VAULT UNLOCKED · "+statusLine)
						l.TextSize = ideMinTextSp
						l.Font.Typeface = font.Typeface("monospace")
						l.Color = th.Pal.TextPrimary
						l.MaxLines = 1
						return components.CenteredLabel(gtx, barH, layout.W, l)
					}),
				}
				if data.OnLockVault != nil {
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.ActionButton(gtx, th, &p.vaultClk, "Lock Vault", true, color.NRGBA{}, data.OnLockVault)
					}))
				}
				return components.HRow(gtx, barH, unit.Dp(8), children...)
			}

			return components.HRow(gtx, barH, unit.Dp(8),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					components.TrackEditorFocus(gtx, &p.passEditor)
					ed := material.Editor(th.Mat, &p.passEditor, "Vault passphrase...")
					ed.TextSize = ideMinTextSp
					ed.Color = th.Pal.TextPrimary
					ed.HintColor = th.Pal.TextMuted
					return ed.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ActionButton(gtx, th, &p.vaultClk, "Unlock", true, color.NRGBA{}, submitUnlock)
				}),
			)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(data.Vaults) == 0 {
				return emptyPanelHint(gtx, th, "No encrypted blind vaults stored on server.")
			}
			return material.List(th.Mat, &p.list).Layout(gtx, len(data.Vaults), func(gtx layout.Context, idx int) layout.Dimensions {
				v := data.Vaults[idx]
				rowH := gtx.Dp(unit.Dp(25))
				w := gtx.Constraints.Max.X
				paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, rowH-1), Max: image.Pt(w, rowH)}.Op())
				return components.HRow(gtx, rowH, unit.Dp(8),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th.Mat, v.VaultID)
						l.TextSize = ideMinTextSp
						l.Font.Typeface = font.Typeface("monospace")
						l.Color = th.Pal.TextPrimary
						l.MaxLines = 1
						return components.CenteredLabel(gtx, rowH, layout.W, l)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						info := fmt.Sprintf("rev %d · %d KiB", v.Revision, max(1, v.BlobBytes/1024))
						l := material.Body2(th.Mat, info)
						l.TextSize = ideMinTextSp
						l.Font.Typeface = font.Typeface("monospace")
						l.Color = th.Pal.TextMuted
						l.MaxLines = 1
						return components.CenteredLabel(gtx, rowH, layout.E, l)
					}),
				)
			})
		}),
	)
}

func (p *ServerPanel) layoutComputeTab(gtx layout.Context, th *theme.Theme, data ServerPanelData) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			barH := gtx.Dp(unit.Dp(30))
			w := gtx.Constraints.Max.X
			paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(w, barH)}.Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, barH-1), Max: image.Pt(w, barH)}.Op())
			children := make([]layout.FlexChild, 0, len(data.ComputeDomains)+2)
			for i := 0; i < len(data.ComputeDomains); i++ {
				d := data.ComputeDomains[i]
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return components.ToolButton(gtx, th, p.domainClick(d), "Run "+string(d), false, func() {
							if data.OnRunCompute != nil {
								data.OnRunCompute(d)
							}
						})
					})
				}))
			}
			children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, barH)}
			}))
			if data.OnRefreshJobs != nil {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ToolButton(gtx, th, &p.refreshClk, "Refresh", false, data.OnRefreshJobs)
				}))
			}
			return components.HRow(gtx, barH, unit.Dp(8), children...)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(data.ComputeJobs) == 0 {
				return emptyPanelHint(gtx, th, "No remote compute jobs executed yet.")
			}
			return material.List(th.Mat, &p.list).Layout(gtx, len(data.ComputeJobs), func(gtx layout.Context, idx int) layout.Dimensions {
				job := data.ComputeJobs[idx]
				rowH := gtx.Dp(unit.Dp(26))
				w := gtx.Constraints.Max.X
				paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, rowH-1), Max: image.Pt(w, rowH)}.Op())

				stCol := th.Pal.TextSecondary
				switch strings.ToLower(job.Status) {
				case "failed":
					stCol = th.Pal.StatusCritical
				case "running":
					stCol = th.Pal.AccentPrimary
				}

				return components.HRow(gtx, rowH, unit.Dp(8),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						sw := gtx.Dp(unit.Dp(74))
						sgtx := gtx
						sgtx.Constraints.Min.X = sw
						sgtx.Constraints.Max.X = sw
						l := material.Body2(th.Mat, strings.ToUpper(job.Status))
						l.TextSize = ideMinTextSp
						l.Font.Typeface = font.Typeface("monospace")
						l.Font.Weight = font.Bold
						l.Color = stCol
						l.MaxLines = 1
						return components.CenteredLabel(sgtx, rowH, layout.W, l)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						txt := fmt.Sprintf("%s  (%s)", job.Domain, job.JobID)
						if job.Stage != "" {
							txt += " · " + job.Stage
						}
						l := material.Body2(th.Mat, txt)
						l.TextSize = ideMinTextSp
						l.Color = th.Pal.TextPrimary
						l.MaxLines = 1
						return components.CenteredLabel(gtx, rowH, layout.W, l)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th.Mat, fmt.Sprintf("%d ms", job.ElapsedMS))
						l.TextSize = ideMinTextSp
						l.Font.Typeface = font.Typeface("monospace")
						l.Color = th.Pal.TextMuted
						l.MaxLines = 1
						return components.CenteredLabel(gtx, rowH, layout.E, l)
					}),
				)
			})
		}),
	)
}
