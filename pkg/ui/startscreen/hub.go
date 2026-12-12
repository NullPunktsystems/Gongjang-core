package startscreen

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"sync"
	"sync/atomic"

	"gioui.org/f32"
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

func (h *Hub) layoutNewProjectForm(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	for h.showPassBtn.Clicked(gtx) {
		h.showPassword = !h.showPassword
		if h.showPassword {
			h.passEd.Mask = 0
			h.confirmEd.Mask = 0
		} else {
			h.passEd.Mask = '•'
			h.confirmEd.Mask = '•'
		}
	}

	name := h.nameEd.Text()
	encryptOn := h.encryptCheck.Value
	pass := h.passEd.Text()
	confirm := h.confirmEd.Text()
	valErr := ValidateNewProject(name, encryptOn, pass, confirm)
	canCreate := !h.busy.Load() && valErr == nil

	submit := false
	for h.createBtn.Clicked(gtx) {
		submit = true
	}
	for {
		ev, ok := h.nameEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submit = true
		}
	}
	for {
		ev, ok := h.confirmEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submit = true
		}
	}
	if submit && canCreate && h.cfg.OnCreateProject != nil {
		req := CreateRequest{
			Name:       strings.TrimSpace(name),
			TemplateID: h.SelectedTemplateID(),
			Encrypt:    encryptOn,
			Password:   pass,
		}
		h.ClearSecrets()
		if err := h.cfg.OnCreateProject(req); err != nil {
			h.mu.Lock()
			h.createErr = err.Error()
			h.mu.Unlock()
		} else {
			h.mu.Lock()
			h.createErr = ""
			h.statusMsg = ""
			h.mu.Unlock()
		}
	}

	h.mu.Lock()
	createErr := h.createErr
	statusMsg := h.statusMsg
	tmplID := h.selectedTemplateID
	h.mu.Unlock()

	tmplTitle := "Blank"
	for _, c := range h.cfg.Templates {
		if c.ID == tmplID {
			tmplTitle = c.Title
			break
		}
	}

	showLbl := "Show"
	if h.showPassword {
		showLbl = "Hide"
	}
	btnLbl := "Create Project"
	if encryptOn {
		btnLbl = "Create Encrypted Vault"
	}

	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.DockHeader(gtx, th, "New Project", nil)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(12), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				form := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return formFieldLabel(gtx, th, "Project Name")
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return industrialInput(gtx, th, &h.nameEd, "e.g. baseline-rev1", 32)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						rowH := gtx.Dp(unit.Dp(24))
						return components.HRow(gtx, rowH, 0,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Body2(th.Mat, "Template")
								lbl.TextSize = unit.Sp(12)
								lbl.Color = th.Pal.TextSecondary
								return components.CenteredLabel(gtx, rowH, layout.W, lbl)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.Badge(gtx, th, tmplTitle, components.ToneNeutral)
							}),
						)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return industrialCheckbox(gtx, th, &h.encryptCheck, "Encrypt with AES-256-GCM vault")
					}),
				}

				if encryptOn {
					score, strengthLbl, strengthTone := PasswordStrength(pass)
					form = append(form,
						layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return industrialInput(gtx, th, &h.passEd, "Vault passphrase (8+ chars)", 32)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return industrialButton(gtx, th, &h.showPassBtn, showLbl, false, false, 32)
								}),
							)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return industrialInput(gtx, th, &h.confirmEd, "Confirm passphrase", 32)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layoutStrengthBar(gtx, th, score, strengthLbl, strengthTone)
						}),
					)
					if valErr != nil && strings.TrimSpace(name) != "" {
						form = append(form,
							layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return statusBanner(gtx, th, valErr.Error(), components.ToneCaution)
							}),
						)
					}
				}

				if createErr != "" {
					form = append(form,
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return statusBanner(gtx, th, createErr, components.ToneCritical)
						}),
					)
				} else if statusMsg != "" {
					form = append(form,
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return statusBanner(gtx, th, statusMsg, components.ToneAccent)
						}),
					)
				}

				form = append(form,
					layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						bgtx := gtx
						bgtx.Constraints.Min.X = gtx.Constraints.Max.X
						return industrialButton(bgtx, th, &h.createBtn, btnLbl, true, !canCreate, 34)
					}),
				)
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, form...)
			})
		}),
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (h *Hub) layoutStatusBar(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	barH := gtx.Dp(unit.Dp(24))
	totalW := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(totalW, barH)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(totalW, 1)}.Op())

	extLabel := "Vault: AES-256-GCM"
	if h.cfg.FileExt != "" {
		extLabel = "Format: " + h.cfg.FileExt
	}
	return components.HRow(gtx, barH, 0,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.StatusCell(gtx, th, h.cfg.AppName+" "+h.cfg.Subtitle, th.Pal.AccentPrimary)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.StatusCell(gtx, th, extLabel, color.NRGBA{})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 0)}
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.StatusCell(gtx, th, "Units: "+th.Units.String(), color.NRGBA{})
		}),
	)
}

func layoutRailItem(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, label, meta string, active bool, onClick func()) layout.Dimensions {
	for clk.Clicked(gtx) {
		if onClick != nil {
			onClick()
		}
	}
	h := gtx.Dp(unit.Dp(34))
	w := gtx.Constraints.Max.X
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		rect := image.Rect(0, 0, w, h)
		if active {
			paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(rect).Op())
			paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(3, h)}.Op())
		} else if clk.Hovered() {
			paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(rect).Op())
		}
		return components.HRow(gtx, h, unit.Dp(12),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, label)
				lbl.TextSize = unit.Sp(12.5)
				lbl.MaxLines = 1
				if active {
					lbl.Font.Weight = font.SemiBold
					lbl.Color = th.Pal.TextPrimary
				} else {
					lbl.Color = th.Pal.TextSecondary
				}
				return components.CenteredLabel(gtx, h, layout.W, lbl)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, meta)
				lbl.TextSize = unit.Sp(12)
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextMuted
				return components.CenteredLabel(gtx, h, layout.E, lbl)
			}),
		)
	})
}

func layoutProjectRow(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, idx int, entry ProjectEntry, selected bool) layout.Dimensions {
	rowH := gtx.Dp(unit.Dp(42))
	w := gtx.Constraints.Max.X
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg := th.Pal.BgPanel
		if idx%2 == 1 {
			bg = th.Pal.BgRowAlt
		}
		if selected {
			bg = th.Pal.BgSelection
		} else if clk.Hovered() {
			bg = th.Pal.BgHover
		}
		paint.FillShape(gtx.Ops, bg, clip.Rect{Max: image.Pt(w, rowH)}.Op())
		if selected {
			paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(2, rowH)}.Op())
		}
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, rowH-1), Max: image.Pt(w, rowH)}.Op())

		meta := FormatBytes(entry.SizeBytes)
		if !entry.Modified.IsZero() {
			meta = entry.Modified.Format("2006-01-02") + " · " + meta
		}
		cols := []layout.FlexChild{
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, entry.Name)
						lbl.TextSize = unit.Sp(13)
						lbl.Font.Weight = font.SemiBold
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextPrimary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, ShortenPath(entry.Path, 56))
						lbl.TextSize = unit.Sp(11.5)
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextMuted
						return lbl.Layout(gtx)
					}),
				)
			}),
		}
		if entry.Encrypted {
			cols = append(cols,
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.Badge(gtx, th, "VAULT", components.ToneAccent)
				}),
			)
		}
		cols = append(cols,
			layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, meta)
				lbl.TextSize = unit.Sp(11.5)
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextSecondary
				return components.CenteredLabel(gtx, rowH, layout.E, lbl)
			}),
		)
		return components.HRow(gtx, rowH, unit.Dp(12), cols...)
	})
}

func layoutTemplateCard(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, card TemplateCard, selected bool) layout.Dimensions {
	w := gtx.Constraints.Max.X
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		macro := op.Record(gtx.Ops)
		dims := layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(10), Bottom: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					hdrH := gtx.Dp(unit.Dp(20))
					cols := []layout.FlexChild{
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Body2(th.Mat, card.Title)
							lbl.TextSize = unit.Sp(13)
							lbl.Font.Weight = font.SemiBold
							lbl.MaxLines = 1
							lbl.Color = th.Pal.TextPrimary
							return components.CenteredLabel(gtx, hdrH, layout.W, lbl)
						}),
					}
					if card.Tag != "" {
						cols = append(cols, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.Badge(gtx, th, card.Tag, components.ToneNeutral)
						}))
					}
					return components.HRow(gtx, hdrH, 0, cols...)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, card.Description)
					lbl.TextSize = unit.Sp(12)
					lbl.Color = th.Pal.TextSecondary
					return lbl.Layout(gtx)
				}),
			)
		})
		call := macro.Stop()

		bg := th.Pal.BgPanel
		if selected {
			bg = th.Pal.BgSelection
		} else if clk.Hovered() {
			bg = th.Pal.BgHover
		}
		box := image.Rect(0, 0, w, dims.Size.Y)
		paint.FillShape(gtx.Ops, bg, clip.Rect(box).Op())
		if selected {
			paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(2, dims.Size.Y)}.Op())
		}
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, dims.Size.Y-1), Max: image.Pt(w, dims.Size.Y)}.Op())
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: box.Max}
	})
}

func formFieldLabel(gtx layout.Context, th *theme.Theme, text string) layout.Dimensions {
	lbl := material.Body2(th.Mat, text)
	lbl.TextSize = unit.Sp(12)
	lbl.Font.Weight = font.SemiBold
	lbl.MaxLines = 1
	lbl.Color = th.Pal.TextSecondary
	return lbl.Layout(gtx)
}

func industrialCheckbox(gtx layout.Context, th *theme.Theme, b *widget.Bool, label string) layout.Dimensions {
	rowH := gtx.Dp(unit.Dp(24))
	boxSz := gtx.Dp(unit.Dp(15))
	return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return components.HRow(gtx, rowH, 0,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				rect := image.Rect(0, 0, boxSz, boxSz)
				bg := th.Pal.BgCanvas
				border := th.Pal.BorderStrong
				if b.Value {
					bg = th.Pal.AccentPrimary
					border = th.Pal.AccentPrimary
				}
				rr := clip.UniformRRect(rect, gtx.Dp(unit.Dp(1)))
				paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
				paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
				if b.Value {
					s := float32(boxSz)
					var p clip.Path
					p.Begin(gtx.Ops)
					p.MoveTo(f32.Pt(s*0.20, s*0.52))
					p.LineTo(f32.Pt(s*0.42, s*0.74))
					p.LineTo(f32.Pt(s*0.82, s*0.26))
					paint.FillShape(gtx.Ops, th.Mat.ContrastFg, clip.Stroke{Path: p.End(), Width: 1.8}.Op())
				}
				return layout.Dimensions{Size: rect.Max}
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, label)
				lbl.TextSize = unit.Sp(12.5)
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextPrimary
				return components.CenteredLabel(gtx, rowH, layout.W, lbl)
			}),
		)
	})
}

func drawVHairline(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	sz := image.Pt(1, gtx.Constraints.Max.Y)
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: sz}.Op())
	return layout.Dimensions{Size: sz}
}

func drawHHairline(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	sz := image.Pt(gtx.Constraints.Max.X, 1)
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: sz}.Op())
	return layout.Dimensions{Size: sz}
}

func layoutEmptyRow(gtx layout.Context, th *theme.Theme, msg string) layout.Dimensions {
	w := gtx.Constraints.Max.X
	macro := op.Record(gtx.Ops)
	dims := layout.UniformInset(unit.Dp(14)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Body2(th.Mat, msg)
		lbl.TextSize = unit.Sp(12.5)
		lbl.Color = th.Pal.TextSecondary
		return lbl.Layout(gtx)
	})
	call := macro.Stop()
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(w, dims.Size.Y)}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: image.Pt(w, dims.Size.Y)}
}

func industrialInput(gtx layout.Context, th *theme.Theme, ed *widget.Editor, hint string, heightDp int) layout.Dimensions {
	h := gtx.Dp(unit.Dp(heightDp))
	w := gtx.Constraints.Max.X
	bg := th.Pal.BgCanvas
	border := th.Pal.BorderSubtle
	if gtx.Focused(ed) {
		border = th.Pal.AccentPrimary
	}
	rad := gtx.Dp(unit.Dp(2))
	rect := image.Rect(0, 0, w, h)
	rr := clip.UniformRRect(rect, rad)
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())

	egtx := gtx
	egtx.Constraints.Min = image.Pt(w, 0)
	egtx.Constraints.Max = image.Pt(w, h)
	cStack := clip.Rect(rect).Push(gtx.Ops)
	layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(egtx, func(gtx layout.Context) layout.Dimensions {
		return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			e := material.Editor(th.Mat, ed, hint)
			e.TextSize = unit.Sp(12.5)
			e.Color = th.Pal.TextPrimary
			e.HintColor = th.Pal.TextMuted
			return e.Layout(gtx)
		})
	})
	cStack.Pop()
	return layout.Dimensions{Size: rect.Max}
}

func industrialButton(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, label string, primary, disabled bool, heightDp int) layout.Dimensions {
	h := gtx.Dp(unit.Dp(heightDp))
	rad := gtx.Dp(unit.Dp(2))
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg := th.Pal.BgElevated
		fg := th.Pal.TextPrimary
		border := th.Pal.BorderStrong
		if primary {
			bg = th.Pal.AccentPrimary
			fg = th.Mat.ContrastFg
			border = th.Pal.AccentPrimary
		} else if clk.Hovered() && !disabled {
			bg = th.Pal.BgHover
		}
		if disabled {
			bg = th.Pal.BgPanel
			fg = th.Pal.TextMuted
			border = th.Pal.BorderSubtle
		}

		macro := op.Record(gtx.Ops)
		igtx := gtx
		igtx.Constraints.Min = image.Pt(gtx.Constraints.Min.X, 0)
		igtx.Constraints.Max.Y = h
		dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(igtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, label)
			lbl.TextSize = unit.Sp(12.5)
			lbl.Font.Weight = font.SemiBold
			lbl.MaxLines = 1
			lbl.Color = fg
			return components.CenteredLabel(gtx, h, layout.Center, lbl)
		})
		call := macro.Stop()

		w := max(dims.Size.X, gtx.Constraints.Min.X)
		rect := image.Rect(0, 0, w, h)
		rr := clip.UniformRRect(rect, rad)
		paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
		paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: rect.Max}
	})
}

func layoutStrengthBar(gtx layout.Context, th *theme.Theme, score int, label string, tone components.Tone) layout.Dimensions {
	_, fg := components.ToneColors(th, tone)
	barH := gtx.Dp(unit.Dp(5))
	rowH := gtx.Dp(unit.Dp(18))
	return components.HRow(gtx, rowH, 0,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			segs := make([]layout.FlexChild, 0, 4)
			for i := 1; i <= 4; i++ {
				segIdx := i
				rightPad := unit.Dp(4)
				if segIdx == 4 {
					rightPad = 0
				}
				segs = append(segs, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Right: rightPad}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						col := th.Pal.BorderSubtle
						if segIdx <= score {
							col = fg
						}
						w := max(gtx.Constraints.Max.X, 1)
						paint.FillShape(gtx.Ops, col, clip.Rect{Max: image.Pt(w, barH)}.Op())
						return layout.Dimensions{Size: image.Pt(w, barH)}
					})
				}))
			}
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, segs...)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, label)
			lbl.TextSize = unit.Sp(11.5)
			lbl.Font.Weight = font.SemiBold
			lbl.MaxLines = 1
			lbl.Color = fg
			return components.CenteredLabel(gtx, rowH, layout.E, lbl)
		}),
	)
}

func statusBanner(gtx layout.Context, th *theme.Theme, text string, tone components.Tone) layout.Dimensions {
	bg, borderCol, accent, fg := components.IndustrialToneStyle(th, tone)
	rad := gtx.Dp(unit.Dp(2))
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Body2(th.Mat, text)
		lbl.TextSize = unit.Sp(12)
		lbl.Font.Weight = font.Medium
		lbl.Color = fg
		return lbl.Layout(gtx)
	})
	call := macro.Stop()

	rect := image.Rect(0, 0, max(dims.Size.X, gtx.Constraints.Max.X), dims.Size.Y)
	rr := clip.UniformRRect(rect, rad)
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	if accent.A > 0 && rect.Dy() > 2 {
		barW := max(3, gtx.Dp(unit.Dp(3)))
		paint.FillShape(gtx.Ops, accent, clip.Rect{Min: image.Pt(1, 1), Max: image.Pt(1+barW, rect.Max.Y-1)}.Op())
	}
	paint.FillShape(gtx.Ops, borderCol, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: rect.Max}
}
