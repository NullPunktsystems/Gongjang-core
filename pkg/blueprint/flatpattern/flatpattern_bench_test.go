package flatpattern

import (
	"math"
	"testing"
)

func TestBendMathGuardsNonFiniteAndSingularity(t *testing.T) {
	if ba := BendAllowance(math.NaN(), 0.002, 0.001, 0.4); ba != 0 {
		t.Fatalf("BendAllowance(NaN) = %v, want 0", ba)
	}
	if bd := BendDeduction(math.NaN(), 0.002, 0.001, 0.4); bd != 0 {
		t.Fatalf("BendDeduction(NaN) = %v, want 0", bd)
	}
	bd180 := BendDeduction(180.0, 0.002, 0.001, 0.4)
	if math.IsNaN(bd180) || math.IsInf(bd180, 0) || math.Abs(bd180) > 1e6 {
		t.Fatalf("BendDeduction(180) blew up: %v", bd180)
	}
}

func BenchmarkUnfoldPart(b *testing.B) {
	spec := PartSpec{
		PartNumber:      "BRK-101",
		Name:            "Mounting Bracket",
		MaterialSpec:    "Al 6061-T6",
		ThicknessM:      0.002,
		WebLengthM:      0.24,
		WebHeightM:      0.12,
		AddReliefs:      true,
		AddToolingHoles: true,
		Bends: []BendSpec{
			{ID: "B1", Direction: "UP", AngleDeg: 90, InsideRadiusM: 0.003, FlangeLengthM: 0.03, KFactor: 0.42},
			{ID: "B2", Direction: "UP", AngleDeg: 90, InsideRadiusM: 0.003, FlangeLengthM: 0.03, KFactor: 0.42},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		fp := Unfold(spec)
		if fp.FlatWidthM <= 0 {
			b.Fatal("invalid flat width")
		}
	}
}
