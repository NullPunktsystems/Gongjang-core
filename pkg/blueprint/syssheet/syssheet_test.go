package syssheet

import (
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/vector"
)

func TestBuildVehicleSystemsSheetAndSVG(t *testing.T) {
	doc := BuildVehicleSystemsSheet(VehicleMeta{
		ID:           "demo-veh-1",
		Name:         "Demo Multi-System Platform",
		Revision:     "B",
		Organization: "NULLPUNKT CORE",
		MassKg:       4200,
	}, nil)
	if doc == nil {
		t.Fatal("BuildVehicleSystemsSheet returned nil")
	}
	if len(doc.Lines) == 0 || len(doc.Texts) == 0 {
		t.Fatalf("expected populated vector primitives, got lines=%d texts=%d", len(doc.Lines), len(doc.Texts))
	}
	svgBytes, err := vector.ExportSVG(doc)
	if err != nil {
		t.Fatalf("vector.ExportSVG failed: %v", err)
	}
	svg := string(svgBytes)
	if !strings.Contains(svg, "<svg") || !strings.Contains(svg, "VEHICLE SYSTEMS") {
		t.Fatalf("unexpected SVG output (len=%d)", len(svg))
	}
}

func BenchmarkBuildVehicleSystemsSheet(b *testing.B) {
	meta := VehicleMeta{
		ID:           "bench-veh-1",
		Name:         "Benchmark Multi-System Platform",
		Revision:     "B",
		Organization: "NULLPUNKT CORE",
		MassKg:       4200,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		doc := BuildVehicleSystemsSheet(meta, nil)
		if doc == nil {
			b.Fatal("nil doc")
		}
	}
}
