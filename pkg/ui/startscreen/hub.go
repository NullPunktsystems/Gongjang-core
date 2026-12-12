package startscreen

import (
	"fmt"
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
	"image"
	"strings"
	"sync"
	"sync/atomic"
)

// Hub section indices.
const (
	SectionProjects  = 0
	SectionTemplates = 1
)

// Hub renders the domain-agnostic industrial Project Hub and encrypted vault
// unlock/lock modals in native Gio.
type Hub struct {
	cfg Config

	// Retained Gio editors (never constructed inside Layout).
	filterEd       widget.Editor
	nameEd         widget.Editor
	passEd         widget.Editor
	confirmEd      widget.Editor
	unlockPassEd   widget.Editor
	modalPassEd    widget.Editor
	modalConfirmEd widget.Editor

	// Retained interactive controls.
	navClicks         [2]widget.Clickable
	narrowTabClicks   [2]widget.Clickable
	newProjectBtn     widget.Clickable
	refreshBtn        widget.Clickable
	themeBtn          widget.Clickable
	blankBtn          widget.Clickable
	createBtn         widget.Clickable
	showPassBtn       widget.Clickable
	showUnlockPassBtn widget.Clickable
	showModalPassBtn  widget.Clickable
	unlockBtn         widget.Clickable
	cancelUnlockBtn   widget.Clickable
	modalApplyBtn     widget.Clickable
	modalCancelBtn    widget.Clickable
	modalBackdropBtn  widget.Clickable
	encryptCheck      widget.Bool

	projectList   widget.List
	templateList  widget.List
	inspectorList widget.List
	narrowList    widget.List
	rowClicks     []widget.Clickable
	tmplClicks    []widget.Clickable

	activeSection      atomic.Int32
	busy               atomic.Bool
	showPassword       bool
	showUnlockPassword bool
	showModalPassword  bool

	mu                 sync.Mutex
	projects           []ProjectEntry
	selectedTemplateID string
	unlockTarget       *ProjectEntry
	lockModalOpen      bool
	lockTarget         ProjectEntry
	lockIsEncrypted    bool
	createErr          string
	unlockErr          string
	modalErr           string
	statusMsg          string
}

// New constructs a Hub configured for the host application.
func New(cfg Config) *Hub {
	if strings.TrimSpace(cfg.AppName) == "" {
		cfg.AppName = "GONGJANG"
	}
	if strings.TrimSpace(cfg.Subtitle) == "" {
		cfg.Subtitle = "Project Hub"
	}
	h := &Hub{
		cfg:           cfg,
		projectList:   widget.List{List: layout.List{Axis: layout.Vertical}},
		templateList:  widget.List{List: layout.List{Axis: layout.Vertical}},
		inspectorList: widget.List{List: layout.List{Axis: layout.Vertical}},
		narrowList:    widget.List{List: layout.List{Axis: layout.Vertical}},
		tmplClicks:    make([]widget.Clickable, len(cfg.Templates)),
	}
	if len(cfg.Templates) > 0 {
		h.selectedTemplateID = cfg.Templates[0].ID
	}
	h.filterEd.SingleLine = true
	h.nameEd.SingleLine = true
	h.nameEd.Submit = true
	h.passEd.SingleLine = true
	h.passEd.Mask = '•'
	h.passEd.Submit = true
	h.confirmEd.SingleLine = true
	h.confirmEd.Mask = '•'
	h.confirmEd.Submit = true
	h.unlockPassEd.SingleLine = true
	h.unlockPassEd.Mask = '•'
	h.unlockPassEd.Submit = true
	h.modalPassEd.SingleLine = true
	h.modalPassEd.Mask = '•'
	h.modalPassEd.Submit = true
	h.modalConfirmEd.SingleLine = true
	h.modalConfirmEd.Mask = '•'
	h.modalConfirmEd.Submit = true
	return h
}

// SetProjects replaces the recent projects list shown in the hub.
func (h *Hub) SetProjects(entries []ProjectEntry) {
	cp := make([]ProjectEntry, len(entries))
	copy(cp, entries)
	h.mu.Lock()
	h.projects = cp
	if len(h.rowClicks) < len(cp) {
		h.rowClicks = append(h.rowClicks, make([]widget.Clickable, len(cp)-len(h.rowClicks))...)
	}
	h.mu.Unlock()
}

// Projects returns a snapshot of the current project list.
func (h *Hub) Projects() []ProjectEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]ProjectEntry, len(h.projects))
	copy(out, h.projects)
	return out
}

// SetActiveSection switches between SectionProjects and SectionTemplates.
func (h *Hub) SetActiveSection(section int) {
	if section < SectionProjects || section > SectionTemplates {
		section = SectionProjects
	}
	h.activeSection.Store(int32(section))
}

// ActiveSection returns the active explorer section index.
func (h *Hub) ActiveSection() int {
	return int(h.activeSection.Load())
}

// SelectTemplate selects a template card by ID.
func (h *Hub) SelectTemplate(id string) {
	h.mu.Lock()
	h.selectedTemplateID = id
	h.mu.Unlock()
}

// SelectedTemplateID returns the currently selected template ID.
func (h *Hub) SelectedTemplateID() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.selectedTemplateID
}

// SetEncryptEnabled toggles the AES-256-GCM encryption checkbox on the new-project form.
func (h *Hub) SetEncryptEnabled(on bool) {
	h.encryptCheck.Value = on
}

// SetFilterQuery sets the search filter editor text.
func (h *Hub) SetFilterQuery(q string) {
	h.filterEd.SetText(q)
}

// OpenUnlockPrompt opens the docked Vault Unlock strip for an encrypted project.
func (h *Hub) OpenUnlockPrompt(entry ProjectEntry, errMsg string) {
	cp := entry
	h.unlockPassEd.SetText("")
	h.mu.Lock()
	h.unlockTarget = &cp
	h.unlockErr = errMsg
	h.mu.Unlock()
	h.activeSection.Store(SectionProjects)
}

// CloseUnlockPrompt dismisses the docked Vault Unlock strip and wipes its passphrase buffer.
func (h *Hub) CloseUnlockPrompt() {
	h.unlockPassEd.SetText("")
	h.mu.Lock()
	h.unlockTarget = nil
	h.unlockErr = ""
	h.mu.Unlock()
}

// ClearSecrets immediately wipes all passphrase and draft form editor buffers.
func (h *Hub) ClearSecrets() {
	h.passEd.SetText("")
	h.confirmEd.SetText("")
	h.unlockPassEd.SetText("")
	h.modalPassEd.SetText("")
	h.modalConfirmEd.SetText("")
	h.nameEd.SetText("")
}

// HasDraftSecrets reports whether any passphrase editor still holds text.
func (h *Hub) HasDraftSecrets() bool {
	return h.passEd.Text() != "" ||
		h.confirmEd.Text() != "" ||
		h.unlockPassEd.Text() != "" ||
		h.modalPassEd.Text() != "" ||
		h.modalConfirmEd.Text() != ""
}

// Layout renders the full-bleed industrial Project Hub.
func (h *Hub) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: gtx.Constraints.Max}.Op())

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return h.layoutTitleBar(gtx, th)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return h.layoutToolStrip(gtx, th)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return h.layoutBody(gtx, th)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return h.layoutStatusBar(gtx, th)
		}),
	)
}

func (h *Hub) layoutTitleBar(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	barH := gtx.Dp(unit.Dp(36))
	totalW := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(totalW, barH)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, barH-1), Max: image.Pt(totalW, barH)}.Op())

	themeLabel := "Light"
	if !th.Dark {
		themeLabel = "Dark"
	}
	for h.themeBtn.Clicked(gtx) {
		th.ToggleTheme()
		if h.cfg.OnThemeToggle != nil {
			h.cfg.OnThemeToggle(th.Dark)
		}
	}
	for h.blankBtn.Clicked(gtx) {
		if h.cfg.OnBlankWorkspace != nil && !h.busy.Load() {
			if err := h.cfg.OnBlankWorkspace(); err != nil {
				h.mu.Lock()
				h.createErr = err.Error()
				h.mu.Unlock()
			} else {
				h.ClearSecrets()
			}
		}
	}

	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, strings.ToUpper(h.cfg.AppName))
			lbl.TextSize = unit.Sp(14)
			lbl.Font.Weight = font.Bold
			lbl.MaxLines = 1
			lbl.Color = th.Pal.TextPrimary
			return components.CenteredLabel(gtx, barH, layout.W, lbl)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.ToolSep(gtx, th)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, h.cfg.Subtitle)
			lbl.TextSize = unit.Sp(12.5)
			lbl.MaxLines = 1
			lbl.Color = th.Pal.TextSecondary
			return components.CenteredLabel(gtx, barH, layout.W, lbl)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 0)}
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return industrialButton(gtx, th, &h.themeBtn, themeLabel, false, false, 26)
		}),
	}
	if h.cfg.OnBlankWorkspace != nil {
		children = append(children,
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return industrialButton(gtx, th, &h.blankBtn, "Blank Workspace", false, h.busy.Load(), 26)
			}),
		)
	}
	return components.HRow(gtx, barH, unit.Dp(12), children...)
}

func (h *Hub) layoutToolStrip(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	barH := gtx.Dp(unit.Dp(40))
	totalW := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(totalW, barH)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, barH-1), Max: image.Pt(totalW, barH)}.Op())

	for h.newProjectBtn.Clicked(gtx) {
		gtx.Execute(key.FocusCmd{Tag: &h.nameEd})
	}
	for h.refreshBtn.Clicked(gtx) {
		if h.cfg.OnRefresh != nil {
			h.SetProjects(h.cfg.OnRefresh())
		}
	}

	filterW := gtx.Dp(unit.Dp(240))
	if maxW := totalW / 3; maxW < filterW {
		filterW = max(gtx.Dp(unit.Dp(110)), maxW)
	}

	return components.HRow(gtx, barH, unit.Dp(12),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return industrialButton(gtx, th, &h.newProjectBtn, "+ New Project", false, false, 28)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return industrialButton(gtx, th, &h.refreshBtn, "Refresh", false, h.cfg.OnRefresh == nil, 28)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.ToolSep(gtx, th)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			egtx := gtx
			egtx.Constraints.Min.X = filterW
			egtx.Constraints.Max.X = filterW
			return industrialInput(egtx, th, &h.filterEd, "Filter projects or templates...", 28)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 0)}
		}),
	)
}

func (h *Hub) layoutBody(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	availW := gtx.Constraints.Max.X
	winDp := float32(availW) / max(gtx.Metric.PxPerDp, 1)
	if winDp < 900 {
		return h.layoutNarrowBody(gtx, th)
	}

	leftPx := gtx.Dp(unit.Dp(210))
	rightPx := gtx.Dp(unit.Dp(380))
	if winDp >= 1200 {
		leftPx = gtx.Dp(unit.Dp(230))
		rightPx = gtx.Dp(unit.Dp(420))
	}

	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lgtx := gtx
			lgtx.Constraints.Min.X = leftPx
			lgtx.Constraints.Max.X = leftPx
			return h.layoutLeftRail(lgtx, th)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return drawVHairline(gtx, th)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return h.layoutExplorer(gtx, th)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return drawVHairline(gtx, th)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			rgtx := gtx
			rgtx.Constraints.Min.X = rightPx
			rgtx.Constraints.Max.X = rightPx
			return h.layoutInspector(rgtx, th)
		}),
	)
}

func (h *Hub) layoutNarrowBody(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	tabs := []string{"Recent Projects", "Templates"}
	active := h.ActiveSection()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.DocTabBar(gtx, th, tabs, active, h.narrowTabClicks[:], func(idx int) {
				h.SetActiveSection(idx)
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return h.narrowList.Layout(gtx, 2, func(gtx layout.Context, idx int) layout.Dimensions {
				if idx == 0 {
					egtx := gtx
					egtx.Constraints.Min.Y = gtx.Dp(unit.Dp(220))
					egtx.Constraints.Max.Y = gtx.Dp(unit.Dp(320))
					return h.layoutExplorer(egtx, th)
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return drawHHairline(gtx, th)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return h.layoutNewProjectForm(gtx, th)
					}),
				)
			})
		}),
	)
}

func (h *Hub) layoutLeftRail(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: gtx.Constraints.Max}.Op())
	h.mu.Lock()
	projCount := len(h.projects)
	h.mu.Unlock()
	active := h.ActiveSection()

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.DockHeader(gtx, th, "Explorer", nil)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutRailItem(gtx, th, &h.navClicks[SectionProjects], "Recent Projects", fmt.Sprintf("%d", projCount), active == SectionProjects, func() {
				h.SetActiveSection(SectionProjects)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutRailItem(gtx, th, &h.navClicks[SectionTemplates], "Templates", fmt.Sprintf("%d", len(h.cfg.Templates)), active == SectionTemplates, func() {
				h.SetActiveSection(SectionTemplates)
			})
		}),
	)
}

func (h *Hub) layoutExplorer(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if h.ActiveSection() == SectionTemplates {
		return h.layoutTemplatesView(gtx, th)
	}
	return h.layoutProjectsView(gtx, th)
}

func (h *Hub) layoutProjectsView(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	h.mu.Lock()
	all := make([]ProjectEntry, len(h.projects))
	copy(all, h.projects)
	var unlockTarget *ProjectEntry
	if h.unlockTarget != nil {
		cp := *h.unlockTarget
		unlockTarget = &cp
	}
	unlockErr := h.unlockErr
	h.mu.Unlock()

	filtered := FilterProjects(all, h.filterEd.Text())
	if len(h.rowClicks) < len(filtered) {
		h.rowClicks = append(h.rowClicks, make([]widget.Clickable, len(filtered)-len(h.rowClicks))...)
	}

	rows := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			title := "Recent Projects"
			if h.cfg.FileExt != "" {
				title += " (" + h.cfg.FileExt + ")"
			}
			return components.DockHeader(gtx, th, title, nil)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(filtered) == 0 {
				msg := "No projects found."
				if strings.TrimSpace(h.filterEd.Text()) != "" {
					msg = "No projects match the current filter."
				}
				return layoutEmptyRow(gtx, th, msg)
			}
			return h.projectList.Layout(gtx, len(filtered), func(gtx layout.Context, idx int) layout.Dimensions {
				entry := filtered[idx]
				clk := &h.rowClicks[idx]
				for clk.Clicked(gtx) {
					h.handleProjectClick(entry)
				}
				selected := unlockTarget != nil && unlockTarget.Path == entry.Path
				return layoutProjectRow(gtx, th, clk, idx, entry, selected)
			})
		}),
	}
	if unlockTarget != nil {
		rows = append(rows,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return drawHHairline(gtx, th)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return h.layoutUnlockStrip(gtx, th, *unlockTarget, unlockErr)
			}),
		)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

func (h *Hub) handleProjectClick(entry ProjectEntry) {
	if h.busy.Load() {
		return
	}
	if entry.Encrypted {
		h.OpenUnlockPrompt(entry, "")
		return
	}
	if h.cfg.OnOpenLocal == nil {
		return
	}
	if err := h.cfg.OnOpenLocal(entry); err != nil {
		h.mu.Lock()
		h.unlockErr = err.Error()
		h.mu.Unlock()
		return
	}
	h.CloseUnlockPrompt()
}

func (h *Hub) layoutUnlockStrip(gtx layout.Context, th *theme.Theme, target ProjectEntry, errMsg string) layout.Dimensions {
	for h.cancelUnlockBtn.Clicked(gtx) {
		h.CloseUnlockPrompt()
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
	if submit && !h.busy.Load() {
		pw := h.unlockPassEd.Text()
		h.unlockPassEd.SetText("")
		if strings.TrimSpace(pw) == "" {
			h.mu.Lock()
			h.unlockErr = "Enter the vault passphrase."
			h.mu.Unlock()
		} else if h.cfg.OnUnlock != nil {
			if err := h.cfg.OnUnlock(target, pw); err != nil {
				h.mu.Lock()
				h.unlockErr = err.Error()
				h.mu.Unlock()
			} else {
				h.CloseUnlockPrompt()
			}
		}
	}

	showLbl := "Show"
	if h.showUnlockPassword {
		showLbl = "Hide"
	}
	w := gtx.Constraints.Max.X
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(10), Bottom: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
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
						return industrialInput(gtx, th, &h.unlockPassEd, "Vault passphrase", 32)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return industrialButton(gtx, th, &h.showUnlockPassBtn, showLbl, false, false, 32)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return industrialButton(gtx, th, &h.unlockBtn, "Unlock", true, h.busy.Load(), 32)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return industrialButton(gtx, th, &h.cancelUnlockBtn, "Cancel", false, false, 32)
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
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: image.Pt(w, dims.Size.Y)}
}

func (h *Hub) layoutTemplatesView(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	filtered := FilterTemplates(h.cfg.Templates, h.filterEd.Text())
	if len(h.tmplClicks) < len(filtered) {
		h.tmplClicks = append(h.tmplClicks, make([]widget.Clickable, len(filtered)-len(h.tmplClicks))...)
	}
	selectedID := h.SelectedTemplateID()

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.DockHeader(gtx, th, "Templates", nil)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(filtered) == 0 {
				return layoutEmptyRow(gtx, th, "No templates match the current filter.")
			}
			return h.templateList.Layout(gtx, len(filtered), func(gtx layout.Context, idx int) layout.Dimensions {
				card := filtered[idx]
				clk := &h.tmplClicks[idx]
				for clk.Clicked(gtx) {
					h.SelectTemplate(card.ID)
				}
				return layoutTemplateCard(gtx, th, clk, card, card.ID == selectedID)
			})
		}),
	)
}

func (h *Hub) layoutInspector(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	return h.inspectorList.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
		return h.layoutNewProjectForm(gtx, th)
	})
}
