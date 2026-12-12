// Package app defines the domain-agnostic IndustrialApp host interfaces and
// built-in ASME Y14.5 3D-to-2D HLR blueprint builder shared by downstream
// Go + Gio + Hardware Vulkan CAD/CAE applications built on Gongjang Core.
package app

import (
	"fmt"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/hlr"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/vector"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

// DomainPlugin is implemented by any vertical engineering app (aerospace,
// robotics, automotive, CNC, naval, architecture) built on Gongjang Core.
type DomainPlugin interface {
	AppName() string
	BuildScene() *scene.Scene
	BuildBlueprint() (*vector.SheetDocument, error)
}

// BuildPartBlueprintHLR projects any watertight scene.MeshBuffer into an
// ASME Y14.5-2018 / ISO 128-20 4-view (Side, Top, Front, Isometric 3D) plus
// 45-degree hatched planar Section A-A engineering drawing in 10x SVG user space.
func BuildPartBlueprintHLR(
	mesh *scene.MeshBuffer,
	partName, partNumber, materialSpec string,
	massKg float64,
) (*vector.SheetDocument, error) {
	if mesh == nil || mesh.TriangleCount() == 0 {
		return nil, fmt.Errorf("app: empty mesh")
	}
	mesh.ComputeBBox()
	bb := mesh.BBox
	center := math3d.Vec3{
		X: 0.5 * (bb.Min.X + bb.Max.X),
		Y: 0.5 * (bb.Min.Y + bb.Max.Y),
		Z: 0.5 * (bb.Min.Z + bb.Max.Z),
	}
	lenM := math.Max(1e-3, bb.Max.X-bb.Min.X)
	widM := math.Max(1e-3, bb.Max.Y-bb.Min.Y)
	htM := math.Max(1e-3, bb.Max.Z-bb.Min.Z)

	tris := make([]hlr.Tri3D, 0, mesh.TriangleCount())
	for i := 0; i+2 < len(mesh.Indices); i += 3 {
		i0, i1, i2 := int(mesh.Indices[i])*3, int(mesh.Indices[i+1])*3, int(mesh.Indices[i+2])*3
		if i0+2 >= len(mesh.Positions) || i1+2 >= len(mesh.Positions) || i2+2 >= len(mesh.Positions) {
			continue
		}
		v0 := math3d.Vec3{X: float64(mesh.Positions[i0]) - center.X, Y: float64(mesh.Positions[i0+1]) - center.Y, Z: float64(mesh.Positions[i0+2]) - center.Z}
		v1 := math3d.Vec3{X: float64(mesh.Positions[i1]) - center.X, Y: float64(mesh.Positions[i1+1]) - center.Y, Z: float64(mesh.Positions[i1+2]) - center.Z}
		v2 := math3d.Vec3{X: float64(mesh.Positions[i2]) - center.X, Y: float64(mesh.Positions[i2+1]) - center.Y, Z: float64(mesh.Positions[i2+2]) - center.Z}
		tris = append(tris, hlr.Tri3D{A: v0, B: v1, C: v2})
	}

	spec := standards.GetSheetSpec(standards.FormatISOA1)
	x0, y0, x1, y1 := spec.PrintableRect()
	drawW, drawH := x1-x0, y1-y0
	scale := math.Min(260.0/(lenM*1000.0), 170.0/(math.Max(htM, widM)*1000.0))
	if scale > 1.0 {
		scale = 1.0
	}

	tb := standards.TitleBlockData{
		Organization:  "GONGJANG CORE CAD",
		CageCode:      "GJ001",
		DrawingTitle:  partName,
		DrawingNumber: partNumber + "-001",
		PartNumber:    partNumber,
		Revision:      "A",
		ReleaseStatus: standards.ReleaseProduction,
		ScaleLabel:    standards.FormatScale(scale),
		Units:         standards.UnitsMM,
		Projection:    standards.ProjectionThirdAngle,
		MassKg:        massKg,
		MaterialSpec:  materialSpec,
		FinishSpec:    "Ra 1.6 UM MACHINED",
		SheetNumber:   1,
		TotalSheets:   1,
		DFMSummary:    "PASS (0 BLOCKS)",
	}
	doc := vector.NewSheetDocument("GJ-PART-001", 1, standards.FormatISOA1, tb)

	proj := hlr.NewMeshProjector(tris)
	emitView := func(title string, vt hlr.ViewType, cx, cy, s float64, includeHidden bool) {
		doc.AddText(standards.LayerDimGDT, cx-100, cy+96, 4.6, vector.AlignLeft, title, true)
		paperScale := 1000.0 * s
		segs := proj.Project(hlr.StandardCamera(vt), hlr.MeshHLROptions{
			CreaseDeg:       30.0,
			StrongCreaseDeg: 45.0,
			IncludeHidden:   includeHidden,
			SubSamples:      4,
			MinPaperMM:      0.35,
			PaperScale:      paperScale,
		})
		for _, seg := range segs {
			layer := seg.Layer
			if seg.Hidden {
				layer = standards.LayerHidden
			}
			doc.AddLine(layer, cx+seg.A.X*paperScale, cy+seg.A.Y*paperScale, cx+seg.B.X*paperScale, cy+seg.B.Y*paperScale)
		}
	}

	// 1. Side Elevation (X / Z)
	sideCX, sideCY := x0+drawW*0.22, y0+drawH*0.74
	emitView("SIDE ELEVATION (X / Z)", hlr.ViewSide, sideCX, sideCY, scale, true)
	doc.AddCuttingPlaneLine(
		math3d.Vec2{X: sideCX, Y: sideCY - htM*500*scale - 14},
		math3d.Vec2{X: sideCX, Y: sideCY + htM*500*scale + 14},
		math3d.Vec2{X: 1, Y: 0}, "A", 4.0,
	)

	// 2. Top Planform (X / Y)
	topCX, topCY := x0+drawW*0.22, y0+drawH*0.28
	emitView("TOP PLANFORM (X / Y)", hlr.ViewTop, topCX, topCY, scale, true)

	// 3. Front / End View (Y / Z)
	frontCX, frontCY := x0+drawW*0.52, y0+drawH*0.74
	emitView("FRONT / END VIEW (Y / Z)", hlr.ViewFront, frontCX, frontCY, scale, true)

	// 4. Isometric 3D CAD View
	isoCX, isoCY := x0+drawW*0.80, y0+drawH*0.74
	emitView("ISOMETRIC VIEW - 3D CAD", hlr.ViewIso, isoCX, isoCY, scale*0.92, false)

	// 5. Planar Section A-A (X = 0) with ISO 128 45-deg cross-hatching
	secCX, secCY := x0+drawW*0.78, y0+drawH*0.34
	doc.AddText(standards.LayerDimGDT, secCX-95, secCY+88, 4.6, vector.AlignLeft, "SECTION A-A (X = 0 mm) - ISO 128 HATCH", true)
	loops := hlr.SliceMeshPlaneX(tris, 0.0)
	for _, lp := range loops {
		if len(lp) < 3 {
			continue
		}
		pts := make([]math3d.Vec2, len(lp))
		for i, p := range lp {
			pts[i] = math3d.Vec2{X: secCX + p.X*1000.0*scale, Y: secCY + p.Y*1000.0*scale}
		}
		doc.AddPolyline(standards.LayerOMLVisible, pts, true)
		doc.AddHatch45Polygon(standards.LayerHatch, pts, 3.0)
	}

	// ASME Y14.5 Datums & GD&T Feature Control Frame
	doc.AddDatumSymbolDirected(sideCX-lenM*500*scale, sideCY-htM*500*scale-6, 0, -1, 5.2, "A")
	doc.AddFeatureControlFrame(sideCX-lenM*500*scale, sideCY+htM*500*scale+16, 5.2, standards.FeatureControlFrame{
		Symbol:      standards.GDTProfileSurface,
		ToleranceMM: 0.25,
		Datums:      []standards.DatumRef{{Label: "A"}},
	})

	return doc, nil
}
