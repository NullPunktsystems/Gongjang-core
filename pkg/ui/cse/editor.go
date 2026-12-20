package cse

import (
	"fmt"
	"image"
	"math"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// Config customizes labels, material tags, and visible chrome on Editor.
type Config struct {
	Title               string
	EmptyMessage        string
	StationEndLabels    [3]string // [first, middle, last], e.g. ["FWD", "MID", "AFT"]
	MaterialTags        []MaterialTag
	VertexCount         int
	ShowClose           bool
	ShowTopologyActions bool
}

// Callbacks bridges user interactions from Editor into a host CAD application.
// All callbacks are optional; when nil, Editor mutates its internal Sections slice.
type Callbacks struct {
	OnClose          func()
	OnStationChange  func(stationIdx int)
	OnPreview        func(stationIdx int, sec Section)
	OnCancelPreview  func()
	OnCommit         func(stationIdx int, sec Section, desc string)
	OnAddStation     func(stationIdx int)
	OnDeleteStation  func(stationIdx int)
	OnSplitStation   func(stationIdx int)
	OnExtrudeStation func(stationIdx int)
	OnVertexFocus    func(activeVert, hoverVert int)
	OnFocusChange    func(focused bool)
	OnUnderlayChange func(cfg UnderlayConfig)
}

// Editor implements a dockable, interactive 2D Cross-Section / Loop Editor
// Gio widget with X/Y mirroring, vertex drag/marquee selection, shape presets,
// straighten/merge/blend controls, station stepping, and panel material tags.
type Editor struct {
	cfg Config
	cb  Callbacks

	sections      []Section
	activeStation int

	list widget.List

	// Header & utility bar controls
	btnClose   widget.Clickable
	btnCopy    widget.Clickable
	btnPaste   widget.Clickable
	btnApply   widget.Clickable
	btnAuto    widget.Clickable
	autoApply  bool
	copiedSec  Section
	hasCopied  bool
	pendingSec *Section

	// Station stepper & mirror toggles
	btnPrevSta widget.Clickable
	btnNextSta widget.Clickable
	btnXMirror widget.Clickable
	btnYMirror widget.Clickable
	xMirror    bool
	yMirror    bool

	// Collapsible section headers (all open by default).
	secVertexClick   widget.Clickable
	secMaterialClick widget.Clickable
	secShapeClick    widget.Clickable
	secVertexOpen    bool
	secMaterialOpen  bool
	secShapeOpen     bool

	// Topology action buttons
	btnDelSeg  widget.Clickable
	btnSplit   widget.Clickable
	btnExtrude widget.Clickable

	// Shape selector, open half-shell & sliders
	shapeClicks [4]widget.Clickable
	btnOpenLoop widget.Clickable
	slWidth     widget.Float
	slHeight    widget.Float
	slStationX  widget.Float
	slOffsetY   widget.Float
	slCenterZ   widget.Float
	slRotateDeg widget.Float
	slExpTop    widget.Float
	slExpBot    widget.Float
	slSuperMN   widget.Float
	slArcStart  widget.Float
	slArcEnd    widget.Float

	// Vertex tools, material tags & neighbor blend
	selectedVerts     map[int]bool
	marqueeActive     bool
	marqueeStart      f32.Point
	marqueeCurrent    f32.Point
	btnStraighten     widget.Clickable
	btnMergeVerts     widget.Clickable
	btnInsertVert     widget.Clickable
	btnDelVerts       widget.Clickable
	btnClearSel       widget.Clickable
	matTagClicks      []widget.Clickable
	btnBlendNeighbors widget.Clickable
	curveModeClicks   [2]widget.Clickable
	btnHardCorner     widget.Clickable
	btnResetTangents  widget.Clickable
	underlay          underlayState

	// Active vertex numeric (Y, Z) inputs
	edVertY        widget.Editor
	edVertZ        widget.Editor
	edVertSyncSta  int
	edVertSyncIdx  int
	edVertSyncY    float64
	edVertSyncZ    float64
	edVertYFocused bool
	edVertZFocused bool

	// Interactive 2D canvas pointer & view state
	canvasTag         int
	focused           bool
	canvasHeightDp    int
	canvasSplitter    components.DragSplitter
	btnFit            widget.Clickable
	viewPxPerM        float64
	viewPanY          float64
	viewPanZ          float64
	viewInitialized   bool
	viewStationIdx    int
	panning           bool
	panStartScreen    f32.Point
	panStartY         float64
	panStartZ         float64
	dragVert          int
	dragTanVert       int
	dragTanOut        bool
	dragCanceled      bool
	hoverVert         int
	hoverTanVert      int
	hoverTanOut       bool
	hoverEdge         int
	activeVert        int
	lastClickTime     time.Time
	lastClickPos      f32.Point
	lastClickEdge     int
	dragPartners      MirrorPartners
	dragStartPts      [][2]float64
	dragMultiPartners map[int]MirrorPartners
	cursorValid       bool
	cursorYM        float64
	cursorZM        float64
	dragPxPerM      float64
	dragOrigSec     Section
	dragCurSec      Section
	dragOrigPending *Section
	dragStaIdx      int
	dragDirty       bool

	// Slider scrub coalescing state
	sliderActive *widget.Float
	sliderField  string
	sliderStaIdx int
	sliderCurSec Section
	sliderDirty  bool
}

// NewEditor constructs a new generic Cross-Section Editor widget.
func NewEditor(cfg Config, cb Callbacks) *Editor {
	if cfg.Title == "" {
		cfg.Title = "Cross-section Editor"
	}
	if cfg.EmptyMessage == "" {
		cfg.EmptyMessage = "No cross-section stations loaded. Add a lofted body or frame to edit loops."
	}
	if cfg.StationEndLabels == ([3]string{}) {
		cfg.StationEndLabels = [3]string{"FWD", "MID", "AFT"}
	}
	if len(cfg.MaterialTags) == 0 {
		cfg.MaterialTags = DefaultMaterialTags()
	}
	if cfg.VertexCount < 3 {
		cfg.VertexCount = DefaultVertexCount
	}
	return &Editor{
		cfg:            cfg,
		cb:             cb,
		list:           widget.List{List: layout.List{Axis: layout.Vertical}},
		autoApply:       true,
		xMirror:         true,
		yMirror:         false,
		secVertexOpen:   true,
		secMaterialOpen: true,
		secShapeOpen:    true,
		matTagClicks:    make([]widget.Clickable, len(cfg.MaterialTags)),
		edVertY:         widget.Editor{SingleLine: true, Submit: true},
		edVertZ:         widget.Editor{SingleLine: true, Submit: true},
		edVertSyncSta:   -1,
		edVertSyncIdx:   -1,
		canvasHeightDp:  248,
		viewStationIdx: -1,
		dragVert:       -1,
		dragTanVert:    -1,
		hoverVert:      -1,
		hoverTanVert:   -1,
		hoverEdge:      -1,
		activeVert:     -1,
		lastClickEdge:  -1,
		dragPartners:   MirrorPartners{XIdx: -1, YIdx: -1, XYIdx: -1},
		underlay:       underlayState{cfg: DefaultUnderlayConfig()},
	}
}

// ID implements dock.Panel.
func (e *Editor) ID() dock.PanelID { return "cross_section_editor" }

// Title implements dock.Panel.
func (e *Editor) Title() string { return e.cfg.Title }

// SetSections replaces the active station list and clamps activeIdx.
func (e *Editor) SetSections(sections []Section, activeIdx int) {
	e.sections = make([]Section, len(sections))
	for i := 0; i < len(sections); i++ {
		e.sections[i] = sections[i].Clone()
	}
	if len(e.sections) == 0 {
		e.activeStation = 0
		e.pendingSec = nil
		return
	}
	e.activeStation = clampInt(activeIdx, 0, len(e.sections)-1)
}

// Sections returns a deep copy of the editor's current station list.
func (e *Editor) Sections() []Section {
	out := make([]Section, len(e.sections))
	for i := 0; i < len(e.sections); i++ {
		out[i] = e.sections[i].Clone()
	}
	return out
}

// ActiveStation returns the currently selected station index.
func (e *Editor) ActiveStation() int { return e.activeStation }

// SetActiveStation selects station idx if within bounds.
func (e *Editor) SetActiveStation(idx int) {
	if len(e.sections) == 0 {
		return
	}
	next := clampInt(idx, 0, len(e.sections)-1)
	if next != e.activeStation {
		e.activeStation = next
		e.pendingSec = nil
		if e.cb.OnStationChange != nil {
			e.cb.OnStationChange(next)
		}
	}
}

// SelectedVertices returns the sorted indices of currently selected vertices.
func (e *Editor) SelectedVertices() []int {
	if len(e.sections) == 0 {
		return nil
	}
	sec := e.currentSection(e.activeStation)
	pts := ContourPoints(sec, e.vertexCount())
	return e.sortedSelectedVerts(len(pts))
}

// HasSelectedVertices reports whether at least one contour vertex is selected.
func (e *Editor) HasSelectedVertices() bool {
	return len(e.SelectedVertices()) > 0
}

// ClearSelection clears the active vertex selection and resets activeVert.
func (e *Editor) ClearSelection() {
	clear(e.selectedVerts)
	e.activeVert = -1
	if e.cb.OnVertexFocus != nil {
		e.cb.OnVertexFocus(-1, e.hoverVert)
	}
}

// SetSelectedVertices replaces the active vertex selection with indices.
func (e *Editor) SetSelectedVertices(indices []int) {
	if e.selectedVerts == nil {
		e.selectedVerts = make(map[int]bool, len(indices))
	} else {
		clear(e.selectedVerts)
	}
	for _, idx := range indices {
		if idx >= 0 {
			e.selectedVerts[idx] = true
		}
	}
}

// DeleteSelectedVertices removes the currently selected vertices from the active
// station, refusing to drop below 4 vertices on a closed loop (or 3 on an open
// arc), and commits the change through the editor's undo/commit pipeline.
func (e *Editor) DeleteSelectedVertices() bool {
	if len(e.sections) == 0 {
		return false
	}
	sIdx := clampInt(e.activeStation, 0, len(e.sections)-1)
	sec := e.currentSection(sIdx)
	pts := ContourPoints(sec, e.vertexCount())
	sel := e.sortedSelectedVerts(len(pts))
	if len(sel) == 0 {
		return false
	}
	expanded := expandSelectionWithMirrors(pts, sel, sec.OffsetY, e.xMirror, e.yMirror)
	updated, ok := deleteVerticesWithDefault(sec, expanded, e.vertexCount())
	if !ok {
		return false
	}
	clear(e.selectedVerts)
	e.activeVert = -1
	e.hoverVert = -1
	if e.cb.OnVertexFocus != nil {
		e.cb.OnVertexFocus(-1, -1)
	}
	e.mutateStation(sIdx, "Delete Vertices", func(s *Section) {
		*s = updated.Clone()
	})
	return true
}

// Focused reports whether the 2D cross-section canvas currently holds keyboard focus.
func (e *Editor) Focused() bool { return e.focused }

// FitView resets pan and zoom so the active cross-section fits cleanly in the canvas.
func (e *Editor) FitView() {
	e.viewPanY = 0
	e.viewPanZ = 0
	e.viewInitialized = false
}

// CanvasHeightDp returns the current resizable 2D canvas height in dp.
func (e *Editor) CanvasHeightDp() int {
	if e.canvasHeightDp <= 0 {
		return 248
	}
	return e.canvasHeightDp
}

// CancelDrag cancels any active 2D vertex or tangent drag and restores exact pre-drag coordinates.
func (e *Editor) CancelDrag() bool {
	if e.dragVert < 0 && e.dragTanVert < 0 {
		if e.marqueeActive {
			e.marqueeActive = false
			return true
		}
		return false
	}
	if !e.autoApply {
		e.pendingSec = e.dragOrigPending
	} else {
		if e.dragStaIdx >= 0 && e.dragStaIdx < len(e.sections) {
			e.sections[e.dragStaIdx] = e.dragOrigSec.Clone()
		}
		if e.cb.OnCancelPreview != nil {
			e.cb.OnCancelPreview()
		} else if e.cb.OnPreview != nil {
			e.cb.OnPreview(e.dragStaIdx, e.dragOrigSec.Clone())
		}
	}
	e.resetDragState()
	e.dragCanceled = true
	return true
}

// InsertVertex subdivides the selected (or hovered/longest) contour edge(s),
// honoring SYM Y and SYM Z mirroring, and selects the newly inserted vertex.
func (e *Editor) InsertVertex() bool {
	if len(e.sections) == 0 {
		return false
	}
	sIdx := clampInt(e.activeStation, 0, len(e.sections)-1)
	sec := e.currentSection(sIdx)
	pts := ContourPoints(sec, e.vertexCount())
	sel := e.sortedSelectedVerts(len(pts))

	var (
		updated  Section
		inserted []int
	)
	if len(sel) == 0 && e.hoverEdge >= 0 {
		updated, inserted = insertVertexOnEdgeWithCount(sec, e.hoverEdge, 0.5, e.xMirror, e.yMirror, len(pts))
	} else {
		updated, inserted = subdivideSelectedEdgesWithCount(sec, sel, e.xMirror, e.yMirror, len(pts))
	}
	if len(inserted) == 0 {
		return false
	}
	e.selectInsertedVertex(inserted[0])
	e.mutateStation(sIdx, "Insert Vertex", func(s *Section) {
		*s = updated.Clone()
	})
	return true
}

func (e *Editor) selectInsertedVertex(idx int) {
	if e.selectedVerts == nil {
		e.selectedVerts = make(map[int]bool, 1)
	} else {
		clear(e.selectedVerts)
	}
	e.selectedVerts[idx] = true
	e.activeVert = idx
	if e.cb.OnVertexFocus != nil {
		e.cb.OnVertexFocus(e.activeVert, e.hoverVert)
	}
}

// NudgeSelected translates all currently selected vertices by (dy, dz) meters,
// honoring SYM Y and SYM Z mirroring.
func (e *Editor) NudgeSelected(dy, dz float64) bool {
	if len(e.sections) == 0 || (dy == 0 && dz == 0) {
		return false
	}
	sIdx := clampInt(e.activeStation, 0, len(e.sections)-1)
	sec := e.currentSection(sIdx)
	pts := ContourPoints(sec, e.vertexCount())
	sel := e.sortedSelectedVerts(len(pts))
	if len(sel) == 0 {
		return false
	}
	updated := nudgeVerticesMirroredWithCount(sec, sel, dy, dz, e.xMirror, e.yMirror, len(pts))
	e.mutateStation(sIdx, "Nudge Vertices", func(s *Section) {
		*s = updated.Clone()
	})
	return true
}

// BlendActiveWithNeighbors blends the active station between its previous and
// next neighbor stations. Returns false if the active station is an end station.
func (e *Editor) BlendActiveWithNeighbors() bool {
	if len(e.sections) < 3 {
		return false
	}
	sIdx := clampInt(e.activeStation, 0, len(e.sections)-1)
	if sIdx <= 0 || sIdx >= len(e.sections)-1 {
		return false
	}
	sec := e.currentSection(sIdx)
	prev := e.sections[sIdx-1]
	next := e.sections[sIdx+1]
	updated := blendBetweenNeighborsWithCount(sec, prev, next, e.vertexCount())
	e.mutateStation(sIdx, "Blend Between Neighbor Stations", func(s *Section) {
		*s = updated.Clone()
	})
	return true
}

func (e *Editor) vertexCount() int {
	if e.cfg.VertexCount < 3 {
		return DefaultVertexCount
	}
	return e.cfg.VertexCount
}

func (e *Editor) currentSection(sIdx int) Section {
	sec := e.sections[sIdx]
	if (e.dragVert >= 0 || e.dragTanVert >= 0) && e.dragDirty && sIdx == e.dragStaIdx {
		return e.dragCurSec
	}
	if e.sliderActive != nil && e.sliderDirty && sIdx == e.sliderStaIdx {
		return e.sliderCurSec
	}
	if e.pendingSec != nil && !e.autoApply {
		return *e.pendingSec
	}
	return sec
}

// Layout renders the full Cross-Section Editor panel.
func (e *Editor) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	e.list.Axis = layout.Vertical
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: gtx.Constraints.Max}.Op())

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return e.layoutHeader(gtx, th)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return e.layoutUtilityBar(gtx, th)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(e.sections) == 0 {
				return layout.Inset{Top: unit.Dp(16), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := components.Label(th, e.cfg.EmptyMessage)
					lbl.TextSize = unit.Sp(13)
					lbl.Color = th.Pal.TextSecondary
					return lbl.Layout(gtx, th)
				})
			}
			nSta := len(e.sections)
			e.activeStation = clampInt(e.activeStation, 0, nSta-1)
			sIdx := e.activeStation
			sec := e.currentSection(sIdx)

			rowCount := 5
			if e.cfg.ShowTopologyActions {
				rowCount = 6
			}
			return components.ScrollList(gtx, th, &e.list, rowCount, func(gtx layout.Context, row int) layout.Dimensions {
				if !e.cfg.ShowTopologyActions && row >= 2 {
					row++
				}
				switch row {
				case 0:
					return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(8), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						if e.canvasHeightDp <= 0 {
							e.canvasHeightDp = 248
						}
						h := gtx.Dp(unit.Dp(e.canvasHeightDp))
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								cgtx := gtx
								cgtx.Constraints.Min.Y = h
								cgtx.Constraints.Max.Y = h
								return e.layoutInteractiveCanvas(cgtx, th, sIdx, sec)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								var deltaPx int
								dims := e.canvasSplitter.LayoutHorizontal(gtx, th, &deltaPx)
								if deltaPx != 0 {
									pxPerDp := float64(max(1, gtx.Dp(unit.Dp(1))))
									deltaDp := int(math.Round(float64(deltaPx) / pxPerDp))
									if deltaDp == 0 {
										if deltaPx > 0 {
											deltaDp = 1
										} else {
											deltaDp = -1
										}
									}
									e.canvasHeightDp = clampInt(e.canvasHeightDp+deltaDp, 180, 640)
								}
								return dims
							}),
						)
					})
				case 1:
					return e.layoutStepperAndMirrorRow(gtx, th, sIdx, nSta)
				case 2:
					return e.layoutTopologyActions(gtx, th, sIdx)
				case 3:
					return e.layoutVertexAndMaterialTools(gtx, th, sIdx, sec)
				case 4:
					return e.layoutShapeSelector(gtx, th, sIdx, sec)
				default:
					return e.layoutStationSliders(gtx, th, sIdx, sec)
				}
			})
		}),
	)
}

func (e *Editor) layoutHeader(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	var rightExtra layout.Widget
	if e.cfg.ShowClose {
		rightExtra = func(gtx layout.Context) layout.Dimensions {
			return components.ToolButton(gtx, th, &e.btnClose, "x", false, func() {
				if e.cb.OnClose != nil {
					e.cb.OnClose()
				}
			})
		}
	}
	return components.DockHeader(gtx, th, e.cfg.Title, rightExtra)
}

func (e *Editor) layoutUtilityBar(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	w := gtx.Constraints.Max.X
	h := gtx.Dp(unit.Dp(38))
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(w, h)}.Op())

	bgtx := gtx
	bgtx.Constraints = layout.Exact(image.Pt(w, h))
	return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(bgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Right: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return components.Button(gtx, th, &e.btnCopy, "Copy", components.ButtonSecondary, components.ButtonCompact, false, func() {
							if len(e.sections) > 0 {
								sIdx := clampInt(e.activeStation, 0, len(e.sections)-1)
								e.copiedSec = e.currentSection(sIdx).Clone()
								e.hasCopied = true
							}
						}, components.ButtonOpts{Machined: true})
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Right: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return components.Button(gtx, th, &e.btnPaste, "Paste", components.ButtonSecondary, components.ButtonCompact, false, func() {
							if !e.hasCopied || len(e.sections) == 0 {
								return
							}
							cp := e.copiedSec.Clone()
							e.mutateStation(e.activeStation, "Paste Cross-Section", func(s *Section) {
								s.Width = cp.Width
								s.Height = cp.Height
								s.OffsetY = cp.OffsetY
								s.CenterZ = cp.CenterZ
								s.RotateDeg = cp.RotateDeg
								s.Shape = cp.Shape
								s.ExpTop = cp.ExpTop
								s.ExpBot = cp.ExpBot
								s.OpenLoop = cp.OpenLoop
								s.OpenArcStartDeg = cp.OpenArcStartDeg
								s.OpenArcEndDeg = cp.OpenArcEndDeg
								s.PanelMaterial = cp.PanelMaterial
								s.SmoothContour = cp.SmoothContour
								s.VertexMeta = cloneVertexMeta(cp.VertexMeta)
								if len(cp.ContourYZ) > 0 {
									s.ContourYZ = append([][2]float64(nil), cp.ContourYZ...)
								} else {
									s.ContourYZ = nil
								}
							})
						}, components.ButtonOpts{Disabled: !e.hasCopied, Machined: true})
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if e.autoApply {
						return layout.Dimensions{}
					}
					return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return components.Button(gtx, th, &e.btnApply, "Apply", components.ButtonPrimary, components.ButtonCompact, false, func() {
							e.applyPending()
						}, components.ButtonOpts{Machined: true})
					})
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Dimensions{}
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return compactCheckbox(gtx, th, &e.btnAuto, "Auto", e.autoApply, func() {
						e.autoApply = !e.autoApply
						if e.autoApply && e.pendingSec != nil {
							e.applyPending()
						}
					})
				}),
			)
		})
	})
}

func (e *Editor) layoutStepperAndMirrorRow(gtx layout.Context, th *theme.Theme, sIdx, nSta int) layout.Dimensions {
	endLabel := e.cfg.StationEndLabels[1]
	if nSta <= 1 || sIdx <= 0 {
		endLabel = e.cfg.StationEndLabels[0]
	} else if sIdx >= nSta-1 {
		endLabel = e.cfg.StationEndLabels[2]
	}

	return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.Button(gtx, th, &e.btnPrevSta, "<", components.ButtonSecondary, components.ButtonCompact, false, func() {
					if e.activeStation > 0 {
						e.SetActiveStation(e.activeStation - 1)
					}
				}, components.ButtonOpts{Disabled: sIdx <= 0, Machined: true})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				boxW := gtx.Dp(unit.Dp(82))
				boxH := gtx.Dp(unit.Dp(24))
				return layout.Inset{Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					rect := image.Rect(0, 0, boxW, boxH)
					rad := gtx.Dp(unit.Dp(4))
					rr := clip.UniformRRect(rect, rad)
					paint.FillShape(gtx.Ops, th.Pal.BgControl, rr.Op(gtx.Ops))
					components.DrawCADBorder(gtx.Ops, gtx, th, rect, rad, th.Pal.BorderSubtle)
					cgtx := gtx
					cgtx.Constraints = layout.Exact(rect.Max)
					layout.Center.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
						lbl := components.Label(th, fmt.Sprintf("%d/%d · %s", sIdx+1, nSta, endLabel))
						lbl.TextSize = unit.Sp(12)
						lbl.Font.Weight = font.Bold
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextPrimary
						return lbl.Layout(gtx, th)
					})
					return layout.Dimensions{Size: rect.Max}
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.Button(gtx, th, &e.btnNextSta, ">", components.ButtonSecondary, components.ButtonCompact, false, func() {
					if e.activeStation+1 < nSta {
						e.SetActiveStation(e.activeStation + 1)
					}
				}, components.ButtonOpts{Disabled: sIdx+1 >= nSta, Machined: true})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return compactCheckbox(gtx, th, &e.btnXMirror, "SYM Y", e.xMirror, func() {
						e.xMirror = !e.xMirror
					})
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return compactCheckbox(gtx, th, &e.btnYMirror, "SYM Z", e.yMirror, func() {
					e.yMirror = !e.yMirror
				})
			}),
		)
	})
}

func (e *Editor) layoutTopologyActions(gtx layout.Context, th *theme.Theme, sIdx int) layout.Dimensions {
	canDelete := len(e.sections) > 2
	delVariant := components.ButtonSecondary
	if canDelete {
		delVariant = components.ButtonDanger
	}
	return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(2), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return components.Button(gtx, th, &e.btnSplit, "+ Insert", components.ButtonSecondary, components.ButtonCompact, false, func() {
						e.pendingSec = nil
						if e.cb.OnSplitStation != nil {
							e.cb.OnSplitStation(sIdx)
						} else {
							e.splitStationLocally(sIdx)
						}
					}, components.ButtonOpts{Machined: true})
				})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(2), Right: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return components.Button(gtx, th, &e.btnExtrude, "Extrude", components.ButtonSecondary, components.ButtonCompact, false, func() {
						e.pendingSec = nil
						if e.cb.OnExtrudeStation != nil {
							e.cb.OnExtrudeStation(sIdx)
						} else {
							e.extrudeStationLocally(sIdx)
						}
					}, components.ButtonOpts{Machined: true})
				})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return components.Button(gtx, th, &e.btnDelSeg, "Delete", delVariant, components.ButtonCompact, false, func() {
						e.pendingSec = nil
						if e.cb.OnDeleteStation != nil {
							e.cb.OnDeleteStation(sIdx)
						} else if len(e.sections) > 2 {
							e.sections = append(e.sections[:sIdx], e.sections[sIdx+1:]...)
							e.activeStation = clampInt(sIdx, 0, len(e.sections)-1)
						}
					}, components.ButtonOpts{Disabled: !canDelete, Machined: true})
				})
			}),
		)
	})
}
