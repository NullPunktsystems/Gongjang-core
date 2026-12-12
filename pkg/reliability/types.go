// Package reliability provides MIL-HDBK-217F / Telcordia SR-332 MTBF,
// Weibull reliability curves, Arrhenius capacitor lifetime analysis,
// interactive FMEA fault injection with thermal propagation, and offline
// fabrication/assembly/BOM manufacturing cost & supply-chain risk estimation.
package reliability

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/thermal"
)

// OperatingEnv represents a MIL-HDBK-217F / Telcordia SR-332 operating environment.
type OperatingEnv string

const (
	EnvGroundBenign        OperatingEnv = "GB"  // Ground, Benign (lab / climate-controlled)
	EnvGroundMobile        OperatingEnv = "GM"  // Ground, Mobile (vehicle / rugged field)
	EnvNavalSheltered      OperatingEnv = "NS"  // Naval, Sheltered (marine hull / engine room)
	EnvAirborneInhabited   OperatingEnv = "AIC" // Airborne, Inhabited, Cargo/Cockpit
	EnvAirborneUninhabited OperatingEnv = "AIF" // Airborne, Uninhabited, Fighter/UAV
	EnvSpaceFlight         OperatingEnv = "SF"  // Space, Flight (orbital / launch)
)

// PartRecord is a domain-agnostic component/part descriptor usable across
// electronics, avionics, automotive, and marine assemblies.
type PartRecord struct {
	ID              string   `json:"id"`
	PartNumber      string   `json:"part_number,omitempty"`
	Value           string   `json:"value,omitempty"`
	Footprint       string   `json:"footprint,omitempty"`
	Category        string   `json:"category,omitempty"` // optional explicit override
	Side            string   `json:"side,omitempty"`     // e.g. "F.Cu", "B.Cu", "TOP", "BOTTOM"
	RailName        string   `json:"rail_name,omitempty"`
	XMM             float64  `json:"x_mm,omitempty"`
	YMM             float64  `json:"y_mm,omitempty"`
	WidthMM         float64  `json:"width_mm,omitempty"`
	HeightMM        float64  `json:"height_mm,omitempty"`
	HeightZMM       float64  `json:"height_z_mm,omitempty"`
	PowerW          float64  `json:"power_w,omitempty"`
	ThermalRjbCW    float64  `json:"thermal_rjb_cw,omitempty"`
	MaxJunctionC    float64  `json:"max_junction_c,omitempty"`
	IsThroughHole   bool     `json:"is_through_hole,omitempty"`
	PinCount        int      `json:"pin_count,omitempty"`
	NetNames        []string `json:"net_names,omitempty"`
	WeibullBeta     float64  `json:"weibull_beta,omitempty"`
	WeibullEtaHours float64  `json:"weibull_eta_hours,omitempty"`
}

// PowerRailSpec describes a power bus or supply rail for fault-injection FMEA.
type PowerRailSpec struct {
	Name          string  `json:"name"`
	NominalVoltV  float64 `json:"nominal_volt_v"`
	BrownoutVoltV float64 `json:"brownout_volt_v,omitempty"`
	MaxCurrentA   float64 `json:"max_current_a"`
	SeriesOhm     float64 `json:"series_ohm,omitempty"`
	NominalLoadA  float64 `json:"nominal_load_a,omitempty"`
}

// SystemSpec is the domain-agnostic assembly descriptor for MTBF and FMEA.
type SystemSpec struct {
	ID          string            `json:"id"`
	Name        string            `json:"name,omitempty"`
	AmbientC    float64           `json:"ambient_c,omitempty"`
	LayerCount  int               `json:"layer_count,omitempty"`
	Parts       []PartRecord      `json:"parts"`
	PowerRails  []PowerRailSpec   `json:"power_rails,omitempty"`
	ThermalGrid *thermal.GridSpec `json:"thermal_grid,omitempty"`
}

// CostSpec is the domain-agnostic manufacturing & BOM costing input.
type CostSpec struct {
	ID                string       `json:"id"`
	AreaCM2           float64      `json:"area_cm2,omitempty"` // optional; computed from LengthMM*WidthMM if <= 0
	LengthMM          float64      `json:"length_mm,omitempty"`
	WidthMM           float64      `json:"width_mm,omitempty"`
	Layers            int          `json:"layers,omitempty"`
	OuterCopperOz     float64      `json:"outer_copper_oz,omitempty"`
	InnerCopperOz     float64      `json:"inner_copper_oz,omitempty"`
	SubstrateMaterial string       `json:"substrate_material,omitempty"`
	HasMicrovias      bool         `json:"has_microvias,omitempty"`
	Parts             []PartRecord `json:"parts"`
}

// WeibullSurvival returns the 2-parameter Weibull survival probability R(t) = exp(-(t/eta)^beta).
func WeibullSurvival(hours, beta, eta float64) float64 {
	if hours <= 0 {
		return 1.0
	}
	if !isFinite(hours) || !isFinite(beta) || !isFinite(eta) || beta <= 0 || eta <= 0 {
		return 0.0
	}
	ratio := hours / eta
	return math.Exp(-math.Pow(ratio, beta))
}

// WeibullMeanLife returns the expected mean time to failure eta * Gamma(1 + 1/beta).
func WeibullMeanLife(beta, eta float64) float64 {
	if !isFinite(beta) || !isFinite(eta) || beta <= 0 || eta <= 0 {
		return 0.0
	}
	return eta * math.Gamma(1.0+1.0/beta)
}

func synthesizeThermalGrid(sys *SystemSpec, ambientC float64) *thermal.GridSpec {
	if sys.ThermalGrid != nil {
		return sys.ThermalGrid.Clone()
	}
	lengthMM := 100.0
	widthMM := 80.0
	sources := make([]thermal.HeatSource, 0, len(sys.Parts))
	for _, p := range sys.Parts {
		w := p.WidthMM
		if w <= 0 {
			w = 6.0
		}
		h := p.HeightMM
		if h <= 0 {
			h = 6.0
		}
		if math.Abs(p.XMM)+w > lengthMM*0.45 {
			lengthMM = (math.Abs(p.XMM) + w) * 2.2
		}
		if math.Abs(p.YMM)+h > widthMM*0.45 {
			widthMM = (math.Abs(p.YMM) + h) * 2.2
		}
		sources = append(sources, thermal.HeatSource{
			ID:           p.ID,
			PartNumber:   p.PartNumber,
			Footprint:    p.Footprint,
			RailName:     p.RailName,
			XMM:          p.XMM,
			YMM:          p.YMM,
			WidthMM:      w,
			HeightMM:     h,
			PowerW:       p.PowerW,
			ThermalRjbCW: p.ThermalRjbCW,
			MaxJunctionC: p.MaxJunctionC,
		})
	}
	layers := sys.LayerCount
	if layers < 1 {
		layers = 4
	}
	return &thermal.GridSpec{
		ID:            sys.ID,
		Name:          sys.Name,
		LengthMM:      lengthMM,
		WidthMM:       widthMM,
		ThicknessMM:   1.6,
		AmbientC:      ambientC,
		Layers:        layers,
		OuterCopperOz: 1.0,
		InnerCopperOz: 0.5,
		HeatSources:   sources,
		RailLoadsA:    map[string]float64{},
	}
}
