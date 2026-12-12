package partplans

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestGenerateAndMultiFormatExports(t *testing.T) {
	parts := []FabricationPart{
		{
			ID:           "rib-01",
			Name:         "Main Structural Rib 01",
			Category:     "structure",
			PartNumber:   "GJ-57-001",
			Quantity:     2,
			MaterialSpec: "AL 7075-T651",
			ThicknessMM:  3.2,
			MassKg:       1.45,
			Contours: []CuttingContour{
				{
					Label:  "OUTER",
					Layer:  "OML",
					Closed: true,
					Points: []math3d.Vec2{{X: 0, Y: 0}, {X: 400, Y: 0}, {X: 380, Y: 140}, {X: 0, Y: 160}},
				},
				{
					Label:  "LIGHTENING_HOLE",
					Layer:  "CUTOUT",
					Closed: true,
					Points: []math3d.Vec2{{X: 120, Y: 40}, {X: 220, Y: 40}, {X: 220, Y: 100}, {X: 120, Y: 100}},
				},
			},
			Dimensions: []DimensionCallout{
				{Label: "OVERALL_CHORD", ValueMM: 400.0, TolPlusMM: 0.15, TolMinusMM: -0.15},
			},
			ProcessRouting: []string{"5-AXIS CNC", "DEBURR", "ANODIZE"},
			Notes:          []string{"BREAK ALL SHARP EDGES 0.25 MM MAX"},
		},
		{
			ID:          "bracket-02",
			Name:        "Actuator Mount Bracket",
			Category:    "hardware",
			PartNumber:  "GJ-27-002",
			Quantity:    4,
			ThicknessMM: 4.0,
			MassKg:      0.42,
			WidthMM:     120,
			HeightMM:    80,
		},
	}

	meta := TitleBlockMeta{
		Organization:     "NULLPUNKT CORE",
		PartNumberPrefix: "GJ-TEST",
		Revision:         "A",
		ProvenanceHash:   "sha256:test123",
	}

	docs, err := Generate(parts, meta)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	if len(docs) != 2 {
		t.Fatalf("expected 2 sheets, got %d", len(docs))
	}

	tmpDir := t.TempDir()
	svgs, err := ExportSVGs(tmpDir, docs, []string{"rib_01", "bracket_02"})
	if err != nil || len(svgs) != 2 {
		t.Fatalf("ExportSVGs failed: len=%d err=%v", len(svgs), err)
	}

	dxfs, err := ExportDXFs(tmpDir, parts)
	if err != nil || len(dxfs) != 2 {
		t.Fatalf("ExportDXFs failed: len=%d err=%v", len(dxfs), err)
	}

	pdfBytes, err := ExportPDF(docs)
	if err != nil || !strings.HasPrefix(string(pdfBytes), "%PDF-1.4") || !strings.Contains(string(pdfBytes), "%%EOF") {
		t.Fatalf("ExportPDF failed: len=%d err=%v", len(pdfBytes), err)
	}

	b1, err := ExportTDP("DEMO-ASSY", parts, meta)
	if err != nil {
		t.Fatalf("ExportTDP r1 failed: %v", err)
	}
	b2, err := ExportTDP("DEMO-ASSY", parts, meta)
	if err != nil {
		t.Fatalf("ExportTDP r2 failed: %v", err)
	}
	if b1.ArchiveSHA != b2.ArchiveSHA {
		t.Fatalf("TDP archive not deterministic: %s vs %s", b1.ArchiveSHA, b2.ArchiveSHA)
	}
	zr, err := zip.NewReader(bytes.NewReader(b1.ArchiveBytes), int64(len(b1.ArchiveBytes)))
	if err != nil || len(zr.File) < 6 {
		t.Fatalf("invalid TDP zip: files=%d err=%v", len(zr.File), err)
	}
}
