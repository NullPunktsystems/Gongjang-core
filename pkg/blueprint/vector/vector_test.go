package vector

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestExportersPDFA_DXF_SVG_Deterministic(t *testing.T) {
	tb := standards.TitleBlockData{
		DrawingTitle:   "WINGBOX PRIMARY STRUCTURE",
		DrawingNumber:  "AS-TEST-57-03-001",
		PartNumber:     "AS-TEST-57-100",
		Revision:       "A",
		ReleaseStatus:  standards.ReleaseProduction,
		ScaleLabel:     "1:10",
		Units:          standards.UnitsDualMM,
		MassKg:         42.5,
		MaterialSpec:   "AL 7075-T651 AMS 4078",
		FinishSpec:     "MIL-A-8625 TYPE II",
		SheetNumber:    1,
		TotalSheets:    7,
		RevisionID:     "rev:0123456789abcdef0123456789abcdef",
		ProvenanceHash: "prov:fedcba9876543210fedcba9876543210",
		DFMSummary:     "PASS (0 BLOCKS)",
	}
	doc := NewSheetDocument("SET03-001", 3, standards.FormatISOA1, tb)
	doc.AddPolyline(standards.LayerOMLVisible, []math3d.Vec2{{X: 100, Y: 100}, {X: 300, Y: 100}, {X: 300, Y: 250}, {X: 100, Y: 250}}, true)
	doc.AddCircle(standards.LayerToolingHole, 150, 175, 3.0)
	doc.AddGDTFrame(320, 200, standards.FeatureControlFrame{
		Symbol:      standards.GDTProfileSurface,
		ToleranceMM: 0.25,
		Datums:      []standards.DatumRef{{Label: "A"}, {Label: "B"}, {Label: "C"}},
	})
	doc.AddDatumSymbol(200, 100, "A")

	// PDF/A-1b validation.
	pdf1, err := ExportPDFA(doc)
	if err != nil {
		t.Fatalf("ExportPDFA: %v", err)
	}
	pdf2, err := ExportPDFA(doc)
	if err != nil {
		t.Fatalf("ExportPDFA repeat: %v", err)
	}
	if sha256.Sum256(pdf1) != sha256.Sum256(pdf2) {
		t.Fatalf("ExportPDFA is not deterministic")
	}
	if !bytes.HasPrefix(pdf1, []byte("%PDF-1.4\n")) {
		t.Fatalf("PDF missing %%PDF-1.4 header")
	}
	pdfStr := string(pdf1)
	for _, needle := range []string{"/GTS_PDFA1", "<pdfaid:part>1</pdfaid:part>", "<pdfaid:conformance>B</pdfaid:conformance>", "xref", "%%EOF"} {
		if !strings.Contains(pdfStr, needle) {
			t.Fatalf("PDF/A-1b missing required token %q", needle)
		}
	}

	// DXF AC1032 validation.
	dxf, err := ExportDXF(doc)
	if err != nil {
		t.Fatalf("ExportDXF: %v", err)
	}
	dxfStr := string(dxf)
	for _, needle := range []string{"AC1032", "OML_VISIBLE", "TOOLING_HOLE", "LWPOLYLINE", "CIRCLE", "EOF"} {
		if !strings.Contains(dxfStr, needle) {
			t.Fatalf("DXF missing required token %q", needle)
		}
	}

	// SVG 1.1 validation.
	svg, err := ExportSVG(doc)
	if err != nil {
		t.Fatalf("ExportSVG: %v", err)
	}
	if !strings.Contains(string(svg), `id="layer_OML_VISIBLE"`) {
		t.Fatalf("SVG missing OML_VISIBLE layer group")
	}
	if doc.CountTextOverlaps() != 0 {
		t.Fatalf("expected 0 non-chrome text overlaps, got %d", doc.CountTextOverlaps())
	}
}

func TestExportSVG_SemanticGroupsRotatedTextAndBezier(t *testing.T) {
	t.Parallel()
	tb := standards.TitleBlockData{
		DrawingTitle:  "FUSELAGE STATION LOFT",
		DrawingNumber: "AS-SVG-001",
		Revision:      "B",
		ReleaseStatus: standards.ReleaseProduction,
		SheetNumber:   1,
		TotalSheets:   1,
	}
	doc := NewSheetDocument("SVG-001", 1, standards.FormatISOA3, tb)
	doc.AddPolyline(standards.LayerOMLVisible, []math3d.Vec2{{X: 40, Y: 40}, {X: 160, Y: 40}, {X: 160, Y: 120}}, false)
	doc.AddLine(standards.LayerCenterline, 40, 80, 160, 80)
	doc.Beziers = append(doc.Beziers, CubicBezier{
		Layer: standards.LayerOMLVisible,
		P0:    math3d.Vec2{X: 40, Y: 120},
		P1:    math3d.Vec2{X: 80, Y: 160},
		P2:    math3d.Vec2{X: 120, Y: 160},
		P3:    math3d.Vec2{X: 160, Y: 120},
	})
	doc.Arcs = append(doc.Arcs, Arc{
		Layer:    standards.LayerOMLVisible,
		Center:   math3d.Vec2{X: 100, Y: 80},
		Radius:   15.0,
		StartRad: 0,
		EndRad:   math.Pi * 0.5,
	})
	// Vertical rotated dimension text (+90 deg CCW -> -90.00 deg in SVG Y-down).
	doc.Texts = append(doc.Texts, Text{
		Layer:    standards.LayerDimGDT,
		Pos:      math3d.Vec2{X: 30, Y: 80},
		HeightMM: 3.5,
		AngleRad: math.Pi * 0.5,
		Align:    AlignCenter,
		Content:  "80.00",
	})
	// Horizontal text must not emit a transform attribute.
	doc.Texts = append(doc.Texts, Text{
		Layer:    standards.LayerDimGDT,
		Pos:      math3d.Vec2{X: 100, Y: 30},
		HeightMM: 3.5,
		AngleRad: 0,
		Align:    AlignCenter,
		Content:  "120.00",
	})

	svgBytes, err := ExportSVG(doc)
	if err != nil {
		t.Fatalf("ExportSVG: %v", err)
	}
	svg := string(svgBytes)

	// 1. Verify all 4 top-level semantic groups exist.
	for _, grp := range []string{`<g id="outline">`, `<g id="stations">`, `<g id="dimensions">`, `<g id="titleblock">`} {
		if !strings.Contains(svg, grp) {
			t.Errorf("SVG missing semantic group %s", grp)
		}
	}

	// 2. Verify canonical nested layers remain intact.
	for _, layer := range []string{`id="layer_OML_VISIBLE"`, `id="layer_CENTERLINE"`, `id="layer_DIM_GDT"`, `id="layer_TITLE_BLOCK"`} {
		if !strings.Contains(svg, layer) {
			t.Errorf("SVG missing nested canonical layer %s", layer)
		}
	}

	// 3. Verify Bezier <path> and Arc <path> output (10x SVG user-space units).
	h := doc.Spec.HeightMM
	wantBezier := fmt.Sprintf(`d="M400.000 %.3f C800.000 %.3f 1200.000 %.3f 1600.000 %.3f"`, (h-120)*10, (h-160)*10, (h-160)*10, (h-120)*10)
	if !strings.Contains(svg, wantBezier) {
		t.Errorf("SVG missing expected Bezier path %s", wantBezier)
	}
	if !strings.Contains(svg, `A150.000 150.000 0 0 0`) {
		t.Errorf("SVG missing expected circular arc path")
	}

	// 4. Verify rotated <text> emits transform="rotate(-90.00 300.000 ...)" and unrotated text does not.
	wantRotate := fmt.Sprintf(`transform="rotate(-90.00 300.000 %.3f)"`, (h-80)*10)
	if !strings.Contains(svg, wantRotate) {
		t.Errorf("SVG missing expected rotated text transform %s", wantRotate)
	}
	if !strings.Contains(svg, `font-size="35.00"`) {
		t.Errorf("SVG missing 10x scaled font-size=\"35.00\" for 3.5mm text")
	}
	for _, line := range strings.Split(svg, "\n") {
		if strings.Contains(line, ">120.00</text>") && strings.Contains(line, "transform=") {
			t.Errorf("unrotated text unexpectedly emitted transform attribute: %s", line)
		}
	}
}

func TestExportSVG_ASMEHierarchyHatchingAndHitRegions(t *testing.T) {
	t.Parallel()
	tb := standards.TitleBlockData{
		DrawingTitle:  "GENERAL ARRANGEMENT",
		DrawingNumber: "AS-GA-001",
		Revision:      "A",
		ReleaseStatus: standards.ReleaseProduction,
		SheetNumber:   1,
		TotalSheets:   1,
	}
	doc := NewSheetDocument("SET01-GA-001", 1, standards.FormatISOA1, tb)
	doc.AddArrowhead(standards.LayerDimGDT, 100, 100, 1, 0, 4.0, 1.2)
	doc.AddHatch45Rect(standards.LayerHatch, 120, 120, 40, 30, 3.0)
	doc.AddPartHitRegion(PartHitRegion{
		PartID:        "MAIN_WING",
		PartName:      "Main Wing",
		PartNumber:    "AS-FX-WNG01",
		Category:      "wing",
		TargetSheetID: "PART-WING-01-MAINWING",
		BoundsMM:      BBox2D{MinX: 150, MinY: 200, MaxX: 320, MaxY: 360},
	})

	if len(doc.Lines) < 5 {
		t.Fatalf("expected 45-deg hatch lines to be generated, got %d total lines", len(doc.Lines))
	}

	svgBytes, err := ExportSVG(doc)
	if err != nil {
		t.Fatalf("ExportSVG: %v", err)
	}
	svg := string(svgBytes)
	for _, want := range []string{
		`width="841.00mm" height="594.00mm" viewBox="0 0 8410.000 5940.000"`,
		`id="layer_OML_VISIBLE" fill="none" stroke="#000000" stroke-width="7.000"`,
		`id="layer_IML_VISIBLE" fill="none" stroke="#111111" stroke-width="4.200"`,
		`id="layer_HIDDEN" fill="none" stroke="#333333" stroke-width="2.400"`,
		`stroke-dasharray="30.00,14.00"`,
		`id="layer_CENTERLINE" fill="none" stroke="#1F4E79" stroke-width="1.400"`,
		`id="layer_DIM_GDT" fill="none" stroke="#000000" stroke-width="1.500"`,
		`id="layer_SIGNATURE_INK" fill="none" stroke="#1B3A7A" stroke-width="2.600"`,
		`id="layer_APPROVAL_STAMP" fill="none" stroke="#B42318" stroke-width="2.800"`,
		`shape-rendering="geometricPrecision"`,
		`text-rendering="geometricPrecision"`,
		`font-stretch="condensed"`,
		`DejaVu Sans Condensed`,
		`letter-spacing="-0.015em"`,
		`RELEASED`,
		`fill="#000000" stroke="none"/>`,
		`<g id="part_hit_regions">`,
		`data-part-id="MAIN_WING"`,
		`data-target-sheet="PART-WING-01-MAINWING"`,
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("SVG missing expected ASME/interactive token %q", want)
		}
	}
}

func TestTitleBlock_LongDrawingTitleBoundedAndStampSheetNumber(t *testing.T) {
	t.Parallel()
	longTitles := []string{
		"PART PLAN - WING/TAIL: FORWARD-SWEPT AEROELASTIC STEALTH WING (-26 DEG)",
		"ISO PART BLUEPRINT - ENGINE: PRATT & WHITNEY F119-PW-100 TURBOFAN",
		"EXTREMELY LONG CUSTOM AEROSPACE STRUCTURAL ASSEMBLY DRAWING TITLE EXCEEDING TWO FULL TITLE BLOCK ROWS BY A VERY WIDE MARGIN",
	}
	for _, title := range longTitles {
		tb := standards.TitleBlockData{
			DrawingTitle:  title,
			DrawingNumber: "AS-X47S-57-P05",
			PartNumber:    "AS-X47S-WNG01",
			Revision:      "A",
			ReleaseStatus: standards.ReleaseProduction,
			MaterialSpec:  "IM7/8552 AEROSPACE CARBON/EPOXY PREPREG",
			FinishSpec:    "MIL-A-8625 TYPE II + MIL-PRF-23377 LOW-OBSERVABLE RAM COATING",
			SheetNumber:   1,
			TotalSheets:   8,
		}
		doc := NewSheetDocument("TEST-TB-01", 1, standards.FormatISOA1, tb)
		bx1 := doc.Spec.WidthMM - doc.Spec.MarginRight
		by0 := doc.Spec.MarginBot
		tx0 := bx1 - doc.Spec.TitleBlockW
		dwgColX := tx0 + doc.Spec.TitleBlockW*0.65

		for _, txt := range doc.Texts {
			if txt.Layer != standards.LayerTitleBlock {
				continue
			}
			// Any text inside the bottom-right title block's left column must never cross into the DWG: column.
			if txt.Pos.Y >= by0 && txt.Pos.Y <= by0+doc.Spec.TitleBlockH && txt.Pos.X >= tx0 && txt.Pos.X < dwgColX {
				bb := EstimateTextBBox(txt)
				if bb.MaxX > dwgColX-0.5 {
					t.Errorf("title-block text %q (pos.x=%.2f, h=%.2f) overflows DWG divider %.2f (maxX=%.2f)",
						txt.Content, txt.Pos.X, txt.HeightMM, dwgColX, bb.MaxX)
				}
			}
		}

		doc.StampSheetNumber(7, 21)
		if doc.SheetSet != 7 || doc.TitleBlock.SheetNumber != 7 || doc.TitleBlock.TotalSheets != 21 {
			t.Fatalf("StampSheetNumber did not update metadata: set=%d num=%d/%d",
				doc.SheetSet, doc.TitleBlock.SheetNumber, doc.TitleBlock.TotalSheets)
		}
		foundStamped := false
		for _, txt := range doc.Texts {
			if txt.Content == "SHEET 7 OF 21" {
				foundStamped = true
			}
			if txt.Content == "SHEET 1 OF 8" {
				t.Errorf("stale SHEET 1 OF 8 label remained after StampSheetNumber")
			}
		}
		if !foundStamped {
			t.Errorf("expected SHEET 7 OF 21 in title block texts after StampSheetNumber")
		}
	}
}

func TestExporters_EdgeCasesNonFiniteArcsXMLEscapingAndPDFABoxFill(t *testing.T) {
	t.Parallel()
	tb := standards.TitleBlockData{
		DrawingTitle:  `BRACKET <A&B> "REV"`,
		DrawingNumber: "GJ-EDGE-01",
		Revision:      "A",
		SheetNumber:   1,
		TotalSheets:   1,
	}
	doc := NewSheetDocument(`S<1>&"A"`, 1, standards.FormatISOA3, tb)
	doc.AddArrowhead(standards.LayerDimGDT, 50, 50, 1, 0, 4.0, 1.2)
	// Non-finite and huge-negative arc angles must not hang or emit NaN.
	doc.Arcs = append(doc.Arcs,
		Arc{Layer: standards.LayerOMLVisible, Center: math3d.Vec2{X: 100, Y: 100}, Radius: 10, StartRad: math.Inf(1), EndRad: 0},
		Arc{Layer: standards.LayerOMLVisible, Center: math3d.Vec2{X: 100, Y: 100}, Radius: 10, StartRad: 0, EndRad: -1e20},
		Arc{Layer: standards.LayerOMLVisible, Center: math3d.Vec2{X: 100, Y: 100}, Radius: -5, StartRad: 0, EndRad: 1},
	)
	doc.Circles = append(doc.Circles, Circle{Layer: standards.LayerOMLVisible, Center: math3d.Vec2{X: 10, Y: 10}, Radius: 0})
	doc.AddHatch45Polygon(standards.LayerHatch, []math3d.Vec2{{X: math.NaN(), Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 10}}, 2.0)

	svgBytes, err := ExportSVG(doc)
	if err != nil {
		t.Fatalf("ExportSVG: %v", err)
	}
	svg := string(svgBytes)
	if strings.Contains(svg, "NaN") || strings.Contains(svg, "Inf") {
		t.Fatalf("SVG contains non-finite coordinates")
	}
	if !strings.Contains(svg, `&lt;A&amp;B&gt; &quot;REV&quot;`) {
		t.Fatalf("SVG did not XML-escape special characters in title text")
	}

	pdfBytes, err := ExportPDFA(doc)
	if err != nil {
		t.Fatalf("ExportPDFA: %v", err)
	}
	pdf := string(pdfBytes)
	if strings.Contains(pdf, "NaN") || strings.Contains(pdf, "+Inf") || strings.Contains(pdf, "-Inf") {
		t.Fatalf("PDF/A contains non-finite coordinates")
	}
	if !strings.Contains(pdf, "\nf\n") {
		t.Fatalf("PDF/A did not emit fill operator 'f' for filled arrowhead polygon")
	}

	dxfBytes, err := ExportDXF(doc)
	if err != nil {
		t.Fatalf("ExportDXF: %v", err)
	}
	if strings.Contains(string(dxfBytes), "NaN") || strings.Contains(string(dxfBytes), "Inf") {
		t.Fatalf("DXF contains non-finite coordinates")
	}
}

func TestExportSVG_NonFiniteEntityGuards(t *testing.T) {
	t.Parallel()
	tb := standards.TitleBlockData{
		DrawingTitle:  "NON-FINITE GUARD TEST",
		DrawingNumber: "GJ-NAN-01",
		Revision:      "A",
		SheetNumber:   1,
		TotalSheets:   1,
	}
	doc := NewSheetDocument("NAN-01", 1, standards.FormatISOA3, tb)
	// Valid entities alongside non-finite entities across every SVG primitive type.
	doc.AddLine(standards.LayerOMLVisible, 10, 10, 100, 10)
	doc.Lines = append(doc.Lines,
		Line{Layer: standards.LayerOMLVisible, A: math3d.Vec2{X: math.NaN(), Y: 10}, B: math3d.Vec2{X: 20, Y: 20}},
		Line{Layer: standards.LayerOMLVisible, A: math3d.Vec2{X: 10, Y: 10}, B: math3d.Vec2{X: math.Inf(1), Y: 20}},
	)
	doc.Polylines = append(doc.Polylines,
		Polyline{Layer: standards.LayerOMLVisible, Points: []math3d.Vec2{{X: 10, Y: 20}, {X: math.NaN(), Y: 30}}},
	)
	doc.Circles = append(doc.Circles,
		Circle{Layer: standards.LayerOMLVisible, Center: math3d.Vec2{X: 50, Y: 50}, Radius: 10},
		Circle{Layer: standards.LayerOMLVisible, Center: math3d.Vec2{X: math.Inf(-1), Y: 50}, Radius: 10},
		Circle{Layer: standards.LayerOMLVisible, Center: math3d.Vec2{X: 50, Y: 50}, Radius: math.NaN()},
		Circle{Layer: standards.LayerOMLVisible, Center: math3d.Vec2{X: 50, Y: 50}, Radius: -2},
	)
	doc.Beziers = append(doc.Beziers,
		CubicBezier{Layer: standards.LayerOMLVisible, P0: math3d.Vec2{X: 0, Y: 0}, P1: math3d.Vec2{X: math.NaN(), Y: 5}, P2: math3d.Vec2{X: 10, Y: 5}, P3: math3d.Vec2{X: 20, Y: 0}},
	)
	doc.Texts = append(doc.Texts,
		Text{Layer: standards.LayerDimGDT, Pos: math3d.Vec2{X: 40, Y: 40}, HeightMM: 3.0, Content: "VALID_TEXT"},
		Text{Layer: standards.LayerDimGDT, Pos: math3d.Vec2{X: math.NaN(), Y: 40}, HeightMM: 3.0, Content: "BAD_POS"},
		Text{Layer: standards.LayerDimGDT, Pos: math3d.Vec2{X: 40, Y: 40}, HeightMM: math.Inf(1), Content: "BAD_HEIGHT"},
		Text{Layer: standards.LayerDimGDT, Pos: math3d.Vec2{X: 40, Y: 40}, HeightMM: 3.0, AngleRad: math.NaN(), Content: "BAD_ANGLE"},
	)
	doc.PartHitRegions = append(doc.PartHitRegions, PartHitRegion{
		PartID:        "BAD_HIT",
		TargetSheetID: "S1",
		BoundsMM:      BBox2D{MinX: math.NaN(), MinY: 0, MaxX: 10, MaxY: 10},
	})

	svgBytes, err := ExportSVG(doc)
	if err != nil {
		t.Fatalf("ExportSVG: %v", err)
	}
	svg := string(svgBytes)
	if strings.Contains(svg, "NaN") || strings.Contains(svg, "Inf") {
		t.Fatalf("SVG emitted non-finite values")
	}
	if !strings.Contains(svg, "VALID_TEXT") {
		t.Fatalf("SVG dropped valid text")
	}
	for _, bad := range []string{"BAD_POS", "BAD_HEIGHT", "BAD_ANGLE", "BAD_HIT"} {
		if strings.Contains(svg, bad) {
			t.Fatalf("SVG emitted non-finite entity %q", bad)
		}
	}
}
