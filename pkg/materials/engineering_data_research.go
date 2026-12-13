//go:build internal_research

package materials

import (
	"embed"
	"image/color"
)

//go:embed data/aluminum.json data/composites.json data/cores_ceramics_ram.json data/polymers_specialty.json data/ti_super_steel.json
var engineeringDataFS embed.FS

const includeResearchMaterials = true

var researchSurfaceMaterials = []MaterialSpec{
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
}
