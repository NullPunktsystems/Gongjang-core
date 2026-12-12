// Package vv implements Gongjang's industrial Verification & Validation (V&V)
// harness aligned with AIAA G-077-1998 and NASA-STD-7009B.
package vv

import (
	"fmt"
	"math"
)

// Verdict represents the three-tier AIAA/ASME acceptance verdict.
type Verdict string

const (
	VerdictPass Verdict = "PASS"
	VerdictWarn Verdict = "WARN"
	VerdictFail Verdict = "FAIL"
)

// ToleranceSpec defines the quantitative acceptance criterion:
// PASS if |actual - expected| <= AbsTol + RelTol * |expected|.
// WARN if WarnFactor > 0 and error > WarnFactor * allowedTol while still <= allowedTol.
type ToleranceSpec struct {
	Name         string  `json:"name"`
	Unit         string  `json:"unit,omitempty"`
	AbsTol       float64 `json:"abs_tol"`
	RelTol       float64 `json:"rel_tol"`
	WarnFactor   float64 `json:"warn_factor,omitempty"` // default 0.75 if 0
	ReferenceDOI string  `json:"reference_doi,omitempty"`
}

// CheckResult captures the quantitative outcome of a single V&V comparison.
type CheckResult struct {
	Name       string  `json:"name"`
	Unit       string  `json:"unit,omitempty"`
	Expected   float64 `json:"expected"`
	Actual     float64 `json:"actual"`
	AbsErr     float64 `json:"abs_err"`
	RelErr     float64 `json:"rel_err"`
	AllowedTol float64 `json:"allowed_tol"`
	Verdict    Verdict `json:"verdict"`
	Message    string  `json:"message,omitempty"`
}

// CheckScalar evaluates actual vs expected under spec.
func CheckScalar(spec ToleranceSpec, expected, actual float64) CheckResult {
	res := CheckResult{
		Name:     spec.Name,
		Unit:     spec.Unit,
		Expected: expected,
		Actual:   actual,
	}
	if math.IsNaN(actual) || math.IsInf(actual, 0) {
		res.Verdict = VerdictFail
		res.AbsErr = math.Inf(1)
		res.RelErr = math.Inf(1)
		res.Message = fmt.Sprintf("%s: non-finite actual value (%v)", spec.Name, actual)
		return res
	}
	if math.IsNaN(expected) || math.IsInf(expected, 0) {
		res.Verdict = VerdictFail
		res.Message = fmt.Sprintf("%s: non-finite expected value (%v)", spec.Name, expected)
		return res
	}

	absErr := math.Abs(actual - expected)
	relErr := 0.0
	if expected != 0 {
		relErr = absErr / math.Abs(expected)
	} else if absErr > 0 {
		relErr = math.Inf(1)
	}
	allowed := spec.AbsTol + spec.RelTol*math.Abs(expected)
	warnFrac := spec.WarnFactor
	if warnFrac <= 0 || warnFrac >= 1 {
		warnFrac = 0.75
	}

	res.AbsErr = absErr
	res.RelErr = relErr
	res.AllowedTol = allowed

	switch {
	case absErr > allowed:
		res.Verdict = VerdictFail
		res.Message = fmt.Sprintf("%s: actual=%.8g expected=%.8g (absErr=%.3e > tol=%.3e)", spec.Name, actual, expected, absErr, allowed)
	case allowed > 0 && absErr > warnFrac*allowed:
		res.Verdict = VerdictWarn
		res.Message = fmt.Sprintf("%s: within tolerance but above %.0f%% warn band (absErr=%.3e / tol=%.3e)", spec.Name, warnFrac*100, absErr, allowed)
	default:
		res.Verdict = VerdictPass
	}
	return res
}

// CheckSliceRMSE compares two slices by Root-Mean-Square Error against maxRMSE.
func CheckSliceRMSE(name, unit string, expected, actual []float64, maxRMSE float64) CheckResult {
	res := CheckResult{Name: name, Unit: unit, AllowedTol: maxRMSE}
	if len(expected) == 0 || len(expected) != len(actual) {
		res.Verdict = VerdictFail
		res.Message = fmt.Sprintf("%s: length mismatch (%d vs %d)", name, len(expected), len(actual))
		return res
	}
	var sumSq float64
	for i := range expected {
		if math.IsNaN(actual[i]) || math.IsInf(actual[i], 0) {
			res.Verdict = VerdictFail
			res.Message = fmt.Sprintf("%s: non-finite value at index %d", name, i)
			return res
		}
		d := actual[i] - expected[i]
		sumSq += d * d
	}
	rmse := math.Sqrt(sumSq / float64(len(expected)))
	res.Actual = rmse
	res.AbsErr = rmse
	if rmse > maxRMSE {
		res.Verdict = VerdictFail
		res.Message = fmt.Sprintf("%s: RMSE=%.4e > max=%.4e", name, rmse, maxRMSE)
	} else if rmse > 0.75*maxRMSE {
		res.Verdict = VerdictWarn
	} else {
		res.Verdict = VerdictPass
	}
	return res
}

// CheckSliceL2 compares two slices by normalized relative L2 norm ||a-e||_2 / ||e||_2.
func CheckSliceL2(name, unit string, expected, actual []float64, maxRelL2 float64) CheckResult {
	res := CheckResult{Name: name, Unit: unit, AllowedTol: maxRelL2}
	if len(expected) == 0 || len(expected) != len(actual) {
		res.Verdict = VerdictFail
		res.Message = fmt.Sprintf("%s: length mismatch (%d vs %d)", name, len(expected), len(actual))
		return res
	}
	var numSq, denSq float64
	for i := range expected {
		if math.IsNaN(actual[i]) || math.IsInf(actual[i], 0) {
			res.Verdict = VerdictFail
			res.Message = fmt.Sprintf("%s: non-finite value at index %d", name, i)
			return res
		}
		d := actual[i] - expected[i]
		numSq += d * d
		denSq += expected[i] * expected[i]
	}
	if denSq == 0 {
		res.Verdict = VerdictFail
		res.Message = fmt.Sprintf("%s: zero expected L2 norm", name)
		return res
	}
	relL2 := math.Sqrt(numSq / denSq)
	res.Actual = relL2
	res.RelErr = relL2
	if relL2 > maxRelL2 {
		res.Verdict = VerdictFail
		res.Message = fmt.Sprintf("%s: relL2=%.4e > max=%.4e", name, relL2, maxRelL2)
	} else if relL2 > 0.75*maxRelL2 {
		res.Verdict = VerdictWarn
	} else {
		res.Verdict = VerdictPass
	}
	return res
}
