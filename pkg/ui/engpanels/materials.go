package engpanels

import (
	"fmt"
	"image"
	"strings"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/materials"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// MaterialCategoryOption maps a UI filter label to a materials.Category.
type MaterialCategoryOption struct {
	Label    string
	Category materials.Category
}

// MaterialsHooks bridges domain-agnostic material catalog actions to a host app.
type MaterialsHooks struct {
	Catalog           *materials.EngineeringCatalog
	Categories        []MaterialCategoryOption
	SearchPlaceholder string
	PrimaryLabel      string
	SecondaryLabel    string
	OnApplyPrimary    func(mat materials.EngineeringMaterial) bool
	OnApplySecondary  func(mat materials.EngineeringMaterial) (string, bool)
}

var importFormatOptions = [5]string{"auto", "json", "csv", "matml", "fcmat"}

// DefaultMaterialCategories builds the filter strip from materials.AllCategories().
func DefaultMaterialCategories() []MaterialCategoryOption {
	cats := materials.AllCategories()
	out := make([]MaterialCategoryOption, 0, len(cats)+1)
	out = append(out, MaterialCategoryOption{Label: "All", Category: ""})
	for _, c := range cats {
		label := strings.ReplaceAll(string(c), "_", " ")
		if len(label) > 0 {
			label = strings.ToUpper(label[:1]) + label[1:]
		}
		out = append(out, MaterialCategoryOption{Label: label, Category: c})
	}
	return out
}

// MaterialsLibrarySection renders the searchable engineering material catalog
// and bounded MatML/FCMat/CSV/JSON importer.
type MaterialsLibrarySection struct {
	hooks  MaterialsHooks
	inited bool

	searchEd     widget.Editor
	importPathEd widget.Editor
	importBtn    widget.Clickable
	clearBtn     widget.Clickable

	applyPrimaryBtn   widget.Clickable
	applySecondaryBtn widget.Clickable
	applyMsg          string
	applyIsErr        bool

	categories []MaterialCategoryOption
	catIdx     int
	catList    widget.List
	catClicks  []widget.Clickable

	fmtIdx    int
	fmtList   widget.List
	fmtClicks [5]widget.Clickable

	matList    widget.List
	detailList widget.List
	rowClicks  []widget.Clickable
	selectedID string

	lastQuery   string
	lastCat     materials.Category
	lastCount   int
	cachedHits  []materials.EngineeringMaterial
	importMsg   string
	importIsErr bool
}

// NewMaterialsLibrarySection constructs a MaterialsLibrarySection with host hooks.
func NewMaterialsLibrarySection(hooks MaterialsHooks) *MaterialsLibrarySection {
	m := &MaterialsLibrarySection{hooks: hooks}
	m.ensureInit()
	return m
}

// SetHooks updates the host callbacks used by the Apply buttons.
func (m *MaterialsLibrarySection) SetHooks(hooks MaterialsHooks) {
	m.hooks = hooks
}

func (m *MaterialsLibrarySection) ensureInit() {
	if m.inited {
		return
	}
	m.searchEd.SingleLine = true
	m.searchEd.Submit = true
	m.importPathEd.SingleLine = true
	m.importPathEd.Submit = true
	m.catList.Axis = layout.Horizontal
	m.fmtList.Axis = layout.Horizontal
	m.matList.Axis = layout.Vertical
	m.detailList.Axis = layout.Vertical
	m.categories = append([]MaterialCategoryOption(nil), m.hooks.Categories...)
	if len(m.categories) == 0 {
		m.categories = DefaultMaterialCategories()
	}
	m.catClicks = make([]widget.Clickable, len(m.categories))
	m.selectedID = "al_7075_t6"
	m.inited = true
}

func (m *MaterialsLibrarySection) catalog() *materials.EngineeringCatalog {
	if m.hooks.Catalog != nil {
		return m.hooks.Catalog
	}
	return materials.DefaultEngineeringCatalog()
}

func (m *MaterialsLibrarySection) refreshHits(cat *materials.EngineeringCatalog) {
	q := strings.TrimSpace(m.searchEd.Text())
	var selCat materials.Category
	if m.catIdx >= 0 && m.catIdx < len(m.categories) {
		selCat = m.categories[m.catIdx].Category
	}
	total := cat.Count()
	if m.cachedHits != nil && q == m.lastQuery && selCat == m.lastCat && total == m.lastCount {
		return
	}
	m.cachedHits = cat.Search(q, selCat, 0, 0, 0)
	if len(m.rowClicks) < len(m.cachedHits) {
		m.rowClicks = make([]widget.Clickable, len(m.cachedHits))
	}
	m.lastQuery = q
	m.lastCat = selCat
	m.lastCount = total
	if m.selectedID == "" && len(m.cachedHits) > 0 {
		m.selectedID = m.cachedHits[0].ID
	}
}

func (m *MaterialsLibrarySection) runImport(cat *materials.EngineeringCatalog) {
	path := strings.TrimSpace(m.importPathEd.Text())
	if path == "" {
		m.importMsg = "Enter a local .json, .csv, .xml/.matml, or .FCMat file path."
		m.importIsErr = true
		return
	}
	format := importFormatOptions[m.fmtIdx]
	parsed, err := materials.ImportFile(path, format)
	if err != nil {
		m.importMsg = fmt.Sprintf("Import error: %v", err)
		m.importIsErr = true
		return
	}
	for _, item := range parsed {
		if err := cat.Register(item); err != nil {
			m.importMsg = fmt.Sprintf("Register error: %v", err)
			m.importIsErr = true
			return
		}
	}
	m.lastCount = -1
	if len(parsed) > 0 {
		m.selectedID = parsed[0].ID
	}
	m.importMsg = fmt.Sprintf("Imported %d material(s) (%d total in catalog).", len(parsed), cat.Count())
	m.importIsErr = false
}

// SelectedID returns the currently highlighted material ID.
func (m *MaterialsLibrarySection) SelectedID() string { return m.selectedID }

// Layout renders the searchable catalog, detail inspector, and file importer.
func (m *MaterialsLibrarySection) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	m.ensureInit()
	cat := m.catalog()

	if m.clearBtn.Clicked(gtx) {
		m.searchEd.SetText("")
		m.catIdx = 0
	}
	if m.importBtn.Clicked(gtx) {
		m.runImport(cat)
	}
	m.refreshHits(cat)

	searchHint := strings.TrimSpace(m.hooks.SearchPlaceholder)
	if searchHint == "" {
		searchHint = "Search materials (e.g. 7075, Ti-6Al-4V, CFRP, Inconel)..."
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return components.TextInput(gtx, th, &m.searchEd, searchHint)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.ToolButton(gtx, th, &m.clearBtn, "Clear", false, nil)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return toolbarLabel(gtx, th, fmt.Sprintf("%d / %d", len(m.cachedHits), cat.Count()))
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return m.catList.Layout(gtx, len(m.categories), func(gtx layout.Context, idx int) layout.Dimensions {
					opt := m.categories[idx]
					return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return components.ToolButton(gtx, th, &m.catClicks[idx], opt.Label, m.catIdx == idx, func() {
							m.catIdx = idx
						})
					})
				})
			})
		}),
		layout.Flexed(0.56, func(gtx layout.Context) layout.Dimensions {
			if len(m.cachedHits) == 0 {
				return textLinesPanel(gtx, th, []string{"No materials match the active filter. Clear search or switch category."})
			}
			return m.matList.Layout(gtx, len(m.cachedHits), func(gtx layout.Context, idx int) layout.Dimensions {
				item := m.cachedHits[idx]
				clk := &m.rowClicks[idx]
				if clk.Clicked(gtx) {
					m.selectedID = item.ID
				}
				return m.layoutCatalogRow(gtx, th, clk, item, idx%2 == 1, item.ID == m.selectedID)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return hairlineDivider(gtx, th)
		}),
		layout.Flexed(0.44, func(gtx layout.Context) layout.Dimensions {
			return m.layoutDetailAndImporter(gtx, th, cat)
		}),
	)
}

func (m *MaterialsLibrarySection) layoutCatalogRow(
	gtx layout.Context,
	th *theme.Theme,
	clk *widget.Clickable,
	item materials.EngineeringMaterial,
	even bool,
	selected bool,
) layout.Dimensions {
	h := gtx.Dp(unit.Dp(24))
	w := gtx.Constraints.Max.X
	if even && !selected {
		paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(w, h)}.Op())
	}
	dims := components.SelectableListRow(gtx, th, clk, components.SelectableListRowOpts{
		Selected: selected,
		HeightDp: unit.Dp(24),
		PadH:     unit.Dp(8),
	}, func(gtx layout.Context) layout.Dimensions {
		return components.HRow(gtx, h, 0,
			layout.Flexed(2.2, func(gtx layout.Context) layout.Dimensions {
				lbl := components.Label(th, item.Name)
				lbl.TextSize = minPanelTextSize
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextPrimary
				return components.CenteredText(gtx, th, h, layout.W, lbl)
			}),
			layout.Flexed(1.0, func(gtx layout.Context) layout.Dimensions {
				return compactCellLabel(gtx, th, h, string(item.Category))
			}),
			layout.Flexed(0.9, func(gtx layout.Context) layout.Dimensions {
				return compactCellLabel(gtx, th, h, fmt.Sprintf("%.0f kg/m3", item.DensityKgM3))
			}),
			layout.Flexed(0.85, func(gtx layout.Context) layout.Dimensions {
				return compactCellLabel(gtx, th, h, fmt.Sprintf("%.1f GPa", item.YoungsModulusGPa))
			}),
			layout.Flexed(0.85, func(gtx layout.Context) layout.Dimensions {
				return compactCellLabel(gtx, th, h, fmt.Sprintf("%.0f MPa", item.YieldStrengthMPa))
			}),
			layout.Flexed(0.75, func(gtx layout.Context) layout.Dimensions {
				return compactCellLabel(gtx, th, h, fmt.Sprintf("%.0f K", item.MaxServiceTempK))
			}),
		)
	})
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(w, h)}.Op())
	return dims
}

func compactCellLabel(gtx layout.Context, th *theme.Theme, h int, text string) layout.Dimensions {
	lbl := components.Label(th, text)
	lbl.TextSize = minPanelTextSize
	lbl.MaxLines = 1
	lbl.Color = th.Pal.TextMuted
	return components.CenteredText(gtx, th, h, layout.W, lbl)
}

func (m *MaterialsLibrarySection) layoutDetailAndImporter(
	gtx layout.Context,
	th *theme.Theme,
	cat *materials.EngineeringCatalog,
) layout.Dimensions {
	sel, ok := cat.ByID(m.selectedID)
	var rows []layout.Widget

	primaryLbl := strings.TrimSpace(m.hooks.PrimaryLabel)
	if primaryLbl == "" {
		primaryLbl = "Apply to Assembly"
	}
	secondaryLbl := strings.TrimSpace(m.hooks.SecondaryLabel)
	if secondaryLbl == "" {
		secondaryLbl = "Apply to Selected Part"
	}

	if ok {
		fMid := sel.StrengthFactorAtTemp(293 + 0.6*(sel.MaxServiceTempK-293))
		fMax := sel.StrengthFactorAtTemp(sel.MaxServiceTempK)
		rows = append(rows,
			func(gtx layout.Context) layout.Dimensions {
				return components.PropCategoryHeader(gtx, th, nil, fmt.Sprintf("Selected: %s (%s)", sel.Name, sel.Standard), true, nil)
			},
			func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.Button(gtx, th, &m.applyPrimaryBtn, primaryLbl, components.ButtonPrimary, components.ButtonCompact, m.hooks.OnApplyPrimary == nil, func() {
								if m.hooks.OnApplyPrimary != nil && m.hooks.OnApplyPrimary(sel) {
									m.applyMsg = "Applied " + sel.Name
									m.applyIsErr = false
								} else {
									m.applyMsg = "Unable to apply material to assembly"
									m.applyIsErr = true
								}
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.Button(gtx, th, &m.applySecondaryBtn, secondaryLbl, components.ButtonSecondary, components.ButtonCompact, m.hooks.OnApplySecondary == nil, func() {
								if m.hooks.OnApplySecondary != nil {
									if target, ok := m.hooks.OnApplySecondary(sel); ok {
										m.applyMsg = fmt.Sprintf("Applied %s to %s", sel.Name, target)
										m.applyIsErr = false
										return
									}
								}
								m.applyMsg = "Select a part to apply material"
								m.applyIsErr = true
							})
						}),
					)
				})
			},
		)
		if m.applyMsg != "" {
			rows = append(rows, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := components.Label(th, m.applyMsg)
					lbl.TextSize = minPanelTextSize
					lbl.Color = th.Pal.TextSecondary
					if m.applyIsErr {
						lbl.Color = th.Pal.StatusCritical
					}
					return lbl.Layout(gtx, th)
				})
			})
		}
		rows = append(rows,
			func(gtx layout.Context) layout.Dimensions {
				return components.PropRowText(gtx, th, "ID / Source", fmt.Sprintf("%s · %s", sel.ID, sel.Source), false)
			},
			func(gtx layout.Context) layout.Dimensions {
				return components.PropRowText(gtx, th, "Density / Modulus", fmt.Sprintf("%.0f kg/m3 · E=%.2f GPa · G=%.2f GPa · nu=%.3f", sel.DensityKgM3, sel.YoungsModulusGPa, sel.EffectiveShearModulusGPa(), sel.PoissonRatio), true)
			},
			func(gtx layout.Context) layout.Dimensions {
				return components.PropRowText(gtx, th, "Strength (Y / UTS / Fat)", fmt.Sprintf("%.0f / %.0f / %.0f MPa", sel.YieldStrengthMPa, sel.UltimateStrengthMPa, sel.FatigueEnduranceMPa), false)
			},
			func(gtx layout.Context) layout.Dimensions {
				return components.PropRowText(gtx, th, "Thermal (k / CTE / Tmax)", fmt.Sprintf("%.2f W/mK · %.2f um/mK · %.0f K", sel.ThermalConductivityWMK, sel.CTEMicroPerK, sel.MaxServiceTempK), true)
			},
			func(gtx layout.Context) layout.Dimensions {
				return components.PropRowText(gtx, th, "Temp Derating", fmt.Sprintf("293K: 100%% · Mid: %.0f%% · Tmax: %.0f%%", fMid*100, fMax*100), false)
			},
		)
		if sel.DielectricEr > 0 {
			rows = append(rows, func(gtx layout.Context) layout.Dimensions {
				return components.PropRowText(gtx, th, "Dielectric (Er / tanD)", fmt.Sprintf("Er=%.2f · tanD=%.4f", sel.DielectricEr, sel.DielectricTanDelta), true)
			})
		}
	}

	rows = append(rows,
		func(gtx layout.Context) layout.Dimensions {
			return components.PropCategoryHeader(gtx, th, nil, "Import Custom Material (MatML 3.1 / .FCMat / CSV / JSON)", true, nil)
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return m.fmtList.Layout(gtx, len(importFormatOptions), func(gtx layout.Context, idx int) layout.Dimensions {
					label := strings.ToUpper(importFormatOptions[idx])
					return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return components.ToolButton(gtx, th, &m.fmtClicks[idx], label, m.fmtIdx == idx, func() {
							m.fmtIdx = idx
						})
					})
				})
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return components.TextInput(gtx, th, &m.importPathEd, "/path/to/material.matml | .FCMat | .csv | .json")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.ToolButton(gtx, th, &m.importBtn, "Import", true, nil)
					}),
				)
			})
		},
	)
	if m.importMsg != "" {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := components.Label(th, m.importMsg)
				lbl.TextSize = minPanelTextSize
				lbl.Color = th.Pal.TextSecondary
				if m.importIsErr {
					lbl.Color = th.Pal.StatusCritical
				}
				return lbl.Layout(gtx, th)
			})
		})
	}

	return m.detailList.Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
		return rows[i](gtx)
	})
}
