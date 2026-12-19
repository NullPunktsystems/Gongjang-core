package cert

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestAuditZonalSeparation(t *testing.T) {
	routes := []Route{
		{ID: "r1", Kind: "primary_bus", CenterCAD: math3d.Vec3{X: 0, Y: 0, Z: 0}},
		{ID: "r2", Kind: "redundant_bus", CenterCAD: math3d.Vec3{X: 0.03, Y: 0, Z: 0}}, // 30 mm < 50 mm
		{ID: "r3", Kind: "hot_duct", CenterCAD: math3d.Vec3{X: 0.20, Y: 0, Z: 0}},      // 200 mm >= 50 mm
	}
	viols := AuditZonalSeparation(routes, nil)
	if len(viols) != 1 || viols[0].RouteA != "r1" || viols[0].RouteB != "r2" {
		t.Fatalf("unexpected violations: %+v", viols)
	}

	routes[0].Shielded = true
	routes[1].Shielded = true
	if got := AuditZonalSeparation(routes, nil); len(got) != 0 {
		t.Fatalf("expected shielded 30mm >= 15mm to pass, got %+v", got)
	}
}

func TestEvaluateCbACredit(t *testing.T) {
	dom := CalibrationDomain{
		Bounds: []ParamBound{
			{Name: "pressure_bar", Min: 1.0, Max: 10.0},
			{Name: "temp_c", Min: -20.0, Max: 80.0},
		},
		MaxCorrelationErrPct: 5.0,
	}
	ok := EvaluateCbACredit(dom, CbAQuery{
		Values:            map[string]float64{"pressure_bar": 5.0, "temp_c": 25.0},
		CorrelationErrPct: 2.1,
	})
	if !ok.CreditAuthorized || ok.Extrapolated {
		t.Fatalf("expected authorized verdict, got %+v", ok)
	}

	bad := EvaluateCbACredit(dom, CbAQuery{
		Values:            map[string]float64{"pressure_bar": math.NaN(), "temp_c": 120.0},
		CorrelationErrPct: 6.0,
	})
	if bad.CreditAuthorized || !bad.Extrapolated || len(bad.Reasons) != 3 {
		t.Fatalf("expected blocked extrapolation verdict, got %+v", bad)
	}

	// Non-finite or inverted calibration bounds and negative correlation errors must be rejected.
	malformed := EvaluateCbACredit(CalibrationDomain{
		Bounds: []ParamBound{
			{Name: "nan_min", Min: math.NaN(), Max: 10.0},
			{Name: "inverted", Min: 10.0, Max: 1.0},
		},
		MaxCorrelationErrPct: -1.0,
	}, CbAQuery{
		Values:            map[string]float64{"nan_min": 5.0, "inverted": 5.0},
		CorrelationErrPct: -0.5,
	})
	if malformed.CreditAuthorized || !malformed.Extrapolated || len(malformed.Reasons) != 3 {
		t.Fatalf("expected malformed domain to be rejected with 3 reasons, got %+v", malformed)
	}
	negErr := EvaluateCbACredit(dom, CbAQuery{
		Values:            map[string]float64{"pressure_bar": 5.0, "temp_c": 25.0},
		CorrelationErrPct: -0.5,
	})
	if negErr.CreditAuthorized || len(negErr.Reasons) != 1 {
		t.Fatalf("expected negative query correlation error to be rejected, got %+v", negErr)
	}
}

func TestEvidenceMatrixAndQualKitDeterministic(t *testing.T) {
	items := []ChecklistItem{
		{ID: "REQ-02", Standard: "ISO-9001", Description: "Traceability", Status: StatusPass},
		{ID: "REQ-01", Standard: "ISO-9001", Description: "Determinism", Status: StatusPass},
	}
	m1, err := BuildEvidenceMatrix("release-v1", "abc123", items)
	if err != nil || !m1.AllPassed || len(m1.EvidenceSHA256) != 64 {
		t.Fatalf("unexpected matrix: %+v err=%v", m1, err)
	}
	itemsRev := []ChecklistItem{items[1], items[0]}
	m2, _ := BuildEvidenceMatrix("release-v1", "abc123", itemsRev)
	if m1.EvidenceSHA256 != m2.EvidenceSHA256 {
		t.Fatal("EvidenceMatrix digest must be order-independent")
	}

	k1 := GenerateToolQualKit("gongjang-cli", "1.0.0", map[string]string{"unit": "PASS"})
	k2 := GenerateToolQualKit("gongjang-cli", "1.0.0", map[string]string{"unit": "PASS"})
	if k1.EvidenceSHA256 != k2.EvidenceSHA256 || len(k1.EvidenceSHA256) != 64 {
		t.Fatalf("unexpected ToolQualKit digest: %+v", k1)
	}
}

func BenchmarkAuditZonalSeparation(b *testing.B) {
	routes := make([]Route, 32)
	kinds := []string{"primary_bus", "redundant_bus", "high_voltage", "fluid_line", "hot_duct"}
	for i := range routes {
		routes[i] = Route{
			ID:        "r" + string(rune('a'+i%26)),
			Kind:      kinds[i%len(kinds)],
			CenterCAD: math3d.Vec3{X: float64(i) * 0.04, Y: float64(i%4) * 0.02, Z: 0},
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = AuditZonalSeparation(routes, nil)
	}
}
