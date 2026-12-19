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

	"github.com/NullPunktsystems/Gongjang-core/pkg/hwvcs"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// VCSTab selects the active sub-view inside VCSPanel.
type VCSTab int

const (
	VCSTabHistory VCSTab = iota
	VCSTabDiff
	VCSTabComments
	VCSTabBugs
)

// VCSPanelData supplies per-frame snapshot data and action hooks to VCSPanel.
type VCSPanelData struct {
	Head             hwvcs.Head
	Commits          []*hwvcs.Commit
	DiffChanges      []hwvcs.FieldChange
	DiffFromRef      string
	DiffToRef        string
	Comments         []hwvcs.Comment
	BugReport        *hwvcs.BugReport
	OnCommit         func(message string)
	OnRollback       func(commitID string)
	OnFocusComment   func(hwvcs.Comment)
	OnResolveComment func(id string)
	OnReopenComment  func(id string)
	OnFocusBug       func(hwvcs.BugFinding)
	OnAutoFixBug     func(bugID string)
	OnScanBugs       func()
}

// VCSPanel is a unified Hardware VCS, History, Diff, Part Comments, and
// Bug-Finder panel wired directly to pkg/hwvcs.
type VCSPanel struct {
	ActiveTab VCSTab

	tabClicks     [4]widget.Clickable
	msgEditor     widget.Editor
	commitClk     widget.Clickable
	scanClk       widget.Clickable
	list          widget.List
	rowClicks     map[string]*widget.Clickable
	actionClicks  map[string]*widget.Clickable
}

// NewVCSPanel constructs a retained VCSPanel.
func NewVCSPanel() *VCSPanel {
	p := &VCSPanel{
		list:         widget.List{List: layout.List{Axis: layout.Vertical}},
		rowClicks:    make(map[string]*widget.Clickable),
		actionClicks: make(map[string]*widget.Clickable),
	}
	p.msgEditor.SingleLine = true
	p.msgEditor.Submit = true
	return p
}

func (p *VCSPanel) clickFor(m map[string]*widget.Clickable, key string) *widget.Clickable {
	if c, ok := m[key]; ok {
		return c
	}
	c := &widget.Clickable{}
	m[key] = c
	return c
}

// Layout draws the unified VCS panel with tab header and active sub-view.
func (p *VCSPanel) Layout(gtx layout.Context, th *theme.Theme, data VCSPanelData) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	if p.rowClicks == nil {
		p.rowClicks = make(map[string]*widget.Clickable)
	}
	if p.actionClicks == nil {
		p.actionClicks = make(map[string]*widget.Clickable)
	}
	p.list.Axis = layout.Vertical

	bugCount := 0
	if data.BugReport != nil {
		bugCount = data.BugReport.TotalBugs
	}
	labels := [4]string{
		fmt.Sprintf("History (%d)", len(data.Commits)),
		fmt.Sprintf("Diff (%d)", len(data.DiffChanges)),
		fmt.Sprintf("Comments (%d)", len(data.Comments)),
		fmt.Sprintf("Bugs (%d)", bugCount),
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.layoutHeader(gtx, th, data.Head, labels)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			switch p.ActiveTab {
			case VCSTabDiff:
				return p.layoutDiff(gtx, th, data)
			case VCSTabComments:
				return p.layoutComments(gtx, th, data)
			case VCSTabBugs:
				return p.layoutBugs(gtx, th, data)
			default:
				return p.layoutHistory(gtx, th, data)
			}
		}),
	)
}

func (p *VCSPanel) layoutHeader(gtx layout.Context, th *theme.Theme, head hwvcs.Head, labels [4]string) layout.Dimensions {
	branch := head.Branch
	if strings.TrimSpace(branch) == "" {
		branch = hwvcs.DefaultBranch
	}
	headShort := shortCommitID(head.CommitID)
	if headShort == "" {
		headShort = "uninitialized"
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			h := gtx.Dp(unit.Dp(26))
			w := gtx.Constraints.Max.X
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(w, h)}.Op())
			return components.HRow(gtx, h, unit.Dp(8),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					info := fmt.Sprintf("BRANCH %s  @  %s", branch, headShort)
					if head.Detached {
						info += " (DETACHED)"
					}
					l := material.Body2(th.Mat, info)
					l.TextSize = ideMinTextSp
					l.Font.Typeface = font.Typeface("monospace")
					l.Font.Weight = font.SemiBold
					l.Color = th.Pal.TextPrimary
					l.MaxLines = 1
					return components.CenteredLabel(gtx, h, layout.W, l)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			h := gtx.Dp(unit.Dp(26))
			w := gtx.Constraints.Max.X
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(w, h)}.Op())
			children := make([]layout.FlexChild, 0, 4)
			for i := 0; i < 4; i++ {
				idx := VCSTab(i)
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

func (p *VCSPanel) layoutHistory(gtx layout.Context, th *theme.Theme, data VCSPanelData) layout.Dimensions {
	submitCommit := func() {
		if data.OnCommit == nil {
			return
		}
		msg := strings.TrimSpace(p.msgEditor.Text())
		if msg == "" {
			msg = "Hardware checkpoint"
		}
		p.msgEditor.SetText("")
		data.OnCommit(msg)
	}
	for {
		ev, ok := p.msgEditor.Update(gtx)
		if !ok {
			break
		}
		if _, sub := ev.(widget.SubmitEvent); sub {
			submitCommit()
		}
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if data.OnCommit == nil {
				return layout.Dimensions{}
			}
			barH := gtx.Dp(unit.Dp(34))
			w := gtx.Constraints.Max.X
			paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(w, barH)}.Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, barH-1), Max: image.Pt(w, barH)}.Op())
			return components.HRow(gtx, barH, unit.Dp(8),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					components.TrackEditorFocus(gtx, &p.msgEditor)
					ed := material.Editor(th.Mat, &p.msgEditor, "Commit message...")
					ed.TextSize = ideMinTextSp
					ed.Color = th.Pal.TextPrimary
					ed.HintColor = th.Pal.TextMuted
					return ed.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ActionButton(gtx, th, &p.commitClk, "Commit", true, color.NRGBA{}, submitCommit)
				}),
			)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(data.Commits) == 0 {
				return emptyPanelHint(gtx, th, "No commits recorded yet.")
			}
			return material.List(th.Mat, &p.list).Layout(gtx, len(data.Commits), func(gtx layout.Context, idx int) layout.Dimensions {
				cm := data.Commits[idx]
				if cm == nil {
					return layout.Dimensions{}
				}
				rowH := gtx.Dp(unit.Dp(26))
				w := gtx.Constraints.Max.X
				paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, rowH-1), Max: image.Pt(w, rowH)}.Op())

				children := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th.Mat, shortCommitID(cm.ID))
						l.TextSize = ideMinTextSp
						l.Font.Typeface = font.Typeface("monospace")
						l.Font.Weight = font.Bold
						l.Color = th.Pal.TextSecondary
						l.MaxLines = 1
						return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return components.CenteredLabel(gtx, rowH, layout.W, l)
						})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th.Mat, cm.Message)
						l.TextSize = ideMinTextSp
						l.Color = th.Pal.TextPrimary
						l.MaxLines = 1
						return components.CenteredLabel(gtx, rowH, layout.W, l)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th.Mat, cm.Timestamp.Format("15:04:05"))
						l.TextSize = ideMinTextSp
						l.Font.Typeface = font.Typeface("monospace")
						l.Color = th.Pal.TextMuted
						l.MaxLines = 1
						return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return components.CenteredLabel(gtx, rowH, layout.E, l)
						})
					}),
				}
				if data.OnRollback != nil {
					cid := cm.ID
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.ToolButton(gtx, th, p.clickFor(p.actionClicks, "rb:"+cid), "Rollback", false, func() {
							data.OnRollback(cid)
						})
					}))
				}
				return components.HRow(gtx, rowH, unit.Dp(8), children...)
			})
		}),
	)
}

func (p *VCSPanel) layoutDiff(gtx layout.Context, th *theme.Theme, data VCSPanelData) layout.Dimensions {
	if len(data.DiffChanges) == 0 {
		return emptyPanelHint(gtx, th, "No structural field differences between selected revisions.")
	}
	return material.List(th.Mat, &p.list).Layout(gtx, len(data.DiffChanges), func(gtx layout.Context, idx int) layout.Dimensions {
		ch := data.DiffChanges[idx]
		rowH := gtx.Dp(unit.Dp(26))
		w := gtx.Constraints.Max.X
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, rowH-1), Max: image.Pt(w, rowH)}.Op())

		kindCol := th.Pal.TextSecondary
		switch ch.Kind {
		case hwvcs.ChangeAdded:
			kindCol = th.Pal.AccentPrimary
		case hwvcs.ChangeRemoved:
			kindCol = th.Pal.StatusCritical
		case hwvcs.ChangeModified:
			kindCol = th.Pal.StatusCaution
		}

		delta := fmt.Sprintf("%s -> %s", ch.Before, ch.After)
		if ch.Kind == hwvcs.ChangeAdded {
			delta = "+ " + ch.After
		} else if ch.Kind == hwvcs.ChangeRemoved {
			delta = "- " + ch.Before
		}

		return components.HRow(gtx, rowH, unit.Dp(8),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				kw := gtx.Dp(unit.Dp(62))
				kgtx := gtx
				kgtx.Constraints.Min.X = kw
				kgtx.Constraints.Max.X = kw
				l := material.Body2(th.Mat, strings.ToUpper(string(ch.Kind)))
				l.TextSize = ideMinTextSp
				l.Font.Typeface = font.Typeface("monospace")
				l.Font.Weight = font.Bold
				l.Color = kindCol
				l.MaxLines = 1
				return components.CenteredLabel(kgtx, rowH, layout.W, l)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(th.Mat, ch.Path)
					l.TextSize = ideMinTextSp
					l.Font.Typeface = font.Typeface("monospace")
					l.Color = th.Pal.TextPrimary
					l.MaxLines = 1
					return components.CenteredLabel(gtx, rowH, layout.W, l)
				})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				l := material.Body2(th.Mat, delta)
				l.TextSize = ideMinTextSp
				l.Font.Typeface = font.Typeface("monospace")
				l.Color = th.Pal.TextSecondary
				l.MaxLines = 1
				return components.CenteredLabel(gtx, rowH, layout.E, l)
			}),
		)
	})
}

func (p *VCSPanel) layoutComments(gtx layout.Context, th *theme.Theme, data VCSPanelData) layout.Dimensions {
	if len(data.Comments) == 0 {
		return emptyPanelHint(gtx, th, "No spatial part review comments pinned.")
	}
	return material.List(th.Mat, &p.list).Layout(gtx, len(data.Comments), func(gtx layout.Context, idx int) layout.Dimensions {
		cm := data.Comments[idx]
		rowH := gtx.Dp(unit.Dp(26))
		w := gtx.Constraints.Max.X
		rowClk := p.clickFor(p.rowClicks, "cmt:"+cm.ID)
		if rowClk.Clicked(gtx) && data.OnFocusComment != nil {
			data.OnFocusComment(cm)
		}
		if rowClk.Hovered() {
			paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect{Max: image.Pt(w, rowH)}.Op())
		}
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, rowH-1), Max: image.Pt(w, rowH)}.Op())

		textCol := th.Pal.TextPrimary
		btnLbl := "Resolve"
		if cm.Status == hwvcs.StatusResolved {
			textCol = th.Pal.TextMuted
			btnLbl = "Reopen"
		}
		title := cm.Title
		if title == "" {
			title = cm.Body
		}

		return components.HRow(gtx, rowH, unit.Dp(8),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return rowClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return components.HRow(gtx, rowH, 0,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := material.Body2(th.Mat, string(cm.Severity))
							l.TextSize = ideMinTextSp
							l.Font.Typeface = font.Typeface("monospace")
							l.Font.Weight = font.Bold
							l.Color = severityTextColor(th, string(cm.Severity))
							l.MaxLines = 1
							return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return components.CenteredLabel(gtx, rowH, layout.W, l)
							})
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							txt := fmt.Sprintf("[%s] %s — %s", cm.Target.Ref, title, cm.Author)
							l := material.Body2(th.Mat, txt)
							l.TextSize = ideMinTextSp
							l.Color = textCol
							l.MaxLines = 1
							return components.CenteredLabel(gtx, rowH, layout.W, l)
						}),
					)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.ToolButton(gtx, th, p.clickFor(p.actionClicks, "cmta:"+cm.ID), btnLbl, false, func() {
					if cm.Status == hwvcs.StatusResolved {
						if data.OnReopenComment != nil {
							data.OnReopenComment(cm.ID)
						}
					} else if data.OnResolveComment != nil {
						data.OnResolveComment(cm.ID)
					}
				})
			}),
		)
	})
}

func (p *VCSPanel) layoutBugs(gtx layout.Context, th *theme.Theme, data VCSPanelData) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			barH := gtx.Dp(unit.Dp(28))
			w := gtx.Constraints.Max.X
			paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(w, barH)}.Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, barH-1), Max: image.Pt(w, barH)}.Op())
			summary := "Bug-Finder ready"
			if data.BugReport != nil {
				summary = fmt.Sprintf("%d findings (%d blocker, %d bug, %d warn)",
					data.BugReport.TotalBugs, data.BugReport.BlockerCount, data.BugReport.BugCount, data.BugReport.WarnCount)
			}
			children := []layout.FlexChild{
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(th.Mat, summary)
					l.TextSize = ideMinTextSp
					l.Color = th.Pal.TextSecondary
					l.MaxLines = 1
					return components.CenteredLabel(gtx, barH, layout.W, l)
				}),
			}
			if data.OnScanBugs != nil {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ToolButton(gtx, th, &p.scanClk, "Scan", false, data.OnScanBugs)
				}))
			}
			return components.HRow(gtx, barH, unit.Dp(8), children...)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if data.BugReport == nil || len(data.BugReport.Findings) == 0 {
				return emptyPanelHint(gtx, th, "0 hardware bugs detected.")
			}
			return material.List(th.Mat, &p.list).Layout(gtx, len(data.BugReport.Findings), func(gtx layout.Context, idx int) layout.Dimensions {
				bf := data.BugReport.Findings[idx]
				rowH := gtx.Dp(unit.Dp(26))
				w := gtx.Constraints.Max.X
				rowClk := p.clickFor(p.rowClicks, "bug:"+bf.ID)
				if rowClk.Clicked(gtx) && data.OnFocusBug != nil {
					data.OnFocusBug(bf)
				}
				if rowClk.Hovered() {
					paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect{Max: image.Pt(w, rowH)}.Op())
				}
				paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, rowH-1), Max: image.Pt(w, rowH)}.Op())

				children := []layout.FlexChild{
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return rowClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return components.HRow(gtx, rowH, 0,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									l := material.Body2(th.Mat, string(bf.Severity))
									l.TextSize = ideMinTextSp
									l.Font.Typeface = font.Typeface("monospace")
									l.Font.Weight = font.Bold
									l.Color = severityTextColor(th, string(bf.Severity))
									l.MaxLines = 1
									return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return components.CenteredLabel(gtx, rowH, layout.W, l)
									})
								}),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									l := material.Body2(th.Mat, fmt.Sprintf("[%s] %s", bf.TargetRef, bf.Title))
									l.TextSize = ideMinTextSp
									l.Color = th.Pal.TextPrimary
									l.MaxLines = 1
									return components.CenteredLabel(gtx, rowH, layout.W, l)
								}),
							)
						})
					}),
				}
				if bf.Fixable && data.OnAutoFixBug != nil {
					fixLbl := bf.AutoFixLabel
					if fixLbl == "" {
						fixLbl = "Auto-Fix"
					}
					bid := bf.ID
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.ToolButton(gtx, th, p.clickFor(p.actionClicks, "fix:"+bid), fixLbl, false, func() {
							data.OnAutoFixBug(bid)
						})
					}))
				}
				return components.HRow(gtx, rowH, unit.Dp(8), children...)
			})
		}),
	)
}

func emptyPanelHint(gtx layout.Context, th *theme.Theme, msg string) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(10), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		l := material.Body2(th.Mat, msg)
		l.TextSize = ideMinTextSp
		l.Color = th.Pal.TextMuted
		return l.Layout(gtx)
	})
}

func shortCommitID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
