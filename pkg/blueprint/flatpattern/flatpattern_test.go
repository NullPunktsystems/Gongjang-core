package flatpattern

import (
	"math"
	"strings"
	"testing"
)

func TestUnfoldAndNestAnalyticalAccuracy(t *testing.T) {
	// Analytical check: 90 deg bend, R_in = 4.0mm, t = 2.0mm, K = 0.40
	// BA = (pi/2) * (4.0 + 0.40*2.0) = 1.5707963268 * 4.8 = 7.5398223686 mm
	ba := BendAllowance(90.0, 0.004, 0.002, 0.40)
	wantBA := (math.Pi / 2.0) * 0.0048
	if math.Abs(ba-wantBA) > 1e-12 {
		t.Fatalf("BendAllowance = %.12f, want %.12f", ba, wantBA)
	}
	bd := BendDeduction(90.0, 0.004, 0.002, 0.40)
	wantBD := 2.0*(0.006) - wantBA
	if math.Abs(bd-wantBD) > 1e-12 {
		t.Fatalf("BendDeduction = %.12f, want %.12f", bd, wantBD)
	}

	part := PartSpec{
		PartNumber:   "AS-TEST-RIB-01",
		Name:         "WING RIB STA 1.500",
		MaterialSpec: "AL 7075-T6",
		ThicknessM:   0.002,
		WebLengthM:   0.450,
		WebHeightM:   0.160,
		Bends: []BendSpec{
			{ID: "B1", Direction: "UP", AngleDeg: 90, InsideRadiusM: 0.008, FlangeLengthM: 0.025, KFactor: 0.42},
			{ID: "B2", Direction: "UP", AngleDeg: 90, InsideRadiusM: 0.008, FlangeLengthM: 0.025, KFactor: 0.42},
		},
		AddReliefs:      true,
		AddToolingHoles: true,
	}
	fp := Unfold(part)
	if len(fp.BendLines) != 2 || len(fp.ReliefRects) != 4 {
		t.Fatalf("expected 2 bend lines and 4 relief notches, got %d / %d", len(fp.BendLines), len(fp.ReliefRects))
	}
	if len(fp.Holes) != 2 {
		t.Fatalf("expected 2 3-2-1 tooling holes, got %d", len(fp.Holes))
	}

	// Verify 1:1 DXF export contains strict CNC layers.
	dxf, err := ExportPartCNC1To1DXF(fp, "rev:test", "prov:test")
	if err != nil {
		t.Fatalf("ExportPartCNC1To1DXF: %v", err)
	}
	for _, tok := range []string{"CUT_PROFILE_1TO1", "BEND_LINE", "BEND_RELIEF", "TOOLING_HOLE"} {
		if !strings.Contains(string(dxf), tok) {
			t.Fatalf("CNC DXF missing layer %s", tok)
		}
	}

	// Verify deterministic nesting.
	nest := NestParts([]FlatPattern{fp, fp, fp, fp}, 2438.4, 1219.2, 1.5, true)
	if nest.SheetCount != 1 || len(nest.Placements) != 4 || nest.UtilizationPct <= 0 {
		t.Fatalf("unexpected nest result: %+v", nest)
	}
}
