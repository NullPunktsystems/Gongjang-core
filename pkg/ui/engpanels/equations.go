package engpanels

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/equations"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/appbase"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// EquationBindingPreset defines a quick-fill target path button in EquationsPanel.
type EquationBindingPreset struct {
	Label  string
	Target string
}

// EquationsHooks bridges domain-agnostic parametric equation authoring to a host app.
type EquationsHooks struct {
	Graph          *equations.Graph
	InitialVars    map[string]float64
	InitialEqs     map[string]string
	TargetPresets  []EquationBindingPreset
	DefaultEqName  string
	DefaultEqExpr  string
	DefaultBindVar string
	DefaultBindTgt string

	OnSetVariable func(name string, val float64) error
	OnSetEquation func(name, expr string) error
	OnBindTarget  func(varName, targetPath string) error
	SeedVariables func() (map[string]float64, error)
	ApplyToModel  func(g *equations.Graph) (string, error)
	OnSceneDirty  func()
	Log           func(category, format string, args ...any)
	PushToast     func(sev appbase.ToastSeverity, msg string, dur time.Duration)
}

// EquationNodeRow describes one variable or derived equation in the DAG UI.
type EquationNodeRow struct {
	Name       string
	IsEquation bool
	Expr       string
	Value      float64
	HasValue   bool
	TopoIndex  int
	InCycle    bool
	BoundTo    []string
}

// EquationsEvalSnapshot is a thread-safe snapshot of the parametric equations DAG state.
type EquationsEvalSnapshot struct {
	Nodes          []EquationNodeRow
	Bindings       []equations.Binding
	TopoOrder      []string
	Values         map[string]float64
	HasCycle       bool
	CyclePath      []string
	EvalError      string
	StatusMsg      string
	StatusTone     components.Tone
	LastAppliedRev string
}

// EquationsPanel provides an interactive Parametric Equations DAG Editor:
// variable and formula authoring, live topological evaluation readout, cycle-error
// highlighting, model parameter bindings, and Undo-safe Apply via EquationsHooks.
type EquationsPanel struct {
	hooks  EquationsHooks
	inited bool

	OnSceneDirty func()

	mu        sync.RWMutex
	graph     *equations.Graph
	varMap    map[string]float64
	eqMap     map[string]string
	snap      EquationsEvalSnapshot
	statusMsg string
	statusTn  components.Tone

	scrollList widget.List
	presetList widget.List
	varOpen    bool
	eqOpen     bool
	bindOpen   bool
	dagOpen    bool

	varHdrClk  widget.Clickable
	eqHdrClk   widget.Clickable
	bindHdrClk widget.Clickable
	dagHdrClk  widget.Clickable

	edVarName  widget.Editor
	edVarVal   widget.Editor
	btnSetVar  widget.Clickable
	btnSeedMod widget.Clickable

	edEqName widget.Editor
	edEqExpr widget.Editor
	btnSetEq widget.Clickable
	btnEval  widget.Clickable
	btnApply widget.Clickable

	edBindVar    widget.Editor
	edBindTarget widget.Editor
	btnAddBind   widget.Clickable

	presets      []EquationBindingPreset
	presetClicks []widget.Clickable
	rowEditClks  map[string]*widget.Clickable
	rowDelClks   map[string]*widget.Clickable
}

// DefaultEquationPresets returns domain-agnostic parameter binding presets.
func DefaultEquationPresets() []EquationBindingPreset {
	return []EquationBindingPreset{
		{Label: "Length", Target: "geometry.length"},
		{Label: "Width", Target: "geometry.width"},
		{Label: "Thickness", Target: "structure.thickness"},
		{Label: "Safety Factor", Target: "structure.safety_factor"},
	}
}

// NewEquationsPanel constructs a Parametric Equations DAG Editor panel.
func NewEquationsPanel(hooks EquationsHooks) *EquationsPanel {
	presets := append([]EquationBindingPreset(nil), hooks.TargetPresets...)
	if len(presets) == 0 {
		presets = DefaultEquationPresets()
	}
	p := &EquationsPanel{
		hooks:        hooks,
		OnSceneDirty: hooks.OnSceneDirty,
		varOpen:      true,
		eqOpen:       true,
		bindOpen:     true,
		dagOpen:      true,
		varMap:       make(map[string]float64),
		eqMap:        make(map[string]string),
		presets:      presets,
		presetClicks: make([]widget.Clickable, len(presets)),
		rowEditClks:  make(map[string]*widget.Clickable),
		rowDelClks:   make(map[string]*widget.Clickable),
	}
	p.ensureInit()
	return p
}

// ID implements dock.Panel.
func (p *EquationsPanel) ID() dock.PanelID { return "equations_dag" }

// Title implements dock.Panel.
func (p *EquationsPanel) Title() string { return "Equations DAG" }

func (p *EquationsPanel) ensureInit() {
	if p.inited {
		return
	}
	p.scrollList.Axis = layout.Vertical
	p.presetList.Axis = layout.Horizontal
	p.edVarName.SingleLine = true
	p.edVarVal.SingleLine = true
	p.edEqName.SingleLine = true
	p.edEqExpr.SingleLine = true
	p.edBindVar.SingleLine = true
	p.edBindTarget.SingleLine = true

	if p.hooks.Graph != nil {
		p.graph = p.hooks.Graph
	} else {
		p.graph = equations.NewGraph()
	}
	for k, v := range p.hooks.InitialVars {
		p.varMap[k] = v
		_ = p.graph.SetVariable(k, v)
	}
	for k, expr := range p.hooks.InitialEqs {
		p.eqMap[k] = expr
		_ = p.graph.SetEquation(k, expr)
	}
	if len(p.varMap) == 0 && len(p.eqMap) == 0 && p.hooks.SeedVariables != nil {
		_ = p.seedFromModelLocked()
	}

	defEqName := strings.TrimSpace(p.hooks.DefaultEqName)
	if defEqName == "" {
		defEqName = "derived_len"
	}
	defEqExpr := strings.TrimSpace(p.hooks.DefaultEqExpr)
	if defEqExpr == "" {
		defEqExpr = "0.5 * base_len"
	}
	defBindVar := strings.TrimSpace(p.hooks.DefaultBindVar)
	if defBindVar == "" {
		defBindVar = "base_len"
	}
	defBindTgt := strings.TrimSpace(p.hooks.DefaultBindTgt)
	if defBindTgt == "" && len(p.presets) > 0 {
		defBindTgt = p.presets[0].Target
	}

	p.edEqName.SetText(defEqName)
	p.edEqExpr.SetText(defEqExpr)
	p.edBindVar.SetText(defBindVar)
	p.edBindTarget.SetText(defBindTgt)

	_ = p.evaluateLocked()
	p.inited = true
}

// Snapshot returns a thread-safe copy of the latest DAG evaluation state.
func (p *EquationsPanel) Snapshot() EquationsEvalSnapshot {
	p.ensureInit()
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := p.snap
	out.Nodes = append([]EquationNodeRow(nil), p.snap.Nodes...)
	out.Bindings = append([]equations.Binding(nil), p.snap.Bindings...)
	out.TopoOrder = append([]string(nil), p.snap.TopoOrder...)
	out.CyclePath = append([]string(nil), p.snap.CyclePath...)
	if len(p.snap.Values) > 0 {
		out.Values = make(map[string]float64, len(p.snap.Values))
		for k, v := range p.snap.Values {
			out.Values[k] = v
		}
	}
	return out
}

// SeedFromModel imports baseline reference parameters from the host model into the DAG.
func (p *EquationsPanel) SeedFromModel() error {
	p.ensureInit()
	p.mu.Lock()
	defer p.mu.Unlock()
	err := p.seedFromModelLocked()
	_ = p.evaluateLocked()
	return err
}

func (p *EquationsPanel) seedFromModelLocked() error {
	if p.hooks.SeedVariables == nil {
		p.setStatusLocked("No host parameter seeder configured", components.ToneCaution)
		return errors.New("equations: nil seed provider")
	}
	vars, err := p.hooks.SeedVariables()
	if err != nil {
		p.setStatusLocked(err.Error(), components.ToneCaution)
		return err
	}
	seeded := 0
	for name, val := range vars {
		if !isFinite(val) || val <= 0 {
			continue
		}
		var setErr error
		if p.hooks.OnSetVariable != nil {
			setErr = p.hooks.OnSetVariable(name, val)
		} else {
			setErr = p.graph.SetVariable(name, val)
		}
		if setErr != nil {
			continue
		}
		delete(p.eqMap, name)
		p.varMap[name] = val
		seeded++
	}
	p.setStatusLocked(fmt.Sprintf("Seeded %d reference variables from active model", seeded), components.ToneNominal)
	return nil
}

// SetVariable defines or updates an independent numeric design variable and re-evaluates the DAG.
func (p *EquationsPanel) SetVariable(name string, val float64) error {
	p.ensureInit()
	cleanName := strings.TrimSpace(name)
	p.mu.Lock()
	defer p.mu.Unlock()

	var err error
	if p.hooks.OnSetVariable != nil {
		err = p.hooks.OnSetVariable(cleanName, val)
	} else {
		err = p.graph.SetVariable(cleanName, val)
	}
	if err != nil {
		p.setStatusLocked(err.Error(), components.ToneCritical)
		return err
	}
	delete(p.eqMap, cleanName)
	p.varMap[cleanName] = val
	_ = p.evaluateLocked()
	if p.snap.EvalError == "" {
		p.setStatusLocked(fmt.Sprintf("Set variable %s = %.6g", cleanName, val), components.ToneNominal)
	}
	return nil
}

// SetEquation compiles exprSrc, registers name as a derived equation node, and re-evaluates the DAG.
func (p *EquationsPanel) SetEquation(name, exprSrc string) error {
	p.ensureInit()
	cleanName := strings.TrimSpace(name)
	cleanExpr := strings.TrimSpace(exprSrc)
	if cleanName == "" && strings.Contains(cleanExpr, "=") {
		parts := strings.SplitN(cleanExpr, "=", 2)
		cleanName = strings.TrimSpace(parts[0])
		cleanExpr = strings.TrimSpace(parts[1])
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	var err error
	if p.hooks.OnSetEquation != nil {
		err = p.hooks.OnSetEquation(cleanName, cleanExpr)
	} else {
		err = p.graph.SetEquation(cleanName, cleanExpr)
	}
	if err != nil {
		p.setStatusLocked(err.Error(), components.ToneCritical)
		return err
	}
	delete(p.varMap, cleanName)
	p.eqMap[cleanName] = cleanExpr
	_ = p.evaluateLocked()
	if p.snap.EvalError == "" {
		p.setStatusLocked(fmt.Sprintf("Set equation %s = %s", cleanName, cleanExpr), components.ToneNominal)
	}
	return nil
}

// RemoveEntry deletes a variable or equation node (and any bindings from it) and re-evaluates the DAG.
func (p *EquationsPanel) RemoveEntry(name string) {
	p.ensureInit()
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.graph.Remove(cleanName)
	delete(p.varMap, cleanName)
	delete(p.eqMap, cleanName)
	_ = p.evaluateLocked()
	if p.snap.EvalError == "" {
		p.setStatusLocked(fmt.Sprintf("Removed %q from equation DAG", cleanName), components.ToneNominal)
	}
}

// BindTarget binds a variable or equation name to a canonical model target path.
func (p *EquationsPanel) BindTarget(varName, targetPath string) error {
	p.ensureInit()
	cleanVar := strings.TrimSpace(varName)
	cleanTarget := strings.TrimSpace(targetPath)
	p.mu.Lock()
	defer p.mu.Unlock()

	var err error
	if p.hooks.OnBindTarget != nil {
		err = p.hooks.OnBindTarget(cleanVar, cleanTarget)
	} else {
		err = p.graph.Bind(cleanVar, cleanTarget)
	}
	if err != nil {
		p.setStatusLocked(err.Error(), components.ToneCritical)
		return err
	}
	_ = p.evaluateLocked()
	p.setStatusLocked(fmt.Sprintf("Bound %s -> %s", cleanVar, cleanTarget), components.ToneNominal)
	return nil
}

// Evaluate recomputes the topological order and resolved values for the current DAG.
func (p *EquationsPanel) Evaluate() (map[string]float64, error) {
	p.ensureInit()
	p.mu.Lock()
	defer p.mu.Unlock()
	err := p.evaluateLocked()
	out := make(map[string]float64, len(p.snap.Values))
	for k, v := range p.snap.Values {
		out[k] = v
	}
	return out, err
}

// ApplyToModel evaluates the DAG and commits bound parameters via EquationsHooks.ApplyToModel.
func (p *EquationsPanel) ApplyToModel() (string, error) {
	p.ensureInit()
	p.mu.Lock()
	evalErr := p.evaluateLocked()
	if evalErr != nil {
		p.mu.Unlock()
		return "", evalErr
	}
	applyFn := p.hooks.ApplyToModel
	graph := p.graph
	cb := p.OnSceneDirty
	p.mu.Unlock()

	if applyFn == nil {
		err := errors.New("equations: no apply handler configured")
		p.mu.Lock()
		p.setStatusLocked(err.Error(), components.ToneCritical)
		p.mu.Unlock()
		return "", err
	}

	rev, err := applyFn(graph)
	p.mu.Lock()
	if err != nil {
		p.setStatusLocked(fmt.Sprintf("Apply failed: %v", err), components.ToneCritical)
		p.mu.Unlock()
		return "", err
	}
	p.snap.LastAppliedRev = rev
	p.setStatusLocked(fmt.Sprintf("Applied %d bindings to model (Undo-safe)", len(graph.Bindings())), components.ToneNominal)
	p.mu.Unlock()

	if p.hooks.Log != nil {
		p.hooks.Log("EQUATIONS", "Applied parametric equation DAG (%d bindings)", len(graph.Bindings()))
	}
	if p.hooks.PushToast != nil {
		p.hooks.PushToast(appbase.ToastSuccess, "Applied parametric equations to model", 3*time.Second)
	}
	if cb != nil {
		cb()
	}
	return rev, nil
}

func (p *EquationsPanel) setStatusLocked(msg string, tone components.Tone) {
	p.statusMsg = msg
	p.statusTn = tone
	p.snap.StatusMsg = msg
	p.snap.StatusTone = tone
}

func (p *EquationsPanel) evaluateLocked() error {
	order, topoErr := p.graph.TopologicalOrder()
	vals, evalErr := p.graph.Evaluate()
	if evalErr == nil && topoErr != nil {
		evalErr = topoErr
	}

	var cyclePath []string
	var cycErr *equations.CycleError
	if errors.As(evalErr, &cycErr) {
		cyclePath = append([]string(nil), cycErr.Cycle...)
	}
	cycleSet := make(map[string]bool, len(cyclePath))
	for _, n := range cyclePath {
		cycleSet[n] = true
	}

	topoIdx := make(map[string]int, len(order))
	for i, name := range order {
		topoIdx[name] = i + 1
	}

	bindings := p.graph.Bindings()
	boundTargets := make(map[string][]string, len(bindings))
	for _, b := range bindings {
		boundTargets[b.Variable] = append(boundTargets[b.Variable], b.Target)
	}

	names := make([]string, 0, len(p.varMap)+len(p.eqMap))
	for k := range p.varMap {
		names = append(names, k)
	}
	for k := range p.eqMap {
		names = append(names, k)
	}
	sort.Strings(names)

	nodes := make([]EquationNodeRow, 0, len(names))
	for _, name := range names {
		expr, isEq := p.eqMap[name]
		row := EquationNodeRow{
			Name:       name,
			IsEquation: isEq,
			Expr:       expr,
			TopoIndex:  topoIdx[name],
			InCycle:    cycleSet[name],
			BoundTo:    boundTargets[name],
		}
		if vals != nil {
			if v, ok := vals[name]; ok {
				row.Value = v
				row.HasValue = true
			}
		} else if !isEq {
			row.Value = p.varMap[name]
			row.HasValue = true
		}
		nodes = append(nodes, row)
	}

	p.snap.Nodes = nodes
	p.snap.Bindings = bindings
	p.snap.TopoOrder = order
	p.snap.Values = vals
	p.snap.HasCycle = len(cyclePath) > 0
	p.snap.CyclePath = cyclePath
	if evalErr != nil {
		p.snap.EvalError = evalErr.Error()
		p.setStatusLocked(evalErr.Error(), components.ToneCritical)
	} else {
		p.snap.EvalError = ""
		if p.statusTn == components.ToneCritical {
			p.setStatusLocked("DAG evaluated cleanly", components.ToneNominal)
		}
	}
	return evalErr
}

func (p *EquationsPanel) rowEditClick(name string) *widget.Clickable {
	clk, ok := p.rowEditClks[name]
	if !ok {
		clk = &widget.Clickable{}
		p.rowEditClks[name] = clk
	}
	return clk
}

func (p *EquationsPanel) rowDelClick(name string) *widget.Clickable {
	clk, ok := p.rowDelClks[name]
	if !ok {
		clk = &widget.Clickable{}
		p.rowDelClks[name] = clk
	}
	return clk
}

// Layout renders the Parametric Equations DAG Editor panel.
func (p *EquationsPanel) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	p.ensureInit()
	snap := p.Snapshot()

	var rows []layout.Widget

	if snap.HasCycle {
		cycleText := "Cycle Detected: " + strings.Join(snap.CyclePath, " -> ")
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.Badge(gtx, th, cycleText, components.ToneCritical)
			})
		})
	} else if snap.EvalError != "" {
		errTxt := snap.EvalError
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.Badge(gtx, th, errTxt, components.ToneCritical)
			})
		})
	} else if len(snap.TopoOrder) > 0 {
		topoText := "Eval Order: " + strings.Join(snap.TopoOrder, " -> ")
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return components.PropRowText(gtx, th, "Topological Order", topoText, false)
		})
	}

	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return components.CategoryHeader(gtx, th, &p.varHdrClk, "Design Variables", p.varOpen, func() {
			p.varOpen = !p.varOpen
		})
	})
	if p.varOpen {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(0.45, func(gtx layout.Context) layout.Dimensions {
						return components.TextInput(gtx, th, &p.edVarName, "var_name", components.TextInputOpts{Monospace: true})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Flexed(0.30, func(gtx layout.Context) layout.Dimensions {
						return components.TextInput(gtx, th, &p.edVarVal, "value", components.TextInputOpts{Monospace: true})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Button(gtx, th, &p.btnSetVar, "Set Var", components.ButtonSecondary, components.ButtonCompact, false, func() {
							rawVal := strings.TrimSpace(p.edVarVal.Text())
							if v, err := strconv.ParseFloat(rawVal, 64); err == nil {
								_ = p.SetVariable(p.edVarName.Text(), v)
							} else {
								p.mu.Lock()
								p.setStatusLocked(fmt.Sprintf("Invalid numeric value %q", rawVal), components.ToneCritical)
								p.mu.Unlock()
							}
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Button(gtx, th, &p.btnSeedMod, "Seed", components.ButtonSecondary, components.ButtonCompact, false, func() {
							_ = p.SeedFromModel()
						})
					}),
				)
			})
		})
	}

	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return components.CategoryHeader(gtx, th, &p.eqHdrClk, "Parametric Formula", p.eqOpen, func() {
			p.eqOpen = !p.eqOpen
		})
	})
	if p.eqOpen {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(0.30, func(gtx layout.Context) layout.Dimensions {
						return components.TextInput(gtx, th, &p.edEqName, "derived_len", components.TextInputOpts{Monospace: true})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Flexed(0.50, func(gtx layout.Context) layout.Dimensions {
						return components.TextInput(gtx, th, &p.edEqExpr, "0.5 * base_len", components.TextInputOpts{Monospace: true})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Button(gtx, th, &p.btnSetEq, "Set Eq", components.ButtonPrimary, components.ButtonCompact, false, func() {
							_ = p.SetEquation(p.edEqName.Text(), p.edEqExpr.Text())
						})
					}),
				)
			})
		})
	}

	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return components.CategoryHeader(gtx, th, &p.bindHdrClk, fmt.Sprintf("Model Bindings (%d)", len(snap.Bindings)), p.bindOpen, func() {
			p.bindOpen = !p.bindOpen
		})
	})
	if p.bindOpen {
		rows = append(rows,
			func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(0.34, func(gtx layout.Context) layout.Dimensions {
							return components.TextInput(gtx, th, &p.edBindVar, "variable", components.TextInputOpts{Monospace: true})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Flexed(0.46, func(gtx layout.Context) layout.Dimensions {
							return components.TextInput(gtx, th, &p.edBindTarget, "geometry.length", components.TextInputOpts{Monospace: true})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.Button(gtx, th, &p.btnAddBind, "Bind", components.ButtonSecondary, components.ButtonCompact, false, func() {
								_ = p.BindTarget(p.edBindVar.Text(), p.edBindTarget.Text())
							})
						}),
					)
				})
			},
			func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return p.presetList.Layout(gtx, len(p.presets), func(gtx layout.Context, idx int) layout.Dimensions {
						pr := p.presets[idx]
						return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return components.Button(gtx, th, &p.presetClicks[idx], pr.Label, components.ButtonSecondary, components.ButtonCompact, false, func() {
								p.edBindTarget.SetText(pr.Target)
							})
						})
					})
				})
			},
		)
	}

	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return components.CategoryHeader(gtx, th, &p.dagHdrClk, fmt.Sprintf("Live DAG Nodes (%d)", len(snap.Nodes)), p.dagOpen, func() {
			p.dagOpen = !p.dagOpen
		})
	})
	nodeCount := 0
	if p.dagOpen {
		if len(snap.Nodes) == 0 {
			rows = append(rows, func(gtx layout.Context) layout.Dimensions {
				return components.PropRowText(gtx, th, "Status", "No variables or equations defined yet", false)
			})
		} else {
			nodeCount = len(snap.Nodes)
		}
	}
	headerCount := len(rows)
	totalRows := headerCount + nodeCount

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.DockHeader(gtx, th, "Parametric Equations DAG", func(gtx layout.Context) layout.Dimensions {
				tone := components.ToneNominal
				badge := fmt.Sprintf("%d Nodes", len(snap.Nodes))
				if snap.HasCycle {
					tone = components.ToneCritical
					badge = "CYCLE ERROR"
				} else if snap.EvalError != "" {
					tone = components.ToneCaution
					badge = "EVAL ERROR"
				}
				return components.Badge(gtx, th, badge, tone)
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return panelScrollList(gtx, th, &p.scrollList, totalRows, func(gtx layout.Context, idx int) layout.Dimensions {
				if idx < headerCount {
					return rows[idx](gtx)
				}
				return p.layoutNodeRow(gtx, th, snap.Nodes[idx-headerCount])
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.layoutActionFooter(gtx, th, snap)
		}),
	)
}

func (p *EquationsPanel) layoutNodeRow(gtx layout.Context, th *theme.Theme, n EquationNodeRow) layout.Dimensions {
	editClk := p.rowEditClick(n.Name)
	delClk := p.rowDelClick(n.Name)

	valStr := "--"
	if n.HasValue {
		valStr = fmt.Sprintf("%.5g", n.Value)
	}
	desc := n.Name
	if n.IsEquation {
		desc = fmt.Sprintf("[#%d] %s = %s", n.TopoIndex, n.Name, n.Expr)
	}
	if len(n.BoundTo) > 0 {
		desc += " -> " + strings.Join(n.BoundTo, ", ")
	}

	return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := components.Label(th, desc)
				lbl.TextSize = minPanelTextSize
				lbl.MaxLines = 1
				if n.InCycle {
					lbl.Color = th.Pal.StatusCritical
				}
				return lbl.Layout(gtx, th)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				tone := components.ToneAccent
				txt := valStr
				if n.InCycle {
					tone = components.ToneCritical
					txt = "CYCLE"
				} else if !n.HasValue {
					tone = components.ToneCaution
					txt = "ERR"
				}
				return components.Badge(gtx, th, txt, tone)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.Button(gtx, th, editClk, "Edit", components.ButtonSecondary, components.ButtonCompact, false, func() {
					if n.IsEquation {
						p.edEqName.SetText(n.Name)
						p.edEqExpr.SetText(n.Expr)
					} else {
						p.edVarName.SetText(n.Name)
						p.edVarVal.SetText(strconv.FormatFloat(n.Value, 'g', 6, 64))
					}
					p.edBindVar.SetText(n.Name)
				})
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.Button(gtx, th, delClk, "Del", components.ButtonSecondary, components.ButtonCompact, false, func() {
					p.RemoveEntry(n.Name)
				})
			}),
		)
	})
}

func (p *EquationsPanel) layoutActionFooter(gtx layout.Context, th *theme.Theme, snap EquationsEvalSnapshot) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if snap.StatusMsg == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return components.Badge(gtx, th, snap.StatusMsg, snap.StatusTone)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(0.42, func(gtx layout.Context) layout.Dimensions {
						return components.Button(gtx, th, &p.btnEval, "Re-Evaluate DAG", components.ButtonSecondary, components.ButtonCompact, false, func() {
							_, _ = p.Evaluate()
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Flexed(0.58, func(gtx layout.Context) layout.Dimensions {
						return components.Button(gtx, th, &p.btnApply, "Apply to Model (Undo-Safe)", components.ButtonPrimary, components.ButtonCompact, false, func() {
							_, _ = p.ApplyToModel()
						})
					}),
				)
			}),
		)
	})
}
