// Package materials provides an industrial and military aerospace surface
// material catalog covering stealth RAM coatings, metallic alloys, autoclave
// composites, dielectric radomes, primers, and civil/test paint finishes.
package materials

import (
	"image/color"
	"strings"
)

// PatternKind selects the procedural micro-surface pattern evaluated on the
// aircraft skin during 3D rendering.
type PatternKind string

const (
	PatternSolid         PatternKind = "solid"
	PatternCarbonWeave   PatternKind = "carbon_weave"
	PatternPanelLines    PatternKind = "panel_lines"
	PatternMetallicSheen PatternKind = "metallic_sheen"
)

// MaterialSpec defines physical, structural, electromagnetic (RAM), and PBR
// visual properties of an aerospace surface material or coating.
type MaterialSpec struct {
	ID              string      `json:"id"`
	Name            string      `json:"name"`
	Category        string      `json:"category"` // "military_lo", "structural_metal", "composite", "dielectric", "civil_finish", "flight_test"
	AMSSpec         string      `json:"ams_spec"`
	AMS595ColorCode string      `json:"ams_595_color_code"`
	DensityKgM3     float64     `json:"density_kg_m3"`
	YoungsModulusGPa float64    `json:"youngs_modulus_gpa"`
	YieldMPa        float64     `json:"yield_mpa"`
	MaxTempK        float64     `json:"max_temp_k"`
	RAMClass        string      `json:"ram_class"` // e.g. "NONE", "BROADBAND_LO", "METALLIC_LO", "TRANSPARENT_ITO", "DIELECTRIC_RADOME"
	Albedo          color.RGBA  `json:"albedo"`
	Metallic        float32     `json:"metallic"`
	Roughness       float32     `json:"roughness"`
	Pattern         PatternKind `json:"pattern"`
}

var catalogList = []MaterialSpec{
	// --- Military LO / Stealth ---
	{
		ID:               "have_glass_v",
		Name:             "Have Glass V Dark Metallic RAM",
		Category:         "military_lo",
		AMSSpec:          "MIL-PRF-85285 / HAVE-GLASS-V",
		AMS595ColorCode:  "FS 36170",
		DensityKgM3:      1850.0,
		YoungsModulusGPa: 6.5,
		YieldMPa:         85.0,
		MaxTempK:         520.0,
		RAMClass:         "BROADBAND_LO",
		Albedo:           color.RGBA{R: 72, G: 77, B: 84, A: 255},
		Metallic:         0.52,
		Roughness:        0.44,
		Pattern:          PatternPanelLines,
	},
	{
		ID:               "raptor_metallic_ram",
		Name:             "Raptor Silver-Gray Anti-Glint Metallic RAM",
		Category:         "military_lo",
		AMSSpec:          "MIL-PRF-85285 / LO-MET-22",
		AMS595ColorCode:  "FS 36251",
		DensityKgM3:      1780.0,
		YoungsModulusGPa: 7.2,
		YieldMPa:         90.0,
		MaxTempK:         540.0,
		RAMClass:         "METALLIC_LO",
		Albedo:           color.RGBA{R: 126, G: 134, B: 144, A: 255},
		Metallic:         0.68,
		Roughness:        0.34,
		Pattern:          PatternMetallicSheen,
	},
	{
		ID:               "b21_pale_stealth",
		Name:             "B-21 Pale-Gray Low-Observable RAM",
		Category:         "military_lo",
		AMSSpec:          "MIL-PRF-85285 / LO-PALE-21",
		AMS595ColorCode:  "FS 36495",
		DensityKgM3:      1720.0,
		YoungsModulusGPa: 6.0,
		YieldMPa:         80.0,
		MaxTempK:         510.0,
		RAMClass:         "BROADBAND_LO",
		Albedo:           color.RGBA{R: 184, G: 190, B: 196, A: 255},
		Metallic:         0.24,
		Roughness:        0.58,
		Pattern:          PatternPanelLines,
	},
	{
		ID:               "ti_6al_4v_raw",
		Name:             "Heat-Tinted Ti-6Al-4V Aft Deck",
		Category:         "military_lo",
		AMSSpec:          "AMS 4911",
		AMS595ColorCode:  "RAW-TI-HT",
		DensityKgM3:      4430.0,
		YoungsModulusGPa: 113.8,
		YieldMPa:         880.0,
		MaxTempK:         870.0,
		RAMClass:         "THERMAL_EXHAUST",
		Albedo:           color.RGBA{R: 138, G: 130, B: 124, A: 255},
		Metallic:         0.86,
		Roughness:        0.28,
		Pattern:          PatternMetallicSheen,
	},
	{
		ID:               "ito_gold_canopy",
		Name:             "Radar-Reflective Gold / ITO Canopy Tint",
		Category:         "military_lo",
		AMSSpec:          "MIL-PRF-25690 / ITO-AU",
		AMS595ColorCode:  "ITO-GOLD",
		DensityKgM3:      1200.0,
		YoungsModulusGPa: 2.4,
		YieldMPa:         62.0,
		MaxTempK:         420.0,
		RAMClass:         "TRANSPARENT_ITO",
		Albedo:           color.RGBA{R: 196, G: 156, B: 68, A: 255},
		Metallic:         0.82,
		Roughness:        0.12,
		Pattern:          PatternSolid,
	},
	{
		ID:               "quartz_radome",
		Name:             "Matte Dielectric Quartz Nose Radome",
		Category:         "military_lo",
		AMSSpec:          "AMS-C-9084 / QUARTZ-CE",
		AMS595ColorCode:  "FS 36118",
		DensityKgM3:      1680.0,
		YoungsModulusGPa: 22.0,
		YieldMPa:         310.0,
		MaxTempK:         480.0,
		RAMClass:         "DIELECTRIC_RADOME",
		Albedo:           color.RGBA{R: 62, G: 66, B: 72, A: 255},
		Metallic:         0.08,
		Roughness:        0.74,
		Pattern:          PatternSolid,
	},

	// --- Civil / Industrial / Test ---
	{
		ID:               "al_2024_polished",
		Name:             "Bare Polished Alclad 2024-T3",
		Category:         "structural_metal",
		AMSSpec:          "AMS-QQ-A-250/5",
		AMS595ColorCode:  "FS 17178",
		DensityKgM3:      2780.0,
		YoungsModulusGPa: 73.1,
		YieldMPa:         345.0,
		MaxTempK:         450.0,
		RAMClass:         "NONE",
		Albedo:           color.RGBA{R: 206, G: 214, B: 224, A: 255},
		Metallic:         0.92,
		Roughness:        0.18,
		Pattern:          PatternMetallicSheen,
	},
	{
		ID:               "cfrp_im7_8552",
		Name:             "Woven Autoclave IM7/8552 Carbon Fiber",
		Category:         "composite",
		AMSSpec:          "BMS 8-276 / AMS 3892",
		AMS595ColorCode:  "CARBON-TWILL",
		DensityKgM3:      1570.0,
		YoungsModulusGPa: 164.0,
		YieldMPa:         1450.0,
		MaxTempK:         450.0,
		RAMClass:         "NONE",
		Albedo:           color.RGBA{R: 46, G: 50, B: 56, A: 255},
		Metallic:         0.18,
		Roughness:        0.38,
		Pattern:          PatternCarbonWeave,
	},
	{
		ID:               "zinc_chromate_primer",
		Name:             "Factory Zinc Chromate Green Primer",
		Category:         "civil_finish",
		AMSSpec:          "MIL-PRF-23377 TYPE I",
		AMS595ColorCode:  "FS 34151",
		DensityKgM3:      1450.0,
		YoungsModulusGPa: 4.0,
		YieldMPa:         55.0,
		MaxTempK:         420.0,
		RAMClass:         "NONE",
		Albedo:           color.RGBA{R: 134, G: 164, B: 112, A: 255},
		Metallic:         0.06,
		Roughness:        0.68,
		Pattern:          PatternPanelLines,
	},
	{
		ID:               "airline_gloss_white",
		Name:             "Commercial Airline Gloss White",
		Category:         "civil_finish",
		AMSSpec:          "AMS 3095 / BMS 10-60",
		AMS595ColorCode:  "FS 17925",
		DensityKgM3:      1380.0,
		YoungsModulusGPa: 3.5,
		YieldMPa:         50.0,
		MaxTempK:         395.0,
		RAMClass:         "NONE",
		Albedo:           color.RGBA{R: 238, G: 242, B: 246, A: 255},
		Metallic:         0.08,
		Roughness:        0.16,
		Pattern:          PatternPanelLines,
	},
	{
		ID:               "flight_test_orange",
		Name:             "NASA / Flight-Test High-Visibility Orange",
		Category:         "flight_test",
		AMSSpec:          "MIL-PRF-85285 / FED-STD-595",
		AMS595ColorCode:  "FS 12197",
		DensityKgM3:      1400.0,
		YoungsModulusGPa: 3.6,
		YieldMPa:         52.0,
		MaxTempK:         400.0,
		RAMClass:         "NONE",
		Albedo:           color.RGBA{R: 236, G: 92, B: 28, A: 255},
		Metallic:         0.10,
		Roughness:        0.24,
		Pattern:          PatternPanelLines,
	},
	{
		ID:               "tactical_ghost_gray",
		Name:             "Air-Superiority Compass Ghost Gray",
		Category:         "civil_finish",
		AMSSpec:          "MIL-PRF-85285 TYPE IV",
		AMS595ColorCode:  "FS 36375",
		DensityKgM3:      1420.0,
		YoungsModulusGPa: 4.2,
		YieldMPa:         60.0,
		MaxTempK:         440.0,
		RAMClass:         "NONE",
		Albedo:           color.RGBA{R: 154, G: 164, B: 176, A: 255},
		Metallic:         0.20,
		Roughness:        0.52,
		Pattern:          PatternPanelLines,
	},
	{
		ID:               "cad_primer_gray",
		Name:             "CAD Studio Primer Gray",
		Category:         "civil_finish",
		AMSSpec:          "MIL-PRF-23377 / CAD-PRIMER",
		AMS595ColorCode:  "FS 36440",
		DensityKgM3:      1450.0,
		YoungsModulusGPa: 4.0,
		YieldMPa:         55.0,
		MaxTempK:         420.0,
		RAMClass:         "NONE",
		Albedo:           color.RGBA{R: 184, G: 192, B: 202, A: 255},
		Metallic:         0.05,
		Roughness:        0.62,
		Pattern:          PatternSolid,
	},
}

var catalogByID map[string]MaterialSpec

func init() {
	catalogByID = make(map[string]MaterialSpec, len(catalogList))
	for _, m := range catalogList {
		catalogByID[m.ID] = m
	}
}

// Catalog returns a copy of the complete aerospace material catalog in
// deterministic order.
func Catalog() []MaterialSpec {
	out := make([]MaterialSpec, len(catalogList))
	copy(out, catalogList)
	return out
}

// Lookup retrieves a MaterialSpec by its canonical ID.
func Lookup(id string) (MaterialSpec, bool) {
	m, ok := catalogByID[strings.ToLower(strings.TrimSpace(id))]
	return m, ok
}

// DefaultForComponent returns the recommended MaterialSpec for an aircraft
// component role (e.g., "fuselage", "main_wing", "vstab", "hstab", "canopy",
// "radome", "aft_deck") and aircraft classification (e.g., "fighter",
// "stealth", "airliner", "transport", "uav", "ga").
func DefaultForComponent(role, classification string) MaterialSpec {
	r := strings.ToLower(strings.TrimSpace(role))
	c := strings.ToLower(strings.TrimSpace(classification))

	isStealth := strings.Contains(c, "stealth") || strings.Contains(c, "5th") || strings.Contains(c, "lo")
	isFighter := isStealth || strings.Contains(c, "fighter") || strings.Contains(c, "military") || strings.Contains(c, "bomber")
	isCivil := strings.Contains(c, "airliner") || strings.Contains(c, "transport") || strings.Contains(c, "commercial") || strings.Contains(c, "ga") || strings.Contains(c, "civil")
	isTest := strings.Contains(c, "test") || strings.Contains(c, "experimental") || strings.Contains(c, "nasa")

	switch {
	case strings.Contains(r, "canopy") || strings.Contains(r, "cockpit"):
		return catalogByID["ito_gold_canopy"]
	case strings.Contains(r, "radome") || strings.Contains(r, "nose"):
		return catalogByID["quartz_radome"]
	case strings.Contains(r, "aft") || strings.Contains(r, "nozzle") || strings.Contains(r, "exhaust"):
		return catalogByID["ti_6al_4v_raw"]
	}

	if isStealth {
		return catalogByID["have_glass_v"]
	}
	if isTest {
		if strings.Contains(r, "wing") || strings.Contains(r, "vstab") || strings.Contains(r, "vtail") || strings.Contains(r, "tail") {
			return catalogByID["flight_test_orange"]
		}
		return catalogByID["airline_gloss_white"]
	}
	if isFighter {
		return catalogByID["tactical_ghost_gray"]
	}
	if isCivil {
		if strings.Contains(r, "wing") || strings.Contains(r, "hstab") {
			return catalogByID["al_2024_polished"]
		}
		return catalogByID["airline_gloss_white"]
	}
	if strings.Contains(c, "uav") || strings.Contains(c, "drone") {
		return catalogByID["cfrp_im7_8552"]
	}
	return catalogByID["al_2024_polished"]
}
