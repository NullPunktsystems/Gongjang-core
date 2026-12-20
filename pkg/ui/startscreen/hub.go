package startscreen

import (
	"fmt"
	"image"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/pointer"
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

// Hub section indices.
const (
	SectionProjects   = 0
	SectionTemplates  = 1
	SectionNewProject = 2
)

const (
	hubPanelRadius   = unit.Dp(16)
	hubControlRadius = unit.Dp(10)
	hubRowRadius     = unit.Dp(10)
	narrowStageDp    = 760
)

// Hub renders the domain-agnostic industrial Project Hub, right-click project
// management menu (open, rename, duplicate, reveal, delete), and encrypted
// vault unlock/lock flows in native Gio.
type Hub struct {
	cfg Config

	// Retained Gio editors (never constructed inside Layout).
	filterEd       widget.Editor
	nameEd         widget.Editor
	passEd         widget.Editor
	confirmEd      widget.Editor
	unlockPassEd   widget.Editor
	renameEd       widget.Editor
	modalPassEd    widget.Editor
	modalConfirmEd widget.Editor

	// Retained interactive controls.
	tabClicks         [3]widget.Clickable
	templatePickerBtn widget.Clickable
	refreshBtn        widget.Clickable
	openFileBtn       widget.Clickable
	themeBtn          widget.Clickable
	blankBtn          widget.Clickable
	createBtn         widget.Clickable
	showPassBtn       widget.Clickable
	showUnlockPassBtn widget.Clickable
	showModalPassBtn  widget.Clickable
	unlockBtn         widget.Clickable
	cancelUnlockBtn   widget.Clickable
	renameSaveBtn     widget.Clickable
	renameCancelBtn   widget.Clickable
	deleteModal       components.ConfirmModal
	ctxOutsideTag     uint8
	ctxCardTag        uint8
	ctxOpenBtn        widget.Clickable
	ctxRenameBtn      widget.Clickable
	ctxDuplicateBtn   widget.Clickable
	ctxRevealBtn      widget.Clickable
	ctxDeleteBtn      widget.Clickable
	modalApplyBtn     widget.Clickable
	modalCancelBtn    widget.Clickable
	modalBackdropBtn  widget.Clickable
	encryptCheck      widget.Bool

	projectList   widget.List
	templateList  widget.List
	inspectorList widget.List
	rowClicks     []widget.Clickable
	rowMoreClicks []widget.Clickable
	rowPtrTags    []*uint8
	tmplClicks    []widget.Clickable

	rootPtrTag uint8
	lastPtrPos f32.Point

	activeSection      atomic.Int32
	busy               atomic.Bool
	showPassword       bool
	showUnlockPassword bool
	showModalPassword  bool

	mu                 sync.Mutex
	projects           []ProjectEntry
	selectedTemplateID string
	ctxMenuTarget      *ProjectEntry
	ctxMenuPos         image.Point
	renameTarget       *ProjectEntry
	renameErr          string
	renameNeedFocus    bool
	deleteTarget       *ProjectEntry
	deleteErr          string
	unlockTarget       *ProjectEntry
	unlockErr          string
	unlockStatus       string
	unlockNeedFocus    bool
	pendingClearUnlock bool
	lockModalOpen      bool
	lockTarget         ProjectEntry
	lockIsEncrypted    bool
	lockNeedFocus      bool
	modalErr           string
	createErr          string
	actionErr          string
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
		tmplClicks:    make([]widget.Clickable, len(cfg.Templates)),
	}
	if len(cfg.Templates) > 0 {
		h.selectedTemplateID = cfg.Templates[0].ID
	}
	for _, ed := range []*widget.Editor{
		&h.filterEd, &h.nameEd, &h.passEd, &h.confirmEd,
		&h.unlockPassEd, &h.renameEd, &h.modalPassEd, &h.modalConfirmEd,
	} {
		ed.SingleLine = true
	}
	for _, ed := range []*widget.Editor{
		&h.nameEd, &h.passEd, &h.confirmEd, &h.unlockPassEd,
		&h.renameEd, &h.modalPassEd, &h.modalConfirmEd,
	} {
		ed.Submit = true
	}
	for _, ed := range []*widget.Editor{
		&h.passEd, &h.confirmEd, &h.unlockPassEd, &h.modalPassEd, &h.modalConfirmEd,
	} {
		ed.Mask = '•'
	}
	return h
}

// SetProjects replaces the recent projects list shown in the hub.
func (h *Hub) SetProjects(entries []ProjectEntry) {
	cp := make([]ProjectEntry, len(entries))
	copy(cp, entries)
	h.mu.Lock()
	h.projects = cp
	h.ensureRowSlotsLocked(len(cp))
	h.mu.Unlock()
}

func (h *Hub) ensureRowSlotsLocked(n int) {
	if len(h.rowClicks) < n {
		h.rowClicks = append(h.rowClicks, make([]widget.Clickable, n-len(h.rowClicks))...)
	}
	if len(h.rowMoreClicks) < n {
		h.rowMoreClicks = append(h.rowMoreClicks, make([]widget.Clickable, n-len(h.rowMoreClicks))...)
	}
	for len(h.rowPtrTags) < n {
		tag := new(uint8)
		h.rowPtrTags = append(h.rowPtrTags, tag)
	}
}

// Projects returns a snapshot of the current project list.
func (h *Hub) Projects() []ProjectEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]ProjectEntry, len(h.projects))
	copy(out, h.projects)
	return out
}

// SetActiveSection switches between SectionProjects, SectionTemplates, and SectionNewProject.
func (h *Hub) SetActiveSection(section int) {
	if section < SectionProjects || section > SectionNewProject {
		section = SectionProjects
	}
	h.activeSection.Store(int32(section))
}

// ActiveSection returns the active browser section index.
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

// OpenContextMenu opens the floating context menu for entry at pos (Hub root coordinates).
func (h *Hub) OpenContextMenu(entry ProjectEntry, pos image.Point) {
	cp := entry
	h.mu.Lock()
	h.ctxMenuTarget = &cp
	h.ctxMenuPos = pos
	h.mu.Unlock()
}

// CloseContextMenu dismisses the floating project context menu.
func (h *Hub) CloseContextMenu() {
	h.mu.Lock()
	h.ctxMenuTarget = nil
	h.mu.Unlock()
}

// IsContextMenuOpen reports whether the floating project context menu is open.
func (h *Hub) IsContextMenuOpen() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ctxMenuTarget != nil
}

// OpenRenamePrompt opens the inline Rename bar for entry.
func (h *Hub) OpenRenamePrompt(entry ProjectEntry) {
	cp := entry
	h.renameEd.SetText(entry.Name)
	h.mu.Lock()
	h.ctxMenuTarget = nil
	h.deleteTarget = nil
	h.deleteErr = ""
	h.unlockTarget = nil
	h.unlockErr = ""
	h.renameTarget = &cp
	h.renameErr = ""
	h.renameNeedFocus = true
	h.actionErr = ""
	h.mu.Unlock()
	h.activeSection.Store(SectionProjects)
}

// CloseRenamePrompt dismisses the inline Rename bar.
func (h *Hub) CloseRenamePrompt() {
	h.renameEd.SetText("")
	h.mu.Lock()
	h.renameTarget = nil
	h.renameErr = ""
	h.renameNeedFocus = false
	h.mu.Unlock()
}

// OpenDeletePrompt opens the centered permanent Delete confirmation modal for entry.
func (h *Hub) OpenDeletePrompt(entry ProjectEntry) {
	cp := entry
	h.mu.Lock()
	h.ctxMenuTarget = nil
	h.renameTarget = nil
	h.renameErr = ""
	h.unlockTarget = nil
	h.unlockErr = ""
	h.deleteTarget = &cp
	h.deleteErr = ""
	h.actionErr = ""
	h.mu.Unlock()
	h.activeSection.Store(SectionProjects)
}

// CloseDeletePrompt dismisses the centered permanent Delete confirmation modal.
func (h *Hub) CloseDeletePrompt() {
	h.mu.Lock()
	h.deleteTarget = nil
	h.deleteErr = ""
	h.mu.Unlock()
}

// IsDeletePromptOpen reports whether the centered permanent Delete confirmation modal is open.
func (h *Hub) IsDeletePromptOpen() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.deleteTarget != nil
}

// OpenUnlockPrompt opens the inline Vault Unlock strip for an encrypted project.
func (h *Hub) OpenUnlockPrompt(entry ProjectEntry, errMsg string) {
	cp := entry
	h.unlockPassEd.SetText("")
	h.mu.Lock()
	h.ctxMenuTarget = nil
	h.renameTarget = nil
	h.renameErr = ""
	h.deleteTarget = nil
	h.deleteErr = ""
	h.unlockTarget = &cp
	h.unlockErr = errMsg
	h.unlockStatus = ""
	h.unlockNeedFocus = true
	h.mu.Unlock()
	h.activeSection.Store(SectionProjects)
}

// CloseUnlockPrompt dismisses the inline Vault Unlock strip and wipes its passphrase buffer.
func (h *Hub) CloseUnlockPrompt() {
	h.unlockPassEd.SetText("")
	h.mu.Lock()
	h.unlockTarget = nil
	h.unlockErr = ""
	h.unlockStatus = ""
	h.unlockNeedFocus = false
	h.pendingClearUnlock = false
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
	h.renameEd.SetText("")
}

// HasDraftSecrets reports whether any passphrase editor still holds text.
func (h *Hub) HasDraftSecrets() bool {
	return h.passEd.Text() != "" ||
		h.confirmEd.Text() != "" ||
		h.unlockPassEd.Text() != "" ||
		h.modalPassEd.Text() != "" ||
		h.modalConfirmEd.Text() != ""
}

// Layout renders the centered industrial Project Hub with top bar, workspace stage,
// status bar, passive pointer tracking, and floating right-click context menu.
func (h *Hub) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}

	h.mu.Lock()
	clearUnlock := h.pendingClearUnlock
	h.pendingClearUnlock = false
	h.mu.Unlock()
	if clearUnlock {
		h.unlockPassEd.SetText("")
	}
	if h.busy.Load() {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(50 * time.Millisecond)})
	}

	// Drain passive root pointer position so right-click and overflow menus
	// anchor cleanly at the cursor in Hub root coordinates.
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &h.rootPtrTag,
			Kinds:  pointer.Move | pointer.Press,
		})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok {
			h.lastPtrPos = pe.Position
		}
	}

	// Process outside-click dismissal BEFORE child rows/buttons so a secondary
	// press on another project row closes the old menu first and lets the row's
	// own press handler open the new menu on the same frame.
	if h.IsContextMenuOpen() {
		for {
			ev, ok := gtx.Event(pointer.Filter{
				Target: &h.ctxOutsideTag,
				Kinds:  pointer.Press,
			})
			if !ok {
				break
			}
			if pe, ok := ev.(pointer.Event); ok && pe.Kind == pointer.Press {
				h.CloseContextMenu()
			}
		}
	}

	return layout.Stack{}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, th.Pal.BgWindow, clip.Rect{Max: gtx.Constraints.Max}.Op())
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return h.layoutTitleBar(gtx, th)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return h.layoutWorkspaceStage(gtx, th)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return h.layoutStatusBar(gtx, th)
				}),
			)
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			rect := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
			pass := pointer.PassOp{}.Push(gtx.Ops)
			event.Op(gtx.Ops, &h.rootPtrTag)
			pass.Pop()
			rect.Pop()
			return h.layoutContextMenuOverlay(gtx, th)
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return h.layoutDeleteModal(gtx, th)
		}),
	)
}

func (h *Hub) layoutTitleBar(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	barH := gtx.Dp(unit.Dp(44))
	totalW := gtx.Constraints.Max.X
	winDp := float32(totalW) / max(gtx.Metric.PxPerDp, 1)
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(totalW, barH)}.Op())

	compact := winDp < 560
	medium := winDp < 700

	themeLabel := "Daylight"
	if !th.Dark {
		themeLabel = "Dark"
	} else if compact {
		themeLabel = "Light"
	}
	blankLabel := "Blank Workspace"
	if compact || medium {
		blankLabel = "Blank"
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

	padX := unit.Dp(14)
	if compact {
		padX = unit.Dp(10)
	}

	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if h.cfg.AppIcon != nil {
				iconSz := gtx.Dp(unit.Dp(22))
				yOff := max(0, (barH-iconSz)/2)
				st := op.Offset(image.Pt(0, yOff)).Push(gtx.Ops)
				igtx := gtx
				igtx.Constraints = layout.Exact(image.Pt(iconSz, iconSz))
				h.cfg.AppIcon(igtx, iconSz)
				st.Pop()
				return layout.Dimensions{Size: image.Pt(iconSz, barH)}
			}
			markW := max(3, gtx.Dp(unit.Dp(3)))
			markH := gtx.Dp(unit.Dp(18))
			yOff := (barH - markH) / 2
			paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{
				Min: image.Pt(0, yOff),
				Max: image.Pt(markW, yOff+markH),
			}.Op())
			return layout.Dimensions{Size: image.Pt(markW, barH)}
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, strings.ToUpper(h.cfg.AppName))
			lbl.TextSize = unit.Sp(14)
			lbl.Font.Weight = font.Bold
			lbl.MaxLines = 1
			lbl.Color = th.Pal.TextPrimary
			return components.CenteredLabel(gtx, barH, layout.W, lbl)
		}),
	}
	if !compact {
		children = append(children,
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
		)
	}
	children = append(children,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 0)}
		}),
	)
	if h.cfg.HeaderRight != nil {
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return h.cfg.HeaderRight(gtx, th)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
		)
	}
	children = append(children,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return industrialButton(gtx, th, &h.themeBtn, themeLabel, false, false, 28)
		}),
	)
	if h.cfg.OnBlankWorkspace != nil {
		children = append(children,
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return industrialButton(gtx, th, &h.blankBtn, blankLabel, false, h.busy.Load(), 28)
			}),
		)
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HRow(gtx, barH, padX, children...)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return drawHHairline(gtx, th)
		}),
	)
}

func (h *Hub) layoutWorkspaceStage(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	availW := gtx.Constraints.Max.X
	winDp := float32(availW) / max(gtx.Metric.PxPerDp, 1)
	if winDp < narrowStageDp {
		return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(10), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return h.layoutNarrowBody(gtx, th)
		})
	}

	padX := unit.Dp(20)
	padY := unit.Dp(16)
	if winDp >= 1200 {
		padX = unit.Dp(28)
		padY = unit.Dp(20)
	}

	return layout.Inset{Top: padY, Bottom: padY, Left: padX, Right: padX}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		maxStageW := gtx.Dp(unit.Dp(1140))
		maxStageH := gtx.Dp(unit.Dp(680))
		stageW := min(gtx.Constraints.Max.X, maxStageW)
		stageH := min(gtx.Constraints.Max.Y, maxStageH)
		cgtx := gtx
		cgtx.Constraints.Min = gtx.Constraints.Max
		return layout.Center.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
			sgtx := gtx
			sgtx.Constraints.Min = image.Pt(stageW, stageH)
			sgtx.Constraints.Max = image.Pt(stageW, stageH)

			rightPx := gtx.Dp(unit.Dp(320))
			if winDp >= 1100 {
				rightPx = gtx.Dp(unit.Dp(352))
			}

			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Start}.Layout(sgtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					bgtx := gtx
					bgtx.Constraints.Min.Y = stageH
					bgtx.Constraints.Max.Y = stageH
					return h.layoutBrowserCard(bgtx, th, false)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(14)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					rgtx := gtx
					rgtx.Constraints.Min = image.Pt(rightPx, 0)
					rgtx.Constraints.Max = image.Pt(rightPx, stageH)
					return h.layoutNewProjectCard(rgtx, th)
				}),
			)
		})
	})
}

func (h *Hub) layoutNarrowBody(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	return h.layoutBrowserCard(gtx, th, true)
}

func (h *Hub) layoutBrowserCard(gtx layout.Context, th *theme.Theme, includeNewTab bool) layout.Dimensions {
	w := gtx.Constraints.Max.X
	minH := gtx.Constraints.Min.Y
	maxH := gtx.Constraints.Max.Y

	h.mu.Lock()
	projCount := len(h.projects)
	h.mu.Unlock()
	active := h.ActiveSection()
	if !includeNewTab && active == SectionNewProject {
		active = SectionProjects
	}

	igtx := gtx
	igtx.Constraints.Min = image.Pt(w, minH)
	igtx.Constraints.Max = image.Pt(w, maxH)
	return industrialPanel(igtx, th, false, func(gtx layout.Context) layout.Dimensions {
		rows := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return h.layoutBrowserHeader(gtx, th, projCount, len(h.cfg.Templates), active, includeNewTab)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return drawHHairline(gtx, th)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				switch active {
				case SectionTemplates:
					return h.layoutTemplatesView(gtx, th)
				case SectionNewProject:
					return h.inspectorList.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
						return h.layoutNewProjectForm(gtx, th)
					})
				default:
					return h.layoutProjectsView(gtx, th)
				}
			}),
		}
		if active != SectionNewProject {
			rows = append(rows,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return drawHHairline(gtx, th)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return h.layoutBrowserFooter(gtx, th)
				}),
			)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}

func (h *Hub) layoutBrowserHeader(gtx layout.Context, th *theme.Theme, projCount, tmplCount, active int, includeNewTab bool) layout.Dimensions {
	w := gtx.Constraints.Max.X
	wDp := float32(w) / max(gtx.Metric.PxPerDp, 1)

	for h.refreshBtn.Clicked(gtx) {
		if h.cfg.OnRefresh != nil {
			h.SetProjects(h.cfg.OnRefresh())
			h.mu.Lock()
			h.actionErr = ""
			h.mu.Unlock()
		}
	}
	for h.openFileBtn.Clicked(gtx) {
		if h.cfg.OnOpenFile != nil {
			h.cfg.OnOpenFile()
		}
	}

	hasOpenFile := h.cfg.OnOpenFile != nil
	tabLabels := []string{
		fmt.Sprintf("Projects (%d)", projCount),
		fmt.Sprintf("Templates (%d)", tmplCount),
	}
	if includeNewTab {
		if wDp < 440 {
			tabLabels = []string{
				fmt.Sprintf("Projects (%d)", projCount),
				"Templates",
				"New",
			}
		} else {
			tabLabels = append(tabLabels, "New Project")
		}
	}

	openLabel := "Open File..."
	if wDp < 480 {
		openLabel = "Open..."
	}

	// On New Project tab (narrow mode), only show the tab strip so the form gets maximum space.
	if includeNewTab && active == SectionNewProject {
		rowH := gtx.Dp(unit.Dp(40))
		return components.HRow(gtx, rowH, unit.Dp(12),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layoutHubTabs(gtx, th, tabLabels, active, h.tabClicks[:len(tabLabels)], func(idx int) {
					h.SetActiveSection(idx)
				})
			}),
		)
	}

	// Wide single-row toolbar when there is guaranteed room for tabs + filter + actions without clipping.
	if !includeNewTab && wDp >= 640 {
		barH := gtx.Dp(unit.Dp(46))
		filterW := min(gtx.Dp(unit.Dp(210)), max(gtx.Dp(unit.Dp(130)), w-gtx.Dp(unit.Dp(470))))
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layoutHubTabs(gtx, th, tabLabels, active, h.tabClicks[:len(tabLabels)], func(idx int) {
					h.SetActiveSection(idx)
				})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 0)}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				egtx := gtx
				egtx.Constraints.Min.X = filterW
				egtx.Constraints.Max.X = filterW
				return industrialInput(egtx, th, &h.filterEd, "Filter...", 30)
			}),
		}
		if hasOpenFile {
			children = append(children,
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return industrialButton(gtx, th, &h.openFileBtn, openLabel, false, false, 30)
				}),
			)
		}
		children = append(children,
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return industrialButton(gtx, th, &h.refreshBtn, "Refresh", false, h.cfg.OnRefresh == nil, 30)
			}),
		)
		return components.HRow(gtx, barH, unit.Dp(14), children...)
	}

	// Medium & narrow 2-row responsive toolbar so Refresh & Open File NEVER clip.
	row1H := gtx.Dp(unit.Dp(40))
	row2H := gtx.Dp(unit.Dp(40))
	padX := unit.Dp(12)
	row2 := []layout.FlexChild{
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return industrialInput(gtx, th, &h.filterEd, "Filter...", 28)
		}),
	}
	if hasOpenFile {
		row2 = append(row2,
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return industrialButton(gtx, th, &h.openFileBtn, openLabel, false, false, 28)
			}),
		)
	}
	row2 = append(row2,
		layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return industrialButton(gtx, th, &h.refreshBtn, "Refresh", false, h.cfg.OnRefresh == nil, 28)
		}),
	)

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HRow(gtx, row1H, padX,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layoutHubTabs(gtx, th, tabLabels, active, h.tabClicks[:len(tabLabels)], func(idx int) {
						h.SetActiveSection(idx)
					})
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HRow(gtx, row2H, padX, row2...)
		}),
	)
}

func (h *Hub) layoutBrowserFooter(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	barH := gtx.Dp(unit.Dp(32))
	wDp := float32(gtx.Constraints.Max.X) / max(gtx.Metric.PxPerDp, 1)

	maxPathRunes := 52
	if wDp < 460 {
		maxPathRunes = max(18, int(wDp/8))
	}
	leftTxt := "Local workspace storage"
	if strings.TrimSpace(h.cfg.StorageDir) != "" {
		leftTxt = ShortenPath(h.cfg.StorageDir, maxPathRunes)
	}
	rightTxt := "Click to open · Right-click to manage"
	if h.ActiveSection() == SectionTemplates {
		rightTxt = "Select a template for New Project"
	}

	return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Bottom: unit.Dp(4), Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		innerH := max(1, barH-gtx.Dp(unit.Dp(8)))
		cols := []layout.FlexChild{
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, leftTxt)
				lbl.TextSize = unit.Sp(11.5)
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextMuted
				return components.CenteredLabel(gtx, innerH, layout.W, lbl)
			}),
		}
		if wDp >= 460 {
			cols = append(cols,
				layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, rightTxt)
					lbl.TextSize = unit.Sp(11.5)
					lbl.MaxLines = 1
					lbl.Color = th.Pal.TextMuted
					return components.CenteredLabel(gtx, innerH, layout.E, lbl)
				}),
			)
		}
		return components.HRow(gtx, innerH, 0, cols...)
	})
}

func (h *Hub) layoutProjectsView(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	h.mu.Lock()
	all := make([]ProjectEntry, len(h.projects))
	copy(all, h.projects)
	var unlockTarget, renameTarget, deleteTarget, ctxTarget *ProjectEntry
	if h.unlockTarget != nil {
		cp := *h.unlockTarget
		unlockTarget = &cp
	}
	if h.renameTarget != nil {
		cp := *h.renameTarget
		renameTarget = &cp
	}
	if h.deleteTarget != nil {
		cp := *h.deleteTarget
		deleteTarget = &cp
	}
	if h.ctxMenuTarget != nil {
		cp := *h.ctxMenuTarget
		ctxTarget = &cp
	}
	unlockErr := h.unlockErr
	renameErr := h.renameErr
	actionErr := h.actionErr
	filtered := FilterProjects(all, h.filterEd.Text())
	h.ensureRowSlotsLocked(len(filtered))
	h.mu.Unlock()

	rows := make([]layout.FlexChild, 0, 5)
	if renameTarget != nil {
		rows = append(rows,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return h.layoutRenameStrip(gtx, th, *renameTarget, renameErr)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return drawHHairline(gtx, th)
			}),
		)
	} else if actionErr != "" {
		rows = append(rows,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(14), Top: unit.Dp(10), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return statusBanner(gtx, th, actionErr, components.ToneCritical)
				})
			}),
		)
	}

	rows = append(rows, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
		if len(filtered) == 0 {
			title := "No projects yet"
			sub := "Create a project on the right or launch a Blank Workspace."
			if strings.TrimSpace(h.filterEd.Text()) != "" {
				title = "No matching projects"
				sub = "Try clearing or shortening your search filter."
			}
			return layoutEmptyState(gtx, th, title, sub)
		}
		return h.projectList.Layout(gtx, len(filtered), func(gtx layout.Context, idx int) layout.Dimensions {
			entry := filtered[idx]
			clk := &h.rowClicks[idx]
			moreClk := &h.rowMoreClicks[idx]
			ptrTag := h.rowPtrTags[idx]

			for {
				ev, ok := gtx.Event(pointer.Filter{
					Target: ptrTag,
					Kinds:  pointer.Press,
				})
				if !ok {
					break
				}
				if pe, ok := ev.(pointer.Event); ok && pe.Buttons.Contain(pointer.ButtonSecondary) {
					h.OpenContextMenu(entry, h.lastPtrPos.Round())
				}
			}

			for moreClk.Clicked(gtx) {
				h.OpenContextMenu(entry, h.lastPtrPos.Round())
			}
			for clk.Clicked(gtx) {
				h.CloseContextMenu()
				h.handleProjectClick(entry)
			}

			selected := (unlockTarget != nil && unlockTarget.Path == entry.Path) ||
				(renameTarget != nil && renameTarget.Path == entry.Path) ||
				(deleteTarget != nil && deleteTarget.Path == entry.Path) ||
				(ctxTarget != nil && ctxTarget.Path == entry.Path)
			return layoutProjectRow(gtx, th, clk, moreClk, ptrTag, idx, entry, selected, h.hasAnyManageActions())
		})
	}))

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

func (h *Hub) hasAnyManageActions() bool {
	return h.cfg.OnOpenLocal != nil ||
		h.cfg.OnRenameProject != nil ||
		h.cfg.OnDuplicateProject != nil ||
		h.cfg.OnRevealProject != nil ||
		h.cfg.OnDeleteProject != nil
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
	h.startAsyncOpenLocal(entry)
}

func (h *Hub) layoutTemplatesView(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	filtered := FilterTemplates(h.cfg.Templates, h.filterEd.Text())
	if len(h.tmplClicks) < len(filtered) {
		h.tmplClicks = append(h.tmplClicks, make([]widget.Clickable, len(filtered)-len(h.tmplClicks))...)
	}
	selectedID := h.SelectedTemplateID()

	if len(filtered) == 0 {
		return layoutEmptyState(gtx, th, "No matching templates", "Clear the search filter to see all available templates.")
	}
	return h.templateList.Layout(gtx, len(filtered), func(gtx layout.Context, idx int) layout.Dimensions {
		card := filtered[idx]
		clk := &h.tmplClicks[idx]
		for clk.Clicked(gtx) {
			h.SelectTemplate(card.ID)
		}
		return layoutTemplateCard(gtx, th, clk, card, card.ID == selectedID)
	})
}
