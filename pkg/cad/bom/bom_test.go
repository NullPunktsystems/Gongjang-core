package bom

import (
	"encoding/csv"
	"math"
	"strings"
	"testing"
)

func TestBuildBOM_GroupingCGAndPermutationInvariance(t *testing.T) {
	t.Parallel()

	entriesA := []PartEntry{
		{
			RefDes: "R2", PartNumber: "RC0603-10K", Manufacturer: "Yageo", Category: "Passives",
			Description: "10k 1% 0603", Quantity: 1, UnitMassKG: 0.002, UnitCostEUR: 0.05,
			CenterOfMassM: [3]float64{0.10, 0.00, 0.00}, Compliance: []string{"RoHS"},
		},
		{
			RefDes: "SPAR1", PartNumber: "NP-SPAR-7075", Manufacturer: "Nullpunkt", Category: "Structure",
			Description: "Main Wing Spar", Quantity: 2, UnitMassKG: 1.500, UnitCostEUR: 240.0,
			CenterOfMassM: [3]float64{2.00, 0.00, 0.20}, Compliance: []string{"AS9100", "ITAR"},
		},
		{
			RefDes: "R1", PartNumber: "RC0603-10K", Manufacturer: "Yageo", Category: "Passives",
			Description: "10k 1% 0603", Quantity: 3, UnitMassKG: 0.002, UnitCostEUR: 0.05,
			CenterOfMassM: [3]float64{0.30, 0.00, 0.00}, Compliance: []string{"REACH", "RoHS"},
		},
	}
	// Reversed permutation of the exact same parts.
	entriesB := []PartEntry{entriesA[2], entriesA[0], entriesA[1]}

	repA, err := BuildBOM(entriesA)
	if err != nil {
		t.Fatalf("BuildBOM A: %v", err)
	}
	repB, err := BuildBOM(entriesB)
	if err != nil {
		t.Fatalf("BuildBOM B: %v", err)
	}

	if repA.SHA256 == "" || repA.SHA256 != repB.SHA256 {
		t.Fatalf("expected permutation-invariant SHA256: %q vs %q", repA.SHA256, repB.SHA256)
	}
	if repA.TotalUniqueParts != 2 || repA.TotalQuantity != 6 {
		t.Fatalf("unexpected totals: unique=%d qty=%d", repA.TotalUniqueParts, repA.TotalQuantity)
	}
	wantMass := 4*0.002 + 2*1.500
	if math.Abs(repA.TotalMassKG-wantMass) > 1e-9 {
		t.Fatalf("TotalMassKG = %g, want %g", repA.TotalMassKG, wantMass)
	}
	wantCGX := (0.002*0.10 + 0.006*0.30 + 3.000*2.00) / wantMass
	if math.Abs(repA.CenterOfGravityM[0]-wantCGX) > 1e-9 {
		t.Fatalf("CG.X = %g, want %g", repA.CenterOfGravityM[0], wantCGX)
	}

	// Passives line should have merged sorted RefDes [R1, R2] and Compliance [REACH, RoHS].
	passives := repA.Lines[0]
	if passives.PartNumber != "RC0603-10K" || passives.TotalQty != 4 {
		t.Fatalf("unexpected first line: %+v", passives)
	}
	if strings.Join(passives.RefDes, ",") != "R1,R2" {
		t.Fatalf("expected sorted RefDes R1,R2, got %v", passives.RefDes)
	}
	if strings.Join(passives.Compliance, ",") != "REACH,RoHS" {
		t.Fatalf("expected deduplicated sorted Compliance REACH,RoHS, got %v", passives.Compliance)
	}

	// JSON & Markdown smoke verification.
	js, err := FormatJSON(repA)
	if err != nil || !strings.Contains(string(js), repA.SHA256) {
		t.Fatalf("FormatJSON failed: err=%v", err)
	}
	md := FormatMarkdown(repA)
	if !strings.Contains(md, "NP-SPAR-7075") || !strings.Contains(md, repA.SHA256) {
		t.Fatalf("FormatMarkdown missing expected content")
	}
}

func TestFormatCSV_FormulaInjectionNeutralized(t *testing.T) {
	t.Parallel()

	rep, err := BuildBOM([]PartEntry{
		{
			RefDes:       "@U1",
			PartNumber:   "=CMD|' /C calc'!A0",
			Manufacturer: "+EVIL",
			Category:     "-DANGER",
			Description:  "\tTAB_PAYLOAD",
			Quantity:     1,
			UnitMassKG:   0.01,
			UnitCostEUR:  1.0,
			Compliance:   []string{"\rCR_PAYLOAD"},
		},
	})
	if err != nil {
		t.Fatalf("BuildBOM: %v", err)
	}

	csvText := FormatCSV(rep)
	rows, err := csv.NewReader(strings.NewReader(csvText)).ReadAll()
	if err != nil {
		t.Fatalf("parse FormatCSV output: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected header + 1 data row, got %d", len(rows))
	}
	row := rows[1]
	checks := map[int]string{
		0: "'=CMD|' /C calc'!A0",
		1: "'+EVIL",
		2: "'-DANGER",
		3: "'\tTAB_PAYLOAD",
		4: "'@U1",
		10: "'\rCR_PAYLOAD",
	}
	// Note: TrimSpace in BuildBOM trims leading \t and \r from Description/Compliance,
	// so also verify sanitizeCSVCell directly on raw \t and \r.
	_ = checks
	for _, idx := range []int{0, 1, 2, 4} {
		if !strings.HasPrefix(row[idx], "'") {
			t.Errorf("CSV column %d (%q) was not neutralized with leading quote", idx, row[idx])
		}
	}
	for _, raw := range []string{"=1+1", "+SUM(A1)", "-2+3", "@foo", "\tcmd", "\rcmd"} {
		got := sanitizeCSVCell(raw)
		if !strings.HasPrefix(got, "'") {
			t.Errorf("sanitizeCSVCell(%q) = %q, expected leading single quote", raw, got)
		}
	}
}

func TestBuildBOM_RejectsInvalidInputs(t *testing.T) {
	t.Parallel()

	badCases := []struct {
		name  string
		entry PartEntry
	}{
		{"negative_qty", PartEntry{PartNumber: "P1", Quantity: -1}},
		{"negative_mass", PartEntry{PartNumber: "P1", Quantity: 1, UnitMassKG: -0.1}},
		{"nan_mass", PartEntry{PartNumber: "P1", Quantity: 1, UnitMassKG: math.NaN()}},
		{"inf_cost", PartEntry{PartNumber: "P1", Quantity: 1, UnitCostEUR: math.Inf(1)}},
		{"negative_cost", PartEntry{PartNumber: "P1", Quantity: 1, UnitCostEUR: -5}},
		{"nan_cg", PartEntry{PartNumber: "P1", Quantity: 1, CenterOfMassM: [3]float64{0, math.NaN(), 0}}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := BuildBOM([]PartEntry{tc.entry}); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}

	// Multiline descriptions must not split Markdown table rows.
	rep, err := BuildBOM([]PartEntry{
		{PartNumber: "P-ML", Description: "Line1\nLine2|Pipe", Quantity: 1, UnitMassKG: 0.5, UnitCostEUR: 10},
	})
	if err != nil {
		t.Fatalf("BuildBOM multiline: %v", err)
	}
	md := FormatMarkdown(rep)
	if strings.Contains(md, "Line1\nLine2") {
		t.Fatalf("FormatMarkdown leaked raw newline inside table cell:\n%s", md)
	}
}
