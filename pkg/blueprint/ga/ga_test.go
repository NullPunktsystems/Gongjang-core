package ga

import (
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/hlr"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/vector"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func sampleAssemblyParts() []ViewMesh {
	hull := BoxPart("HULL-01", "Primary Hull", "structure",
		math3d.Vec3{X: 0, Y: -1.0, Z: -0.6},
		math3d.Vec3{X: 8.0, Y: 1.0, Z: 0.8},
	)
	hull.PartNumber = "GJ-100-01"
	hull.Material = "AL 7075-T6"
	hull.MassKg = 420

	wing := BoxPart("WING-01", "Main Foil", "lifting",
		math3d.Vec3{X: 2.5, Y: -4.5, Z: -0.1},
		math3d.Vec3{X: 4.5, Y: 4.5, Z: 0.2},
	)
	wing.PartNumber = "GJ-200-01"
	wing.Material = "IM7/8552 CFRP"
	wing.MassKg = 180
	wing.ExplodeOffset = math3d.Vec3{X: 0, Y: 0, Z: 2.0}

	tail := BoxPart("TAIL-01", "Vertical Fin", "stabilizer",
		math3d.Vec3{X: 6.8, Y: -0.1, Z: 0.8},
		math3d.Vec3{X: 7.9, Y: 0.1, Z: 2.6},
	)
	tail.PartNumber = "GJ-300-01"
	tail.Material = "TI-6AL-4V"
	tail.MassKg = 45

	return []ViewMesh{hull, wing, tail}
}

func TestGenerateMultiViewGAWithIsoExplodedDimsAndBalloons(t *testing.T) {
	parts := sampleAssemblyParts()
	spec := GASpec{
		SheetID:         "GA-TEST-001",
		Title:           "GENERIC VEHICLE GENERAL ARRANGEMENT",
		Format:          standards.FormatISOA1,
		Units:           standards.UnitsDualMM,
		Projection:      standards.ProjectionThirdAngle,
		IncludeIso:      true,
		IncludeExploded: true,
		ExplodeFactor:   1.2,
		Parts:           parts,
		Dimensions: []DimCallout{
			{
				View:        hlr.ViewTop,
				Orientation: DimHorizontal,
				P1:          math3d.Vec3{X: 0, Y: -4.5, Z: 0},
				P2:          math3d.Vec3{X: 8.0, Y: -4.5, Z: 0},
				ChainGroup:  "len",
				ToleranceMM: 0.5,
			},
			{
				View:        hlr.ViewTop,
				Orientation: DimHorizontal,
				P1:          math3d.Vec3{X: 2.5, Y: -4.5, Z: 0},
				P2:          math3d.Vec3{X: 4.5, Y: -4.5, Z: 0},
				ChainGroup:  "len",
			},
			{
				View:        hlr.ViewSide,
				Orientation: DimVertical,
				P1:          math3d.Vec3{X: 8.0, Y: 0, Z: -0.6},
				P2:          math3d.Vec3{X: 8.0, Y: 0, Z: 2.6},
				ChainGroup:  "ht",
			},
		},
		Balloons: []BalloonCallout{
			{ItemNumber: 1, View: hlr.ViewTop, Anchor3D: math3d.Vec3{X: 1.5, Y: 0, Z: 0}, Label: "HULL"},
			{ItemNumber: 2, View: hlr.ViewTop, Anchor3D: math3d.Vec3{X: 3.5, Y: 3.0, Z: 0}, Label: "FOIL"},
			{ItemNumber: 3, View: hlr.ViewSide, Anchor3D: math3d.Vec3{X: 7.4, Y: 0, Z: 2.0}, Label: "FIN"},
		},
		Specs: []SpecRow{
			{Key: "Total Mass", Value: "645 kg"},
			{Key: "Envelope", Value: "8.0 x 9.0 x 3.2 m"},
		},
		GDTFrames: []standards.FeatureControlFrame{
			{
				Symbol:      standards.GDTProfileSurface,
				ToleranceMM: 0.25,
				Datums:      []standards.DatumRef{{Label: "A"}, {Label: "B"}},
			},
		},
	}

	res, err := Generate(spec)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	if res.Doc == nil {
		t.Fatal("expected non-nil SheetDocument")
	}
	if res.MainScale <= 0 || res.FrontScale <= 0 || res.IsoScale <= 0 {
		t.Fatalf("invalid scales: main=%g front=%g iso=%g", res.MainScale, res.FrontScale, res.IsoScale)
	}
	if res.ExplodedViewport == nil {
		t.Fatal("expected ExplodedViewport when IncludeExploded=true")
	}
	if res.DimensionCount != 3 {
		t.Fatalf("DimensionCount = %d, want 3", res.DimensionCount)
	}
	if res.BalloonCount != 3 {
		t.Fatalf("BalloonCount = %d, want 3", res.BalloonCount)
	}
	if len(res.Doc.PartHitRegions) != len(parts)*3 {
		t.Fatalf("PartHitRegions = %d, want %d (3 orthographic views)", len(res.Doc.PartHitRegions), len(parts)*3)
	}

	svgBytes, err := vector.ExportSVG(res.Doc)
	if err != nil {
		t.Fatalf("ExportSVG failed: %v", err)
	}
	svg := string(svgBytes)
	if !strings.Contains(svg, "<svg") || !strings.Contains(svg, "GENERIC VEHICLE GENERAL ARRANGEMENT") {
		t.Fatalf("SVG export missing expected header/title (len=%d)", len(svg))
	}
}

func TestGenerateFirstAngleAutoEnvelope(t *testing.T) {
	spec := GASpec{
		Projection: standards.ProjectionFirstAngle,
		IncludeIso: true,
		Parts:      sampleAssemblyParts(),
	}
	res, err := Generate(spec)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	// First-angle puts Side view above Top view.
	if res.Viewports[hlr.ViewSide].Y0 <= res.Viewports[hlr.ViewTop].Y0 {
		t.Fatalf("First-angle projection expected Side Y0 (%.1f) > Top Y0 (%.1f)",
			res.Viewports[hlr.ViewSide].Y0, res.Viewports[hlr.ViewTop].Y0)
	}
	if res.DimensionCount != 3 {
		t.Fatalf("auto envelope DimensionCount = %d, want 3", res.DimensionCount)
	}
}

func TestGenerateRejectsEmptyParts(t *testing.T) {
	if _, err := Generate(GASpec{}); err == nil {
		t.Fatal("expected error for empty Parts")
	}
}
