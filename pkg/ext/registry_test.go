package ext_test

import (
	"context"
	"errors"
	"testing"

	"github.com/cinderflaer/gongjang-core/pkg/ext"
	"github.com/cinderflaer/gongjang-core/pkg/render/scene"
)

type dummyMenu struct{ id string }

func (d dummyMenu) ID() string                    { return d.id }
func (d dummyMenu) Menu() string                  { return "Export" }
func (d dummyMenu) Label() string                 { return "Export STEP" }
func (d dummyMenu) Shortcut() string              { return "Ctrl+Shift+S" }
func (d dummyMenu) Execute(context.Context) error { return nil }

type dummyRenderer struct{ id string }

func (d dummyRenderer) ID() string                  { return d.id }
func (d dummyRenderer) Label() string               { return "Thermal Overlay" }
func (d dummyRenderer) PrepareScene(*scene.Scene) error { return nil }

type dummySolver struct{ id string }

func (d dummySolver) ID() string     { return d.id }
func (d dummySolver) Name() string   { return "Static FEA" }
func (d dummySolver) Domain() string { return "structures" }
func (d dummySolver) Solve(_ context.Context, _ map[string]float64) (ext.SolveResult, error) {
	return ext.SolveResult{SolverID: d.id, Converged: true, Metrics: map[string]float64{"fos": 2.1}}, nil
}

type dummyExporter struct{ id string }

func (d dummyExporter) ID() string                         { return d.id }
func (d dummyExporter) Label() string                      { return "STEP AP242" }
func (d dummyExporter) FileExtension() string              { return ".step" }
func (d dummyExporter) Export(context.Context, string) error { return nil }

type dummyPanel struct{ id string }

func (d dummyPanel) ID() string              { return d.id }
func (d dummyPanel) Title() string           { return "Geometry" }
func (d dummyPanel) Zone() ext.PanelZone     { return ext.ZoneInspector }
func (d dummyPanel) Build(b ext.PanelBuilder) { b.Section("Dimensions") }

func TestAPIVersionGate(t *testing.T) {
	if err := ext.ValidateAPIVersion("aperture", ext.APIVersion); err != nil {
		t.Fatalf("expected current API version to pass, got %v", err)
	}
	err := ext.ValidateAPIVersion("stale-plugin", ext.APIVersion+1)
	if !errors.Is(err, ext.ErrIncompatibleAPIVersion) {
		t.Fatalf("expected ErrIncompatibleAPIVersion, got %v", err)
	}
}

func TestExtensionPointRegistry(t *testing.T) {
	reg := ext.NewRegistry()
	if err := reg.RegisterMenu(dummyMenu{"exp_step"}); err != nil {
		t.Fatalf("RegisterMenu: %v", err)
	}
	if err := reg.RegisterMenu(dummyMenu{"exp_step"}); !errors.Is(err, ext.ErrDuplicateExtension) {
		t.Fatalf("expected ErrDuplicateExtension, got %v", err)
	}
	if err := reg.RegisterRenderer(dummyRenderer{"thermal"}); err != nil {
		t.Fatalf("RegisterRenderer: %v", err)
	}
	if err := reg.RegisterPhysicsSolver(dummySolver{"fea"}); err != nil {
		t.Fatalf("RegisterPhysicsSolver: %v", err)
	}
	if err := reg.RegisterExporter(dummyExporter{"step"}); err != nil {
		t.Fatalf("RegisterExporter: %v", err)
	}
	if err := reg.RegisterUIPanel(dummyPanel{"geom"}); err != nil {
		t.Fatalf("RegisterUIPanel: %v", err)
	}

	if len(reg.Menus()) != 1 || len(reg.Renderers()) != 1 || len(reg.PhysicsSolvers()) != 1 || len(reg.Exporters()) != 1 {
		t.Fatalf("unexpected extension counts")
	}
	if len(reg.PanelsForZone(ext.ZoneInspector)) != 1 {
		t.Fatalf("expected 1 inspector panel")
	}
	res, err := reg.PhysicsSolvers()[0].Solve(context.Background(), nil)
	if err != nil || !res.Converged || res.Metrics["fos"] != 2.1 {
		t.Fatalf("unexpected solve result: %+v err=%v", res, err)
	}
}
