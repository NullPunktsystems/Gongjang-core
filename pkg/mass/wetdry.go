package mass

import (
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// WetDryItem represents one lumped mass component with optional consumable
// fuel/propellant mass located at CGCAD (in meters).
type WetDryItem struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Category   string      `json:"category,omitempty"`
	DryMassKg  float64     `json:"dry_mass_kg"`
	FuelMassKg float64     `json:"fuel_mass_kg,omitempty"`
	CGCAD      math3d.Vec3 `json:"cg_cad"`
}

// WetDrySummary holds aggregate dry, fuel, and wet masses alongside dry and wet
// 3D centers of gravity in the CAD frame.
type WetDrySummary struct {
	DryMassKg  float64     `json:"dry_mass_kg"`
	FuelMassKg float64     `json:"fuel_mass_kg"`
	WetMassKg  float64     `json:"wet_mass_kg"`
	DryCG      math3d.Vec3 `json:"dry_cg"`
	WetCG      math3d.Vec3 `json:"wet_cg"`
}

// ComputeWetDryBalance computes total dry, fuel, and wet mass and 3D CG shifts
// across items. Non-finite or negative masses and non-finite CG coordinates are
// safely ignored/clamped so the returned summary is always finite.
func ComputeWetDryBalance(items []WetDryItem) WetDrySummary {
	var out WetDrySummary
	var dryMom, wetMom math3d.Vec3

	for _, it := range items {
		if !it.CGCAD.IsFinite() {
			continue
		}
		dry := finitePositive(it.DryMassKg)
		fuel := finitePositive(it.FuelMassKg)
		if strings.EqualFold(strings.TrimSpace(it.Category), "fuel") {
			fuel += dry
			dry = 0
		}
		wet := dry + fuel
		if dry > 0 {
			out.DryMassKg += dry
			dryMom = dryMom.Add(it.CGCAD.Scale(dry))
		}
		if fuel > 0 {
			out.FuelMassKg += fuel
		}
		if wet > 0 {
			out.WetMassKg += wet
			wetMom = wetMom.Add(it.CGCAD.Scale(wet))
		}
	}

	if out.WetMassKg > 0 {
		out.WetCG = wetMom.Scale(1.0 / out.WetMassKg)
	}
	if out.DryMassKg > 0 {
		out.DryCG = dryMom.Scale(1.0 / out.DryMassKg)
	} else {
		out.DryCG = out.WetCG
	}
	return out
}

func finitePositive(v float64) float64 {
	if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}
