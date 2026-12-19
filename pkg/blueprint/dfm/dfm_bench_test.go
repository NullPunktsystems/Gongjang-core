package dfm

import "testing"

func BenchmarkAuditDFM(b *testing.B) {
	in := AuditInput{
		PartNumber:           "PART-01",
		MaterialSpec:         "Al 7075-T6",
		ThicknessMM:          2.0,
		InsideBendRadiusMM:   4.0,
		FlangeLengthMM:       14.0,
		HasBendRelief:        true,
		HoleToBendDistMM:     8.0,
		FastenerDiaMM:        4.8,
		FastenerEdgeDistMM:   10.0,
		FastenerPitchMM:      20.0,
		ToolAccessClear:      true,
		CountersinkDepthMM:   1.0,
		SkinThicknessMM:      2.0,
		PocketCornerRadiusMM: 6.0,
		MinCutterRadiusMM:    4.0,
		PocketDepthRatio:     3.0,
		MinWallThicknessMM:   1.5,
		MinStructuralMoS:     0.25,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = Validate(in, false)
	}
}
