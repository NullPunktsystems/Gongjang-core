package allowables

import (
	"math"
	"testing"
)

func TestCatalogCompleteness(t *testing.T) {
	cat := Catalog()
	if len(cat) != 5 {
		t.Fatalf("expected 5 aerospace materials in catalog, got %d", len(cat))
	}
	for _, m := range cat {
		if m.BBasisRTD.Ftu < m.ABasisRTD.Ftu {
			t.Errorf("%s: B-Basis Ftu (%.1f) < A-Basis Ftu (%.1f)", m.ID, m.BBasisRTD.Ftu, m.ABasisRTD.Ftu)
		}
		if m.BBasisRTD.Fty < m.ABasisRTD.Fty {
			t.Errorf("%s: B-Basis Fty (%.1f) < A-Basis Fty (%.1f)", m.ID, m.BBasisRTD.Fty, m.ABasisRTD.Fty)
		}
		if m.BBasisRTD.Fcy < m.ABasisRTD.Fcy {
			t.Errorf("%s: B-Basis Fcy (%.1f) < A-Basis Fcy (%.1f)", m.ID, m.BBasisRTD.Fcy, m.ABasisRTD.Fcy)
		}
		if m.BBasisRTD.Fsu < m.ABasisRTD.Fsu {
			t.Errorf("%s: B-Basis Fsu (%.1f) < A-Basis Fsu (%.1f)", m.ID, m.BBasisRTD.Fsu, m.ABasisRTD.Fsu)
		}
	}
}

func TestQueryAllowableAliasesAndBases(t *testing.T) {
	cases := []struct {
		query string
		want  string
	}{
		{"AMS 4045 Al 7075-T6", "ams_4045_al7075_t6"},
		{"7075-T6", "ams_4045_al7075_t6"},
		{"AMS 4037 Al 2024-T3", "ams_4037_al2024_t3"},
		{"AMS 4911 Ti-6Al-4V", "ams_4911_ti6al4v"},
		{"IM7/8552 CFRP Quasi-Iso", "im7_8552_cfrp_qi"},
		{"AMS 5596 Inconel 718", "ams_5596_inconel718"},
	}

	for _, tc := range cases {
		resA, err := QueryAllowable(tc.query, "A", RoomTempK, false)
		if err != nil {
			t.Fatalf("QueryAllowable(%q, A) error: %v", tc.query, err)
		}
		if resA.MaterialID != tc.want {
			t.Errorf("QueryAllowable(%q) resolved %q, want %q", tc.query, resA.MaterialID, tc.want)
		}
		resB, err := QueryAllowable(tc.query, "T90/95", RoomTempK, false)
		if err != nil {
			t.Fatalf("QueryAllowable(%q, T90/95) error: %v", tc.query, err)
		}
		if resB.Basis != BasisB {
			t.Errorf("expected BasisB, got %q", resB.Basis)
		}
		if resB.Ftu <= resA.Ftu {
			t.Errorf("%s: expected B-Basis Ftu (%.2f) > A-Basis Ftu (%.2f)", tc.query, resB.Ftu, resA.Ftu)
		}
		if resA.Et <= 0 || resA.Ec <= 0 {
			t.Errorf("%s: non-positive elastic moduli Et=%.1f Ec=%.1f", tc.query, resA.Et, resA.Ec)
		}
	}
}

func TestTemperatureKnockdownMonotonicity(t *testing.T) {
	temps := []float64{294.26, 366, 422, 533, 672, 850, 1000}
	for _, rec := range Catalog() {
		prevFtu := math.Inf(1)
		prevEt := math.Inf(1)
		for _, T := range temps {
			res, err := QueryAllowable(rec.ID, BasisA, T, false)
			if err != nil {
				t.Fatalf("%s at %.1f K: %v", rec.ID, T, err)
			}
			if res.Ftu > prevFtu+1e-6 {
				t.Errorf("%s: Ftu increased with temp at %.1f K (%.2f > %.2f)", rec.ID, T, res.Ftu, prevFtu)
			}
			if res.Et > prevEt+1e-6 {
				t.Errorf("%s: Et increased with temp at %.1f K (%.2f > %.2f)", rec.ID, T, res.Et, prevEt)
			}
			prevFtu = res.Ftu
			prevEt = res.Et
		}
	}

	// Verify Inconel 718 outperforms Al 7075-T6 dramatically at 800 K.
	in718, err := QueryAllowable("AMS 5596 Inconel 718", BasisA, 800, false)
	if err != nil {
		t.Fatal(err)
	}
	al7075, err := QueryAllowable("AMS 4045 Al 7075-T6", BasisA, 800, false)
	if err != nil {
		t.Fatal(err)
	}
	if in718.Ftu < 900 || al7075.Ftu > 100 {
		t.Errorf("unexpected 800 K strengths: Inconel718=%.1f MPa, Al7075=%.1f MPa", in718.Ftu, al7075.Ftu)
	}
	if !al7075.OverServiceTemp || in718.OverServiceTemp {
		t.Errorf("service temp flags wrong at 800 K: al7075=%v in718=%v", al7075.OverServiceTemp, in718.OverServiceTemp)
	}
}

func TestCFRPWetEnvironmentalKnockdown(t *testing.T) {
	dry, err := QueryAllowable("IM7/8552 CFRP Quasi-Iso", BasisA, 380, false)
	if err != nil {
		t.Fatal(err)
	}
	wet, err := QueryAllowable("IM7/8552 CFRP Quasi-Iso", BasisA, 380, true)
	if err != nil {
		t.Fatal(err)
	}
	if wet.Fcy >= dry.Fcy {
		t.Errorf("expected ETW wet knockdown on CFRP Fcy: wet=%.2f >= dry=%.2f", wet.Fcy, dry.Fcy)
	}
	if wet.Fsu >= dry.Fsu {
		t.Errorf("expected ETW wet knockdown on CFRP Fsu: wet=%.2f >= dry=%.2f", wet.Fsu, dry.Fsu)
	}
	if wet.Ftu >= dry.Ftu {
		t.Errorf("expected ETW wet knockdown on CFRP Ftu: wet=%.2f >= dry=%.2f", wet.Ftu, dry.Ftu)
	}
}

func TestQueryAllowableErrors(t *testing.T) {
	if _, err := QueryAllowable("unobtanium", BasisA, 300, false); err == nil {
		t.Error("expected error for unknown material")
	}
	if _, err := QueryAllowable("7075-T6", "C", 300, false); err == nil {
		t.Error("expected error for invalid basis")
	}
	if _, err := QueryAllowable("7075-T6", BasisA, 150, false); err == nil {
		t.Error("expected error for temp below 218 K")
	}
	if _, err := QueryAllowable("7075-T6", BasisA, 1200, false); err == nil {
		t.Error("expected error for temp above 1000 K")
	}
}

func TestComputeStatisticalMoS(t *testing.T) {
	// Applied 200 MPa, Allowable 450 MPa, SF 1.5 -> 450 / 300 - 1 = 0.50
	mos := ComputeStatisticalMoS(200, 450, 1.5)
	if math.Abs(mos-0.5) > 1e-12 {
		t.Fatalf("got MoS=%.6f, want 0.50", mos)
	}
	// Negative margin when applied*SF > allowable
	mosNeg := ComputeStatisticalMoS(350, 450, 1.5)
	if mosNeg >= 0 {
		t.Fatalf("expected negative MoS, got %.6f", mosNeg)
	}
	// Zero applied stress -> +Inf
	if !math.IsInf(ComputeStatisticalMoS(0, 450, 1.5), 1) {
		t.Error("expected +Inf MoS for zero applied stress")
	}
	// Invalid allowable or SF -> -1.0
	if ComputeStatisticalMoS(100, 0, 1.5) != -1.0 {
		t.Error("expected -1.0 for zero allowable")
	}
	if ComputeStatisticalMoS(100, 450, 0) != -1.0 {
		t.Error("expected -1.0 for zero safety factor")
	}
}
