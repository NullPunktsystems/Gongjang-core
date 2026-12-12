package sustainability_test

import (
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/sustainability"
)

func TestLCASAFReductionAndICAOCO2Metric(t *testing.T) {
	t.Parallel()

	baseIn := sustainability.LCAInput{
		MTOMKg:          78000,
		EmptyMassKg:     42000,
		CFRPFraction:    0.45,
		FuelBurnKgPerKm: 2.35,
		RGFM2:           125.0,
		AnnualKm:        1.8e6,
		ServiceYears:    25,
		Pathway:         sustainability.PathwayJetA,
	}
	jetA, err := sustainability.EvaluateLCA(baseIn)
	if err != nil {
		t.Fatal(err)
	}
	if !jetA.ICAOCompliant || jetA.TotalLifecycleTCO2 <= 0 {
		t.Fatalf("unexpected Jet-A LCA result: %+v", jetA)
	}

	safIn := baseIn
	safIn.Pathway = sustainability.PathwayPtLSAF
	ptl, err := sustainability.EvaluateLCA(safIn)
	if err != nil {
		t.Fatal(err)
	}
	if ptl.ReductionVsJetAPct < 85.0 || ptl.TotalLifecycleTCO2 >= jetA.TotalLifecycleTCO2 {
		t.Fatalf("expected PtL SAF >85%% operational CO2 reduction, got %+v", ptl)
	}
}
