package engpanels

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/optim/montecarlo"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/appbase"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/charts"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/filedialog"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

const (
	analysisTabDiff   = 0
	analysisTabScript = 1
	analysisTabMC     = 2
)

var analysisTabLabels = []string{"Revision Diff", "Batch Script", "Monte Carlo"}

// DiffKPIRow represents one engineering delta KPI row in Revision Diff.
type DiffKPIRow struct {
	Label string
	Value string
}

// DiffComponentRow represents one component change entry in Revision Diff.
type DiffComponentRow struct {
	ID      string
	Summary string
}

// DiffReportSummary holds domain-agnostic revision diff deltas and component changes.
type DiffReportSummary struct {
	AddedCount    int
	RemovedCount  int
	ModifiedCount int
	KPIs          []DiffKPIRow
	Components    []DiffComponentRow
}

// DiffPanelSnapshot holds a thread-safe view of the Revision Diff & Ghost state.
type DiffPanelSnapshot struct {
	BaselineLabel string
	HasBaseline   bool
	ShowGhost     bool
	Running       bool
	Report        *DiffReportSummary
	LastError     string
	StatusMsg     string
	StatusTone    components.Tone
}

// ScriptPreset defines a quick-insert batch script preset button.
type ScriptPreset struct {
	Label  string
	Source string
}

// ScriptRow holds one recorded sweep row from a batch script execution.
type ScriptRow struct {
	Index            int
	Values           map[string]float64
	AssertionsPassed bool
}

// ScriptAssertion holds one evaluated assertion outcome from a batch script.
type ScriptAssertion struct {
	Line       int
	Expression string
	Operator   string
	Actual     float64
	Bound      float64
	Passed     bool
}

// ScriptResultSummary holds domain-agnostic batch script execution output.
type ScriptResultSummary struct {
	Columns             []string
	Rows                []ScriptRow
	Assertions          []ScriptAssertion
	StepsExecuted       int
	AllAssertionsPassed bool
	CSVData             string
	JSONData            []byte
}

// BatchScriptSnapshot holds a thread-safe view of the Batch Scripting Console.
type BatchScriptSnapshot struct {
	Source          string
	Timeout         time.Duration
	Running         bool
	Result          *ScriptResultSummary
	LastError       string
	StatusMsg       string
	StatusTone      components.Tone
	LastExportPath  string
	LastExportBytes []byte
}

// MonteCarloUIParams configures interactive Monte Carlo dispersion inputs.
type MonteCarloUIParams struct {
	NumSamples   int
	Seed         uint64
	MassSigmaKg  float64
	CGShiftMaxM  float64
	AngleErrDeg  float64
	ForceTolPct  float64
	EnvSigmaUnit float64
}

// MonteCarloMetricSpec maps a montecarlo.Report metric key to a display label and unit.
type MonteCarloMetricSpec struct {
	Key   string
	Label string
	Unit  string
}

// MonteCarloSnapshot holds a thread-safe view of the Monte Carlo CEP95 studio.
type MonteCarloSnapshot struct {
	Params     MonteCarloUIParams
	Running    bool
	Report     *montecarlo.Report
	LastError  string
	StatusMsg  string
	StatusTone components.Tone
}

// AnalysisHooks bridges Revision Diff, Batch Scripting, and Monte Carlo to a host app.
type AnalysisHooks struct {
	BaselineFileLabel  string
	BaselineFileFilter string
	BaselineFileGlob   string
	ScriptPlaceholder  string
	ScriptPresets      []ScriptPreset

	CaptureBaseline    func() (label string, err error)
	LoadBaselineBytes  func(label string, raw []byte) (resolvedLabel string, err error)
	CompareBaseline    func(ctx context.Context) (*DiffReportSummary, error)
	RunScript          func(ctx context.Context, src string, timeout time.Duration) (*ScriptResultSummary, error)
	CheckExportAllowed func() error
	NotifyLicense      func(category, msg string)

	BuildMonteCarloRun func(ctx context.Context, params MonteCarloUIParams) (montecarlo.Config, montecarlo.EvalFunc, error)
	MCConvergenceKey   string
	MCMetrics          []MonteCarloMetricSpec

	OnSceneDirty func()
	OnMarkDirty  func()
	Log          func(category, format string, args ...any)
	PushToast    func(sev appbase.ToastSeverity, msg string, dur time.Duration)
	OpenFileFn   func(title, filterName, pattern string) (string, error)
	SaveFileFn   func(title, defaultName, filterName, pattern string) (string, error)
}

// AnalysisPanel provides a unified 3-tab engineering studio for Revision Diff & 3D Ghost,
// Offline Batch Scripting Console, and Seeded Monte Carlo Dispersion / CEP95 analysis.
type AnalysisPanel struct {
	hooks  AnalysisHooks
	inited bool

	OnSceneDirty func()
	ExportDir    string
	OpenFileFn   func(title, filterName, pattern string) (string, error)
	SaveFileFn   func(title, defaultName, filterName, pattern string) (string, error)

	mu sync.RWMutex

	activeTab int
	tabClicks [3]widget.Clickable

	// Tab 0: Revision Diff
	diffList        widget.List
	hasBaseline     bool
	baselineLabel   string
	showGhost       bool
	diffRunning     bool
	diffReport      *DiffReportSummary
	diffErr         string
	diffStatus      string
	diffStatusTone  components.Tone
	diffCancel      context.CancelFunc
	btnLoadBaseline widget.Clickable
	btnCapBaseline  widget.Clickable
	btnRunDiff      widget.Clickable
	togGhost        widget.Clickable
	diffKPIOpen     bool
	diffPartsOpen   bool
	diffKPIHdrClk   widget.Clickable
	diffPartsHdrClk widget.Clickable

	// Tab 1: Batch Scripting Console
	scriptList         widget.List
	scriptPresetList   widget.List
	scriptEd           widget.Editor
	scriptSrc          string
	scriptTimeout      time.Duration
	scriptRunning      bool
	scriptResult       *ScriptResultSummary
	scriptErr          string
	scriptStatus       string
	scriptStatusTone   components.Tone
	scriptExportPath   string
	scriptExportBytes  []byte
	scriptCancel       context.CancelFunc
	slScriptTimeout    widget.Float
	btnRunScript       widget.Clickable
	btnCancelScript    widget.Clickable
	presetClicks       []widget.Clickable
	btnExportScriptCSV widget.Clickable
	btnExportScriptJSN widget.Clickable
	scriptTableOpen    bool
	scriptTableHdrClk  widget.Clickable

	// Tab 2: Monte Carlo CEP95
	mcList        widget.List
	mcParams      MonteCarloUIParams
	mcRunning     bool
	mcReport      *montecarlo.Report
	mcErr         string
	mcStatus      string
	mcStatusTone  components.Tone
	mcCancel      context.CancelFunc
	mcSeedEd      widget.Editor
	slMCSamples   widget.Float
	slMCMass      widget.Float
	slMCCG        widget.Float
	slMCAngle     widget.Float
	slMCForce     widget.Float
	slMCEnv       widget.Float
	btnRunMC      widget.Clickable
	btnCancelMC   widget.Clickable
	mcChartMode   int
	mcChartClicks [2]widget.Clickable
	mcChartState  charts.State
	mcTolOpen     bool
	mcStatsOpen   bool
	mcTolHdrClk   widget.Clickable
	mcStatsHdrClk widget.Clickable
}

// NewAnalysisPanel constructs the Revision Diff, Batch Scripting, and Monte Carlo panel.
func NewAnalysisPanel(hooks AnalysisHooks) *AnalysisPanel {
	p := &AnalysisPanel{
		hooks:           hooks,
		OnSceneDirty:    hooks.OnSceneDirty,
		OpenFileFn:      hooks.OpenFileFn,
		SaveFileFn:      hooks.SaveFileFn,
		diffKPIOpen:     true,
		diffPartsOpen:   true,
		scriptTableOpen: true,
		mcTolOpen:       true,
		mcStatsOpen:     true,
		presetClicks:    make([]widget.Clickable, len(hooks.ScriptPresets)),
	}
	p.ensureInit()
	return p
}

// ID implements dock.Panel.
func (p *AnalysisPanel) ID() dock.PanelID { return "diff_script_mc" }

// Title implements dock.Panel.
func (p *AnalysisPanel) Title() string { return "Diff, Script & Monte Carlo" }

func (p *AnalysisPanel) ensureInit() {
	if p.inited {
		return
	}
	p.diffList.Axis = layout.Vertical
	p.scriptList.Axis = layout.Vertical
	p.scriptPresetList.Axis = layout.Horizontal
	p.mcList.Axis = layout.Vertical

	p.scriptEd.SingleLine = false
	if len(p.hooks.ScriptPresets) > 0 {
		p.scriptSrc = p.hooks.ScriptPresets[0].Source
	} else {
		p.scriptSrc = "set param_a = 1.0\nsweep x from 0.0 to 10.0 step 2.0 {\n  record\n}\n"
	}
	p.scriptEd.SetText(p.scriptSrc)
	p.scriptTimeout = 5 * time.Second

	p.mcParams = MonteCarloUIParams{
		NumSamples:   64,
		Seed:         20260501,
		MassSigmaKg:  1.5,
		CGShiftMaxM:  0.025,
		AngleErrDeg:  0.35,
		ForceTolPct:  3.0,
		EnvSigmaUnit: 3.0,
	}
	p.mcSeedEd.SingleLine = true
	p.mcSeedEd.SetText(fmt.Sprintf("%d", p.mcParams.Seed))

	p.inited = true
}

// ActiveTab returns the active studio tab index (0=Diff, 1=Script, 2=MonteCarlo).
func (p *AnalysisPanel) ActiveTab() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.activeTab
}

// SetActiveTab switches the active studio tab (0=Diff, 1=Script, 2=MonteCarlo).
func (p *AnalysisPanel) SetActiveTab(idx int) {
	if idx < 0 || idx >= len(analysisTabLabels) {
		return
	}
	p.mu.Lock()
	p.activeTab = idx
	p.mu.Unlock()
}

// GhostOverlayEnabled reports whether the 3D revision ghost overlay toggle is active.
func (p *AnalysisPanel) GhostOverlayEnabled() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.showGhost
}

// SetGhostOverlayEnabled toggles the 3D revision ghost overlay and notifies OnSceneDirty.
func (p *AnalysisPanel) SetGhostOverlayEnabled(on bool) {
	p.mu.Lock()
	changed := p.showGhost != on
	p.showGhost = on
	cb := p.OnSceneDirty
	p.mu.Unlock()
	if changed && cb != nil {
		cb()
	}
	if changed && p.hooks.OnMarkDirty != nil {
		p.hooks.OnMarkDirty()
	}
}

// DiffSnapshot returns a thread-safe snapshot of Tab 0 (Revision Diff) state.
func (p *AnalysisPanel) DiffSnapshot() DiffPanelSnapshot {
	p.ensureInit()
	p.mu.RLock()
	defer p.mu.RUnlock()
	return DiffPanelSnapshot{
		BaselineLabel: p.baselineLabel,
		HasBaseline:   p.hasBaseline,
		ShowGhost:     p.showGhost,
		Running:       p.diffRunning,
		Report:        p.diffReport,
		LastError:     p.diffErr,
		StatusMsg:     p.diffStatus,
		StatusTone:    p.diffStatusTone,
	}
}

// CaptureCurrentAsBaseline captures the active model as the diff baseline via AnalysisHooks.
func (p *AnalysisPanel) CaptureCurrentAsBaseline() error {
	p.ensureInit()
	if p.hooks.CaptureBaseline == nil {
		err := errors.New("diff: no baseline capture handler configured")
		p.setDiffError(err)
		return err
	}
	label, err := p.hooks.CaptureBaseline()
	if err != nil {
		p.setDiffError(err)
		return err
	}
	if strings.TrimSpace(label) == "" {
		label = "Captured Baseline"
	}
	p.mu.Lock()
	p.hasBaseline = true
	p.baselineLabel = label
	p.diffErr = ""
	p.diffStatus = "Captured current revision as baseline"
	p.diffStatusTone = components.ToneNominal
	cb := p.OnSceneDirty
	showGhost := p.showGhost
	p.mu.Unlock()
	if showGhost && cb != nil {
		cb()
	}
	return nil
}

// LoadBaselineBytes passes raw baseline bytes to AnalysisHooks.LoadBaselineBytes.
func (p *AnalysisPanel) LoadBaselineBytes(label string, raw []byte) error {
	p.ensureInit()
	if p.hooks.LoadBaselineBytes == nil {
		err := errors.New("diff: no baseline loader configured")
		p.setDiffError(err)
		return err
	}
	resolved, err := p.hooks.LoadBaselineBytes(label, raw)
	if err != nil {
		p.setDiffError(err)
		return err
	}
	if strings.TrimSpace(resolved) == "" {
		resolved = label
	}
	p.mu.Lock()
	p.hasBaseline = true
	p.baselineLabel = resolved
	p.diffErr = ""
	p.diffStatus = fmt.Sprintf("Loaded baseline %s", resolved)
	p.diffStatusTone = components.ToneNominal
	cb := p.OnSceneDirty
	showGhost := p.showGhost
	p.mu.Unlock()
	if showGhost && cb != nil {
		cb()
	}
	return nil
}

const maxBaselineFileBytes = 32 << 20 // 32 MiB cap for revision baseline files

// LoadBaselineFile reads a baseline file from disk (bounded to 32 MiB) and loads it.
func (p *AnalysisPanel) LoadBaselineFile(path string) error {
	clean := filepath.Clean(strings.TrimSpace(path))
	if clean == "" || clean == "." {
		return errors.New("diff: empty baseline path")
	}
	f, err := os.Open(clean)
	if err != nil {
		p.setDiffError(err)
		return err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxBaselineFileBytes+1))
	if err != nil {
		p.setDiffError(err)
		return err
	}
	if len(raw) > maxBaselineFileBytes {
		err = fmt.Errorf("diff: baseline file exceeds %d byte limit", maxBaselineFileBytes)
		p.setDiffError(err)
		return err
	}
	return p.LoadBaselineBytes(filepath.Base(clean), raw)
}

func (p *AnalysisPanel) setDiffError(err error) {
	if err == nil {
		return
	}
	p.mu.Lock()
	p.diffErr = err.Error()
	p.diffStatus = err.Error()
	p.diffStatusTone = components.ToneCritical
	p.mu.Unlock()
}

// CompareAgainstBaselineSync runs AnalysisHooks.CompareBaseline synchronously.
func (p *AnalysisPanel) CompareAgainstBaselineSync(ctx context.Context) (*DiffReportSummary, error) {
	p.ensureInit()
	if ctx == nil {
		ctx = context.Background()
	}
	if p.hooks.CompareBaseline == nil {
		err := errors.New("diff: no compare handler configured")
		p.setDiffError(err)
		return nil, err
	}
	rep, err := p.hooks.CompareBaseline(ctx)
	if err != nil {
		p.setDiffError(err)
		return nil, err
	}
	p.mu.Lock()
	p.diffReport = rep
	p.diffErr = ""
	if rep != nil {
		p.diffStatus = fmt.Sprintf("Diff complete: +%d / -%d / ~%d components", rep.AddedCount, rep.RemovedCount, rep.ModifiedCount)
	}
	p.diffStatusTone = components.ToneNominal
	cb := p.OnSceneDirty
	showGhost := p.showGhost
	p.mu.Unlock()
	if showGhost && cb != nil {
		cb()
	}
	if p.hooks.OnMarkDirty != nil {
		p.hooks.OnMarkDirty()
	}
	return rep, nil
}

// CompareAgainstBaselineAsync executes the revision diff off the UI thread.
func (p *AnalysisPanel) CompareAgainstBaselineAsync(onDone func(*DiffReportSummary, error)) {
	p.ensureInit()
	p.mu.Lock()
	if p.diffCancel != nil {
		p.diffCancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	p.diffCancel = cancel
	p.diffRunning = true
	p.diffErr = ""
	p.diffStatus = "Computing revision diff..."
	p.diffStatusTone = components.ToneAccent
	p.mu.Unlock()

	go func() {
		defer cancel()
		rep, err := p.CompareAgainstBaselineSync(ctx)
		p.mu.Lock()
		p.diffRunning = false
		p.mu.Unlock()
		if onDone != nil {
			onDone(rep, err)
		}
	}()
}

func (p *AnalysisPanel) pickAndLoadBaselineAsync() {
	openFn := p.OpenFileFn
	if openFn == nil {
		openFn = filedialog.PickOpenFile
	}
	filterName := strings.TrimSpace(p.hooks.BaselineFileFilter)
	if filterName == "" {
		filterName = "Project Revision (*.json)"
	}
	pattern := strings.TrimSpace(p.hooks.BaselineFileGlob)
	if pattern == "" {
		pattern = "*.json"
	}
	go func() {
		chosen, err := openFn("Select Baseline Revision", filterName, pattern)
		if err != nil {
			if !errors.Is(err, filedialog.ErrCanceled) {
				p.setDiffError(err)
			}
			return
		}
		if strings.TrimSpace(chosen) == "" {
			return
		}
		if err := p.LoadBaselineFile(chosen); err != nil {
			return
		}
		p.CompareAgainstBaselineAsync(func(rep *DiffReportSummary, dErr error) {
			if dErr == nil && rep != nil && p.hooks.PushToast != nil {
				p.hooks.PushToast(appbase.ToastSuccess, fmt.Sprintf("Loaded baseline %s", filepath.Base(chosen)), 3*time.Second)
			}
		})
	}()
}

// Layout renders the unified 3-tab analysis studio panel.
func (p *AnalysisPanel) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	p.ensureInit()
	tab := p.ActiveTab()

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.DockHeader(gtx, th, "Revision Diff, Batch Script & Monte Carlo", func(gtx layout.Context) layout.Dimensions {
				return components.Badge(gtx, th, analysisTabLabels[tab], components.ToneAccent)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.SegmentedControl(
					gtx, th,
					analysisTabLabels,
					tab,
					p.tabClicks[:],
					components.SegmentedOpts{FullWidth: true, HeightDp: unit.Dp(26)},
					func(idx int) { p.SetActiveTab(idx) },
				)
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			switch tab {
			case analysisTabScript:
				return p.layoutScriptTab(gtx, th)
			case analysisTabMC:
				return p.layoutMonteCarloTab(gtx, th)
			default:
				return p.layoutDiffTab(gtx, th)
			}
		}),
	)
}

func (p *AnalysisPanel) layoutDiffTab(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	snap := p.DiffSnapshot()
	loadLabel := strings.TrimSpace(p.hooks.BaselineFileLabel)
	if loadLabel == "" {
		loadLabel = "Load Baseline..."
	}

	var headRows []layout.Widget
	headRows = append(headRows,
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(0.40, func(gtx layout.Context) layout.Dimensions {
						return components.Button(gtx, th, &p.btnLoadBaseline, loadLabel, components.ButtonPrimary, components.ButtonCompact, false, func() {
							p.pickAndLoadBaselineAsync()
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Flexed(0.32, func(gtx layout.Context) layout.Dimensions {
						return components.Button(gtx, th, &p.btnCapBaseline, "Capture Current", components.ButtonSecondary, components.ButtonCompact, false, func() {
							_ = p.CaptureCurrentAsBaseline()
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Flexed(0.28, func(gtx layout.Context) layout.Dimensions {
						lbl := "Compare"
						if snap.Running {
							lbl = "Running..."
						}
						return components.Button(gtx, th, &p.btnRunDiff, lbl, components.ButtonSecondary, components.ButtonCompact, snap.Running, func() {
							p.CompareAgainstBaselineAsync(nil)
						})
					}),
				)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			baseName := "None loaded"
			if snap.HasBaseline {
				baseName = snap.BaselineLabel
			}
			return components.PropRowText(gtx, th, "Baseline Revision", baseName, false)
		},
		func(gtx layout.Context) layout.Dimensions {
			return components.PropRowToggle(gtx, th, "3D Ghost Overlay", snap.ShowGhost, false, &p.togGhost, func() {
				p.SetGhostOverlayEnabled(!snap.ShowGhost)
			})
		},
	)
	if snap.StatusMsg != "" {
		msg, tone := snap.StatusMsg, snap.StatusTone
		headRows = append(headRows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.Badge(gtx, th, msg, tone)
			})
		})
	}

	var kpis []DiffKPIRow
	var comps []DiffComponentRow
	hasRep := snap.Report != nil
	if hasRep {
		headRows = append(headRows, func(gtx layout.Context) layout.Dimensions {
			return components.CategoryHeader(gtx, th, &p.diffKPIHdrClk, "Engineering Delta KPIs", p.diffKPIOpen, func() {
				p.diffKPIOpen = !p.diffKPIOpen
			})
		})
		if p.diffKPIOpen {
			kpis = snap.Report.KPIs
		}
		if p.diffPartsOpen {
			comps = snap.Report.Components
		}
	}

	headN := len(headRows)
	kpiN := len(kpis)
	partsHdrN := 0
	emptyCompN := 0
	if hasRep {
		partsHdrN = 1
		if p.diffPartsOpen && len(comps) == 0 {
			emptyCompN = 1
		}
	}
	total := headN + kpiN + partsHdrN + emptyCompN + len(comps)

	return panelScrollList(gtx, th, &p.diffList, total, func(gtx layout.Context, idx int) layout.Dimensions {
		if idx < headN {
			return headRows[idx](gtx)
		}
		idx -= headN
		if idx < kpiN {
			k := kpis[idx]
			return components.PropRowText(gtx, th, k.Label, k.Value, false)
		}
		idx -= kpiN
		if hasRep && idx == 0 {
			return components.CategoryHeader(gtx, th, &p.diffPartsHdrClk,
				fmt.Sprintf("Component Changes (%d)", len(snap.Report.Components)), p.diffPartsOpen, func() {
					p.diffPartsOpen = !p.diffPartsOpen
				})
		}
		idx -= partsHdrN
		if emptyCompN == 1 && idx == 0 {
			return components.PropRowText(gtx, th, "Changes", "Revisions are structurally identical", false)
		}
		idx -= emptyCompN
		c := comps[idx]
		return components.PropRowText(gtx, th, c.ID, c.Summary, false)
	})
}
