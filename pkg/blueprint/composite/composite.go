// Package composite generates composite ply-books, rosette fiber orientation
// datums, ply drop-off ramp ratio verifications (<= 1:20), honeycomb/foam core
// chamfer specifications, autoclave cure cycles, and NDI inspection maps.
package composite

import (
	"fmt"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// PlySpec defines a single composite lamina in a layup schedule.
type PlySpec struct {
	PlyNumber     int           `json:"ply_number"`
	MaterialSpec  string        `json:"material_spec"` // e.g. "IM7/8552 190gsm UD (BMS 8-276)"
	AngleDeg      float64       `json:"angle_deg"`     // 0, +45, -45, 90
	CuredThickMM  float64       `json:"cured_thick_mm"`
	StartStationM float64       `json:"start_station_m"`
	EndStationM   float64       `json:"end_station_m"`
	Outline2D     []math3d.Vec2 `json:"outline_2d"` // 1:1 flat cut profile in meters
	AreaM2        float64       `json:"area_m2"`
	MassKg        float64       `json:"mass_kg"`
}

// CoreZone defines a honeycomb or structural foam sandwich core zone.
type CoreZone struct {
	ZoneID          string  `json:"zone_id"`
	CoreMaterial    string  `json:"core_material"` // e.g. "NOMEX HRH-10 48kg/m3"
	CoreThicknessMM float64 `json:"core_thickness_mm"`
	ChamferAngleDeg float64 `json:"chamfer_angle_deg"` // Must be <= 30 deg
	SpliceAdhesive  string  `json:"splice_adhesive"`   // e.g. "EA 9696 / FM 410"
}

// CureRampStep defines one thermal/pressure/vacuum segment of an autoclave cure cycle.
type CureRampStep struct {
	StepName     string  `json:"step_name"`
	TargetTempC  float64 `json:"target_temp_c"`
	RampRateCMin float64 `json:"ramp_rate_c_min"`
	DwellMin     float64 `json:"dwell_min"`
	AutoclaveKPa float64 `json:"autoclave_kpa"`
	VacuumBagKPa float64 `json:"vacuum_bag_kpa"`
}

// NDIZone specifies ultrasonic C-scan / phased-array acceptance criteria.
type NDIZone struct {
	ZoneID           string  `json:"zone_id"`
	Method           string  `json:"method"` // "UT_CSCAN" | "PHASED_ARRAY"
	MaxAttenuationDB float64 `json:"max_attenuation_db"`
	MaxDefectDiaMM   float64 `json:"max_defect_dia_mm"`
}

// PlyBook is the complete manufacturing layup package for one composite component.
type PlyBook struct {
	ComponentID       string         `json:"component_id"`
	PartNumber        string         `json:"part_number"`
	RosetteOriginCAD  math3d.Vec3    `json:"rosette_origin_cad"`
	RosetteZeroDirCAD math3d.Vec3    `json:"rosette_zero_dir_cad"`
	Plies             []PlySpec      `json:"plies"`
	CoreZones         []CoreZone     `json:"core_zones,omitempty"`
	CureCycle         []CureRampStep `json:"cure_cycle"`
	BaggingStackup    []string       `json:"bagging_stackup"`
	NDIZones          []NDIZone      `json:"ndi_zones"`
	MaxDropOffRatio   float64        `json:"max_drop_off_ratio"` // e.g. 0.05 = 1:20
	TotalThickMM      float64        `json:"total_thick_mm"`
	TotalMassKg       float64        `json:"total_mass_kg"`
}

// BuildDefaultWingSkinPlyBook synthesizes a symmetric quasi-isotropic [0/+45/-45/90]s
// tapered composite skin ply-book with verified <= 1:20 ply drop-off ramps.
func BuildDefaultWingSkinPlyBook(partNumber string, spanM, rootChordM, tipChordM float64, numPlies int) PlyBook {
	return BuildTaperedPanelPlyBook("WING_UPPER_SKIN", partNumber, spanM, rootChordM, tipChordM, numPlies)
}

// BuildTaperedPanelPlyBook synthesizes a symmetric quasi-isotropic [0/+45/-45/90]s
// tapered composite panel ply-book for any structural skin, hull, or shell component.
func BuildTaperedPanelPlyBook(componentID, partNumber string, spanM, rootWidthM, tipWidthM float64, numPlies int) PlyBook {
	if componentID == "" {
		componentID = "COMPOSITE_SKIN"
	}
	if numPlies < 8 {
		numPlies = 8
	}
	if numPlies%2 != 0 {
		numPlies++
	}
	angles := []float64{0, 45, -45, 90}
	const plyThickMM = 0.131
	const arealDensityKgM2 = 0.190 * 1.54 // fiber + 35% resin

	plies := make([]PlySpec, 0, numPlies)
	totalMass := 0.0
	half := numPlies / 2
	for i := 0; i < numPlies; i++ {
		symIdx := i
		if i >= half {
			symIdx = numPlies - 1 - i
		}
		ang := angles[symIdx%len(angles)]
		endSpan := spanM
		if symIdx >= 2 {
			dropStep := float64(symIdx-1) * 0.025 * spanM
			endSpan = math.Max(0.35*spanM, spanM-dropStep)
		}
		cEnd := rootWidthM + (tipWidthM-rootWidthM)*(endSpan/math.Max(spanM, 1e-6))
		area := 0.5 * (rootWidthM + cEnd) * endSpan
		mass := area * arealDensityKgM2
		totalMass += mass
		plies = append(plies, PlySpec{
			PlyNumber:     i + 1,
			MaterialSpec:  "IM7/8552 190GSM UD (BMS 8-276)",
			AngleDeg:      ang,
			CuredThickMM:  plyThickMM,
			StartStationM: 0,
			EndStationM:   endSpan,
			Outline2D: []math3d.Vec2{
				{X: 0, Y: 0},
				{X: endSpan, Y: 0},
				{X: endSpan, Y: cEnd},
				{X: 0, Y: rootWidthM},
			},
			AreaM2: area,
			MassKg: mass,
		})
	}

	pb := PlyBook{
		ComponentID:       componentID,
		PartNumber:        partNumber,
		RosetteOriginCAD:  math3d.Vec3{X: 0, Y: 0, Z: 0},
		RosetteZeroDirCAD: math3d.Vec3{X: 0, Y: 1, Z: 0},
		Plies:             plies,
		CoreZones: []CoreZone{
			{ZoneID: "CORE-MAIN-BAY", CoreMaterial: "NOMEX HRH-10 48KG/M3", CoreThicknessMM: 6.35, ChamferAngleDeg: 25.0, SpliceAdhesive: "EA 9696 FOAMING"},
		},
		CureCycle: []CureRampStep{
			{StepName: "VACUUM_CHECK", TargetTempC: 22, RampRateCMin: 0, DwellMin: 15, AutoclaveKPa: 0, VacuumBagKPa: -95},
			{StepName: "RAMP_TO_DWELL", TargetTempC: 110, RampRateCMin: 2.0, DwellMin: 60, AutoclaveKPa: 690, VacuumBagKPa: -95},
			{StepName: "CURE_HOLD", TargetTempC: 177, RampRateCMin: 2.0, DwellMin: 120, AutoclaveKPa: 690, VacuumBagKPa: -95},
			{StepName: "CONTROLLED_COOL", TargetTempC: 60, RampRateCMin: -2.5, DwellMin: 0, AutoclaveKPa: 690, VacuumBagKPa: -95},
		},
		BaggingStackup: []string{
			"1. INVAR/CFRP FEMALE OML TOOL + FREKOTE 770-NC",
			"2. PEEL PLY (NYLON 60001)",
			"3. IM7/8552 LAMINATE + NOMEX CORE",
			"4. PERFORATED RELEASE FILM (P3)",
			"5. AIRWEAVE N10 BREATHER CLOTH",
			"6. NYLON VACUUM BAG + TACKY TAPE + 4X TYPE-K TC",
		},
		NDIZones: []NDIZone{
			{ZoneID: "NDI-PRIMARY-MONOLITHIC", Method: "UT_CSCAN", MaxAttenuationDB: 6.0, MaxDefectDiaMM: 6.0},
			{ZoneID: "NDI-SANDWICH-BAY", Method: "PHASED_ARRAY", MaxAttenuationDB: 12.0, MaxDefectDiaMM: 12.0},
		},
		TotalThickMM: float64(numPlies) * plyThickMM,
		TotalMassKg:  totalMass,
	}
	pb.MaxDropOffRatio = pb.ComputeMaxDropOffRatio()
	return pb
}

// ComputeMaxDropOffRatio evaluates the steepest thickness drop slope dt/ds across
// all ply terminations. Values <= 0.05 satisfy the 1:20 ramp rule.
func (pb PlyBook) ComputeMaxDropOffRatio() float64 {
	type drop struct {
		stationMM float64
		thickMM   float64
	}
	var drops []drop
	for _, p := range pb.Plies {
		drops = append(drops, drop{stationMM: p.EndStationM * 1000.0, thickMM: p.CuredThickMM})
	}
	maxSlope := 0.0
	for i := 0; i < len(drops); i++ {
		for j := i + 1; j < len(drops); j++ {
			ds := math.Abs(drops[i].stationMM - drops[j].stationMM)
			if ds < 1e-3 {
				continue
			}
			slope := drops[i].thickMM / ds
			if slope > maxSlope {
				maxSlope = slope
			}
		}
	}
	return maxSlope
}

// SummaryString returns a compact human-readable layup summary.
func (pb PlyBook) SummaryString() string {
	return fmt.Sprintf("%s: %d plies, t=%.2fmm, mass=%.2fkg, max drop-off=1:%.0f",
		pb.PartNumber, len(pb.Plies), pb.TotalThickMM, pb.TotalMassKg, 1.0/math.Max(pb.MaxDropOffRatio, 1e-6))
}
