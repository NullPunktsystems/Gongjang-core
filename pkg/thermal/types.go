// Package thermal provides a domain-agnostic 2D finite-volume heat-transfer PDE
// solver for multi-layer plates, electronics boards, battery packs, and
// enclosures. It models spatially varying thermal conductivity, localized heat
// spreaders and thermal vias, component dissipation, temperature-dependent
// Joule heating, natural/forced/high-altitude convection, surface radiation,
// coldplate conduction clamping, and implicit backward-Euler transient heating.
package thermal

import (
	"errors"
	"fmt"
	"math"
)

// CoolingMode selects the thermal boundary environment applied to the domain.
type CoolingMode string

const (
	// CoolingStillAir models natural convection in sea-level still air (~10 W/m^2K).
	CoolingStillAir CoolingMode = "still_air"
	// CoolingForcedAir models forced convection driven by AirflowMPS.
	CoolingForcedAir CoolingMode = "forced_air"
	// CoolingColdplate models conduction-cooled clamping rails and mounting bosses
	// tied to ChassisTempC.
	CoolingColdplate CoolingMode = "coldplate"
	// CoolingHighAltitude models ISA air-density-derated convection at AltitudeKM
	// with surface radiation.
	CoolingHighAltitude CoolingMode = "high_altitude"
)

// String returns the canonical string identifier of the cooling mode.
func (m CoolingMode) String() string {
	if m == "" {
		return string(CoolingStillAir)
	}
	return string(m)
}

const (
	// Physical constants.
	kFR4WMK          = 0.30           // Default dielectric/substrate conductivity [W/(m*K)]
	kCopperWMK       = 385.0          // Electrolytic copper thermal conductivity [W/(m*K)]
	copperMMPerOz    = 0.034798       // 1 oz/ft^2 copper foil thickness [mm]
	copperRho20OhmM  = 1.68e-8        // Copper electrical resistivity at 20 C [Ohm*m]
	copperAlphaC     = 0.00393        // Copper resistivity temperature coefficient [1/C]
	stefanBoltzmann  = 5.670374419e-8 // Stefan-Boltzmann constant [W/(m^2*K^4)]
	kelvinOffset     = 273.15
	stillAirHWM2K    = 10.0 // Natural convection coefficient [W/(m^2*K)]
	coldplateTopH    = 10.0 // Top surface convection inside chassis [W/(m^2*K)]
	coldplateGapH    = 28.0 // Bottom chassis thermal gap-pad coupling [W/(m^2*K)]
	wedgeLockWidthMM = 5.0  // Conduction rail contact strip width [mm]

	// Default volumetric heat capacities [J/(m^3*K)].
	rhoCpFR4    = 1850.0 * 1100.0
	rhoCpCopper = 8960.0 * 385.0

	// Solver limits and defaults.
	defaultAmbientC     = 25.0
	defaultEmissivity   = 0.85
	defaultGridStepMM   = 2.0
	defaultMaxIter      = 600
	defaultTolC         = 1e-3
	defaultAirflowMPS   = 2.0
	defaultMaxJunctionC = 125.0
	cautionMarginC      = 15.0
	minGridDim          = 4
	maxGridDim          = 200
	maxIterCap          = 10000
	maxTransientSec     = 86400.0
	transientSteps      = 24
	maxTempBoundC       = 1500.0
	minTempBoundC       = -200.0
)

// Sentinel errors returned by Solve when inputs fail validation.
var (
	ErrNilSpec       = errors.New("thermal: nil grid spec")
	ErrInvalidOption = errors.New("thermal: invalid solve option")
	ErrNonFinite     = errors.New("thermal: non-finite numerical result")
)

// MaterialLayer describes one homogeneous planar material layer in a composite
// plate stackup (e.g. aluminum cold-plate, TIM, FR-4 core, copper plane).
type MaterialLayer struct {
	Name                   string  `json:"name,omitempty"`
	ThicknessMM            float64 `json:"thickness_mm"`
	ConductivityWMK        float64 `json:"conductivity_wmk"`
	VolumetricHeatCapJm3K  float64 `json:"volumetric_heat_cap_jm3k,omitempty"`
	FillFraction           float64 `json:"fill_fraction,omitempty"` // default 1.0
}

// ConductiveRegion represents a localized rectangular heat-spreading layer or
// copper pour added on top of the baseline stackup.
type ConductiveRegion struct {
	ID              string  `json:"id,omitempty"`
	Layer           string  `json:"layer,omitempty"` // e.g. "F.Cu", "B.Cu", "In1.Cu"
	XMM             float64 `json:"x_mm"`
	YMM             float64 `json:"y_mm"`
	WidthMM         float64 `json:"width_mm"`
	HeightMM        float64 `json:"height_mm"`
	ThicknessMM     float64 `json:"thickness_mm,omitempty"`     // optional explicit thickness
	FillBoost       float64 `json:"fill_boost,omitempty"`       // default 0.50
	ConductivityWMK float64 `json:"conductivity_wmk,omitempty"` // default copper (385)
}

// ThermalVia models a localized through-thickness thermal bridge or plated via.
type ThermalVia struct {
	XMM         float64 `json:"x_mm"`
	YMM         float64 `json:"y_mm"`
	DrillMM     float64 `json:"drill_mm"`
	PlatingMM   float64 `json:"plating_mm,omitempty"`   // default 0.025 mm
	BoostFactor float64 `json:"boost_factor,omitempty"` // default 2.5
}

// HeatSource models a rectangular heat-dissipating component, battery cell,
// motor driver, or avionics module mounted on the thermal domain.
type HeatSource struct {
	ID           string  `json:"id"`
	PartNumber   string  `json:"part_number,omitempty"`
	Footprint    string  `json:"footprint,omitempty"`
	RailName     string  `json:"rail_name,omitempty"`
	XMM          float64 `json:"x_mm"`
	YMM          float64 `json:"y_mm"`
	WidthMM      float64 `json:"width_mm"`
	HeightMM     float64 `json:"height_mm"`
	RotationDeg  float64 `json:"rotation_deg,omitempty"`
	PowerW       float64 `json:"power_w"`
	ThermalRjbCW float64 `json:"thermal_rjb_cw,omitempty"`
	MaxJunctionC float64 `json:"max_junction_c,omitempty"`
}

// ThermalNode couples dynamic rail-current dissipation (I^2 * RdsOn + QuiescentW)
// onto matching HeatSources by ID prefix or RailName.
type ThermalNode struct {
	ID           string  `json:"id"`
	RailName     string  `json:"rail_name,omitempty"`
	QuiescentW   float64 `json:"quiescent_w"`
	RdsOnOhm     float64 `json:"rds_on_ohm"`
	ThermalRJaCW float64 `json:"thermal_rja_cw,omitempty"`
	MaxJunctionC float64 `json:"max_junction_c,omitempty"`
}

// ConductiveTrace models a current-carrying conductor segment (PCB trace,
// busbar, or cable run) with temperature-dependent Joule heating.
type ConductiveTrace struct {
	ID                string  `json:"id,omitempty"`
	Net               string  `json:"net,omitempty"`
	Layer             string  `json:"layer,omitempty"`
	X1MM              float64 `json:"x1_mm"`
	Y1MM              float64 `json:"y1_mm"`
	X2MM              float64 `json:"x2_mm"`
	Y2MM              float64 `json:"y2_mm"`
	WidthMM           float64 `json:"width_mm"`
	CurrentA          float64 `json:"current_a"`
	ThicknessMM       float64 `json:"thickness_mm,omitempty"`
	CopperOz          float64 `json:"copper_oz,omitempty"`
	Resistivity20OhmM float64 `json:"resistivity_20_ohm_m,omitempty"` // default copper 1.68e-8
	TempCoeffPerC     float64 `json:"temp_coeff_per_c,omitempty"`     // default copper 0.00393
}

// MountingClamp defines a circular conduction-clamped boss or fastener site
// used when CoolingColdplate is active.
type MountingClamp struct {
	XMM        float64 `json:"x_mm"`
	YMM        float64 `json:"y_mm"`
	DiameterMM float64 `json:"diameter_mm"`
}

// GridSpec is the domain-agnostic 2D plate thermal problem definition.
// Coordinates are centered at (0, 0) spanning [-LengthMM/2, +LengthMM/2] x
// [-WidthMM/2, +WidthMM/2].
type GridSpec struct {
	ID                          string             `json:"id,omitempty"`
	Name                        string             `json:"name,omitempty"`
	LengthMM                    float64            `json:"length_mm"`
	WidthMM                     float64            `json:"width_mm"`
	ThicknessMM                 float64            `json:"thickness_mm"`
	AmbientC                    float64            `json:"ambient_c,omitempty"`
	Layers                      int                `json:"layers,omitempty"`
	OuterCopperOz               float64            `json:"outer_copper_oz,omitempty"`
	InnerCopperOz               float64            `json:"inner_copper_oz,omitempty"`
	SubstrateConductivityWMK    float64            `json:"substrate_conductivity_wmk,omitempty"`
	SubstrateVolumetricHeatCap  float64            `json:"substrate_volumetric_heat_cap,omitempty"`
	ConductiveConductivityWMK   float64            `json:"conductive_conductivity_wmk,omitempty"`
	ConductiveVolumetricHeatCap float64            `json:"conductive_volumetric_heat_cap,omitempty"`
	MaterialLayers              []MaterialLayer    `json:"material_layers,omitempty"`
	ConductiveRegions           []ConductiveRegion `json:"conductive_regions,omitempty"`
	ThermalVias                 []ThermalVia       `json:"thermal_vias,omitempty"`
	HeatSources                 []HeatSource       `json:"heat_sources,omitempty"`
	ThermalNodes                []ThermalNode      `json:"thermal_nodes,omitempty"`
	Traces                      []ConductiveTrace  `json:"traces,omitempty"`
	MountingClamps              []MountingClamp    `json:"mounting_clamps,omitempty"`
	RailLoadsA                  map[string]float64 `json:"rail_loads_a,omitempty"`
}

// Validate checks geometric and numerical sanity of the thermal domain spec.
func (s *GridSpec) Validate() error {
	if s == nil {
		return ErrNilSpec
	}
	if !isFinite(s.LengthMM) || s.LengthMM <= 0 {
		return fmt.Errorf("%w: length_mm %.4f must be positive", ErrInvalidOption, s.LengthMM)
	}
	if !isFinite(s.WidthMM) || s.WidthMM <= 0 {
		return fmt.Errorf("%w: width_mm %.4f must be positive", ErrInvalidOption, s.WidthMM)
	}
	if !isFinite(s.ThicknessMM) || s.ThicknessMM <= 0 {
		return fmt.Errorf("%w: thickness_mm %.4f must be positive", ErrInvalidOption, s.ThicknessMM)
	}
	for i, hs := range s.HeatSources {
		if !isFinite(hs.PowerW) || hs.PowerW < 0 {
			return fmt.Errorf("%w: heat_source[%d] (%s) invalid power_w %.4f", ErrInvalidOption, i, hs.ID, hs.PowerW)
		}
	}
	return nil
}

// Clone returns a deep copy of GridSpec safe for fault injection or sweeps.
func (s *GridSpec) Clone() *GridSpec {
	if s == nil {
		return nil
	}
	cp := *s
	if s.MaterialLayers != nil {
		cp.MaterialLayers = append([]MaterialLayer(nil), s.MaterialLayers...)
	}
	if s.ConductiveRegions != nil {
		cp.ConductiveRegions = append([]ConductiveRegion(nil), s.ConductiveRegions...)
	}
	if s.ThermalVias != nil {
		cp.ThermalVias = append([]ThermalVia(nil), s.ThermalVias...)
	}
	if s.HeatSources != nil {
		cp.HeatSources = append([]HeatSource(nil), s.HeatSources...)
	}
	if s.ThermalNodes != nil {
		cp.ThermalNodes = append([]ThermalNode(nil), s.ThermalNodes...)
	}
	if s.Traces != nil {
		cp.Traces = append([]ConductiveTrace(nil), s.Traces...)
	}
	if s.MountingClamps != nil {
		cp.MountingClamps = append([]MountingClamp(nil), s.MountingClamps...)
	}
	if s.RailLoadsA != nil {
		cp.RailLoadsA = make(map[string]float64, len(s.RailLoadsA))
		for k, v := range s.RailLoadsA {
			cp.RailLoadsA[k] = v
		}
	}
	return &cp
}

// SolveOptions configures the boundary conditions, discretization, and solver
// controls for Solve.
type SolveOptions struct {
	AmbientC         float64            `json:"ambient_c"`
	ChassisTempC     float64            `json:"chassis_temp_c"`
	Cooling          CoolingMode        `json:"cooling"`
	AirflowMPS       float64            `json:"airflow_mps"`
	AltitudeKM       float64            `json:"altitude_km"`
	Emissivity       float64            `json:"emissivity"`
	DisableRadiation bool               `json:"disable_radiation,omitempty"`
	GridStepMM       float64            `json:"grid_step_mm"`
	MaxIter          int                `json:"max_iter"`
	TolC             float64            `json:"tol_c"`
	TransientSec     float64            `json:"transient_sec"`
	RailLoadsA       map[string]float64 `json:"rail_loads_a,omitempty"`
}

// DefaultSolveOptions returns standard steady-state sea-level still-air options.
func DefaultSolveOptions() SolveOptions {
	return SolveOptions{
		AmbientC:     defaultAmbientC,
		ChassisTempC: defaultAmbientC,
		Cooling:      CoolingStillAir,
		AirflowMPS:   0,
		AltitudeKM:   0,
		Emissivity:   defaultEmissivity,
		GridStepMM:   defaultGridStepMM,
		MaxIter:      defaultMaxIter,
		TolC:         defaultTolC,
		TransientSec: 0,
		RailLoadsA:   map[string]float64{},
	}
}

// SourceThermalResult reports the solved surface temperature, junction
// temperature, thermal margin, and health status for a single HeatSource.
type SourceThermalResult struct {
	ID            string  `json:"id"`
	PartNumber    string  `json:"part_number,omitempty"`
	PowerW        float64 `json:"power_w"`
	BoardTempC    float64 `json:"board_temp_c"`
	JunctionTempC float64 `json:"junction_temp_c"`
	MaxJunctionC  float64 `json:"max_junction_c"`
	MarginC       float64 `json:"margin_c"`
	Status        string  `json:"status"`
}

// TransientPoint captures domain temperature statistics at one instant along a
// transient heating curve.
type TransientPoint struct {
	TimeSec float64 `json:"time_sec"`
	MinC    float64 `json:"min_c"`
	MeanC   float64 `json:"mean_c"`
	MaxC    float64 `json:"max_c"`
}

// ThermalField holds the complete 2D finite-volume temperature solution,
// per-source junction predictions, optional transient curve, and engineering
// recommendations.
type ThermalField struct {
	NX              int                   `json:"nx"`
	NY              int                   `json:"ny"`
	OriginXMM       float64               `json:"origin_x_mm"`
	OriginYMM       float64               `json:"origin_y_mm"`
	StepMM          float64               `json:"step_mm"`
	StepXMM         float64               `json:"step_x_mm"`
	StepYMM         float64               `json:"step_y_mm"`
	GridC           []float64             `json:"grid_c"`
	MinC            float64               `json:"min_c"`
	MaxC            float64               `json:"max_c"`
	MeanC           float64               `json:"mean_c"`
	HotspotXMM      float64               `json:"hotspot_x_mm"`
	HotspotYMM      float64               `json:"hotspot_y_mm"`
	TotalPowerW     float64               `json:"total_power_w"`
	TraceJouleW     float64               `json:"trace_joule_w"`
	EffectiveKWMK   float64               `json:"effective_k_wmk"`
	ConvectionHWM2K float64               `json:"convection_h_wm2k"`
	Iterations      int                   `json:"iterations"`
	Converged       bool                  `json:"converged"`
	SolveTimeMS     float64               `json:"solve_time_ms"`
	Sources         []SourceThermalResult `json:"sources"`
	Transient       []TransientPoint      `json:"transient"`
	Recommendations []string              `json:"recommendations"`
}

// ProbeTempC returns the bilinearly interpolated temperature [C] at
// domain-local coordinates (xMM, yMM). Returns (0, false) if the field is
// invalid or the coordinate lies outside the domain bounds.
func (f *ThermalField) ProbeTempC(xMM, yMM float64) (float64, bool) {
	if f == nil || f.NX <= 0 || f.NY <= 0 || len(f.GridC) != f.NX*f.NY {
		return 0, false
	}
	if !isFinite(xMM) || !isFinite(yMM) {
		return 0, false
	}
	dx := f.stepX()
	dy := f.stepY()
	if dx <= 0 || dy <= 0 {
		return 0, false
	}

	boardW := float64(f.NX) * dx
	boardH := float64(f.NY) * dy
	if xMM < f.OriginXMM || xMM > f.OriginXMM+boardW ||
		yMM < f.OriginYMM || yMM > f.OriginYMM+boardH {
		return 0, false
	}

	fx := (xMM-f.OriginXMM)/dx - 0.5
	fy := (yMM-f.OriginYMM)/dy - 0.5
	fx = clamp(fx, 0, float64(f.NX-1))
	fy = clamp(fy, 0, float64(f.NY-1))

	ix0 := int(math.Floor(fx))
	iy0 := int(math.Floor(fy))
	ix1 := min(ix0+1, f.NX-1)
	iy1 := min(iy0+1, f.NY-1)
	tx := fx - float64(ix0)
	ty := fy - float64(iy0)

	t00 := f.GridC[iy0*f.NX+ix0]
	t10 := f.GridC[iy0*f.NX+ix1]
	t01 := f.GridC[iy1*f.NX+ix0]
	t11 := f.GridC[iy1*f.NX+ix1]

	b0 := t00*(1-tx) + t10*tx
	b1 := t01*(1-tx) + t11*tx
	val := b0*(1-ty) + b1*ty
	if !isFinite(val) {
		return 0, false
	}
	return val, true
}

func (f *ThermalField) stepX() float64 {
	if f.StepXMM > 0 {
		return f.StepXMM
	}
	return f.StepMM
}

func (f *ThermalField) stepY() float64 {
	if f.StepYMM > 0 {
		return f.StepYMM
	}
	return f.StepMM
}
