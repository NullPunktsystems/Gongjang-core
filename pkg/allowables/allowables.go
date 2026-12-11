// Package allowables implements an MMPDS-15 / CMH-17 statistical material
// allowables engine providing A-Basis (T99/95) and B-Basis (T90/95) design
// strengths and elastic moduli with temperature knockdown interpolation
// (218 K .. 1000 K) and environmental wet/dry knockdown factors.
package allowables

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// Statistical basis identifiers per MMPDS-15 / CMH-17.
const (
	BasisA = "A" // T99/95: 99% of population exceeds value with 95% confidence (single-load-path)
	BasisB = "B" // T90/95: 90% of population exceeds value with 95% confidence (redundant structure)
)

// Valid temperature domain (Kelvin): cold-soak ISA tropopause (-55 C) to 1000 K.
const (
	MinTempK = 218.0
	MaxTempK = 1000.0
	RoomTempK = 294.26 // 70 F / 21.1 C RTD reference
)

// TempPoint defines a point on a piecewise-linear temperature knockdown curve.
type TempPoint struct {
	TempK  float64 `json:"temp_k"`
	Factor float64 `json:"factor"`
}

// BasisStrengths holds room-temperature dry (RTD) design allowables in MPa.
type BasisStrengths struct {
	Ftu float64 `json:"ftu_mpa"` // Ultimate tensile strength (MPa)
	Fty float64 `json:"fty_mpa"` // Tensile yield strength (MPa)
	Fcy float64 `json:"fcy_mpa"` // Compressive yield / ultimate strength (MPa)
	Fsu float64 `json:"fsu_mpa"` // Ultimate shear strength (MPa)
}

// MaterialRecord stores the full MMPDS-15 / CMH-17 statistical dataset for one material.
type MaterialRecord struct {
	ID              string         `json:"id"`
	Name            string         `json:"name"`
	Spec            string         `json:"spec"`
	Standard        string         `json:"standard"` // "MMPDS-15" or "CMH-17"
	IsComposite     bool           `json:"is_composite"`
	DensityKgM3     float64        `json:"density_kg_m3"`
	PoissonRatio    float64        `json:"poisson_ratio"`
	MaxServiceTempK float64        `json:"max_service_temp_k"`
	ABasisRTD       BasisStrengths `json:"a_basis_rtd"`
	BBasisRTD       BasisStrengths `json:"b_basis_rtd"`
	EtRTD           float64        `json:"e_t_rtd_mpa"` // Tension elastic modulus (MPa)
	EcRTD           float64        `json:"e_c_rtd_mpa"` // Compression elastic modulus (MPa)

	// Temperature knockdown curves (218 K .. 1000 K), normalized to 1.0 at RTD.
	StrengthTempCurve []TempPoint `json:"strength_temp_curve"`
	ModulusTempCurve  []TempPoint `json:"modulus_temp_curve"`

	// Wet environmental knockdown factors (1.0 for metals; <1.0 for polymer-matrix composites).
	WetFactorFiber  float64 `json:"wet_factor_fiber"`  // Applies to Ftu, Fty, Et
	WetFactorMatrix float64 `json:"wet_factor_matrix"` // Applies to Fcy, Fsu, Ec
	WetTempPenaltyK float64 `json:"wet_temp_penalty_k"` // Effective Tg shift (K) when wet

	Notes   string   `json:"notes"`
	Aliases []string `json:"aliases,omitempty"`
}

// AllowableResult is the evaluated statistical allowable at the requested basis,
// temperature, and environmental condition.
type AllowableResult struct {
	MaterialID   string  `json:"material_id"`
	MaterialName string  `json:"material_name"`
	Spec         string  `json:"spec"`
	Standard     string  `json:"standard"`
	Basis        string  `json:"basis"`
	BasisDesc    string  `json:"basis_desc"`
	TempK        float64 `json:"temp_k"`
	Wet          bool    `json:"wet"`

	// Knocked-down allowables in MPa.
	Ftu float64 `json:"ftu_mpa"`
	Fty float64 `json:"fty_mpa"`
	Fcy float64 `json:"fcy_mpa"`
	Fsu float64 `json:"fsu_mpa"`
	Et  float64 `json:"e_t_mpa"`
	Ec  float64 `json:"e_c_mpa"`

	DensityKgM3     float64 `json:"density_kg_m3"`
	PoissonRatio    float64 `json:"poisson_ratio"`
	MaxServiceTempK float64 `json:"max_service_temp_k"`
	OverServiceTemp bool    `json:"over_service_temp"`

	TempKnockdownStrength float64 `json:"temp_knockdown_strength"`
	TempKnockdownModulus  float64 `json:"temp_knockdown_modulus"`
	WetKnockdownFiber     float64 `json:"wet_knockdown_fiber"`
	WetKnockdownMatrix    float64 `json:"wet_knockdown_matrix"`
	Notes                 string  `json:"notes"`
}

var catalog = []MaterialRecord{
	{
		ID:              "ams_4045_al7075_t6",
		Name:            "AMS 4045 Al 7075-T6",
		Spec:            "AMS 4045",
		Standard:        "MMPDS-15",
		IsComposite:     false,
		DensityKgM3:     2810,
		PoissonRatio:    0.33,
		MaxServiceTempK: 422.0, // 300 F
		ABasisRTD:       BasisStrengths{Ftu: 538, Fty: 469, Fcy: 462, Fsu: 317},
		BBasisRTD:       BasisStrengths{Ftu: 552, Fty: 483, Fcy: 476, Fsu: 324},
		EtRTD:           71000,
		EcRTD:           72400,
		StrengthTempCurve: []TempPoint{
			{218, 1.04}, {294.26, 1.00}, {366, 0.94}, {394, 0.87},
			{422, 0.72}, {450, 0.50}, {477, 0.32}, {533, 0.16}, {600, 0.08}, {1000, 0.02},
		},
		ModulusTempCurve: []TempPoint{
			{218, 1.03}, {294.26, 1.00}, {366, 0.96}, {422, 0.90},
			{477, 0.82}, {533, 0.72}, {600, 0.55}, {1000, 0.15},
		},
		WetFactorFiber:  1.0,
		WetFactorMatrix: 1.0,
		Notes:           "MMPDS-15 Table 3.7.4.0(b) bare sheet/plate L-dir. High strength-to-weight; overages rapidly above 394 K.",
		Aliases:         []string{"ams 4045 al 7075-t6", "ams 4045", "al 7075-t6", "7075-t6", "al7075"},
	},
	{
		ID:              "ams_4037_al2024_t3",
		Name:            "AMS 4037 Al 2024-T3",
		Spec:            "AMS 4037",
		Standard:        "MMPDS-15",
		IsComposite:     false,
		DensityKgM3:     2780,
		PoissonRatio:    0.33,
		MaxServiceTempK: 450.0, // 350 F
		ABasisRTD:       BasisStrengths{Ftu: 441, Fty: 324, Fcy: 276, Fsu: 269},
		BBasisRTD:       BasisStrengths{Ftu: 448, Fty: 331, Fcy: 283, Fsu: 276},
		EtRTD:           72400,
		EcRTD:           73800,
		StrengthTempCurve: []TempPoint{
			{218, 1.03}, {294.26, 1.00}, {366, 0.96}, {422, 0.88},
			{450, 0.78}, {477, 0.62}, {533, 0.34}, {600, 0.15}, {1000, 0.03},
		},
		ModulusTempCurve: []TempPoint{
			{218, 1.03}, {294.26, 1.00}, {366, 0.97}, {422, 0.92},
			{477, 0.85}, {533, 0.75}, {600, 0.58}, {1000, 0.16},
		},
		WetFactorFiber:  1.0,
		WetFactorMatrix: 1.0,
		Notes:           "MMPDS-15 Table 3.2.3.0(b) bare sheet L-dir. Damage-tolerant fuselage & lower wing skin alloy.",
		Aliases:         []string{"ams 4037 al 2024-t3", "ams 4037", "al 2024-t3", "2024-t3", "al2024"},
	},
	{
		ID:              "ams_4911_ti6al4v",
		Name:            "AMS 4911 Ti-6Al-4V",
		Spec:            "AMS 4911",
		Standard:        "MMPDS-15",
		IsComposite:     false,
		DensityKgM3:     4430,
		PoissonRatio:    0.31,
		MaxServiceTempK: 672.0, // 750 F
		ABasisRTD:       BasisStrengths{Ftu: 924, Fty: 869, Fcy: 910, Fsu: 545},
		BBasisRTD:       BasisStrengths{Ftu: 958, Fty: 903, Fcy: 945, Fsu: 565},
		EtRTD:           110300,
		EcRTD:           113100,
		StrengthTempCurve: []TempPoint{
			{218, 1.05}, {294.26, 1.00}, {422, 0.88}, {533, 0.79},
			{588, 0.75}, {672, 0.67}, {755, 0.54}, {866, 0.34}, {1000, 0.14},
		},
		ModulusTempCurve: []TempPoint{
			{218, 1.03}, {294.26, 1.00}, {422, 0.94}, {533, 0.88},
			{672, 0.80}, {755, 0.73}, {866, 0.60}, {1000, 0.42},
		},
		WetFactorFiber:  1.0,
		WetFactorMatrix: 1.0,
		Notes:           "MMPDS-15 Table 5.4.1.0(b) annealed sheet/plate. Primary bulkheads, supersonic leading edges, CFRP-compatible galvanic match.",
		Aliases:         []string{"ams 4911 ti-6al-4v", "ams 4911", "ti-6al-4v", "ti6al4v", "ti-6-4"},
	},
	{
		ID:              "im7_8552_cfrp_qi",
		Name:            "IM7/8552 CFRP Quasi-Iso",
		Spec:            "CMH-17 / NMS 128/2",
		Standard:        "CMH-17",
		IsComposite:     true,
		DensityKgM3:     1580,
		PoissonRatio:    0.31,
		MaxServiceTempK: 394.0, // 250 F ETW service limit
		ABasisRTD:       BasisStrengths{Ftu: 758, Fty: 758, Fcy: 552, Fsu: 283},
		BBasisRTD:       BasisStrengths{Ftu: 827, Fty: 827, Fcy: 607, Fsu: 310},
		EtRTD:           58600,
		EcRTD:           54500,
		StrengthTempCurve: []TempPoint{
			{218, 0.97}, {294.26, 1.00}, {355, 0.94}, {394, 0.86},
			{422, 0.74}, {455, 0.50}, {490, 0.22}, {600, 0.05}, {1000, 0.01},
		},
		ModulusTempCurve: []TempPoint{
			{218, 1.01}, {294.26, 1.00}, {355, 0.98}, {394, 0.95},
			{422, 0.88}, {455, 0.72}, {490, 0.40}, {600, 0.12}, {1000, 0.02},
		},
		WetFactorFiber:  0.95,
		WetFactorMatrix: 0.84,
		WetTempPenaltyK: 30.0, // Moisture plasticizes epoxy, lowering effective Tg by ~30 K
		Notes:           "CMH-17-3G Hexcel IM7/8552 [45/0/-45/90]2s quasi-isotropic laminate. Wet condition applies ETW matrix knockdown and 30 K Tg shift.",
		Aliases:         []string{"im7/8552 cfrp quasi-iso", "im7/8552", "im7-8552", "cfrp", "cfrp quasi-iso"},
	},
	{
		ID:              "ams_5596_inconel718",
		Name:            "AMS 5596 Inconel 718",
		Spec:            "AMS 5596",
		Standard:        "MMPDS-15",
		IsComposite:     false,
		DensityKgM3:     8190,
		PoissonRatio:    0.29,
		MaxServiceTempK: 922.0, // 1200 F
		ABasisRTD:       BasisStrengths{Ftu: 1241, Fty: 1034, Fcy: 1048, Fsu: 738},
		BBasisRTD:       BasisStrengths{Ftu: 1276, Fty: 1069, Fcy: 1082, Fsu: 758},
		EtRTD:           200000,
		EcRTD:           204000,
		StrengthTempCurve: []TempPoint{
			{218, 1.04}, {294.26, 1.00}, {477, 0.94}, {644, 0.90},
			{811, 0.85}, {922, 0.76}, {977, 0.64}, {1000, 0.58},
		},
		ModulusTempCurve: []TempPoint{
			{218, 1.02}, {294.26, 1.00}, {477, 0.95}, {644, 0.90},
			{811, 0.84}, {922, 0.79}, {1000, 0.74},
		},
		WetFactorFiber:  1.0,
		WetFactorMatrix: 1.0,
		Notes:           "MMPDS-15 Table 6.3.5.0(b) precipitation-hardened nickel superalloy. TVC nozzle petals, hot exhaust ducts, and engine mounts.",
		Aliases:         []string{"ams 5596 inconel 718", "ams 5596", "inconel 718", "in718", "inconel718"},
	},
}

// Catalog returns a copy of all supported MMPDS-15 / CMH-17 material records.
func Catalog() []MaterialRecord {
	out := make([]MaterialRecord, len(catalog))
	copy(out, catalog)
	return out
}

// LookupMaterial resolves a material ID or alias (case-insensitive).
func LookupMaterial(materialID string) (MaterialRecord, bool) {
	norm := normalizeKey(materialID)
	for _, rec := range catalog {
		if normalizeKey(rec.ID) == norm || normalizeKey(rec.Name) == norm || normalizeKey(rec.Spec) == norm {
			return rec, true
		}
		for _, alias := range rec.Aliases {
			if normalizeKey(alias) == norm {
				return rec, true
			}
		}
	}
	return MaterialRecord{}, false
}

// QueryAllowable returns the statistical A-Basis or B-Basis material allowables
// at the specified operating temperature (Kelvin, 218..1000 K) and wet/dry state.
func QueryAllowable(materialID, basis string, tempK float64, wet bool) (AllowableResult, error) {
	rec, ok := LookupMaterial(materialID)
	if !ok {
		return AllowableResult{}, fmt.Errorf("allowables: unknown material %q (available: %s)", materialID, strings.Join(availableIDs(), ", "))
	}
	if math.IsNaN(tempK) || math.IsInf(tempK, 0) || tempK < MinTempK || tempK > MaxTempK {
		return AllowableResult{}, fmt.Errorf("allowables: temperature %.2f K out of valid range [%.0f K, %.0f K]", tempK, MinTempK, MaxTempK)
	}

	normBasis, basisDesc, baseStrengths, err := resolveBasis(basis, rec)
	if err != nil {
		return AllowableResult{}, err
	}

	effTemp := tempK
	wetFiber := 1.0
	wetMatrix := 1.0
	if wet {
		wetFiber = rec.WetFactorFiber
		wetMatrix = rec.WetFactorMatrix
		if rec.WetTempPenaltyK > 0 && tempK > RoomTempK {
			effTemp = math.Min(MaxTempK, tempK+rec.WetTempPenaltyK)
		}
	}

	kStrength := interpCurve(rec.StrengthTempCurve, effTemp)
	kModulus := interpCurve(rec.ModulusTempCurve, effTemp)

	return AllowableResult{
		MaterialID:            rec.ID,
		MaterialName:          rec.Name,
		Spec:                  rec.Spec,
		Standard:              rec.Standard,
		Basis:                 normBasis,
		BasisDesc:             basisDesc,
		TempK:                 tempK,
		Wet:                   wet,
		Ftu:                   round2(baseStrengths.Ftu * kStrength * wetFiber),
		Fty:                   round2(baseStrengths.Fty * kStrength * wetFiber),
		Fcy:                   round2(baseStrengths.Fcy * kStrength * wetMatrix),
		Fsu:                   round2(baseStrengths.Fsu * kStrength * wetMatrix),
		Et:                    round2(rec.EtRTD * kModulus * wetFiber),
		Ec:                    round2(rec.EcRTD * kModulus * wetMatrix),
		DensityKgM3:           rec.DensityKgM3,
		PoissonRatio:          rec.PoissonRatio,
		MaxServiceTempK:       rec.MaxServiceTempK,
		OverServiceTemp:       tempK > rec.MaxServiceTempK,
		TempKnockdownStrength: round4(kStrength),
		TempKnockdownModulus:  round4(kModulus),
		WetKnockdownFiber:     round4(wetFiber),
		WetKnockdownMatrix:    round4(wetMatrix),
		Notes:                 rec.Notes,
	}, nil
}

// ComputeStatisticalMoS computes the aerospace Margin of Safety:
//
//	MoS = allowableMPa / (appliedStressMPa * safetyFactor) - 1.0
//
// Positive MoS (>= 0) indicates structural adequacy. Returns +Inf if applied
// stress is <= 0 with valid positive allowable and safety factor; returns -1.0
// if allowable or safety factor is non-positive.
func ComputeStatisticalMoS(appliedStressMPa, allowableMPa, safetyFactor float64) float64 {
	if allowableMPa <= 0 || safetyFactor <= 0 || math.IsNaN(appliedStressMPa) || math.IsNaN(allowableMPa) || math.IsNaN(safetyFactor) {
		return -1.0
	}
	if appliedStressMPa <= 0 {
		return math.Inf(1)
	}
	return (allowableMPa / (appliedStressMPa * safetyFactor)) - 1.0
}

func resolveBasis(basis string, rec MaterialRecord) (string, string, BasisStrengths, error) {
	b := strings.ToUpper(strings.TrimSpace(basis))
	switch b {
	case "", "A", "A-BASIS", "ABASIS", "T99/95", "T99":
		return BasisA, "T99/95 (99% population, 95% confidence)", rec.ABasisRTD, nil
	case "B", "B-BASIS", "BBASIS", "T90/95", "T90":
		return BasisB, "T90/95 (90% population, 95% confidence)", rec.BBasisRTD, nil
	default:
		return "", "", BasisStrengths{}, fmt.Errorf("allowables: unsupported basis %q (use 'A' or 'B')", basis)
	}
}

func interpCurve(pts []TempPoint, tempK float64) float64 {
	if len(pts) == 0 {
		return 1.0
	}
	if tempK <= pts[0].TempK {
		return pts[0].Factor
	}
	last := pts[len(pts)-1]
	if tempK >= last.TempK {
		return last.Factor
	}
	idx := sort.Search(len(pts), func(i int) bool { return pts[i].TempK >= tempK })
	if idx == 0 {
		return pts[0].Factor
	}
	p0, p1 := pts[idx-1], pts[idx]
	if p1.TempK == p0.TempK {
		return p1.Factor
	}
	t := (tempK - p0.TempK) / (p1.TempK - p0.TempK)
	return p0.Factor + t*(p1.Factor-p0.Factor)
}

func normalizeKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	repl := strings.NewReplacer("_", " ", "-", " ", "/", " ")
	s = repl.Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

func availableIDs() []string {
	ids := make([]string, len(catalog))
	for i, r := range catalog {
		ids[i] = r.ID
	}
	return ids
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
