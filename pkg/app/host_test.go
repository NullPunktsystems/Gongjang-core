package app_test

import (
	"testing"

	gjapp "github.com/cinderflaer/gongjang-core/pkg/app"
	"github.com/cinderflaer/gongjang-core/pkg/blueprint/vector"
	"github.com/cinderflaer/gongjang-core/pkg/livery"
	"github.com/cinderflaer/gongjang-core/pkg/render/gpuvk"
	"github.com/cinderflaer/gongjang-core/pkg/render/scene"
)

type stubPlugin struct {
	gjapp.BasePlugin
	mesh *scene.MeshBuffer
	liv  livery.LiverySpec
}

func (p *stubPlugin) Manifest() gjapp.AppManifest {
	return gjapp.AppManifest{
		ID:            "cnc-starter",
		Name:          "CNC Studio",
		DisplayTitle:  "CNC Studio — Powered by Gongjang Core",
		Version:       "0.2.0",
		FileExtension: ".cnc",
		DefaultDark:   true,
		ShowRightDock: true,
	}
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
		mesh: scene.BuildSampleIndustrialAssembly(0.62, 0.36, 0.14),
		liv:  livery.DefaultLivery(),
	}
	pl.SetViewportShading(gpuvk.ShadingPBRWithEdges)
	pl.Camera().Distance = 1.45

	host := gjapp.NewHost(pl, gjapp.LaunchOptions{InitialTab: "3d"})
	defer host.Close()
	if host.ActiveTabIdx != 0 {
		t.Fatalf("expected tab 0, got %d", host.ActiveTabIdx)
	}

	img, err := gjapp.RenderHeadlessFrame(pl, 640, 360, true)
	if err != nil {
		t.Fatalf("RenderHeadlessFrame: %v", err)
	}
	if img.Bounds().Dx() != 640 || img.Bounds().Dy() != 360 {
		t.Fatalf("unexpected frame size: %v", img.Bounds())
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
