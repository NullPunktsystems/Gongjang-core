package vector

import (
	"fmt"
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func buildBenchmarkEngineeringSheet() *SheetDocument {
	tb := standards.TitleBlockData{
		DrawingTitle:   "WINGBOX PRIMARY STRUCTURE — GENERAL ARRANGEMENT",
		DrawingNumber:  "NP-BENCH-57-01-001",
		PartNumber:     "NP-WBX-100",
		Revision:       "C",
		ReleaseStatus:  standards.ReleaseProduction,
		ScaleLabel:     "1:10",
		Units:          standards.UnitsDualMM,
		MassKg:         64.2,
		MaterialSpec:   "IM7/8552 CFRP + AL 7075-T651",
		FinishSpec:     "MIL-A-8625 TYPE II",
		SheetNumber:    1,
		TotalSheets:    12,
		RevisionID:     "rev:abcdef0123456789abcdef0123456789",
		ProvenanceHash: "prov:9876543210fedcba9876543210fedcba",
		DFMSummary:     "PASS (0 BLOCKS)",
	}
	doc := NewSheetDocument("BENCH-GA-001", 1, standards.FormatISOA1, tb)

	// 250 structural / station lines
	for i := 0; i < 250; i++ {
		x := 60.0 + float64(i)*2.6
		doc.AddLine(standards.LayerOMLVisible, x, 80, x, 500)
	}
	// 40 closed structural ribs / polylines
	for i := 0; i < 40; i++ {
		ox := 80.0 + float64(i%10)*65.0
		oy := 120.0 + float64(i/10)*90.0
		doc.AddPolyline(standards.LayerIMLVisible, []math3d.Vec2{
			{X: ox, Y: oy}, {X: ox + 45, Y: oy}, {X: ox + 45, Y: oy + 30}, {X: ox, Y: oy + 30},
		}, true)
	}
	// 60 fastener / tooling circles
	for i := 0; i < 60; i++ {
		doc.AddCircle(standards.LayerToolingHole, 90+float64(i)*10.5, 220+float64(i%5)*25, 2.5)
	}
	// 24 fillet arcs
	for i := 0; i < 24; i++ {
		doc.Arcs = append(doc.Arcs, Arc{
			Layer:    standards.LayerOMLVisible,
			Center:   math3d.Vec2{X: 120 + float64(i)*24, Y: 360},
			Radius:   8.0,
			StartRad: 0,
			EndRad:   math.Pi * 0.5,
		})
	}
	// 20 aerodynamic OML cubic Beziers
	for i := 0; i < 20; i++ {
		oy := 110.0 + float64(i)*18.0
		doc.Beziers = append(doc.Beziers, CubicBezier{
			Layer: standards.LayerOMLVisible,
			P0:    math3d.Vec2{X: 100, Y: oy},
			P1:    math3d.Vec2{X: 240, Y: oy + 22},
			P2:    math3d.Vec2{X: 480, Y: oy + 18},
			P3:    math3d.Vec2{X: 680, Y: oy},
		})
	}
	// 40 engineering dimension callout texts
	for i := 0; i < 40; i++ {
		doc.Texts = append(doc.Texts, Text{
			Layer:    standards.LayerDimGDT,
			Pos:      math3d.Vec2{X: 100 + float64(i%8)*80, Y: 95 + float64(i/8)*75},
			HeightMM: 3.2,
			Content:  fmt.Sprintf("STA %.1f", 100.0+float64(i)*12.5),
		})
	}
	return doc
}

func BenchmarkExportDXF(b *testing.B) {
	doc := buildBenchmarkEngineeringSheet()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := ExportDXF(doc)
		if err != nil || len(out) == 0 {
			b.Fatalf("ExportDXF failed: err=%v len=%d", err, len(out))
		}
	}
}

func BenchmarkExportPDFA(b *testing.B) {
	doc := buildBenchmarkEngineeringSheet()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := ExportPDFA(doc)
		if err != nil || len(out) == 0 {
			b.Fatalf("ExportPDFA failed: err=%v len=%d", err, len(out))
		}
	}
}

func BenchmarkExportSVG(b *testing.B) {
	doc := buildBenchmarkEngineeringSheet()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := ExportSVG(doc)
		if err != nil || len(out) == 0 {
			b.Fatalf("ExportSVG failed: err=%v len=%d", err, len(out))
		}
	}
}
