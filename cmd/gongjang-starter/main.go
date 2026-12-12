// Command gongjang-starter demonstrates a complete vertical industrial CAD app
// built strictly through Gongjang Core's versioned Extension Points (pkg/ext)
// and IndustryPlugin host (pkg/app) — importing ZERO gioui.org packages!
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"

	gjapp "github.com/NullPunktsystems/Gongjang-core/pkg/app"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/vector"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ext"
	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/gpuvk"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

type cncDrivePlugin struct {
	gjapp.BasePlugin
	lengthM, flangeM, boreM float64
	mesh                    *scene.MeshBuffer
	liv                     livery.LiverySpec
}

func newCNCDrivePlugin() *cncDrivePlugin {
	p := &cncDrivePlugin{
		lengthM: 0.62,
		flangeM: 0.36,
		boreM:   0.14,
		liv:     livery.DefaultLivery(),
	}
	p.SetViewportShading(gpuvk.ShadingPBRWithEdges)
	p.Camera().Distance = 1.45
	p.rebuild()
	return p
}

func (p *cncDrivePlugin) rebuild() {
	p.mesh = scene.BuildSampleIndustrialAssembly(p.lengthM, p.flangeM, p.boreM)
}

func (p *cncDrivePlugin) Manifest() gjapp.AppManifest {
	return gjapp.AppManifest{
		ID:             "cnc-starter",
		Name:           "GONGJANG STARTER",
		DisplayTitle:   "Gongjang Starter — Industrial CAD Template",
		Version:        "0.3.0",
		CoreAPIVersion: ext.APIVersion,
		FileExtension:  ".gj",
		DefaultWidth:   1360,
		DefaultHeight:  840,
		DefaultDark:    true,
		ShowRightDock:  true,
	}
}

func (p *cncDrivePlugin) Tabs() []gjapp.TabSpec {
	return []gjapp.TabSpec{
		{ID: "3d", Label: "3D", Kind: gjapp.TabViewport3D},
		{ID: "blueprints", Label: "Blueprints", Kind: gjapp.TabBlueprint},
	}
}

func (p *cncDrivePlugin) RegisterExtensions(reg *ext.Registry) error {
	if err := reg.RegisterUIPanel(&cncParamsPanel{p: p}); err != nil {
		return err
	}
	return reg.RegisterExporter(&cncSVGExporter{p: p})
}

func (p *cncDrivePlugin) Scene() *scene.Scene {
	return &scene.Scene{
		Primary:   p.mesh,
		CompNames: map[uint32]string{1: "base_plate", 2: "housing", 3: "flange", 4: "shaft", 5: "gusset"},
		Livery:    &p.liv,
	}
}

func (p *cncDrivePlugin) BlueprintSheets() []*vector.SheetDocument {
	doc, err := gjapp.BuildPartBlueprintHLR(p.mesh, "CNC DRIVE HOUSING & FLANGE ASSEMBLY", "GJ-ASM-100", "TI-6AL-4V AMS 4911", 18.4)
	if err != nil {
		return nil
	}
	return []*vector.SheetDocument{doc}
}

func (p *cncDrivePlugin) StatusBar() gjapp.StatusBarSnapshot {
	return gjapp.StatusBarSnapshot{
		ProjectLabel: fmt.Sprintf("CNC Drive Housing (%d tris)", p.mesh.TriangleCount()),
		StatusBadge:  "BUILDABLE",
		StatusOK:     true,
		UnitsLabel:   "SI (mm)",
		SyncLabel:    "Local",
	}
}

// cncParamsPanel implements ext.GongjangPanel with ZERO Gio imports.
type cncParamsPanel struct{ p *cncDrivePlugin }

func (c *cncParamsPanel) ID() string          { return "cnc_params" }
func (c *cncParamsPanel) Title() string       { return "CNC DRIVE HOUSING" }
func (c *cncParamsPanel) Zone() ext.PanelZone { return ext.ZoneInspector }
func (c *cncParamsPanel) Build(b ext.PanelBuilder) {
	b.Section("CNC DRIVE HOUSING PARAMS")
	b.Metric("STATUS", "BUILDABLE", true)
	b.Metric("TRIANGLES", fmt.Sprintf("%d", c.p.mesh.TriangleCount()), true)
	b.Slider("len", "Housing Length", c.p.lengthM*1000, 300, 1200, "mm", func(v float64) {
		c.p.lengthM = v / 1000.0
		c.p.rebuild()
	})
	b.Slider("flange", "Flange Dia", c.p.flangeM*1000, 200, 650, "mm", func(v float64) {
		c.p.flangeM = v / 1000.0
		c.p.rebuild()
	})
	b.Slider("bore", "Bore Dia", c.p.boreM*1000, 60, c.p.flangeM*650, "mm", func(v float64) {
		c.p.boreM = v / 1000.0
		c.p.rebuild()
	})
}

type cncSVGExporter struct{ p *cncDrivePlugin }

func (e *cncSVGExporter) ID() string            { return "svg_blueprint" }
func (e *cncSVGExporter) Label() string         { return "ASME Y14.5 Blueprint SVG" }
func (e *cncSVGExporter) FileExtension() string { return ".svg" }
func (e *cncSVGExporter) Export(_ context.Context, targetPath string) error {
	sheets := e.p.BlueprintSheets()
	if len(sheets) == 0 {
		return fmt.Errorf("no sheets")
	}
	svgBytes, err := vector.ExportSVG(sheets[0])
	if err != nil {
		return err
	}
	return os.WriteFile(targetPath, svgBytes, 0o644)
}

func main() {
	exportSVG := flag.String("export-svg", "", "Headless mode: export sample ASME Y14.5 blueprint SVG and exit")
	flag.Parse()

	plugin := newCNCDrivePlugin()
	if *exportSVG != "" {
		exp := &cncSVGExporter{p: plugin}
		if err := exp.Export(context.Background(), *exportSVG); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("Exported ASME Y14.5 3D-HLR blueprint: %s\n", *exportSVG)
		return
	}

	if err := gjapp.Run(plugin, gjapp.LaunchOptions{InitialTab: "3d"}); err != nil {
		log.Fatal(err)
	}
}
