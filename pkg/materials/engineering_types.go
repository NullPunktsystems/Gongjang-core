// Engineering catalog types: material properties, categories, validation
// and temperature derating. The surface-finish catalog lives in materials.go.

package materials

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// Category classifies aerospace and engineering materials into standard families.
type Category string

const (
	CategoryAluminum         Category = "aluminum"
	CategoryTitanium         Category = "titanium"
	CategorySuperalloy       Category = "superalloy"
	CategorySteel            Category = "steel"
	CategoryComposite        Category = "composite"
	CategoryCore             Category = "core"
	CategoryCeramicTPS       Category = "ceramic_tps"
	CategoryRAMStealth       Category = "ram_stealth"
	CategoryPolymerElastomer Category = "polymer_elastomer"
	CategoryCopperRefractory Category = "copper_refractory"
	CategoryFastenerBearing  Category = "fastener_bearing"
	CategoryCustom           Category = "custom"
)

// AllCategories lists all built-in material categories in deterministic display order.
func AllCategories() []Category {
	cats := []Category{
		CategoryAluminum,
		CategoryTitanium,
		CategorySuperalloy,
		CategorySteel,
		CategoryComposite,
		CategoryCore,
		CategoryCeramicTPS,
	}
	if includeResearchMaterials {
		cats = append(cats, CategoryRAMStealth)
	}
	return append(cats,
		CategoryPolymerElastomer,
		CategoryCopperRefractory,
		CategoryFastenerBearing,
		CategoryCustom,
	)
}

// ParseCategory normalizes a user or file category string into a known Category.
func ParseCategory(raw string) Category {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "-", "_")
	s = strings.ReplaceAll(s, " ", "_")
	switch s {
	case "aluminum", "aluminium", "al", "aluminum_alloy":
		return CategoryAluminum
	case "titanium", "ti", "titanium_alloy":
		return CategoryTitanium
	case "superalloy", "nickel", "nickel_superalloy", "cobalt_superalloy", "inconel":
		return CategorySuperalloy
	case "steel", "stainless", "stainless_steel", "alloy_steel", "maraging":
		return CategorySteel
	case "composite", "cfrp", "gfrp", "aramid", "laminate", "cmh17":
		return CategoryComposite
	case "core", "honeycomb", "foam", "sandwich_core":
		return CategoryCore
	case "ceramic", "ceramic_tps", "cmc", "tps", "ceramics":
		return CategoryCeramicTPS
	case "ram", "stealth", "ram_stealth", "radar_absorber", "coating":
		return CategoryRAMStealth
	case "polymer", "elastomer", "polymer_elastomer", "plastic", "seal":
		return CategoryPolymerElastomer
	case "copper", "refractory", "copper_refractory", "ballast", "thermal_spreader", "beryllium", "tungsten":
		return CategoryCopperRefractory
	case "fastener", "bearing", "fastener_bearing", "hardware_alloy":
		return CategoryFastenerBearing
	default:
		return CategoryCustom
	}
}

// TempDeratingPoint specifies the retained strength/modulus fraction at a given temperature.
type TempDeratingPoint struct {
	TempK           float64 `json:"temp_k"`
	RetentionFactor float64 `json:"retention_factor"`
}

// EngineeringMaterial holds verified aerospace engineering mechanical, thermal, and electromagnetic properties.
type EngineeringMaterial struct {
	ID                     string              `json:"id"`
	Name                   string              `json:"name"`
	Category               Category            `json:"category"`
	Standard               string              `json:"standard"`
	Source                 string              `json:"source"`
	DensityKgM3            float64             `json:"density_kg_m3"`
	YoungsModulusGPa       float64             `json:"youngs_modulus_gpa"`
	ShearModulusGPa        float64             `json:"shear_modulus_gpa,omitempty"`
	PoissonRatio           float64             `json:"poisson_ratio"`
	YieldStrengthMPa       float64             `json:"yield_strength_mpa"`
	UltimateStrengthMPa    float64             `json:"ultimate_strength_mpa"`
	FatigueEnduranceMPa    float64             `json:"fatigue_endurance_mpa"`
	ThermalConductivityWMK float64             `json:"thermal_conductivity_w_mk"`
	CTEMicroPerK           float64             `json:"cte_micro_per_k"`
	MaxServiceTempK        float64             `json:"max_service_temp_k"`
	DielectricEr           float64             `json:"dielectric_er,omitempty"`
	DielectricTanDelta     float64             `json:"dielectric_tan_delta,omitempty"`
	IsComposite            bool                `json:"is_composite,omitempty"`
	E1GPa                  float64             `json:"e1_gpa,omitempty"`
	E2GPa                  float64             `json:"e2_gpa,omitempty"`
	G12GPa                 float64             `json:"g12_gpa,omitempty"`
	Nu12                   float64             `json:"nu12,omitempty"`
	TempDeratingCurve      []TempDeratingPoint `json:"temp_derating_curve,omitempty"`
	Notes                  string              `json:"notes,omitempty"`
}

// Sentinel errors for material lookup, validation, and import.
var (
	ErrNotFound         = errors.New("material not found")
	ErrInvalidMaterial  = errors.New("invalid material properties")
	ErrImportTooLarge   = errors.New("import payload exceeds maximum allowed size")
	ErrUnsupportedInput = errors.New("unsupported import format")
	ErrUnsafeXML        = errors.New("unsafe XML directive rejected")
	ErrUnsafePath       = errors.New("unsafe file path rejected")
)

// ValidationError identifies a specific field failure during material validation.
type ValidationError struct {
	MaterialID string
	Field      string
	Reason     string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("invalid material %q field %s: %s", e.MaterialID, e.Field, e.Reason)
}

func (e *ValidationError) Unwrap() error {
	return ErrInvalidMaterial
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// Validate checks physical realizability and finite numeric bounds on a EngineeringMaterial.
func (m EngineeringMaterial) Validate() error {
	if strings.TrimSpace(m.ID) == "" {
		return &ValidationError{MaterialID: m.ID, Field: "id", Reason: "must not be empty"}
	}
	if strings.TrimSpace(m.Name) == "" {
		return &ValidationError{MaterialID: m.ID, Field: "name", Reason: "must not be empty"}
	}
	if !isFinite(m.DensityKgM3) || m.DensityKgM3 <= 0 || m.DensityKgM3 > 30000 {
		return &ValidationError{MaterialID: m.ID, Field: "density_kg_m3", Reason: "must be finite and in (0, 30000]"}
	}
	if !isFinite(m.YoungsModulusGPa) || m.YoungsModulusGPa <= 0 || m.YoungsModulusGPa > 2500 {
		return &ValidationError{MaterialID: m.ID, Field: "youngs_modulus_gpa", Reason: "must be finite and in (0, 2500]"}
	}
	if !isFinite(m.ShearModulusGPa) || m.ShearModulusGPa < 0 || m.ShearModulusGPa > 1200 {
		return &ValidationError{MaterialID: m.ID, Field: "shear_modulus_gpa", Reason: "must be finite and in [0, 1200]"}
	}
	if !isFinite(m.PoissonRatio) || m.PoissonRatio <= -1.0 || m.PoissonRatio >= 0.5 {
		return &ValidationError{MaterialID: m.ID, Field: "poisson_ratio", Reason: "must be finite and in (-1.0, 0.5)"}
	}
	if !isFinite(m.YieldStrengthMPa) || m.YieldStrengthMPa < 0 {
		return &ValidationError{MaterialID: m.ID, Field: "yield_strength_mpa", Reason: "must be finite and >= 0"}
	}
	if !isFinite(m.UltimateStrengthMPa) || m.UltimateStrengthMPa < 0 {
		return &ValidationError{MaterialID: m.ID, Field: "ultimate_strength_mpa", Reason: "must be finite and >= 0"}
	}
	if !isFinite(m.FatigueEnduranceMPa) || m.FatigueEnduranceMPa < 0 {
		return &ValidationError{MaterialID: m.ID, Field: "fatigue_endurance_mpa", Reason: "must be finite and >= 0"}
	}
	if !isFinite(m.ThermalConductivityWMK) || m.ThermalConductivityWMK < 0 {
		return &ValidationError{MaterialID: m.ID, Field: "thermal_conductivity_w_mk", Reason: "must be finite and >= 0"}
	}
	if !isFinite(m.CTEMicroPerK) || m.CTEMicroPerK < -50 || m.CTEMicroPerK > 500 {
		return &ValidationError{MaterialID: m.ID, Field: "cte_micro_per_k", Reason: "must be finite and in [-50, 500]"}
	}
	if !isFinite(m.MaxServiceTempK) || m.MaxServiceTempK <= 0 || m.MaxServiceTempK > 4500 {
		return &ValidationError{MaterialID: m.ID, Field: "max_service_temp_k", Reason: "must be finite and in (0, 4500]"}
	}
	if !isFinite(m.DielectricEr) || m.DielectricEr < 0 {
		return &ValidationError{MaterialID: m.ID, Field: "dielectric_er", Reason: "must be finite and >= 0"}
	}
	if !isFinite(m.DielectricTanDelta) || m.DielectricTanDelta < 0 {
		return &ValidationError{MaterialID: m.ID, Field: "dielectric_tan_delta", Reason: "must be finite and >= 0"}
	}
	for i, pt := range m.TempDeratingCurve {
		if !isFinite(pt.TempK) || pt.TempK <= 0 {
			return &ValidationError{MaterialID: m.ID, Field: "temp_derating_curve", Reason: fmt.Sprintf("point %d temp_k must be > 0", i)}
		}
		if !isFinite(pt.RetentionFactor) || pt.RetentionFactor < 0 || pt.RetentionFactor > 1.5 {
			return &ValidationError{MaterialID: m.ID, Field: "temp_derating_curve", Reason: fmt.Sprintf("point %d retention_factor must be in [0, 1.5]", i)}
		}
		if i > 0 && pt.TempK <= m.TempDeratingCurve[i-1].TempK {
			return &ValidationError{MaterialID: m.ID, Field: "temp_derating_curve", Reason: "points must be strictly increasing in temp_k"}
		}
	}
	return nil
}

// EffectiveShearModulusGPa returns ShearModulusGPa if explicitly set, or derives
// G = E / (2*(1+nu)) for isotropic materials.
func (m EngineeringMaterial) EffectiveShearModulusGPa() float64 {
	if m.ShearModulusGPa > 0 {
		return m.ShearModulusGPa
	}
	if m.YoungsModulusGPa <= 0 {
		return 0
	}
	return m.YoungsModulusGPa / (2.0 * (1.0 + m.PoissonRatio))
}

// StrengthFactorAtTemp linearly interpolates the material's temperature derating curve.
// If no curve is stored, a conservative default curve based on MaxServiceTempK is used.
func (m EngineeringMaterial) StrengthFactorAtTemp(tempK float64) float64 {
	if !isFinite(tempK) || tempK <= 0 {
		return 1.0
	}
	curve := m.TempDeratingCurve
	if len(curve) == 0 {
		curve = defaultDeratingCurve(m.MaxServiceTempK)
	}
	if tempK <= curve[0].TempK {
		return curve[0].RetentionFactor
	}
	last := curve[len(curve)-1]
	if tempK >= last.TempK {
		return last.RetentionFactor
	}
	for i := 1; i < len(curve); i++ {
		if tempK <= curve[i].TempK {
			p0, p1 := curve[i-1], curve[i]
			t := (tempK - p0.TempK) / (p1.TempK - p0.TempK)
			return p0.RetentionFactor + t*(p1.RetentionFactor-p0.RetentionFactor)
		}
	}
	return last.RetentionFactor
}

// defaultDeratingCurve synthesizes a 4-point room-to-service-limit derating curve
// when a material entry omits an explicit table.
func defaultDeratingCurve(maxTempK float64) []TempDeratingPoint {
	if maxTempK <= 310 {
		return []TempDeratingPoint{
			{TempK: 293, RetentionFactor: 1.00},
			{TempK: math.Max(310, maxTempK), RetentionFactor: 0.70},
		}
	}
	tMid := 293.0 + 0.55*(maxTempK-293.0)
	tHigh := 293.0 + 0.85*(maxTempK-293.0)
	return []TempDeratingPoint{
		{TempK: 293, RetentionFactor: 1.00},
		{TempK: math.Round(tMid), RetentionFactor: 0.88},
		{TempK: math.Round(tHigh), RetentionFactor: 0.72},
		{TempK: math.Round(maxTempK), RetentionFactor: 0.52},
	}
}
