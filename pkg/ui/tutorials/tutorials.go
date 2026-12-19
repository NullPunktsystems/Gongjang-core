package tutorials

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
)

// WalkthroughID identifies a guided walkthrough scenario.
type WalkthroughID string

const (
	// PrefsSchemaVersion is the current JSON schema version for persisted tutorial progress.
	PrefsSchemaVersion = 1

	maxPrefsFileBytes = 1 << 20 // 1 MiB
)

// Step defines a single guided walkthrough milestone with a state predicate
// and an optional deterministic example builder.
type Step[S any] struct {
	ID              string
	Title           string
	Instruction     string
	SpotlightTarget string
	Predicate       func(S) bool
	Apply           func() error
	FormatNotMet    func(S) string
}

// Scenario groups the ordered steps of a guided walkthrough.
type Scenario[S any] struct {
	ID      WalkthroughID
	Title   string
	Summary string
	Steps   []Step[S]
}

// JSONStep is the declarative JSON representation of a tutorial step.
type JSONStep struct {
	ID              string `json:"id"`
	Title           string `json:"title"`
	Instruction     string `json:"instruction"`
	SpotlightTarget string `json:"spotlight_target,omitempty"`
}

// JSONScenario is the declarative JSON representation of a tutorial scenario.
type JSONScenario struct {
	ID      WalkthroughID `json:"id"`
	Title   string        `json:"title"`
	Summary string        `json:"summary,omitempty"`
	Steps   []JSONStep    `json:"steps"`
}

// LoadScenariosJSON parses declarative tutorial scenarios from JSON bytes.
func LoadScenariosJSON(data []byte) ([]JSONScenario, error) {
	if len(data) == 0 {
		return nil, errors.New("tutorials: empty scenarios JSON")
	}
	var out []JSONScenario
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("tutorials: decode scenarios JSON: %w", err)
	}
	for i, sc := range out {
		if strings.TrimSpace(string(sc.ID)) == "" {
			return nil, fmt.Errorf("tutorials: scenario[%d] has empty id", i)
		}
		if strings.TrimSpace(sc.Title) == "" {
			return nil, fmt.Errorf("tutorials: scenario %q has empty title", sc.ID)
		}
	}
	return out, nil
}

// BindJSONScenarios binds predicate and apply callbacks by step ID onto JSON scenarios.
func BindJSONScenarios[S any](
	defs []JSONScenario,
	predicates map[string]func(S) bool,
	applies map[string]func() error,
) []Scenario[S] {
	out := make([]Scenario[S], len(defs))
	for i, d := range defs {
		steps := make([]Step[S], len(d.Steps))
		for j, st := range d.Steps {
			steps[j] = Step[S]{
				ID:              st.ID,
				Title:           st.Title,
				Instruction:     st.Instruction,
				SpotlightTarget: st.SpotlightTarget,
				Predicate:       predicates[st.ID],
				Apply:           applies[st.ID],
			}
		}
		out[i] = Scenario[S]{
			ID:      d.ID,
			Title:   d.Title,
			Summary: d.Summary,
			Steps:   steps,
		}
	}
	return out
}

// Preferences persists onboarding completion, step progress, and dismissal state as JSON.
type Preferences struct {
	SchemaVersion      int                    `json:"schema_version"`
	Dismissed          bool                   `json:"dismissed"`
	Active             bool                   `json:"active"`
	ActiveScenario     WalkthroughID          `json:"active_scenario"`
	StepProgress       map[WalkthroughID]int  `json:"step_progress,omitempty"`
	CompletedScenarios map[WalkthroughID]bool `json:"completed_scenarios,omitempty"`
}

// DefaultPreferencesPath resolves the per-user onboarding state JSON file path for appID.
func DefaultPreferencesPath(appID string) (string, error) {
	id := strings.TrimSpace(appID)
	if id == "" {
		return "", errors.New("tutorials: empty appID")
	}
	if strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return "", fmt.Errorf("tutorials: invalid appID %q", appID)
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("tutorials: resolve user config dir: %w", err)
	}
	return filepath.Join(cfgDir, "nullpunkt", id, "tutorials_prefs.json"), nil
}

// PanelConfig configures hooks and metadata for a generic tutorials Panel.
type PanelConfig[S any] struct {
	Snapshot          func() S
	OnCaptureBaseline func()
	OnDirty           func()
	PrefsPath         string
	HeaderLabel       string
	InitialScenario   WalkthroughID
	PanelID           dock.PanelID
	PanelTitle        string
}

// Panel manages interactive guided walkthroughs and renders a compact CAD banner.
// When Dismissed == true or Active == false, Layout returns zero Dimensions with 0 allocations.
type Panel[S any] struct {
	Dismissed      bool
	Active         bool
	ActiveScenario WalkthroughID
	StepIndex      int

	cfg                PanelConfig[S]
	scenarios          []Scenario[S]
	stepProgress       map[WalkthroughID]int
	completedScenarios map[WalkthroughID]bool
	prefsPath          string
	lastStatus         string

	scenarioList widget.List
	scenarioClks []widget.Clickable
	applyClk     widget.Clickable
	resetClk     widget.Clickable
	dismissClk   widget.Clickable
}

// NewPanel constructs a guided-walkthrough Panel for the given scenarios.
func NewPanel[S any](scenarios []Scenario[S], cfg PanelConfig[S]) *Panel[S] {
	copied := make([]Scenario[S], len(scenarios))
	for i, sc := range scenarios {
		sc.Steps = append([]Step[S](nil), sc.Steps...)
		copied[i] = sc
	}
	initial := cfg.InitialScenario
	if initial == "" && len(copied) > 0 {
		initial = copied[0].ID
	}
	if strings.TrimSpace(cfg.HeaderLabel) == "" {
		cfg.HeaderLabel = "GUIDED WALKTHROUGH"
	}
	if cfg.PanelID == "" {
		cfg.PanelID = "tutorials"
	}
	if strings.TrimSpace(cfg.PanelTitle) == "" {
		cfg.PanelTitle = "Guided Walkthroughs"
	}
	p := &Panel[S]{
		Dismissed:          false,
		Active:             len(copied) > 0,
		ActiveScenario:     initial,
		cfg:                cfg,
		scenarios:          copied,
		stepProgress:       make(map[WalkthroughID]int, len(copied)),
		completedScenarios: make(map[WalkthroughID]bool, len(copied)),
		prefsPath:          strings.TrimSpace(cfg.PrefsPath),
		scenarioClks:       make([]widget.Clickable, len(copied)),
	}
	p.captureBaseline()
	return p
}

// ID implements dock.Panel.
func (p *Panel[S]) ID() dock.PanelID {
	if p == nil {
		return "tutorials"
	}
	return p.cfg.PanelID
}

// Title implements dock.Panel.
func (p *Panel[S]) Title() string {
	if p == nil {
		return "Guided Walkthroughs"
	}
	return p.cfg.PanelTitle
}

// LastStatus returns the most recent status or error string recorded by the panel.
func (p *Panel[S]) LastStatus() string {
	if p == nil {
		return ""
	}
	return p.lastStatus
}

// Scenarios returns a copy of all registered walkthrough scenarios.
func (p *Panel[S]) Scenarios() []Scenario[S] {
	if p == nil {
		return nil
	}
	out := make([]Scenario[S], len(p.scenarios))
	copy(out, p.scenarios)
	return out
}

// SetPreferencesPath binds an optional JSON persistence path saved on completion or dismissal.
func (p *Panel[S]) SetPreferencesPath(path string) {
	if p == nil {
		return
	}
	p.prefsPath = strings.TrimSpace(path)
}

// SelectScenario activates the requested walkthrough scenario and clears Dismissed.
func (p *Panel[S]) SelectScenario(id WalkthroughID) bool {
	if p == nil {
		return false
	}
	idx := p.scenarioIndex(id)
	if idx < 0 {
		return false
	}
	p.ActiveScenario = id
	p.Active = true
	p.Dismissed = false
	p.StepIndex = p.stepProgress[id]
	maxStep := len(p.scenarios[idx].Steps)
	if p.StepIndex < 0 || p.StepIndex > maxStep {
		p.StepIndex = 0
	}
	p.lastStatus = ""
	p.captureBaseline()
	p.persistBestEffort()
	p.markDirty()
	return true
}

// ResetScenario restarts the active walkthrough from Step 0.
func (p *Panel[S]) ResetScenario() {
	if p == nil {
		return
	}
	id := p.ActiveScenario
	p.stepProgress[id] = 0
	p.completedScenarios[id] = false
	p.StepIndex = 0
	p.Active = true
	p.Dismissed = false
	p.lastStatus = ""
	p.captureBaseline()
	p.persistBestEffort()
	p.markDirty()
}

// Dismiss hides the walkthrough banner immediately so Layout returns 0x0 with zero clutter.
func (p *Panel[S]) Dismiss() {
	if p == nil {
		return
	}
	p.Dismissed = true
	p.Active = false
	p.persistBestEffort()
	p.markDirty()
}

// Reopen restores the walkthrough banner from a dismissed state.
func (p *Panel[S]) Reopen() {
	if p == nil {
		return
	}
	p.Dismissed = false
	p.Active = true
	p.persistBestEffort()
	p.markDirty()
}

// IsScenarioCompleted reports whether id has passed all walkthrough steps.
func (p *Panel[S]) IsScenarioCompleted(id WalkthroughID) bool {
	if p == nil {
		return false
	}
	return p.completedScenarios[id]
}

// CurrentScenario returns the active Scenario definition.
func (p *Panel[S]) CurrentScenario() (Scenario[S], bool) {
	if p == nil {
		return Scenario[S]{}, false
	}
	idx := p.scenarioIndex(p.ActiveScenario)
	if idx < 0 {
		return Scenario[S]{}, false
	}
	return p.scenarios[idx], true
}

// CurrentStep returns the active Step definition if the scenario is not yet complete.
func (p *Panel[S]) CurrentStep() (Step[S], bool) {
	sc, ok := p.CurrentScenario()
	if !ok || p.completedScenarios[sc.ID] || p.StepIndex < 0 || p.StepIndex >= len(sc.Steps) {
		return Step[S]{}, false
	}
	return sc.Steps[p.StepIndex], true
}

// CurrentSnapshot obtains a live state snapshot via PanelConfig.Snapshot.
func (p *Panel[S]) CurrentSnapshot() S {
	var zero S
	if p == nil || p.cfg.Snapshot == nil {
		return zero
	}
	return p.cfg.Snapshot()
}

// EvaluateSnapshot inspects snap against the active scenario's step predicates and
// auto-advances through all consecutively satisfied steps. Returns true if progress changed.
func (p *Panel[S]) EvaluateSnapshot(snap S) bool {
	if p == nil || p.Dismissed || !p.Active {
		return false
	}
	idx := p.scenarioIndex(p.ActiveScenario)
	if idx < 0 {
		return false
	}
	sc := p.scenarios[idx]
	if p.completedScenarios[sc.ID] {
		return false
	}

	advanced := false
	for p.StepIndex < len(sc.Steps) {
		step := sc.Steps[p.StepIndex]
		if step.Predicate == nil || !step.Predicate(snap) {
			break
		}
		p.StepIndex++
		p.stepProgress[sc.ID] = p.StepIndex
		advanced = true
	}
	if p.StepIndex >= len(sc.Steps) {
		p.completedScenarios[sc.ID] = true
		p.lastStatus = fmt.Sprintf("Completed %s walkthrough", sc.Title)
		advanced = true
	}
	if advanced {
		p.persistBestEffort()
		p.markDirty()
	}
	return advanced
}

// Sync evaluates the current live snapshot for auto-advance.
func (p *Panel[S]) Sync() bool {
	if p == nil || p.Dismissed || !p.Active {
		return false
	}
	return p.EvaluateSnapshot(p.CurrentSnapshot())
}

// ApplyCurrentStep executes the current step's Apply hook and validates step progression.
func (p *Panel[S]) ApplyCurrentStep() error {
	if p == nil {
		return errors.New("tutorials: nil panel")
	}
	idx := p.scenarioIndex(p.ActiveScenario)
	if idx < 0 {
		return fmt.Errorf("tutorials: unknown scenario %q", p.ActiveScenario)
	}
	sc := p.scenarios[idx]
	if p.completedScenarios[sc.ID] || p.StepIndex >= len(sc.Steps) {
		p.completedScenarios[sc.ID] = true
		p.persistBestEffort()
		return nil
	}

	step := sc.Steps[p.StepIndex]
	if step.Apply != nil {
		if err := step.Apply(); err != nil {
			p.lastStatus = err.Error()
			return err
		}
	}
	snap := p.CurrentSnapshot()
	if step.Predicate != nil && !step.Predicate(snap) {
		detail := ""
		if step.FormatNotMet != nil {
			detail = strings.TrimSpace(step.FormatNotMet(snap))
		}
		var err error
		if detail != "" {
			err = fmt.Errorf("tutorials: step %q predicate not yet satisfied (%s)", step.Title, detail)
		} else {
			err = fmt.Errorf("tutorials: step %q predicate not yet satisfied", step.Title)
		}
		p.lastStatus = err.Error()
		return err
	}
	p.EvaluateSnapshot(snap)
	return nil
}

// SavePreferences writes onboarding completion and dismissal state atomically as JSON.
func (p *Panel[S]) SavePreferences(path string) error {
	if p == nil {
		return errors.New("tutorials: nil panel")
	}
	target := strings.TrimSpace(path)
	if target == "" {
		target = p.prefsPath
	}
	if target == "" {
		return errors.New("tutorials: empty preferences path")
	}
	if err := safeio.ValidateSafePath(target); err != nil {
		return fmt.Errorf("tutorials: unsafe preferences path: %w", err)
	}
	clean := filepath.Clean(target)
	if err := os.MkdirAll(filepath.Dir(clean), 0o750); err != nil {
		return fmt.Errorf("tutorials: mkdir preferences dir: %w", err)
	}

	prefs := p.ExportPreferences()
	raw, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return fmt.Errorf("tutorials: encode preferences: %w", err)
	}
	tmp := clean + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("tutorials: write temp preferences: %w", err)
	}
	if err := os.Rename(tmp, clean); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("tutorials: commit preferences: %w", err)
	}
	p.prefsPath = clean
	return nil
}

// LoadPreferences restores onboarding completion, step index, and dismissal state from JSON.
func (p *Panel[S]) LoadPreferences(path string) error {
	if p == nil {
		return errors.New("tutorials: nil panel")
	}
	target := strings.TrimSpace(path)
	if target == "" {
		target = p.prefsPath
	}
	if target == "" {
		return errors.New("tutorials: empty preferences path")
	}
	if err := safeio.ValidateSafePath(target); err != nil {
		return fmt.Errorf("tutorials: unsafe preferences path: %w", err)
	}
	clean := filepath.Clean(target)
	raw, err := safeio.ReadFileBounded(clean, maxPrefsFileBytes)
	if err != nil {
		return fmt.Errorf("tutorials: read preferences: %w", err)
	}
	var prefs Preferences
	if err := json.Unmarshal(raw, &prefs); err != nil {
		return fmt.Errorf("tutorials: decode preferences: %w", err)
	}
	p.prefsPath = clean
	p.ApplyPreferences(prefs)
	return nil
}

// ExportPreferences snapshots the panel's persistence state.
func (p *Panel[S]) ExportPreferences() Preferences {
	prog := make(map[WalkthroughID]int, len(p.stepProgress))
	for k, v := range p.stepProgress {
		prog[k] = v
	}
	comp := make(map[WalkthroughID]bool, len(p.completedScenarios))
	for k, v := range p.completedScenarios {
		comp[k] = v
	}
	return Preferences{
		SchemaVersion:      PrefsSchemaVersion,
		Dismissed:          p.Dismissed,
		Active:             p.Active,
		ActiveScenario:     p.ActiveScenario,
		StepProgress:       prog,
		CompletedScenarios: comp,
	}
}

// ApplyPreferences applies a Preferences snapshot onto p.
func (p *Panel[S]) ApplyPreferences(prefs Preferences) {
	if p == nil {
		return
	}
	p.Dismissed = prefs.Dismissed
	p.Active = prefs.Active && !prefs.Dismissed
	if p.scenarioIndex(prefs.ActiveScenario) >= 0 {
		p.ActiveScenario = prefs.ActiveScenario
	}
	if p.stepProgress == nil {
		p.stepProgress = make(map[WalkthroughID]int, len(p.scenarios))
	}
	for k, v := range prefs.StepProgress {
		if p.scenarioIndex(k) >= 0 && v >= 0 {
			p.stepProgress[k] = v
		}
	}
	if p.completedScenarios == nil {
		p.completedScenarios = make(map[WalkthroughID]bool, len(p.scenarios))
	}
	for k, v := range prefs.CompletedScenarios {
		if p.scenarioIndex(k) >= 0 {
			p.completedScenarios[k] = v
		}
	}
	p.StepIndex = p.stepProgress[p.ActiveScenario]
}

func (p *Panel[S]) scenarioIndex(id WalkthroughID) int {
	for i, sc := range p.scenarios {
		if sc.ID == id {
			return i
		}
	}
	return -1
}

func (p *Panel[S]) captureBaseline() {
	if p.cfg.OnCaptureBaseline != nil {
		p.cfg.OnCaptureBaseline()
	}
}

func (p *Panel[S]) persistBestEffort() {
	if p.prefsPath != "" {
		_ = p.SavePreferences(p.prefsPath)
	}
}

func (p *Panel[S]) markDirty() {
	if p.cfg.OnDirty != nil {
		p.cfg.OnDirty()
	}
}
