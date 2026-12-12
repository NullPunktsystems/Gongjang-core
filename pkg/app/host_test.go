package app_test

import (
	"context"
	"errors"
	"testing"

	gjapp "github.com/NullPunktsystems/Gongjang-core/pkg/app"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/vector"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ext"
	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/gpuvk"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

type stubPlugin struct {
	gjapp.BasePlugin
	apiVersion int
	mesh       *scene.MeshBuffer
	liv        livery.LiverySpec
}

type stubPanel struct{}

func (stubPanel) ID() string              { return "cnc.params" }
func (stubPanel) Title() string           { return "PART DIMENSIONS" }
func (stubPanel) Zone() ext.PanelZone     { return ext.ZoneInspector }
func (stubPanel) Build(b ext.PanelBuilder) { b.Section("PART DIMENSIONS"); b.Metric("Alloy", "Ti-6Al-4V", true) }

type stubExporter struct{}

func (stubExporter) ID() string                               { return "cnc.svg" }
func (stubExporter) Label() string                            { return "ASME Y14.5 SVG" }
func (stubExporter) FileExtension() string                    { return ".svg" }
func (stubExporter) Export(_ context.Context, _ string) error { return nil }

func (p *stubPlugin) Manifest() gjapp.AppManifest {
	return gjapp.AppManifest{
		ID:             "cnc-starter",
		Name:           "CNC Studio",
		DisplayTitle:   "CNC Studio — Powered by Gongjang Core",
		Version:        "0.3.0",
		CoreAPIVersion: p.apiVersion,
		FileExtension:  ".cnc",
		DefaultDark:    true,
		ShowRightDock:  true,
	}
}

func (p *stubPlugin) RegisterExtensions(reg *ext.Registry) error {
	if err := reg.RegisterUIPanel(stubPanel{}); err != nil {
		return err
	}
	return reg.RegisterExporter(stubExporter{})
}

func (p *stubPlugin) Tabs() []gjapp.TabSpec {
	return []gjapp.TabSpec{
		{ID: "3d", Label: "3D", Kind: gjapp.TabViewport3D},
		{ID: "blueprints", Label: "Blueprints", Kind: gjapp.TabBlueprint},
	}
}

func (p *stubPlugin) Scene() *scene.Scene {
	return &scene.Scene{
		Primary:   p.mesh,
		CompNames: map[uint32]string{1: "base_plate", 2: "housing", 3: "flange", 4: "shaft", 5: "gusset"},
		Livery:    &p.liv,
	}
}

func (p *stubPlugin) BlueprintSheets() []*vector.SheetDocument {
	doc, err := gjapp.BuildPartBlueprintHLR(p.mesh, "CNC DRIVE HOUSING", "GJ-100", "TI-6AL-4V", 18.4)
	if err != nil {
		return nil
	}
	return []*vector.SheetDocument{doc}
}

func (p *stubPlugin) StatusBar() gjapp.StatusBarSnapshot {
	return gjapp.StatusBarSnapshot{
		ProjectLabel: "CNC Drive Housing",
		StatusBadge:  "BUILDABLE",
		StatusOK:     true,
		UnitsLabel:   "SI (mm)",
		SyncLabel:    "Local",
	}
}

func TestIndustryPluginHostAndHeadlessRender(t *testing.T) {
	pl := &stubPlugin{
		apiVersion: ext.APIVersion,
		mesh:       scene.BuildSampleIndustrialAssembly(0.62, 0.36, 0.14),
		liv:        livery.DefaultLivery(),
	}
	pl.SetViewportShading(gpuvk.ShadingPBRWithEdges)
	pl.Camera().Distance = 1.45

	host, err := gjapp.NewHost(pl, gjapp.LaunchOptions{InitialTab: "3d"})
	if err != nil {
		t.Fatalf("NewHost: %v", err)
	}
	defer host.Close()
	if host.ActiveTabIdx != 0 {
		t.Fatalf("expected tab 0, got %d", host.ActiveTabIdx)
	}
	if len(host.Ext.PanelsForZone(ext.ZoneInspector)) != 1 {
		t.Fatalf("expected 1 registered inspector GongjangPanel, got %d", len(host.Ext.PanelsForZone(ext.ZoneInspector)))
	}
	if len(host.Ext.Exporters()) != 1 {
		t.Fatalf("expected 1 registered exporter, got %d", len(host.Ext.Exporters()))
	}

	img, err := gjapp.RenderHeadlessFrame(pl, 640, 360, true)
	if err != nil {
		t.Fatalf("RenderHeadlessFrame: %v", err)
	}
	if img.Bounds().Dx() != 640 || img.Bounds().Dy() != 360 {
		t.Fatalf("unexpected frame size: %v", img.Bounds())
	}
	nonZeroAlpha := 0
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 0 {
			nonZeroAlpha++
		}
	}
	if nonZeroAlpha == 0 {
		t.Fatalf("RenderHeadlessFrame produced a completely blank image")
	}

	sheets := pl.BlueprintSheets()
	if len(sheets) != 1 {
		t.Fatalf("expected 1 blueprint sheet, got %d", len(sheets))
	}
	svg, err := vector.ExportSVG(sheets[0])
	if err != nil || len(svg) < 1000 {
		t.Fatalf("ExportSVG failed: len=%d err=%v", len(svg), err)
	}
}

func TestNewHostRejectsIncompatibleAPIVersion(t *testing.T) {
	bad := &stubPlugin{
		apiVersion: ext.APIVersion + 99,
		mesh:       scene.BuildSampleIndustrialAssembly(0.5, 0.3, 0.12),
		liv:        livery.DefaultLivery(),
	}
	host, err := gjapp.NewHost(bad, gjapp.LaunchOptions{})
	if host != nil {
		host.Close()
		t.Fatalf("expected nil host on API version mismatch")
	}
	if !errors.Is(err, ext.ErrIncompatibleAPIVersion) {
		t.Fatalf("expected ErrIncompatibleAPIVersion, got %v", err)
	}
}

type nilCameraPlugin struct {
	stubPlugin
}

func (p *nilCameraPlugin) Camera() *camera.State { return nil }
func (p *nilCameraPlugin) Tabs() []gjapp.TabSpec { return nil }

func TestHostSafetyNilCameraCloseIdempotentAndBounds(t *testing.T) {
	pl := &nilCameraPlugin{
		stubPlugin: stubPlugin{
			apiVersion: ext.APIVersion,
			mesh:       scene.BuildSampleIndustrialAssembly(0.5, 0.3, 0.12),
			liv:        livery.DefaultLivery(),
		},
	}
	host, err := gjapp.NewHost(pl, gjapp.LaunchOptions{})
	if err != nil {
		t.Fatalf("NewHost: %v", err)
	}
	// Close must be idempotent and nil-safe.
	host.Close()
	host.Close()
	var nilHost *gjapp.Host
	nilHost.Close()

	// RenderHeadlessFrame must handle nil Camera() without panicking.
	img, err := gjapp.RenderHeadlessFrame(pl, 64, 64, true)
	if err != nil {
		t.Fatalf("RenderHeadlessFrame with nil camera: %v", err)
	}
	if img.Bounds().Dx() != 64 || img.Bounds().Dy() != 64 {
		t.Fatalf("unexpected frame bounds: %v", img.Bounds())
	}
}
