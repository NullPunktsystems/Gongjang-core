package composites

import (
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/composite"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// ThicknessAndArealWeight returns cured laminate + core + adhesive film total
// thickness (mm) and areal density in both g/m^2 and kg/m^2.
func (lam Laminate) ThicknessAndArealWeight() (thickMM, arealGm2, arealKgM2 float64, err error) {
	_, totalMM, _, _, gm2, _, err := lam.expandLayers()
	if err != nil {
		return 0, 0, 0, err
	}
	return totalMM, gm2, gm2 / 1000.0, nil
}

// TotalThicknessMM returns total cured laminate + core thickness in mm (0 if invalid).
func (lam Laminate) TotalThicknessMM() float64 {
	t, _, _, err := lam.ThicknessAndArealWeight()
	if err != nil {
		return 0
	}
	return t
}

// ArealDensityGm2 returns total cured areal density in g/m^2 (0 if invalid).
func (lam Laminate) ArealDensityGm2() float64 {
	_, gm2, _, err := lam.ThicknessAndArealWeight()
	if err != nil {
		return 0
	}
	return gm2
}

// ArealDensityKgM2 returns total cured areal density in kg/m^2 (0 if invalid).
func (lam Laminate) ArealDensityKgM2() float64 {
	_, _, kgm2, err := lam.ThicknessAndArealWeight()
	if err != nil {
		return 0
	}
	return kgm2
}

// MergeArealDensityMap copies base and populates each valid component assignment
// with its exact composite ply-stack + core + adhesive areal density (g/m^2).
func MergeArealDensityMap(base map[string]float64, assignments map[string]Laminate) map[string]float64 {
	merged := make(map[string]float64, len(base)+len(assignments))
	for k, v := range base {
		merged[k] = v
	}
	for compID, lam := range assignments {
		id := strings.TrimSpace(compID)
		if id == "" {
			continue
		}
		if _, gm2, _, err := lam.ThicknessAndArealWeight(); err == nil && gm2 > 0 {
			merged[id] = gm2
		}
	}
	return merged
}

// CutPatternRow describes one flat 2D ply cut-pattern and BOM schedule entry.
type CutPatternRow struct {
	PlyNumber       int         `json:"ply_number"`
	Zone            string      `json:"zone"`
	MaterialID      string      `json:"material_id"`
	MaterialSpec    string      `json:"material_spec"`
	FiberAngleDeg   float64     `json:"fiber_angle_deg"`
	ArrowVector2D   math3d.Vec2 `json:"arrow_vector_2d"`
	CuredThickMM    float64     `json:"cured_thick_mm"`
	BoundingLengthM float64     `json:"bounding_length_m"`
	BoundingWidthM  float64     `json:"bounding_width_m"`
	FlatAreaM2      float64     `json:"flat_area_m2"`
	ArealWeightGm2  float64     `json:"areal_weight_gm2"`
	MassKg          float64     `json:"mass_kg"`
	DropOffStationM float64     `json:"drop_off_station_m"`
}

// CutPatternTable holds the complete flat 2D ply cut-pattern and BOM schedule
// accompanying an ASME Y14.5 / ISO 128 composite TDP ply-book.
type CutPatternTable struct {
	PartID           string          `json:"part_id"`
	PartNumber       string          `json:"part_number"`
	PanelAreaM2      float64         `json:"panel_area_m2"`
	Rows             []CutPatternRow `json:"rows"`
	CoreMaterialSpec string          `json:"core_material_spec,omitempty"`
	CoreThicknessMM  float64         `json:"core_thickness_mm,omitempty"`
	CoreMassKg       float64         `json:"core_mass_kg,omitempty"`
	AdhesiveMassKg   float64         `json:"adhesive_mass_kg,omitempty"`
	SurfaceFilmKg    float64         `json:"surface_film_kg,omitempty"`
	TotalPlies       int             `json:"total_plies"`
	TotalThicknessMM float64         `json:"total_thickness_mm"`
	ArealDensityGm2  float64         `json:"areal_density_gm2"`
	TotalMassKg      float64         `json:"total_mass_kg"`
}

// BuildTDPPlyBook converts a structural Laminate and reference panel area (m^2)
// into a blueprint composite.PlyBook and flat 2D CutPatternTable for ASME Y14.5 /
// ISO 128 Engineering TDP fabrication packages.
func BuildTDPPlyBook(partID string, lam Laminate, panelAreaM2 float64) (composite.PlyBook, CutPatternTable) {
	id := strings.TrimSpace(partID)
	if id == "" {
		id = strings.TrimSpace(lam.ID)
	}
	if id == "" {
		id = "COMPOSITE_PANEL"
	}
	partNum := "PN-" + strings.ToUpper(id)

	area := panelAreaM2
	if !isFinite(area) || area <= 0 {
		area = 1.0
	}
	// Nominal 2:1 structural skin panel flat-pattern envelope (L * W = area).
	panelLenM := math.Sqrt(2.0 * area)
	panelWidM := area / panelLenM

	layers, totalMM, _, coreMM, arealGm2, maxCureC, err := lam.expandLayers()
	if err != nil {
		return composite.PlyBook{ComponentID: id, PartNumber: partNum}, CutPatternTable{PartID: id, PartNumber: partNum}
	}

	var plies []composite.PlySpec
	var rows []CutPatternRow
	var totalPlyMassKg float64

	plyNum := 0
	for _, lyr := range layers {
		if lyr.isCore {
			continue
		}
		plyNum++
		endFrac := lyr.plyLayer.DropOffEndFrac
		if endFrac <= 0 {
			endFrac = 1.0
		}
		endStationM := endFrac * panelLenM
		plyArea := endStationM * panelWidM
		plyGm2 := lyr.plyMat.EffectiveArealWeightGm2()
		plyMassKg := plyArea * (plyGm2 / 1000.0)
		totalPlyMassKg += plyMassKg

		rad := lyr.plyLayer.AngleDeg * math.Pi / 180.0
		sinA, cosA := math.Sincos(rad)
		specStr := lyr.plyMat.SpecCode
		if specStr == "" {
			specStr = lyr.plyMat.Name
		}

		plies = append(plies, composite.PlySpec{
			PlyNumber:     plyNum,
			MaterialSpec:  specStr,
			AngleDeg:      lyr.plyLayer.AngleDeg,
			CuredThickMM:  lyr.plyMat.CuredThickMM,
			StartStationM: 0,
			EndStationM:   endStationM,
			Outline2D: []math3d.Vec2{
				{X: 0, Y: 0},
				{X: endStationM, Y: 0},
				{X: endStationM, Y: panelWidM},
				{X: 0, Y: panelWidM},
			},
			AreaM2: plyArea,
			MassKg: plyMassKg,
		})

		rows = append(rows, CutPatternRow{
			PlyNumber:       plyNum,
			Zone:            lyr.zone,
			MaterialID:      lyr.plyMat.ID,
			MaterialSpec:    specStr,
			FiberAngleDeg:   lyr.plyLayer.AngleDeg,
			ArrowVector2D:   math3d.Vec2{X: cosA, Y: sinA},
			CuredThickMM:    lyr.plyMat.CuredThickMM,
			BoundingLengthM: endStationM,
			BoundingWidthM:  panelWidM,
			FlatAreaM2:      plyArea,
			ArealWeightGm2:  plyGm2,
			MassKg:          plyMassKg,
			DropOffStationM: endStationM,
		})
	}

	var coreZones []composite.CoreZone
	var coreSpec string
	var coreMassKg, adhMassKg float64
	if lam.Core != nil {
		coreMat, adhPerSideGm2, cErr := lam.Core.ResolveCore()
		if cErr == nil {
			coreSpec = coreMat.SpecCode
			if coreSpec == "" {
				coreSpec = coreMat.Name
			}
			coreMassKg = area * (coreMM * 1e-3) * coreMat.DensityKgM3
			adhMassKg = area * (2.0 * adhPerSideGm2 / 1000.0)
			coreZones = append(coreZones, composite.CoreZone{
				ZoneID:          "CORE-MAIN-BAY",
				CoreMaterial:    coreSpec,
				CoreThicknessMM: coreMM,
				ChamferAngleDeg: 20.0,
				SpliceAdhesive:  coreMat.SpliceAdhesive,
			})
		}
	}

	surfFilmKg := area * (lam.ExtraSurfaceFilmGm2 / 1000.0)
	totalMassKg := totalPlyMassKg + coreMassKg + adhMassKg + surfFilmKg

	cureHoldC := 177.0
	if maxCureC > 80 {
		cureHoldC = maxCureC
	}
	autoclaveKPa := 620.0
	if lam.Core != nil {
		autoclaveKPa = 310.0 // Co-cured sandwich core pressure cap to prevent core crush
	}

	ndiZones := []composite.NDIZone{
		{ZoneID: "NDI-LAMINATE-SKIN", Method: "UT_CSCAN", MaxAttenuationDB: 6.0, MaxDefectDiaMM: 6.0},
	}
	bagging := []string{
		"1. FEMALE OML TOOL + MOLD RELEASE",
		"2. NYLON PEEL PLY",
		"3. ORIENTED COMPOSITE LAMINATE STACK",
		"4. PERFORATED RELEASE FILM",
		"5. BREATHER CLOTH",
		"6. VACUUM BAG + SEALANT TAPE + THERMOCOUPLES",
	}
	if lam.Core != nil {
		ndiZones = append(ndiZones, composite.NDIZone{
			ZoneID:           "NDI-SANDWICH-BONDLINES",
			Method:           "PHASED_ARRAY",
			MaxAttenuationDB: 12.0,
			MaxDefectDiaMM:   12.0,
		})
		bagging[2] = "3. FACESHEETS + FILM ADHESIVE + CHAMFERED SANDWICH CORE"
	}

	pb := composite.PlyBook{
		ComponentID:       id,
		PartNumber:        partNum,
		RosetteOriginCAD:  math3d.Vec3{},
		RosetteZeroDirCAD: math3d.Vec3{X: 1, Y: 0, Z: 0},
		Plies:             plies,
		CoreZones:         coreZones,
		CureCycle: []composite.CureRampStep{
			{StepName: "VACUUM_DEBULK", TargetTempC: 22, RampRateCMin: 0, DwellMin: 15, AutoclaveKPa: 0, VacuumBagKPa: -95},
			{StepName: "INTERMEDIATE_DWELL", TargetTempC: 107, RampRateCMin: 2.0, DwellMin: 45, AutoclaveKPa: autoclaveKPa, VacuumBagKPa: -95},
			{StepName: "CURE_HOLD", TargetTempC: cureHoldC, RampRateCMin: 2.0, DwellMin: 120, AutoclaveKPa: autoclaveKPa, VacuumBagKPa: -95},
			{StepName: "CONTROLLED_COOL", TargetTempC: 55, RampRateCMin: -2.5, DwellMin: 0, AutoclaveKPa: autoclaveKPa, VacuumBagKPa: -95},
		},
		BaggingStackup: bagging,
		NDIZones:       ndiZones,
		TotalThickMM:   totalMM,
		TotalMassKg:    totalMassKg,
	}
	pb.MaxDropOffRatio = pb.ComputeMaxDropOffRatio()

	table := CutPatternTable{
		PartID:           id,
		PartNumber:       partNum,
		PanelAreaM2:      area,
		Rows:             rows,
		CoreMaterialSpec: coreSpec,
		CoreThicknessMM:  coreMM,
		CoreMassKg:       coreMassKg,
		AdhesiveMassKg:   adhMassKg,
		SurfaceFilmKg:    surfFilmKg,
		TotalPlies:       plyNum,
		TotalThicknessMM: totalMM,
		ArealDensityGm2:  arealGm2,
		TotalMassKg:      totalMassKg,
	}
	return pb, table
}

// NewQuasiIsotropicLaminate constructs a standard symmetric balanced
// [0 / +45 / -45 / 90]s 8-ply monolithic or sandwich structural laminate.
func NewQuasiIsotropicLaminate(id, plyMaterialID string, core *SandwichCoreLayer) Laminate {
	if plyMaterialID == "" {
		plyMaterialID = "CFK_IM7_8552_UD"
	}
	return Laminate{
		ID:        id,
		Name:      id,
		Symmetric: true,
		Plies: []PlyLayer{
			{MaterialID: plyMaterialID, AngleDeg: 0},
			{MaterialID: plyMaterialID, AngleDeg: 45},
			{MaterialID: plyMaterialID, AngleDeg: -45},
			{MaterialID: plyMaterialID, AngleDeg: 90},
		},
		Core: core,
	}
}
