// Package studio provides generic PBR/Cycles studio material translation,
// camera & lighting rigs, cutaway/decal/gizmo scene composition, multi-material
// OBJ export, and headless Blender Cycles script generation for 3D CAD scenes.
package studio

import (
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/materials"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// Canonical PBR material group identifiers emitted in studio exports and shader rigs.
const (
	MatBrushedAl       = "mat_brushed_al"
	MatStealthRAM      = "mat_stealth_ram"
	MatTitaniumDark    = "mat_titanium_dark"
	MatInconelHot      = "mat_inconel_hot"
	MatGoldITOGlass    = "mat_gold_ito_glass"
	MatFuelAmber       = "mat_fuel_amber"
	MatEngineFan       = "mat_engine_fan"
	MatGearboxCast     = "mat_gearbox_cast"
	MatCockpitInterior = "mat_cockpit_interior"
	MatAvionicAnodized = "mat_avionic_anodized"
	MatGlassXRay       = "mat_glass_xray"
	MatNoseRadome      = "mat_nose_radome"
	MatClashCrimson    = "mat_clash_crimson"
)

// PBRMaterial describes Principled BSDF physical shading parameters for one studio material.
type PBRMaterial struct {
	ID               string     `json:"id"`
	Name             string     `json:"name"`
	BaseColor        [4]float64 `json:"base_color"`
	Metallic         float64    `json:"metallic"`
	Roughness        float64    `json:"roughness"`
	Anisotropic      float64    `json:"anisotropic"`
	IOR              float64    `json:"ior"`
	Transmission     float64    `json:"transmission"`
	CoatWeight       float64    `json:"coat_weight"`
	CoatRoughness    float64    `json:"coat_roughness"`
	EmissionStrength float64    `json:"emission_strength"`
	EmissionColor    [4]float64 `json:"emission_color"`
	MicroGrainScale  float64    `json:"micro_grain_scale"`
	BumpStrength     float64    `json:"bump_strength"`
}

// DefaultMaterialCatalog returns the 13 canonical studio PBR materials.
func DefaultMaterialCatalog() map[string]PBRMaterial {
	return map[string]PBRMaterial{
		MatBrushedAl: {
			ID: MatBrushedAl, Name: "Brushed Aluminum",
			BaseColor: [4]float64{0.76, 0.79, 0.83, 1.0}, Metallic: 0.92, Roughness: 0.27,
			Anisotropic: 0.65, IOR: 1.45, CoatWeight: 0.15, CoatRoughness: 0.12,
			MicroGrainScale: 18.0, BumpStrength: 0.025,
		},
		MatStealthRAM: {
			ID: MatStealthRAM, Name: "Low-Observable Metallic RAM",
			BaseColor: [4]float64{0.16, 0.18, 0.21, 1.0}, Metallic: 0.58, Roughness: 0.38,
			IOR: 1.45, CoatWeight: 0.22, CoatRoughness: 0.28,
			MicroGrainScale: 28.0, BumpStrength: 0.02,
		},
		MatTitaniumDark: {
			ID: MatTitaniumDark, Name: "Machined Ti-6Al-4V",
			BaseColor: [4]float64{0.28, 0.27, 0.26, 1.0}, Metallic: 0.90, Roughness: 0.31,
			Anisotropic: 0.50, IOR: 1.45, MicroGrainScale: 24.0, BumpStrength: 0.03,
		},
		MatInconelHot: {
			ID: MatInconelHot, Name: "Heat-Tinted Inconel 718",
			BaseColor: [4]float64{0.34, 0.24, 0.18, 1.0}, Metallic: 0.94, Roughness: 0.29,
			IOR: 1.45, MicroGrainScale: 22.0, BumpStrength: 0.03,
		},
		MatGoldITOGlass: {
			ID: MatGoldITOGlass, Name: "Gold-ITO Refractive Canopy",
			BaseColor: [4]float64{0.94, 0.78, 0.38, 1.0}, Metallic: 0.04, Roughness: 0.03,
			IOR: 1.52, Transmission: 0.92, CoatWeight: 0.50, CoatRoughness: 0.02,
		},
		MatFuelAmber: {
			ID: MatFuelAmber, Name: "Amber Fuel Cell",
			BaseColor: [4]float64{0.88, 0.50, 0.08, 1.0}, Metallic: 0.02, Roughness: 0.20,
			IOR: 1.44, Transmission: 0.25, CoatWeight: 0.35, CoatRoughness: 0.10,
		},
		MatEngineFan: {
			ID: MatEngineFan, Name: "Machined Rotor Blades",
			BaseColor: [4]float64{0.64, 0.68, 0.73, 1.0}, Metallic: 0.95, Roughness: 0.20,
			Anisotropic: 0.75, IOR: 1.45, MicroGrainScale: 30.0, BumpStrength: 0.02,
		},
		MatGearboxCast: {
			ID: MatGearboxCast, Name: "Sand-Cast Housing",
			BaseColor: [4]float64{0.20, 0.22, 0.25, 1.0}, Metallic: 0.72, Roughness: 0.50,
			IOR: 1.45, MicroGrainScale: 65.0, BumpStrength: 0.06,
		},
		MatCockpitInterior: {
			ID: MatCockpitInterior, Name: "Matte Interior",
			BaseColor: [4]float64{0.07, 0.08, 0.09, 1.0}, Metallic: 0.12, Roughness: 0.68, IOR: 1.45,
		},
		MatAvionicAnodized: {
			ID: MatAvionicAnodized, Name: "Hard-Anodized Electronics",
			BaseColor: [4]float64{0.14, 0.30, 0.52, 1.0}, Metallic: 0.82, Roughness: 0.26,
			IOR: 1.45, CoatWeight: 0.20, CoatRoughness: 0.12,
		},
		MatGlassXRay: {
			ID: MatGlassXRay, Name: "X-Ray Cutaway Fresnel Shell",
			BaseColor: [4]float64{0.66, 0.86, 0.98, 1.0}, Metallic: 0.0, Roughness: 0.06,
			IOR: 1.12, Transmission: 0.86, CoatWeight: 0.40, CoatRoughness: 0.05,
		},
		MatNoseRadome: {
			ID: MatNoseRadome, Name: "Dielectric Quartz Radome",
			BaseColor: [4]float64{0.24, 0.26, 0.29, 1.0}, Metallic: 0.05, Roughness: 0.36,
			IOR: 1.45, CoatWeight: 0.15, CoatRoughness: 0.15,
		},
		MatClashCrimson: {
			ID: MatClashCrimson, Name: "Clash / DFM Crimson Highlight",
			BaseColor: [4]float64{0.86, 0.12, 0.12, 1.0}, Metallic: 0.15, Roughness: 0.30,
			IOR: 1.45, EmissionStrength: 0.55, EmissionColor: [4]float64{0.86, 0.12, 0.12, 1.0},
		},
	}
}

// MaterialFromSpec translates a Gongjang-core materials.MaterialSpec into a PBRMaterial.
func MaterialFromSpec(spec materials.MaterialSpec) PBRMaterial {
	return PBRMaterial{
		ID:   spec.ID,
		Name: spec.Name,
		BaseColor: [4]float64{
			float64(spec.Albedo.R) / 255.0,
			float64(spec.Albedo.G) / 255.0,
			float64(spec.Albedo.B) / 255.0,
			float64(spec.Albedo.A) / 255.0,
		},
		Metallic:  float64(spec.Metallic),
		Roughness: float64(spec.Roughness),
		IOR:       1.45,
	}
}

// HasCanopyComponent reports whether compNames contains an explicit canopy/cockpit component.
func HasCanopyComponent(compNames map[uint32]string) bool {
	for _, name := range compNames {
		if livery.NormalizeComponentRole(name) == "canopy" {
			return true
		}
		low := strings.ToLower(name)
		if strings.Contains(low, "canopy") || strings.Contains(low, "cockpit") {
			return true
		}
	}
	return false
}

// ResolvePrimaryMaterial maps a primary mesh triangle's role, livery, and position
// to a canonical studio PBR material identifier.
func ResolvePrimaryMaterial(
	liv *livery.LiverySpec,
	compName string,
	posCAD, normalCAD math3d.Vec3,
	bbox math3d.BBox3,
	xray bool,
	hasDedicatedCanopy bool,
) string {
	role := livery.NormalizeComponentRole(compName)
	if role == "fuselage" && !bbox.IsEmpty() {
		acLen := bbox.Max.X - bbox.Min.X
		acH := bbox.Max.Z - bbox.Min.Z
		if acLen > 1e-3 {
			xFrac := (posCAD.X - bbox.Min.X) / acLen
			zFrac := 0.5
			if acH > 1e-3 {
				zFrac = (posCAD.Z - bbox.Min.Z) / acH
			}
			isDorsalCanopy := !hasDedicatedCanopy && xFrac >= 0.18 && xFrac <= 0.36 &&
				normalCAD.Z > 0.35 && zFrac > 0.52 && math.Abs(posCAD.Y) < 0.75
			switch {
			case xFrac < 0.13:
				role = "radome"
			case isDorsalCanopy:
				role = "canopy"
			case xFrac > 0.88:
				role = "aft_deck"
			}
		}
	}

	if role == "canopy" {
		return MatGoldITOGlass
	}
	if xray {
		return MatGlassXRay
	}

	switch role {
	case "radome":
		return MatNoseRadome
	case "aft_deck":
		return MatTitaniumDark
	}

	if liv != nil {
		matSpec := livery.ResolveMaterial(liv, compName, posCAD, normalCAD, bbox)
		id := strings.ToLower(matSpec.ID)
		switch {
		case strings.Contains(id, "ito") || strings.Contains(id, "canopy"):
			return MatGoldITOGlass
		case strings.Contains(id, "radome") || strings.Contains(id, "quartz"):
			return MatNoseRadome
		case strings.Contains(id, "inconel"):
			return MatInconelHot
		case strings.Contains(id, "ti_") || strings.Contains(id, "titanium"):
			return MatTitaniumDark
		case strings.Contains(id, "ram") || strings.Contains(id, "have_glass") ||
			strings.Contains(id, "stealth") || strings.Contains(id, "ghost") ||
			strings.Contains(id, "cfrp"):
			return MatStealthRAM
		}
	}
	return MatBrushedAl
}

// ResolveMovingPartMaterial maps an articulated moving part role to a studio PBR material ID.
func ResolveMovingPartMaterial(role string, liv *livery.LiverySpec, xray bool) string {
	r := strings.ToLower(strings.TrimSpace(role))
	switch {
	case strings.Contains(r, "clash"):
		return MatClashCrimson
	case strings.Contains(r, "canopy"):
		return MatGoldITOGlass
	case strings.Contains(r, "cockpit") || strings.Contains(r, "seat") || strings.Contains(r, "interior"):
		return MatCockpitInterior
	case strings.Contains(r, "nozzle") || strings.Contains(r, "tvc") || strings.Contains(r, "exhaust"):
		return MatInconelHot
	case strings.Contains(r, "gear") || strings.Contains(r, "strut") || strings.Contains(r, "wheel"):
		return MatTitaniumDark
	case xray:
		return MatGlassXRay
	case liv != nil && (strings.Contains(strings.ToLower(liv.ID), "have_glass") ||
		strings.Contains(strings.ToLower(liv.ID), "raptor") ||
		strings.Contains(strings.ToLower(liv.ID), "ghost")):
		return MatStealthRAM
	default:
		return MatBrushedAl
	}
}

// ResolveHardwareMaterial maps an internal/external hardware role to a studio PBR material ID.
func ResolveHardwareMaterial(role string) string {
	r := strings.ToLower(strings.TrimSpace(role))
	switch {
	case strings.Contains(r, "clash"):
		return MatClashCrimson
	case strings.Contains(r, "fan") || strings.Contains(r, "spinner"):
		return MatEngineFan
	case strings.Contains(r, "gearbox"):
		return MatGearboxCast
	case strings.Contains(r, "hot") || strings.Contains(r, "nozzle") || strings.Contains(r, "open_valve"):
		return MatInconelHot
	case strings.Contains(r, "fuel") || strings.Contains(r, "fastener"):
		return MatFuelAmber
	case strings.Contains(r, "cockpit") || strings.Contains(r, "seat"):
		return MatCockpitInterior
	case strings.Contains(r, "avionic") || strings.Contains(r, "radar") ||
		strings.Contains(r, "open_pump") || strings.Contains(r, "open_connector") || strings.Contains(r, "actuator_eha"):
		return MatAvionicAnodized
	case strings.Contains(r, "engine") || strings.Contains(r, "duct") || strings.Contains(r, "gear") ||
		strings.Contains(r, "open_sensor") || strings.Contains(r, "np_board"):
		return MatTitaniumDark
	case strings.Contains(r, "open_pipe") || strings.Contains(r, "open_bearing") ||
		strings.Contains(r, "open_thermal") || strings.Contains(r, "structural_frame") ||
		strings.Contains(r, "weapon") || strings.Contains(r, "pylon"):
		return MatBrushedAl
	default:
		return MatAvionicAnodized
	}
}
