package vv

import (
	"errors"
	"math"
)

// GCIResult holds Roache's 3-grid Richardson extrapolation & Grid Convergence Index
// per AIAA G-077-1998 and ASME V&V 20-2009.
type GCIResult struct {
	RefinementRatio float64 `json:"refinement_ratio"`
	F1Fine          float64 `json:"f1_fine"`
	F2Medium        float64 `json:"f2_medium"`
	F3Coarse        float64 `json:"f3_coarse"`
	ObservedOrderP  float64 `json:"observed_order_p"`
	ExtrapolatedF   float64 `json:"extrapolated_f"`
	GCI21Fine       float64 `json:"gci_21_fine"`      // Relative GCI on fine grid (fraction, e.g. 0.005 = 0.5%)
	GCI32Medium     float64 `json:"gci_32_medium"`    // Relative GCI on medium grid
	AsymptoticRatio float64 `json:"asymptotic_ratio"` // GCI32 / (r^p * GCI21) ~ 1.0 in asymptotic range
	Monotonic       bool    `json:"monotonic"`
}

// ComputeGCI computes Roache's 3-grid GCI for constant refinement ratio r = h2/h1 = h3/h2 > 1.
// fs is the safety factor (standard Fs = 1.25 for 3-grid studies; defaults to 1.25 if <= 0).
func ComputeGCI(r, f1Fine, f2Med, f3Coarse, fs float64) (GCIResult, error) {
	if r <= 1.0 {
		return GCIResult{}, errors.New("vv: refinement ratio r must be > 1.0")
	}
	if fs <= 0 {
		fs = 1.25
	}
	eps21 := f2Med - f1Fine
	eps32 := f3Coarse - f2Med

	res := GCIResult{
		RefinementRatio: r,
		F1Fine:          f1Fine,
		F2Medium:        f2Med,
		F3Coarse:        f3Coarse,
		Monotonic:       eps21*eps32 > 0,
	}

	if math.Abs(eps21) < 1e-15 {
		// Exact or machine-precision convergence already achieved
		res.ExtrapolatedF = f1Fine
		res.AsymptoticRatio = 1.0
		return res, nil
	}
	if math.Abs(eps32) < 1e-15 {
		return res, errors.New("vv: degenerate coarse difference eps32 == 0")
	}

	ratio := math.Abs(eps32 / eps21)
	if ratio <= 1.0 {
		return res, errors.New("vv: non-convergent grid sequence (|f3-f2| <= |f2-f1|)")
	}

	p := math.Log(ratio) / math.Log(r)
	rp := math.Pow(r, p)
	denom := rp - 1.0

	fExt := f1Fine + (f1Fine-f2Med)/denom

	scale1 := math.Abs(f1Fine)
	if scale1 < 1e-15 {
		scale1 = 1.0
	}
	scale2 := math.Abs(f2Med)
	if scale2 < 1e-15 {
		scale2 = 1.0
	}

	gci21 := fs * (math.Abs(eps21) / scale1) / denom
	gci32 := fs * (math.Abs(eps32) / scale2) / denom

	asymp := 1.0
	if gci21 > 0 {
		asymp = gci32 / (rp * gci21)
	}

	res.ObservedOrderP = p
	res.ExtrapolatedF = fExt
	res.GCI21Fine = gci21
	res.GCI32Medium = gci32
	res.AsymptoticRatio = asymp
	return res, nil
}
