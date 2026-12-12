// Package ext defines Gongjang Core's versioned, contract-first Extension Point
// API. Domain applications (such as aerospace, robotics, automotive, or CNC
// IDEs) extend the engine strictly through Go interfaces rather than reaching
// into internal rendering or UI backends.
//
// Every plugin declares TargetAPIVersion() matching ext.APIVersion. When the
// core introduces a breaking contract change, APIVersion increments and
// Registry.ValidateAPI rejects incompatible plugins cleanly with
// ErrIncompatibleAPIVersion instead of failing at runtime.
package ext

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

// APIVersion is the monotonically increasing Gongjang Core plugin contract version.
// Increment whenever a breaking change is made to an extension interface.
const APIVersion = 1

var (
	// ErrIncompatibleAPIVersion is returned when a plugin targets a Core API
	// version that does not match ext.APIVersion.
	ErrIncompatibleAPIVersion = errors.New("gongjang-core/ext: incompatible plugin API version")

	// ErrDuplicateExtension is returned when registering two extensions with the same ID.
	ErrDuplicateExtension = errors.New("gongjang-core/ext: duplicate extension ID")
)

// ValidateAPIVersion checks that a plugin's declared API version matches Core's APIVersion.
func ValidateAPIVersion(pluginName string, targetVersion int) error {
	if targetVersion != APIVersion {
		return fmt.Errorf("%w: plugin %q targets API v%d, core requires v%d",
			ErrIncompatibleAPIVersion, pluginName, targetVersion, APIVersion)
	}
	return nil
}

// PanelZone identifies which machined dock zone hosts a GongjangPanel.
type PanelZone string

const (
	ZoneExplorer  PanelZone = "explorer"
	ZoneInspector PanelZone = "inspector"
	ZoneBottom    PanelZone = "bottom"
	ZoneWorkspace PanelZone = "workspace"
)

// PanelBuilder is the backend-agnostic declarative UI builder passed to
// GongjangPanel.Build so domain plugins render crisp industrial controls
// (sections, metrics, sliders, toggles, action buttons) without importing Gio.
type PanelBuilder interface {
	Section(title string)
	Metric(label, value string, nominal bool)
	Slider(id, label string, value, minVal, maxVal float64, unitLabel string, onChange func(float64))
	Toggle(id, label string, value bool, onChange func(bool))
	Action(id, label string, primary bool, onClick func())
}

// GongjangPanel is the contract implemented by domain UI panels.
// Panels describe intent via PanelBuilder; Core renders them with its exact
// machined industrial chrome, typography, and theme tokens.
type GongjangPanel interface {
	ID() string
	Title() string
	Zone() PanelZone
	Build(b PanelBuilder)
}

// MenuExtension registers a top-level menu command and optional keyboard shortcut.
type MenuExtension interface {
	ID() string
	Menu() string // e.g. "File", "Edit", "Geometry", "Analysis", "Export"
	Label() string
	Shortcut() string // e.g. "Ctrl+E", "F", ""
	Execute(ctx context.Context) error
}

// RendererExtension registers a custom 3D visualization or overlay pass.
type RendererExtension interface {
	ID() string
	Label() string
	PrepareScene(sc *scene.Scene) error
}

// SolveResult holds standardized scalar telemetry and status returned by a PhysicsSolver.
type SolveResult struct {
	SolverID  string             `json:"solver_id"`
	Converged bool               `json:"converged"`
	Metrics   map[string]float64 `json:"metrics"`
	Warnings  []string           `json:"warnings,omitempty"`
}

// PhysicsSolver registers a domain physics or engineering analysis kernel
// (aerodynamics, FEA, CFD, thermal, kinematics, stealth, or circuit simulation).
type PhysicsSolver interface {
	ID() string
	Name() string
	Domain() string // e.g. "aero", "structures", "thermal", "flight"
	Solve(ctx context.Context, params map[string]float64) (SolveResult, error)
}

// Exporter registers an engineering artifact exporter (STEP AP242, IGES, DXF,
// ASME Y14.5 SVG, PDF/A, BOM CSV, or signed TDP ZIP).
type Exporter interface {
	ID() string
	Label() string
	FileExtension() string // e.g. ".svg", ".step", ".dxf", ".zip"
	Export(ctx context.Context, targetPath string) error
}

// Registry is Gongjang Core's explicit Extension Point container.
// Plugins register capabilities strictly through its five extension points:
// RegisterMenu, RegisterRenderer, RegisterPhysicsSolver, RegisterExporter,
// and RegisterUIPanel.
type Registry struct {
	mu        sync.RWMutex
	menus     map[string]MenuExtension
	renderers map[string]RendererExtension
	solvers   map[string]PhysicsSolver
	exporters map[string]Exporter
	panels    map[string]GongjangPanel
}

// NewRegistry creates an empty, concurrency-safe extension point registry.
func NewRegistry() *Registry {
	return &Registry{
		menus:     make(map[string]MenuExtension),
		renderers: make(map[string]RendererExtension),
		solvers:   make(map[string]PhysicsSolver),
		exporters: make(map[string]Exporter),
		panels:    make(map[string]GongjangPanel),
	}
}

// RegisterMenu adds a MenuExtension to the Core menu bar and command palette.
func (r *Registry) RegisterMenu(m MenuExtension) error {
	if m == nil || m.ID() == "" {
		return fmt.Errorf("gongjang-core/ext: invalid menu extension")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.menus == nil {
		r.menus = make(map[string]MenuExtension)
	}
	if _, dup := r.menus[m.ID()]; dup {
		return fmt.Errorf("%w: menu %q", ErrDuplicateExtension, m.ID())
	}
	r.menus[m.ID()] = m
	return nil
}

// RegisterRenderer adds a custom 3D RendererExtension pass.
func (r *Registry) RegisterRenderer(ren RendererExtension) error {
	if ren == nil || ren.ID() == "" {
		return fmt.Errorf("gongjang-core/ext: invalid renderer extension")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.renderers == nil {
		r.renderers = make(map[string]RendererExtension)
	}
	if _, dup := r.renderers[ren.ID()]; dup {
		return fmt.Errorf("%w: renderer %q", ErrDuplicateExtension, ren.ID())
	}
	r.renderers[ren.ID()] = ren
	return nil
}

// RegisterPhysicsSolver adds a domain PhysicsSolver kernel.
func (r *Registry) RegisterPhysicsSolver(s PhysicsSolver) error {
	if s == nil || s.ID() == "" {
		return fmt.Errorf("gongjang-core/ext: invalid physics solver")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.solvers == nil {
		r.solvers = make(map[string]PhysicsSolver)
	}
	if _, dup := r.solvers[s.ID()]; dup {
		return fmt.Errorf("%w: solver %q", ErrDuplicateExtension, s.ID())
	}
	r.solvers[s.ID()] = s
	return nil
}

// RegisterExporter adds an engineering artifact Exporter (STEP, DXF, SVG, TDP, etc.).
func (r *Registry) RegisterExporter(e Exporter) error {
	if e == nil || e.ID() == "" {
		return fmt.Errorf("gongjang-core/ext: invalid exporter")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.exporters == nil {
		r.exporters = make(map[string]Exporter)
	}
	if _, dup := r.exporters[e.ID()]; dup {
		return fmt.Errorf("%w: exporter %q", ErrDuplicateExtension, e.ID())
	}
	r.exporters[e.ID()] = e
	return nil
}

// RegisterUIPanel adds a declarative GongjangPanel to its declared dock zone.
func (r *Registry) RegisterUIPanel(p GongjangPanel) error {
	if p == nil || p.ID() == "" {
		return fmt.Errorf("gongjang-core/ext: invalid UI panel")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.panels == nil {
		r.panels = make(map[string]GongjangPanel)
	}
	if _, dup := r.panels[p.ID()]; dup {
		return fmt.Errorf("%w: panel %q", ErrDuplicateExtension, p.ID())
	}
	r.panels[p.ID()] = p
	return nil
}

// Menus returns all registered menus sorted by ID.
func (r *Registry) Menus() []MenuExtension {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]MenuExtension, 0, len(r.menus))
	for _, v := range r.menus {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

// Renderers returns all registered renderer extensions sorted by ID.
func (r *Registry) Renderers() []RendererExtension {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]RendererExtension, 0, len(r.renderers))
	for _, v := range r.renderers {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

// PhysicsSolvers returns all registered physics solvers sorted by ID.
func (r *Registry) PhysicsSolvers() []PhysicsSolver {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]PhysicsSolver, 0, len(r.solvers))
	for _, v := range r.solvers {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

// Exporters returns all registered exporters sorted by ID.
func (r *Registry) Exporters() []Exporter {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Exporter, 0, len(r.exporters))
	for _, v := range r.exporters {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

// PanelsForZone returns all registered UI panels targeting zone, sorted by ID.
func (r *Registry) PanelsForZone(zone PanelZone) []GongjangPanel {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []GongjangPanel
	for _, p := range r.panels {
		if p.Zone() == zone {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}
