package engpanels

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/composite"
	"github.com/NullPunktsystems/Gongjang-core/pkg/composites"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/appbase"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/filedialog"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

var (
	compMatLabels = []string{"CFK IM7", "CFK T700", "GFK E-Glass", "GFK S-2"}
	compMatIDs    = []string{"CFK_IM7_8552_UD", "CFK_T700_UD", "GFK_EGLASS_UD", "GFK_S2GLASS_UD"}

	compCoreLabels = []string{"Monolithic", "Nomex 48", "Rohacell 71", "PVC H80"}
	compCoreIDs    = []string{"", "CORE_NOMEX_HRH10_48", "CORE_ROHACELL_71WF", "CORE_PVC_H80"}
)

// CompositesHooks bridges domain-agnostic CLT laminate, reservoir, and reference
// envelope actions to a host desktop app.
type CompositesHooks struct {
	DefaultPartID      string
	DefaultExportName  string
	DefaultPanelAreaM2 float64

	CheckExportAllowed func() error
	NotifyLicense      func(category, msg string)
	PartAreaAndID      func() (partID string, areaM2 float64)
	OnLaminateChanged  func(lam composites.Laminate)
	OnMarkDirty        func()
	OnSceneDirty       func()
	Log                func(category, format string, args ...any)
	PushToast          func(sev appbase.ToastSeverity, msg string, dur time.Duration)
	SaveFileFn         func(title, defaultName, filterName, pattern string) (string, error)

	// Optional reservoir / fluid-slosh & reference envelope callbacks.
	ModelRevision      func() string
	EvaluateFluidBurn  func(bounds ReservoirBoundsConfig, pitchDeg, rollDeg float64) FluidBurnSummary
	OnBoundsChanged    func(bounds ReservoirBoundsConfig, pitchDeg, rollDeg float64)
	ReferenceEnvelopes func() []ReferenceEnvelopeSummary
	DeleteEnvelope     func(id string) bool
	ClearEnvelopes     func() int
}

// CompositesPanel provides an interactive CFK/GFK/Core laminate stack editor,
// Classical Laminate Theory [A B; B D] + Tsai-Wu + sandwich buckling sizing
// readout, optional volumetric fluid-burn CG-shift inspector, reference envelopes
// list, and ASME Y14.5 / ISO 128 TDP ply-book exporter.
type CompositesPanel struct {
	hooks CompositesHooks

	scrollList   widget.List
	plyTableList widget.List
	burnList     widget.List

	matIdx     int
	matClicks  [4]widget.Clickable
	coreIdx    int
	coreClicks [4]widget.Clickable

	btnAdd0     widget.Clickable
	btnAdd45    widget.Clickable
	btnAddNeg45 widget.Clickable
	btnAdd90    widget.Clickable
	btnQuasiIso widget.Clickable
	btnPopPly   widget.Clickable
	btnSymmetry widget.Clickable
	btnExport   widget.Clickable

	slCoreThick widget.Float
	slNxLoad    widget.Float
	slPanelLen  widget.Float
	slTankPitch widget.Float

	plies         []composites.PlyLayer
	symmetric     bool
	coreThickMM   float64
	appliedNxKNm  float64
	panelLengthM  float64
	sloshPitchDeg float64

	lamDirty  bool
	lamCache  composites.CLTProperties
	strCache  composites.StrengthAnalysis
	buckCache composites.SandwichStabilityResult

	burnDirty   bool
	lastModelID string
	lastPitch   float64
	burnCache   FluidBurnSummary

	mu             sync.Mutex
	OnSceneDirty   func()
	ExportDir      string
	SaveFileFn     func(title, defaultName, filterName, pattern string) (string, error)
	LastExportPath string

	lastPlyBook  composite.PlyBook
	lastCutTable composites.CutPatternTable
	exportStatus string
	exportTone   components.Tone
	aux          compositesAuxState
	initialized  bool
}

// NewCompositesPanel constructs a CompositesPanel with a balanced symmetric
// [0 / +45 / -45 / 90]s CFK IM7/8552 baseline stack.
func NewCompositesPanel(hooks CompositesHooks) *CompositesPanel {
	p := &CompositesPanel{
		hooks:        hooks,
		OnSceneDirty: hooks.OnSceneDirty,
		SaveFileFn:   hooks.SaveFileFn,
	}
	p.ensureInit()
	return p
}

// ID implements dock.Panel.
func (p *CompositesPanel) ID() dock.PanelID { return "composites" }

// Title implements dock.Panel.
func (p *CompositesPanel) Title() string { return "Composites & Tanks" }

func (p *CompositesPanel) ensureInit() {
	if p.initialized {
		return
	}
	p.initialized = true
	p.scrollList.Axis = layout.Vertical
	p.plyTableList.Axis = layout.Vertical
	p.burnList.Axis = layout.Vertical
	p.matIdx = 0
	p.coreIdx = 1
	p.symmetric = true
	p.coreThickMM = 8.0
	p.appliedNxKNm = -160.0
	p.panelLengthM = 0.75
	p.sloshPitchDeg = 4.0
	p.initAux()
	p.resetQuasiIsotropic()
	p.burnDirty = true
}

func (p *CompositesPanel) activeMaterialID() string {
	if p.matIdx < 0 || p.matIdx >= len(compMatIDs) {
		return compMatIDs[0]
	}
	return compMatIDs[p.matIdx]
}

func (p *CompositesPanel) syncLaminateToHost() {
	if p.hooks.OnLaminateChanged != nil && len(p.plies) > 0 {
		p.hooks.OnLaminateChanged(p.snapshotLaminate())
	}
}

func (p *CompositesPanel) snapshotLaminate() composites.Laminate {
	var core *composites.SandwichCoreLayer
	if p.coreIdx > 0 && p.coreIdx < len(compCoreIDs) {
		core = &composites.SandwichCoreLayer{
			MaterialID:  compCoreIDs[p.coreIdx],
			ThicknessMM: p.coreThickMM,
		}
	}
	cp := make([]composites.PlyLayer, len(p.plies))
	copy(cp, p.plies)
	partID := strings.TrimSpace(p.hooks.DefaultPartID)
	if partID == "" {
		partID = "primary_skin"
	}
	return composites.Laminate{
		ID:        partID,
		Name:      "Primary Composite Skin",
		Plies:     cp,
		Symmetric: p.symmetric,
		Core:      core,
	}
}

func (p *CompositesPanel) resetQuasiIsotropic() {
	matID := p.activeMaterialID()
	p.plies = []composites.PlyLayer{
		{MaterialID: matID, AngleDeg: 0},
		{MaterialID: matID, AngleDeg: 45},
		{MaterialID: matID, AngleDeg: -45},
		{MaterialID: matID, AngleDeg: 90},
	}
	p.lamDirty = true
	p.syncLaminateToHost()
}

// AddPly appends a ply with the active lamina material and fiber angle (deg).
func (p *CompositesPanel) AddPly(angleDeg float64) {
	p.ensureInit()
	if len(p.plies) >= 64 {
		return
	}
	p.plies = append(p.plies, composites.PlyLayer{
		MaterialID: p.activeMaterialID(),
		AngleDeg:   angleDeg,
	})
	p.lamDirty = true
	p.syncLaminateToHost()
}

// PopPly removes the last editable ply while keeping at least 1 lamina in the stack.
func (p *CompositesPanel) PopPly() {
	p.ensureInit()
	if len(p.plies) <= 1 {
		return
	}
	p.plies = p.plies[:len(p.plies)-1]
	p.lamDirty = true
	p.syncLaminateToHost()
}

// SetSymmetric sets whether the layup mirrors symmetrically about the mid-plane.
func (p *CompositesPanel) SetSymmetric(sym bool) {
	p.ensureInit()
	if p.symmetric != sym {
		p.symmetric = sym
		p.lamDirty = true
		p.syncLaminateToHost()
	}
}

// Laminate returns a snapshot of the panel's current composite Laminate specification.
func (p *CompositesPanel) Laminate() composites.Laminate {
	p.ensureInit()
	return p.snapshotLaminate()
}

func (p *CompositesPanel) setExportStatus(msg string, tone components.Tone) {
	p.mu.Lock()
	p.exportStatus = msg
	p.exportTone = tone
	p.mu.Unlock()
	if p.hooks.OnMarkDirty != nil {
		p.hooks.OnMarkDirty()
	}
}

func (p *CompositesPanel) exportStatusSnapshot() (string, components.Tone) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.exportStatus, p.exportTone
}

// ExportTDPPlyBook generates the ASME Y14.5 / ISO 128 TDP PlyBook and 2D flat
// cut-pattern schedule, writing to disk via p.ExportDir or p.SaveFileFn when configured.
func (p *CompositesPanel) ExportTDPPlyBook() (composite.PlyBook, composites.CutPatternTable, error) {
	return p.exportTDPPlyBookWithSaver(p.SaveFileFn)
}

func (p *CompositesPanel) startExportTDPPlyBookDialog() {
	saveFn := p.SaveFileFn
	if saveFn == nil {
		saveFn = filedialog.PickSaveFile
	}
	go func() {
		_, _, _ = p.exportTDPPlyBookWithSaver(saveFn)
	}()
}

func (p *CompositesPanel) exportTDPPlyBookWithSaver(
	saveFn func(title, defaultName, filterName, pattern string) (string, error),
) (composite.PlyBook, composites.CutPatternTable, error) {
	p.ensureInit()
	if p.hooks.CheckExportAllowed != nil {
		if err := p.hooks.CheckExportAllowed(); err != nil {
			if p.hooks.NotifyLicense != nil {
				p.hooks.NotifyLicense("EXPORT", err.Error())
			}
			p.setExportStatus("License required for ASME Y14.5 TDP Ply-Book export", components.ToneCaution)
			return composite.PlyBook{}, composites.CutPatternTable{}, err
		}
	}
	areaM2 := p.hooks.DefaultPanelAreaM2
	if areaM2 <= 0 {
		areaM2 = 4.2
	}
	partID := strings.TrimSpace(p.hooks.DefaultPartID)
	if partID == "" {
		partID = "primary_skin"
	}
	if p.hooks.PartAreaAndID != nil {
		if id, a := p.hooks.PartAreaAndID(); a > 0.01 {
			areaM2 = a
			if strings.TrimSpace(id) != "" {
				partID = strings.TrimSpace(id)
			}
		}
	}

	pb, cut := composites.BuildTDPPlyBook(partID, p.Laminate(), areaM2)
	payload := struct {
		Standard string                     `json:"standard"`
		PlyBook  composite.PlyBook          `json:"ply_book"`
		CutTable composites.CutPatternTable `json:"cut_table"`
	}{
		Standard: "ASME Y14.5 / ISO 128",
		PlyBook:  pb,
		CutTable: cut,
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		p.setExportStatus(fmt.Sprintf("Marshal failed: %v", err), components.ToneCritical)
		return composite.PlyBook{}, composites.CutPatternTable{}, err
	}

	defaultName := strings.TrimSpace(p.hooks.DefaultExportName)
	if defaultName == "" {
		defaultName = "composite_ply_book.json"
	}
	var outPath string
	if p.ExportDir != "" {
		outPath = filepath.Join(p.ExportDir, defaultName)
	} else if saveFn != nil {
		chosen, sErr := saveFn(
			"Export ASME Y14.5 / ISO 128 Composite TDP Ply-Book (.json)",
			defaultName,
			"Composite Ply-Book JSON (*.json)",
			"*.json",
		)
		if sErr != nil {
			if errors.Is(sErr, filedialog.ErrCanceled) {
				return pb, cut, sErr
			}
			p.setExportStatus(fmt.Sprintf("Save dialog failed: %v", sErr), components.ToneCritical)
			return pb, cut, sErr
		}
		chosen = strings.TrimSpace(chosen)
		if chosen == "" {
			return pb, cut, filedialog.ErrCanceled
		}
		outPath = filedialog.EnforceSaveExtension(chosen, "*.json")
	}

	p.mu.Lock()
	p.lastPlyBook = pb
	p.lastCutTable = cut
	p.mu.Unlock()

	if outPath != "" {
		if wErr := os.WriteFile(outPath, raw, 0o600); wErr != nil {
			p.setExportStatus(fmt.Sprintf("Write failed: %v", wErr), components.ToneCritical)
			return pb, cut, wErr
		}
		p.mu.Lock()
		p.LastExportPath = outPath
		p.mu.Unlock()
		p.setExportStatus(fmt.Sprintf("Exported %s (%d plies, %.2f kg)", filepath.Base(outPath), cut.TotalPlies, cut.TotalMassKg), components.ToneNominal)
		if p.hooks.Log != nil {
			p.hooks.Log("EXPORT", "Exported ASME Y14.5 composite TDP ply-book to %s (%d bytes)", filepath.Base(outPath), len(raw))
		}
		if p.hooks.PushToast != nil {
			p.hooks.PushToast(appbase.ToastSuccess, fmt.Sprintf("Exported %s", filepath.Base(outPath)), 4*time.Second)
		}
	} else {
		p.setExportStatus(fmt.Sprintf("Generated %s (%d plies, %.2f mm, %.2f kg)", pb.PartNumber, cut.TotalPlies, cut.TotalThicknessMM, cut.TotalMassKg), components.ToneAccent)
	}
	return pb, cut, nil
}

// LastExportedPlyBook returns the most recently generated TDP PlyBook and CutPatternTable.
func (p *CompositesPanel) LastExportedPlyBook() (composite.PlyBook, composites.CutPatternTable) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastPlyBook, p.lastCutTable
}

func (p *CompositesPanel) refreshCalculations() {
	if p.lamDirty {
		lam := p.Laminate()
		p.syncLaminateToHost()
		if clt, err := composites.EvaluateCLT(lam); err == nil {
			p.lamCache = clt
		}
		nxNm := p.appliedNxKNm * 1000.0
		if str, err := composites.EvaluateStrength(lam, composites.InPlaneAndBendingLoad{
			Nx:  nxNm,
			Ny:  0.15 * nxNm,
			Nxy: 0.10 * math.Abs(nxNm),
		}); err == nil {
			p.strCache = str
		}
		compLoad := math.Max(1000.0, -nxNm)
		if nxNm > 0 {
			compLoad = 0.25 * nxNm
		}
		if buck, err := composites.EvaluatePanelBuckling(lam, composites.PanelBucklingInput{
			LengthAM: p.panelLengthM,
			WidthBM:  0.60 * p.panelLengthM,
			NxCompNm: compLoad,
		}); err == nil {
			p.buckCache = buck
		}
		p.lamDirty = false
	}

	var rev string
	if p.hooks.ModelRevision != nil {
		rev = p.hooks.ModelRevision()
	}
	if p.burnDirty || rev != p.lastModelID ||
		math.Abs(p.sloshPitchDeg-p.lastPitch) > 1e-4 ||
		math.Abs(p.aux.sloshRollDeg-p.aux.lastRoll) > 1e-4 {
		p.lastModelID = rev
		p.lastPitch = p.sloshPitchDeg
		p.aux.lastRoll = p.aux.sloshRollDeg
		if p.hooks.EvaluateFluidBurn != nil {
			p.burnCache = p.hooks.EvaluateFluidBurn(p.aux.bounds, p.sloshPitchDeg, p.aux.sloshRollDeg)
		}
		p.burnDirty = false
	}
}

// Layout renders the Composites & Volumetric Tanks inspector and analysis panel.
func (p *CompositesPanel) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	p.ensureInit()
	p.refreshCalculations()

	sections := []layout.Widget{
		func(gtx layout.Context) layout.Dimensions { return p.layoutStackEditorCard(gtx, th) },
		func(gtx layout.Context) layout.Dimensions { return p.layoutCLTKPIsCard(gtx, th) },
		func(gtx layout.Context) layout.Dimensions { return p.layoutPlyScheduleCard(gtx, th) },
		func(gtx layout.Context) layout.Dimensions { return p.layoutVolumetricTanksCard(gtx, th) },
		func(gtx layout.Context) layout.Dimensions { return p.layoutReferenceEnvelopesCard(gtx, th) },
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.DockHeader(gtx, th, "Composite Laminates (CLT) & Volumetric Reservoirs", func(gtx layout.Context) layout.Dimensions {
				symTxt := "Unsymmetric"
				tone := components.ToneCaution
				if p.lamCache.IsSymmetric && p.lamCache.IsBalanced {
					symTxt = "Sym + Balanced"
					tone = components.ToneNominal
				} else if p.lamCache.IsSymmetric {
					symTxt = "Symmetric"
					tone = components.ToneNominal
				}
				return components.Badge(gtx, th, symTxt, tone)
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return panelScrollList(gtx, th, &p.scrollList, len(sections), func(gtx layout.Context, idx int) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, sections[idx])
			})
		}),
	)
}

func (p *CompositesPanel) layoutStackEditorCard(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	return components.Card(gtx, th, "Laminate & Sandwich Layup Schedule", func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := components.Label(th, "Lamina Material (CFK / GFK)")
				lbl.Color = th.Pal.TextSecondary
				lbl.TextSize = minPanelTextSize
				return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return lbl.Layout(gtx, th)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return components.SegmentedControl(gtx, th, compMatLabels, p.matIdx, p.matClicks[:], components.SegmentedOpts{
						FullWidth: true,
						HeightDp:  unit.Dp(24),
					}, func(idx int) {
						p.matIdx = idx
						matID := p.activeMaterialID()
						for i := range p.plies {
							p.plies[i].MaterialID = matID
						}
						p.lamDirty = true
						p.syncLaminateToHost()
					})
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := components.Label(th, "Sandwich Core")
				lbl.Color = th.Pal.TextSecondary
				lbl.TextSize = minPanelTextSize
				return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return lbl.Layout(gtx, th)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return components.SegmentedControl(gtx, th, compCoreLabels, p.coreIdx, p.coreClicks[:], components.SegmentedOpts{
						FullWidth: true,
						HeightDp:  unit.Dp(24),
					}, func(idx int) {
						p.coreIdx = idx
						p.lamDirty = true
						p.syncLaminateToHost()
					})
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return components.Button(gtx, th, &p.btnAdd0, "+ 0 deg", components.ButtonSecondary, components.ButtonCompact, false, func() { p.AddPly(0) })
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return components.Button(gtx, th, &p.btnAdd45, "+45 deg", components.ButtonSecondary, components.ButtonCompact, false, func() { p.AddPly(45) })
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return components.Button(gtx, th, &p.btnAddNeg45, "-45 deg", components.ButtonSecondary, components.ButtonCompact, false, func() { p.AddPly(-45) })
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return components.Button(gtx, th, &p.btnAdd90, "+90 deg", components.ButtonSecondary, components.ButtonCompact, false, func() { p.AddPly(90) })
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return components.Button(gtx, th, &p.btnPopPly, "Pop", components.ButtonGhost, components.ButtonCompact, false, func() { p.PopPly() })
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return components.Button(gtx, th, &p.btnQuasiIso, "Quasi-Iso", components.ButtonGhost, components.ButtonCompact, false, func() { p.resetQuasiIsotropic() })
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							symLabel := "Sym: OFF"
							if p.symmetric {
								symLabel = "Sym: ON"
							}
							return components.Button(gtx, th, &p.btnSymmetry, symLabel, components.ButtonSecondary, components.ButtonCompact, p.symmetric, func() {
								p.SetSymmetric(!p.symmetric)
							}, components.ButtonOpts{AccentTint: true})
						}),
					)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if p.coreIdx == 0 {
					return layout.Dimensions{}
				}
				dims, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Core Thickness", fmt.Sprintf("%.1f mm", p.coreThickMM), &p.slCoreThick, p.coreThickMM, 2.0, 25.0)
				if ev.Changed {
					p.coreThickMM = ev.Value
					p.lamDirty = true
					p.syncLaminateToHost()
				}
				return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(layout.Context) layout.Dimensions { return dims })
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				dims, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Running Load Nx", fmt.Sprintf("%+.0f kN/m", p.appliedNxKNm), &p.slNxLoad, p.appliedNxKNm, -600.0, 600.0)
				if ev.Changed {
					p.appliedNxKNm = ev.Value
					p.lamDirty = true
				}
				return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(layout.Context) layout.Dimensions { return dims })
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				dims, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Bay Length a", fmt.Sprintf("%.2f m", p.panelLengthM), &p.slPanelLen, p.panelLengthM, 0.25, 2.50)
				if ev.Changed {
					p.panelLengthM = ev.Value
					p.lamDirty = true
				}
				return dims
			}),
		)
	})
}

func (p *CompositesPanel) layoutCLTKPIsCard(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	c := p.lamCache
	s := p.strCache
	b := p.buckCache

	twTone, twBadge := components.ToneNominal, "PASS"
	if s.FirstPlyFailed || s.MinTsaiWuRF < 1.0 {
		twTone, twBadge = components.ToneCritical, "FPF"
	} else if s.MinTsaiWuRF < 1.5 {
		twTone, twBadge = components.ToneCaution, "LOW"
	}

	buckTone, buckBadge := components.ToneNominal, "STABLE"
	if b.ReserveFactor < 1.0 {
		buckTone, buckBadge = components.ToneCritical, "BUCKLE"
	} else if b.ReserveFactor < 1.5 {
		buckTone, buckBadge = components.ToneCaution, "MARGIN"
	}

	warpBadge, warpTone := "FLAT", components.ToneNominal
	if c.CureWarpageRisk {
		warpBadge, warpTone = "WARP", components.ToneCaution
	}

	modEx, modEy, modGxy := c.FacesheetExGPa, c.FacesheetEyGPa, c.FacesheetGxyGPa
	if c.CoreThicknessMM <= 0 {
		modEx, modEy, modGxy = c.ExGPa, c.EyGPa, c.GxyGPa
	}

	kpis := []components.KPI{
		{Label: "Moduli Ex / Ey / Gxy", Value: fmt.Sprintf("%.1f / %.1f / %.1f GPa", modEx, modEy, modGxy)},
		{Label: "Areal Weight & Gauge", Value: fmt.Sprintf("%.0f g/m^2 (%.2f mm)", c.ArealDensityGm2, c.TotalThicknessMM), Badge: fmt.Sprintf("%d plies", c.NumStructuralPlies), Tone: components.ToneNeutral},
		{Label: "Tsai-Wu Reserve Factor", Value: fmt.Sprintf("RF %.2f (FI %.3f)", s.MinTsaiWuRF, s.MaxTsaiWuFI), Badge: twBadge, Tone: twTone},
		{Label: "Panel Buckling & Wrinkling", Value: fmt.Sprintf("RF %.2f (%.0f kN/m)", b.ReserveFactor, b.GoverningCriticalLoadNm/1000.0), Badge: buckBadge, Tone: buckTone},
		{Label: "ABD Stiffness A11 / D11", Value: fmt.Sprintf("%.1f MN/m | %.0f N*m", c.A[0][0]*1e-6, c.D[0][0]), Badge: warpBadge, Tone: warpTone},
		{Label: "Fluid Burn CG Excursion", Value: fmt.Sprintf("%.1f kg | dX %.0f mm", p.burnCache.FullMassKg, p.burnCache.CGTravelXM*1000.0)},
	}

	return components.Card(gtx, th, "Classical Laminate Theory (ABD) & Stability Margins", func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.KPIGrid(gtx, th, 3, kpis) }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.Divider(gtx, th) }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Button(gtx, th, &p.btnExport, "Export ASME Y14.5 TDP Ply-Book", components.ButtonPrimary, components.ButtonStandard, false, func() {
							p.startExportTDPPlyBookDialog()
						})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						expStatus, expTone := p.exportStatusSnapshot()
						if expStatus == "" {
							return layout.Dimensions{}
						}
						return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							lbl := components.Label(th, expStatus)
							lbl.TextSize = minPanelTextSize
							lbl.Font.Weight = font.Medium
							if expTone == components.ToneCaution {
								lbl.Color = th.Pal.StatusCaution
							} else if expTone == components.ToneCritical {
								lbl.Color = th.Pal.StatusCritical
							} else {
								lbl.Color = th.Pal.TextSecondary
							}
							lbl.MaxLines = 1
							return lbl.Layout(gtx, th)
						})
					}),
				)
			}),
		)
	})
}

func (p *CompositesPanel) layoutPlyScheduleCard(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	headers := []string{"#", "Zone", "Material", "Angle", "Sig1 (MPa)", "Tsai-Wu RF"}
	weights := []float32{0.08, 0.18, 0.24, 0.14, 0.18, 0.18}
	rows := make([][]components.TableCell, 0, len(p.strCache.Plies))
	for _, pl := range p.strCache.Plies {
		tone := components.ToneNominal
		if pl.TsaiWuRF < 1.0 {
			tone = components.ToneCritical
		} else if pl.TsaiWuRF < 1.5 {
			tone = components.ToneCaution
		}
		rows = append(rows, []components.TableCell{
			{Text: fmt.Sprintf("%d", pl.PlyIndex+1)},
			{Text: pl.Zone},
			{Text: pl.MaterialID},
			{Text: fmt.Sprintf("%+.0f deg", pl.AngleDeg)},
			{Text: fmt.Sprintf("%+.1f", pl.Sigma1MPa)},
			{Text: fmt.Sprintf("%.2f", pl.TsaiWuRF), IsBadge: true, Tone: tone},
		})
	}
	return components.Card(gtx, th, "Ply-by-Ply Stress Recovery & First-Ply Failure Schedule", func(gtx layout.Context) layout.Dimensions {
		maxH := gtx.Dp(unit.Dp(190))
		tgtx := gtx
		if tgtx.Constraints.Max.Y > maxH {
			tgtx.Constraints.Max.Y = maxH
		}
		tgtx.Constraints.Min.Y = 0
		return components.DataTableVirtual(tgtx, th, &p.plyTableList, headers, weights, rows)
	})
}
