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
	SectionProjects  = 0
	SectionTemplates = 1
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
	tabClicks         [2]widget.Clickable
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
	narrowList    widget.List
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
		narrowList:    widget.List{List: layout.List{Axis: layout.Vertical}},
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

// SetActiveSection switches between SectionProjects and SectionTemplates.
func (h *Hub) SetActiveSection(section int) {
	if section < SectionProjects || section > SectionTemplates {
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
	barH := gtx.Dp(unit.Dp(48))
	totalW := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgWindow, clip.Rect{Max: image.Pt(totalW, barH)}.Op())

	themeLabel := "Daylight"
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
			if h.cfg.AppIcon != nil {
				iconSz := gtx.Dp(unit.Dp(24))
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
		layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, strings.ToUpper(h.cfg.AppName))
			lbl.TextSize = unit.Sp(15)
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
	}
	if h.cfg.HeaderRight != nil {
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return h.cfg.HeaderRight(gtx, th)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		)
	}
	children = append(children,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.GlassSurface(gtx, th, components.GlassOpts{
				Radius:   th.RadiusPill,
				Clear:    true,
				NoShadow: true,
			}, func(gtx layout.Context) layout.Dimensions {
				items := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Button(gtx, th, &h.themeBtn, themeLabel, components.ButtonGhost, components.ButtonStandard, false, nil)
					}),
				}
				if h.cfg.OnBlankWorkspace != nil {
					items = append(items,
						layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.Button(gtx, th, &h.blankBtn, "Blank Workspace", components.ButtonGhost, components.ButtonStandard, false, nil, components.ButtonOpts{Disabled: h.busy.Load()})
						}),
					)
				}
				return layout.Inset{Left: unit.Dp(4), Right: unit.Dp(4), Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, items...)
				})
			})
		}),
	)
	return components.HRow(gtx, barH, unit.Dp(16), children...)
}

func (h *Hub) layoutWorkspaceStage(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	availW := gtx.Constraints.Max.X
	winDp := float32(availW) / max(gtx.Metric.PxPerDp, 1)
	if winDp < 860 {
		return layout.Inset{Top: unit.Dp(12), Bottom: unit.Dp(12), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return h.layoutNarrowBody(gtx, th)
		})
	}

	padX := unit.Dp(28)
	padY := unit.Dp(24)
	if winDp >= 1320 {
		padX = unit.Dp(36)
		padY = unit.Dp(28)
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

			rightPx := gtx.Dp(unit.Dp(348))
			if winDp >= 1200 {
				rightPx = gtx.Dp(unit.Dp(368))
			}

			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Start}.Layout(sgtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					bgtx := gtx
					bgtx.Constraints.Min.Y = stageH
					bgtx.Constraints.Max.Y = stageH
					return h.layoutBrowserCard(bgtx, th)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(20)}.Layout),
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
	return h.narrowList.Layout(gtx, 2, func(gtx layout.Context, idx int) layout.Dimensions {
		if idx == 0 {
			egtx := gtx
			egtx.Constraints.Min.Y = gtx.Dp(unit.Dp(280))
			egtx.Constraints.Max.Y = gtx.Dp(unit.Dp(380))
			return h.layoutBrowserCard(egtx, th)
		}
		return layout.Inset{Top: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return h.layoutNewProjectCard(gtx, th)
		})
	})
}

func (h *Hub) layoutBrowserCard(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	w := gtx.Constraints.Max.X
	minH := gtx.Constraints.Min.Y
	maxH := gtx.Constraints.Max.Y

	h.mu.Lock()
	projCount := len(h.projects)
	h.mu.Unlock()
	active := h.ActiveSection()

	igtx := gtx
	igtx.Constraints.Min = image.Pt(w, minH)
	igtx.Constraints.Max = image.Pt(w, maxH)
	return components.GlassSurface(igtx, th, components.GlassOpts{
		Radius: th.RadiusDock,
	}, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return h.layoutBrowserHeader(gtx, th, projCount, len(h.cfg.Templates), active)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if active == SectionTemplates {
					return h.layoutTemplatesView(gtx, th)
				}
				return h.layoutProjectsView(gtx, th)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return h.layoutBrowserFooter(gtx, th)
			}),
		)
	})
}

func (h *Hub) layoutBrowserHeader(gtx layout.Context, th *theme.Theme, projCount, tmplCount, active int) layout.Dimensions {
	barH := gtx.Dp(unit.Dp(54))
	w := gtx.Constraints.Max.X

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
	filterW := gtx.Dp(unit.Dp(200))
	if hasOpenFile {
		switch {
		case w < gtx.Dp(unit.Dp(540)):
			filterW = max(gtx.Dp(unit.Dp(90)), w/5)
		case w < gtx.Dp(unit.Dp(660)):
			filterW = max(gtx.Dp(unit.Dp(110)), w-gtx.Dp(unit.Dp(450)))
		}
	} else if w < gtx.Dp(unit.Dp(580)) {
		filterW = max(gtx.Dp(unit.Dp(110)), w/4)
	}

	tabLabels := []string{
		fmt.Sprintf("Projects (%d)", projCount),
		fmt.Sprintf("Templates (%d)", tmplCount),
	}
	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.SegmentedControl(gtx, th, tabLabels, active, h.tabClicks[:], components.SegmentedOpts{HeightDp: 32}, func(idx int) {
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
			return pillInput(egtx, th, &h.filterEd, "Filter...", 32)
		}),
	}
	if hasOpenFile {
		children = append(children,
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return industrialButton(gtx, th, &h.openFileBtn, "Open File...", false, false, 32)
			}),
		)
	}
	children = append(children,
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return industrialButton(gtx, th, &h.refreshBtn, "Refresh", false, h.cfg.OnRefresh == nil, 32)
		}),
	)

	return components.HRow(gtx, barH, unit.Dp(16), children...)
}

func (h *Hub) layoutBrowserFooter(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	barH := gtx.Dp(unit.Dp(40))

	leftTxt := "Local workspace storage"
	if strings.TrimSpace(h.cfg.StorageDir) != "" {
		leftTxt = ShortenPath(h.cfg.StorageDir, 52)
	}
	rightTxt := "Click to open · Right-click to manage"
	if h.ActiveSection() == SectionTemplates {
		rightTxt = "Select a template for New Project"
	}

	return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Bottom: unit.Dp(6), Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		innerH := max(1, barH-gtx.Dp(unit.Dp(10)))
		return components.HRow(gtx, innerH, 0,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, leftTxt)
				lbl.TextSize = unit.Sp(11.5)
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextMuted
				return components.CenteredLabel(gtx, innerH, layout.W, lbl)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, rightTxt)
				lbl.TextSize = unit.Sp(11.5)
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextMuted
				return components.CenteredLabel(gtx, innerH, layout.E, lbl)
			}),
		)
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
