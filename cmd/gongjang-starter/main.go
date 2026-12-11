// Command gongjang-starter is the minimal zero-domain-code Industrial CAD desktop
// template built on Gongjang Core (Go + Gio + Hardware Vulkan 4x MSAA + ASME Y14.5 HLR).
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"log"
	"os"

	gioapp "gioui.org/app"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	gjapp "github.com/cinderflaer/gongjang-core/pkg/app"
	"github.com/cinderflaer/gongjang-core/pkg/blueprint/vector"
	"github.com/cinderflaer/gongjang-core/pkg/livery"
	"github.com/cinderflaer/gongjang-core/pkg/render/camera"
	"github.com/cinderflaer/gongjang-core/pkg/render/gpuvk"
	"github.com/cinderflaer/gongjang-core/pkg/render/scene"
	"github.com/cinderflaer/gongjang-core/pkg/render/swrast"
	"github.com/cinderflaer/gongjang-core/pkg/ui/components"
	"github.com/cinderflaer/gongjang-core/pkg/ui/theme"
	"github.com/cinderflaer/gongjang-core/pkg/vault"
)

func main() {
	exportSVG := flag.String("export-svg", "", "Headless mode: export sample ASME Y14.5 blueprint SVG and exit")
	flag.Parse()

	if st := vault.HardenProcessMemory(); st.Err != nil {
		log.Printf("warning: process memory hardening partial: %v", st.Err)
	}

	mesh := scene.BuildSampleIndustrialAssembly(0.62, 0.36, 0.14)

	if *exportSVG != "" {
		doc, err := gjapp.BuildPartBlueprintHLR(mesh, "CNC DRIVE HOUSING & FLANGE ASSEMBLY", "GJ-ASM-100", "TI-6AL-4V AMS 4911", 18.4)
		if err != nil {
			log.Fatal(err)
		}
		svgBytes, err := vector.ExportSVG(doc)
		if err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(*exportSVG, svgBytes, 0o644); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("Exported ASME Y14.5 3D-HLR blueprint: %s (%d bytes)\n", *exportSVG, len(svgBytes))
		return
	}

	go func() {
		w := new(gioapp.Window)
		w.Option(
			gioapp.Title("Gongjang Core — Industrial CAD Starter"),
			gioapp.Size(unit.Dp(1280), unit.Dp(800)),
		)
		if err := run(w, mesh); err != nil {
			log.Fatal(err)
		}
		os.Exit(0)
	}()
	gioapp.Main()
}

func run(w *gioapp.Window, mesh *scene.MeshBuffer) error {
	vk, err := gpuvk.New()
	if err != nil {
		log.Printf("Vulkan unavailable (%v), falling back to pure-Go swrast", err)
	}
	if vk != nil {
		defer vk.Close()
	}

	liv := livery.DefaultLivery()
	sc := &scene.Scene{
		Primary:   mesh,
		CompNames: map[uint32]string{1: "base_plate", 2: "housing", 3: "flange", 4: "shaft", 5: "gusset"},
		Livery:    &liv,
	}
	cam := camera.DefaultIso()
	cam.Distance = 1.45

	th := theme.New()
	mode := gpuvk.ShadingPBRWithEdges
	if vk != nil {
		vk.SetViewportShadingMode(mode)
	}

	var (
		modeClicks          = make([]widget.Clickable, 3)
		btnTheme, btnExport widget.Clickable
		frameBuf            *image.RGBA
		statusMsg           = "READY  |  SHADED+EDGES  |  GONGJANG CORE"
		ops                 op.Ops
	)

	for {
		switch e := w.Event().(type) {
		case gioapp.DestroyEvent:
			return e.Err
		case gioapp.FrameEvent:
			gtx := gioapp.NewContext(&ops, e)

			paint.Fill(gtx.Ops, th.Pal.BgCanvas)
			layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				// Top industrial instrument bar (0-1dp corners, 1px hairline border)
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					h := gtx.Dp(unit.Dp(36))
					sz := image.Pt(gtx.Constraints.Max.X, h)
					paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: sz}.Op())
					gtx.Constraints.Max.Y = h
					gtx.Constraints.Min.Y = h
					layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Body2(th.Mat, "GONGJANG CORE  //  INDUSTRIAL CAD TEMPLATE")
								lbl.Color = th.Pal.TextPrimary
								lbl.TextSize = unit.Sp(12)
								return lbl.Layout(gtx)
							}),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 1)} }),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.SegmentedControl(gtx, th, []string{"SHADED", "EDGES", "WIRE"}, int(mode), modeClicks, func(idx int) {
									mode = gpuvk.ViewportShadingMode(idx)
									if vk != nil {
										vk.SetViewportShadingMode(mode)
									}
									names := []string{"SHADED PBR  |  4x MSAA", "SHADED + EDGES  |  TOPOLOGICAL HARD EDGES", "WIREFRAME HLR"}
									if idx >= 0 && idx < len(names) {
										statusMsg = names[idx]
									}
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := "LIGHT"
								if !th.Dark {
									lbl = "DARK"
								}
								return components.ActionButton(gtx, th, &btnTheme, lbl, false, color.NRGBA{}, func() {
									th.ToggleTheme()
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.ActionButton(gtx, th, &btnExport, "EXPORT SVG", true, color.NRGBA{}, func() {
									if doc, err := gjapp.BuildPartBlueprintHLR(mesh, "CNC DRIVE HOUSING & FLANGE ASSEMBLY", "GJ-ASM-100", "TI-6AL-4V AMS 4911", 18.4); err == nil {
										if svgBytes, err := vector.ExportSVG(doc); err == nil {
											_ = os.WriteFile("gongjang_sample_blueprint.svg", svgBytes, 0o644)
											statusMsg = fmt.Sprintf("EXPORTED gongjang_sample_blueprint.svg (%d KB)", len(svgBytes)/1024)
										}
									}
								})
							}),
						)
					})
					paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, h-1), Max: sz}.Op())
					return layout.Dimensions{Size: sz}
				}),
				// Central 3D Vulkan viewport
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					vw, vh := gtx.Constraints.Max.X, gtx.Constraints.Max.Y
					if vw > 16 && vh > 16 {
						if frameBuf == nil || frameBuf.Bounds().Dx() != vw || frameBuf.Bounds().Dy() != vh {
							frameBuf = image.NewRGBA(image.Rect(0, 0, vw, vh))
						}
						opts := swrast.Options{Camera: cam, DarkTheme: th.Dark}
						if vk != nil {
							_, _ = vk.Render(frameBuf, sc, opts, 1)
						} else {
							fb := swrast.NewFramebuffer(vw, vh)
							swrast.Render(fb, sc, opts)
							copy(frameBuf.Pix, fb.Image.Pix)
						}
						paint.NewImageOp(frameBuf).Add(gtx.Ops)
						paint.PaintOp{}.Add(gtx.Ops)
					}
					return layout.Dimensions{Size: gtx.Constraints.Max}
				}),
				// Bottom 24dp status strip
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					h := gtx.Dp(unit.Dp(24))
					sz := image.Pt(gtx.Constraints.Max.X, h)
					paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: sz}.Op())
					paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(sz.X, 1)}.Op())
					layout.Inset{Left: unit.Dp(10), Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Caption(th.Mat, statusMsg)
						lbl.Color = th.Pal.StatusNominal
						lbl.TextSize = unit.Sp(11)
						return lbl.Layout(gtx)
					})
					return layout.Dimensions{Size: sz}
				}),
			)
			e.Frame(gtx.Ops)
		}
	}
}
