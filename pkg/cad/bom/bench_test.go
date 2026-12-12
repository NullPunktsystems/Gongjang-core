package bom

import (
	"fmt"
	"testing"
)

func BenchmarkBuildBOM500(b *testing.B) {
	entries := make([]PartEntry, 500)
	cats := [4]string{"Structure", "Avionics", "Passives", "Harness"}
	for i := 0; i < 500; i++ {
		entries[i] = PartEntry{
			RefDes:        fmt.Sprintf("D%03d", i),
			PartNumber:    fmt.Sprintf("NP-PART-%03d", i%120),
			Manufacturer:  fmt.Sprintf("MFR-%d", i%8),
			Category:      cats[i%len(cats)],
			Description:   "Engineering Component",
			Quantity:      1 + (i % 4),
			UnitMassKG:    0.005 + float64(i%20)*0.001,
			UnitCostEUR:   0.25 + float64(i%50)*0.10,
			CenterOfMassM: [3]float64{float64(i%10) * 0.1, float64(i%7) * 0.05, 0.02},
			Compliance:    []string{"RoHS", "AS9100"},
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rep, err := BuildBOM(entries)
		if err != nil {
			b.Fatalf("BuildBOM: %v", err)
		}
		if rep.TotalUniqueParts == 0 {
			b.Fatalf("empty BOM")
		}
	}
}
