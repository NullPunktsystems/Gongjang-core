// Package hardware provides Gongjang-core's 3D vehicle/industrial hardware
// catalog, internal/external subsystem packaging layouts, OML/bay protrusion &
// pairwise clash auditing, propulsion & fluid plumbing routing, built-up
// mass/CG/inertia computation, coupled drag/RCS/thrust deltas, turbine cycle
// sizing, and real-world hardware control APIs.
package hardware

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

//go:embed defaults/hardware_catalog.json
var catalogJSON []byte

// Category classifies vehicle and industrial hardware subsystems.
type Category string

const (
	CategoryEngine      Category = "engine"
	CategoryInletNozzle Category = "inlet_nozzle"
	CategoryFuel        Category = "fuel"
	CategoryAvionics    Category = "avionics"
	CategoryCockpit     Category = "cockpit"
	CategoryWeapons     Category = "weapons"
	CategoryGear        Category = "gear"
)

// MountType indicates whether hardware is packaged inside the envelope or carried externally.
type MountType string

const (
	MountInternal MountType = "internal"
	MountExternal MountType = "external"
)

// NozzleStyle identifies the procedural 3D exhaust/propulsor architecture for an engine.
type NozzleStyle string

const (
	NozzleTurkeyFeather   NozzleStyle = "turkey_feather"
	NozzleStealth2D       NozzleStyle = "stealth_2d"
	NozzleStealthSawtooth NozzleStyle = "stealth_sawtooth"
	NozzleTVC3D           NozzleStyle = "tvc_3d"
	NozzleHighBPRCowl     NozzleStyle = "high_bpr_cowl"
	NozzleVTOL4Nozzle     NozzleStyle = "vtol_4nozzle"
	NozzleTurboprop       NozzleStyle = "turboprop"
	NozzlePistonProp      NozzleStyle = "piston_prop"
)

// ValidNozzleStyle reports whether style is one of the canonical engine nozzle architectures.
func ValidNozzleStyle(style NozzleStyle) bool {
	switch style {
	case NozzleTurkeyFeather,
		NozzleStealth2D,
		NozzleStealthSawtooth,
		NozzleTVC3D,
		NozzleHighBPRCowl,
		NozzleVTOL4Nozzle,
		NozzleTurboprop,
		NozzlePistonProp:
		return true
	default:
		return false
	}
}

// CatalogEntry defines an industrial/vehicle hardware item with nominal SI
// dimensions, mass/fuel, propulsion, thermodynamic, electrical, thermal,
// aerodynamic, and RCS specs.
type CatalogEntry struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Category       Category  `json:"category"`
	Mount          MountType `json:"mount"`
	LengthM        float64   `json:"length_m"`
	WidthM         float64   `json:"width_m"`
	HeightM        float64   `json:"height_m"`
	DryMassKg      float64   `json:"dry_mass_kg"`
	FuelCapacityKg float64   `json:"fuel_capacity_kg"`
	ThrustSLkN     float64   `json:"thrust_sl_kn"`
	PowerGenKW     float64   `json:"power_gen_kw"`
	PowerDrawKW    float64   `json:"power_draw_kw"`
	HeatRejectKW   float64   `json:"heat_reject_kw"`
	CoolingCapKW   float64   `json:"cooling_cap_kw"`
	DragAreaM2     float64   `json:"drag_area_m2"`
	RCSBoostDBsm   float64   `json:"rcs_boost_dbsm"`

	// Optional OEM propulsion thermodynamic & dimensional specifications.
	DryThrustKN     float64     `json:"dry_thrust_kn,omitempty"`
	ABThrustKN      float64     `json:"ab_thrust_kn,omitempty"`
	OPR             float64     `json:"opr,omitempty"`
	BPR             float64     `json:"bpr,omitempty"`
	FPR             float64     `json:"fpr,omitempty"`
	LPCStages       int         `json:"lpc_stages,omitempty"`
	HPCStages       int         `json:"hpc_stages,omitempty"`
	MassFlowKgS     float64     `json:"mass_flow_kg_s,omitempty"`
	CombustorTempK  float64     `json:"combustor_temp_k,omitempty"`
	ABTempK         float64     `json:"ab_temp_k,omitempty"`
	ABFuelAirRatio  float64     `json:"ab_fuel_air_ratio,omitempty"`
	HPTPR           float64     `json:"hpt_pr,omitempty"`
	LPTPR           float64     `json:"lpt_pr,omitempty"`
	IdleThrottle    float64     `json:"idle_throttle,omitempty"`
	TSFCDry         float64     `json:"tsfc_dry,omitempty"`
	TSFCAB          float64     `json:"tsfc_ab,omitempty"`
	ShaftPowerKW    float64     `json:"shaft_power_kw,omitempty"`
	HydraulicLoad   float64     `json:"hydraulic_load,omitempty"`
	AlternatorLoad  float64     `json:"alternator_load,omitempty"`
	TVCMaxDeg       float64     `json:"tvc_max_deg,omitempty"`
	NozzleStyle     NozzleStyle `json:"nozzle_style,omitempty"`
	PropBlades      int         `json:"prop_blades,omitempty"`
	PropDiamM       float64     `json:"prop_diam_m,omitempty"`
	Manufacturer    string      `json:"manufacturer,omitempty"`
	TypicalAircraft string      `json:"typical_aircraft,omitempty"`

	// Optional intake/exhaust duct & fuel-line plumbing specifications.
	CaptureAreaM2 float64 `json:"capture_area_m2,omitempty"`
	DuctBendDeg   float64 `json:"duct_bend_deg,omitempty"`
	DuctLengthM   float64 `json:"duct_length_m,omitempty"`
	PipeODmm      float64 `json:"pipe_od_mm,omitempty"`

	// Optional public OEM store, sensor, crew, and gear metadata.
	StoreType      string  `json:"store_type,omitempty"`
	ATAChapter     string  `json:"ata_chapter,omitempty"`
	RangeKm        float64 `json:"range_km,omitempty"`
	MaxMach        float64 `json:"max_mach,omitempty"`
	WarheadKg      float64 `json:"warhead_kg,omitempty"`
	CustomMeshPath string  `json:"custom_mesh_path,omitempty"`
	DragIndex      float64 `json:"drag_index,omitempty"`
	RCSM2          float64 `json:"rcs_m2,omitempty"`
	MaxG           float64 `json:"max_g,omitempty"`
	PowerKW        float64 `json:"power_kw,omitempty"`
	TRModules      int     `json:"tr_modules,omitempty"`
	CGFracX        float64 `json:"cg_frac_x,omitempty"`
	Notes          string  `json:"notes,omitempty"`
}

var (
	catalogEntries []CatalogEntry
	catalogIndex   map[string]CatalogEntry
)

func init() {
	var list []CatalogEntry
	if err := json.Unmarshal(catalogJSON, &list); err != nil {
		panic(fmt.Sprintf("hardware: failed to parse embedded hardware_catalog.json: %v", err))
	}
	catalogEntries = list
	catalogIndex = make(map[string]CatalogEntry, len(list))
	for _, e := range list {
		key := strings.ToLower(strings.TrimSpace(e.ID))
		if _, dup := catalogIndex[key]; dup {
			panic(fmt.Sprintf("hardware: duplicate catalog id %q in embedded hardware_catalog.json", e.ID))
		}
		catalogIndex[key] = e
	}
}

// Catalog returns a copy of all hardware catalog entries.
func Catalog() []CatalogEntry {
	out := make([]CatalogEntry, len(catalogEntries))
	copy(out, catalogEntries)
	return out
}

// Lookup retrieves a CatalogEntry by canonical ID (case-insensitive).
func Lookup(id string) (CatalogEntry, bool) {
	e, ok := catalogIndex[strings.ToLower(strings.TrimSpace(id))]
	return e, ok
}

// ByCategory returns all CatalogEntry items matching the specified Category.
func ByCategory(cat Category) []CatalogEntry {
	var out []CatalogEntry
	for _, e := range catalogEntries {
		if e.Category == cat {
			out = append(out, e)
		}
	}
	return out
}
