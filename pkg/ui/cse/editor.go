package cse

import (
	"fmt"
	"image"
	"image/color"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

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

	// Topology action buttons
	btnDelSeg  widget.Clickable
	btnSplit   widget.Clickable
	btnExtrude widget.Clickable
	btnAddLoop widget.Clickable

	// Shape selector, open half-shell & sliders
	shapeClicks [3]widget.Clickable
	btnOpenLoop widget.Clickable
	slWidth     widget.Float
	slHeight    widget.Float
	slStationX  widget.Float
	slOffsetY   widget.Float
	slCenterZ   widget.Float
	slRotateDeg widget.Float
	slExpTop    widget.Float
	slExpBot    widget.Float
	slArcStart  widget.Float
	slArcEnd    widget.Float

	// Vertex & material tools
	selectedVerts  map[int]bool
	marqueeActive  bool
	marqueeStart   f32.Point
	marqueeCurrent f32.Point
	btnStraighten  widget.Clickable
	btnMergeVerts  widget.Clickable
	btnDelVerts    widget.Clickable
	btnClearSel    widget.Clickable
	btnNudgeYM     widget.Clickable
	btnNudgeYP     widget.Clickable
	btnNudgeZM     widget.Clickable
	btnNudgeZP     widget.Clickable
	blendTargetIdx int
	blendClicks    [5]widget.Clickable
	slBlend        widget.Float
	btnApplyBlend  widget.Clickable
	matClicks      []widget.Clickable

	// Interactive 2D canvas pointer state
	canvasTag         int
	focused           bool
	dragVert          int
	hoverVert         int
	activeVert        int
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
		cfg:          cfg,
		cb:           cb,
		list:         widget.List{List: layout.List{Axis: layout.Vertical}},
		autoApply:    true,
		xMirror:      true,
		yMirror:      false,
		dragVert:     -1,
		hoverVert:    -1,
		activeVert:   -1,
		dragPartners: MirrorPartners{XIdx: -1, YIdx: -1, XYIdx: -1},
		matClicks:    make([]widget.Clickable, len(cfg.MaterialTags)),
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

// ClearSelection clears the active vertex selection.
func (e *Editor) ClearSelection() {
	clear(e.selectedVerts)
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
	updated, ok := deleteVerticesWithDefault(sec, sel, e.vertexCount())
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

func (e *Editor) vertexCount() int {
	if e.cfg.VertexCount < 3 {
		return DefaultVertexCount
	}
	return e.cfg.VertexCount
}

func (e *Editor) currentSection(sIdx int) Section {
	sec := e.sections[sIdx]
	if e.dragVert >= 0 && e.dragDirty && sIdx == e.dragStaIdx {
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
					lbl := material.Body2(th.Mat, e.cfg.EmptyMessage)
					lbl.TextSize = unit.Sp(13)
					lbl.Color = th.Pal.TextSecondary
					return lbl.Layout(gtx)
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
			return material.List(th.Mat, &e.list).Layout(gtx, rowCount, func(gtx layout.Context, row int) layout.Dimensions {
				if !e.cfg.ShowTopologyActions && row >= 2 {
					row++
				}
				switch row {
				case 0:
					return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(8), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						h := gtx.Dp(unit.Dp(286))
						cgtx := gtx
						cgtx.Constraints.Min.Y = h
						cgtx.Constraints.Max.Y = h
						return e.layoutInteractiveCanvas(cgtx, th, sIdx, sec)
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
	h := gtx.Dp(unit.Dp(32))
	w := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, h)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(w, h)}.Op())

	hgtx := gtx
	hgtx.Constraints = layout.Exact(image.Pt(w, h))
	return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(8)}.Layout(hgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
			if !e.cfg.ShowClose {
				lbl := material.Body2(th.Mat, e.cfg.Title)
				lbl.TextSize = unit.Sp(13)
				lbl.Font.Weight = font.SemiBold
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextPrimary
				return lbl.Layout(gtx)
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, e.cfg.Title)
					lbl.TextSize = unit.Sp(13)
					lbl.Font.Weight = font.SemiBold
					lbl.MaxLines = 1
					lbl.Color = th.Pal.TextPrimary
					return lbl.Layout(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					for e.btnClose.Clicked(gtx) {
						if e.cb.OnClose != nil {
							e.cb.OnClose()
						}
					}
					return e.btnClose.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						sz := gtx.Dp(unit.Dp(22))
						rect := image.Rect(0, 0, sz, sz)
						col := th.Pal.StatusCritical
						if e.btnClose.Hovered() {
							col.A = 0xDD
						}
						paint.FillShape(gtx.Ops, col, clip.UniformRRect(rect, gtx.Dp(unit.Dp(1))).Op(gtx.Ops))
						cgtx := gtx
						cgtx.Constraints = layout.Exact(rect.Max)
						layout.Center.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
							xLbl := material.Body2(th.Mat, "x")
							xLbl.TextSize = unit.Sp(12)
							xLbl.Font.Weight = font.Bold
							xLbl.Color = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
							return xLbl.Layout(gtx)
						})
						return layout.Dimensions{Size: rect.Max}
					})
				}),
			)
		})
	})
}

func (e *Editor) layoutUtilityBar(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	w := gtx.Constraints.Max.X
	h := gtx.Dp(unit.Dp(38))
	paint.FillShape(gtx.Ops, th.Pal.BgCategory, clip.Rect{Max: image.Pt(w, h)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(w, h)}.Op())

	bgtx := gtx
	bgtx.Constraints = layout.Exact(image.Pt(w, h))
	return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(bgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Right: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return components.CompactActionButton(gtx, th, &e.btnCopy, "Copy", false, color.NRGBA{}, func() {
							if len(e.sections) > 0 {
								sIdx := clampInt(e.activeStation, 0, len(e.sections)-1)
								e.copiedSec = e.currentSection(sIdx).Clone()
								e.hasCopied = true
							}
						})
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Right: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return components.CompactActionButton(gtx, th, &e.btnPaste, "Paste", e.hasCopied, color.NRGBA{}, func() {
							if !e.hasCopied || len(e.sections) == 0 {
								return
							}
							cp := e.copiedSec.Clone()
							e.mutateStation(e.activeStation, "Paste Cross-Section", func(s *Section) {
								s.Width = cp.Width
								s.Height = cp.Height
								s.CenterZ = cp.CenterZ
								s.Shape = cp.Shape
								s.ExpTop = cp.ExpTop
								s.ExpBot = cp.ExpBot
								s.OpenLoop = cp.OpenLoop
								s.OpenArcStartDeg = cp.OpenArcStartDeg
								s.OpenArcEndDeg = cp.OpenArcEndDeg
								s.PanelMaterial = cp.PanelMaterial
								if len(cp.ContourYZ) > 0 {
									s.ContourYZ = append([][2]float64(nil), cp.ContourYZ...)
								} else {
									s.ContourYZ = nil
								}
							})
						})
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return components.CompactActionButton(gtx, th, &e.btnApply, "Apply", false, th.Pal.AccentPrimary, func() {
							e.applyPending()
						})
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

	return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6), Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.CompactActionButton(gtx, th, &e.btnPrevSta, "<", false, color.NRGBA{}, func() {
					if e.activeStation > 0 {
						e.SetActiveStation(e.activeStation - 1)
					}
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				boxW := gtx.Dp(unit.Dp(92))
				boxH := gtx.Dp(unit.Dp(30))
				return layout.Inset{Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					rect := image.Rect(0, 0, boxW, boxH)
					paint.FillShape(gtx.Ops, th.Pal.BgElevated, clip.Rect(rect).Op())
					paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
					cgtx := gtx
					cgtx.Constraints = layout.Exact(rect.Max)
					layout.Center.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, fmt.Sprintf("%d/%d · %s", sIdx+1, nSta, endLabel))
						lbl.TextSize = unit.Sp(12)
						lbl.Font.Weight = font.Bold
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextPrimary
						return lbl.Layout(gtx)
					})
					return layout.Dimensions{Size: rect.Max}
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.CompactActionButton(gtx, th, &e.btnNextSta, ">", false, color.NRGBA{}, func() {
					if e.activeStation+1 < nSta {
						e.SetActiveStation(e.activeStation + 1)
					}
				})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return compactCheckbox(gtx, th, &e.btnXMirror, "X MIRROR", e.xMirror, func() {
						e.xMirror = !e.xMirror
					})
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return compactCheckbox(gtx, th, &e.btnYMirror, "Y MIRROR", e.yMirror, func() {
					e.yMirror = !e.yMirror
				})
			}),
		)
	})
}

func (e *Editor) layoutTopologyActions(gtx layout.Context, th *theme.Theme, sIdx int) layout.Dimensions {
	return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6), Top: unit.Dp(2), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Right: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								gtx.Constraints.Min.X = gtx.Constraints.Max.X
								return components.CompactActionButton(gtx, th, &e.btnDelSeg, "Delete Station", false, color.NRGBA{}, func() {
									e.pendingSec = nil
									if e.cb.OnDeleteStation != nil {
										e.cb.OnDeleteStation(sIdx)
									} else if len(e.sections) > 2 {
										e.sections = append(e.sections[:sIdx], e.sections[sIdx+1:]...)
										e.activeStation = clampInt(sIdx, 0, len(e.sections)-1)
									}
								})
							})
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								gtx.Constraints.Min.X = gtx.Constraints.Max.X
								return components.CompactActionButton(gtx, th, &e.btnSplit, "Split Section", false, color.NRGBA{}, func() {
									e.pendingSec = nil
									if e.cb.OnSplitStation != nil {
										e.cb.OnSplitStation(sIdx)
									} else {
										e.splitStationLocally(sIdx)
									}
								})
							})
						}),
					)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Right: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.X = gtx.Constraints.Max.X
							return components.CompactActionButton(gtx, th, &e.btnExtrude, "Extrude End", false, color.NRGBA{}, func() {
								e.pendingSec = nil
								if e.cb.OnExtrudeStation != nil {
									e.cb.OnExtrudeStation(sIdx)
								} else {
									e.extrudeStationLocally(sIdx)
								}
							})
						})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.X = gtx.Constraints.Max.X
							return components.CompactActionButton(gtx, th, &e.btnAddLoop, "Add Loop", false, color.NRGBA{}, func() {
								e.pendingSec = nil
								if e.cb.OnAddStation != nil {
									e.cb.OnAddStation(sIdx)
								} else {
									e.splitStationLocally(sIdx)
								}
							})
						})
					}),
				)
			}),
		)
	})
}
