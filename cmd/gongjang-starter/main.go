// Command gongjang-starter demonstrates a complete vertical industrial CAD app
// built as a tiny ~100-line IndustryPlugin on top of Gongjang Core.
// Core automatically provides the 4-zone industrial chrome, Hardware Vulkan
// 4x MSAA PBR / SHADED+EDGES / WIRE viewport, orbit controls, Dark/Light themes,
// ASME Y14.5 Blueprint Studio, and encrypted vault memory hardening.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	gjapp "github.com/cinderflaer/gongjang-core/pkg/app"
	"github.com/cinderflaer/gongjang-core/pkg/blueprint/vector"
	"github.com/cinderflaer/gongjang-core/pkg/livery"
	"github.com/cinderflaer/gongjang-core/pkg/render/gpuvk"
	"github.com/cinderflaer/gongjang-core/pkg/render/scene"
	"github.com/cinderflaer/gongjang-core/pkg/ui/components"
	"github.com/cinderflaer/gongjang-core/pkg/ui/theme"
)

type cncDrivePlugin struct {
	gjapp.BasePlugin
	lengthM, flangeM, boreM float64
	mesh                    *scene.MeshBuffer
	liv                     livery.LiverySpec
	slLen, slFlange, slBore widget.Float
}

func newCNCDrivePlugin() *cncDrivePlugin {
	p := &cncDrivePlugin{
		lengthM: 0.62,
		flangeM: 0.36,
		boreM:   0.14,
		liv:     livery.DefaultLivery(),
	}
	p.slLen.Value = float32(p.lengthM)
	p.slFlange.Value = float32(p.flangeM)
	p.slBore.Value = float32(p.boreM)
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
		ID:            "cnc-starter",
		Name:          "GONGJANG STARTER",
		DisplayTitle:  "Gongjang Starter — Industrial CAD Template",
		Version:       "0.2.0",
		FileExtension: ".gj",
		DefaultWidth:  1360,
		DefaultHeight: 840,
		DefaultDark:   true,
		ShowRightDock: true,
	}
}

func (p *cncDrivePlugin) Tabs() []gjapp.TabSpec {
	return []gjapp.TabSpec{
		{ID: "3d", Label: "3D", Kind: gjapp.TabViewport3D},
		{ID: "blueprints", Label: "Blueprints", Kind: gjapp.TabBlueprint},
	}
}

func (p *cncDrivePlugin) Scene() *scene.Scene {
	return &scene.Scene{
		Primary:   p.mesh,
		CompNames: map[uint32]string{1: "base_plate", 2: "housing", 3: "flange", 4: "shaft", 5: "gusset"},
		Livery:    &p.liv,
	}
}

func (p *cncDrivePlugin) RenderInspector(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(10), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, "CNC DRIVE HOUSING PARAMS")
				lbl.Color = th.Pal.TextPrimary
				lbl.TextSize = unit.Sp(12)
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				d, changed := components.SliderRow(gtx, th, "Housing Length", fmt.Sprintf("%.0f mm", p.lengthM*1000), &p.slLen, 0.30, 1.20)
				if changed {
					p.lengthM = float64(p.slLen.Value)
					p.rebuild()
				}
				return d
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				d, changed := components.SliderRow(gtx, th, "Flange Dia", fmt.Sprintf("%.0f mm", p.flangeM*1000), &p.slFlange, 0.20, 0.65)
				if changed {
					p.flangeM = float64(p.slFlange.Value)
					p.rebuild()
				}
				return d
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				d, changed := components.SliderRow(gtx, th, "Bore Dia", fmt.Sprintf("%.0f mm", p.boreM*1000), &p.slBore, 0.06, float32(p.flangeM*0.65))
				if changed {
					p.boreM = float64(p.slBore.Value)
					p.rebuild()
				}
				return d
			}),
		)
	})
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

func main() {
	exportSVG := flag.String("export-svg", "", "Headless mode: export sample ASME Y14.5 blueprint SVG and exit")
	flag.Parse()

	plugin := newCNCDrivePlugin()
	if *exportSVG != "" {
		sheets := plugin.BlueprintSheets()
		svgBytes, err := vector.ExportSVG(sheets[0])
		if err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(*exportSVG, svgBytes, 0o644); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("Exported ASME Y14.5 3D-HLR blueprint: %s (%d bytes)\n", *exportSVG, len(svgBytes))
		return
	}

	if err := gjapp.Run(plugin, gjapp.LaunchOptions{InitialTab: "3d"}); err != nil {
		log.Fatal(err)
	}
}
