// Package mechatronics provides gongjang-core's domain-agnostic mechanical and
// electromechanical CAD primitives shared across all Nullpunkt apps:
// ISO/AN detail fasteners, parametric internal structural frames, kinematic
// joints/motors/servos, and the cross-app .np-board electronic board contract.
package mechatronics

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// FastenerHead identifies the mechanical head profile for 3D geometry & blueprints.
type FastenerHead string

const (
	HeadSocketCap   FastenerHead = "socket_cap"  // ISO 4762 / DIN 912
	HeadCountersunk FastenerHead = "countersunk" // ISO 10642 flush aerospace skin screw
	HeadHexBolt     FastenerHead = "hex_bolt"    // AN / NAS aerospace structural hex bolt
	HeadHiLok       FastenerHead = "hilok"       // HL10 titanium shear pin + collar
	HeadHexStandoff FastenerHead = "standoff"    // Threaded hex PCB/avionics standoff
)

// FastenerMaterial identifies structural alloy strength allowables.
type FastenerMaterial struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	DensityKgM3   float64 `json:"density_kg_m3"`
	TensileMPa    float64 `json:"tensile_mpa"`
	ShearMPa      float64 `json:"shear_mpa"`
	MaxTempC      float64 `json:"max_temp_c"`
}

// FastenerSpec defines standardized physical dimensions for a fastener series.
type FastenerSpec struct {
	StandardID       string       `json:"standard_id"` // e.g. "M3", "M6", "AN4", "HL10-6", "STANDOFF-M3"
	Head             FastenerHead `json:"head"`
	NominalDiaMM     float64      `json:"nominal_dia_mm"`
	PitchMM          float64      `json:"pitch_mm"`
	ClearanceDrillMM float64      `json:"clearance_drill_mm"`
	HeadDiaMM        float64      `json:"head_dia_mm"`
	HeadHeightMM     float64      `json:"head_height_mm"`
	TensileAreaMM2   float64      `json:"tensile_area_mm2"`
	MaterialID       string       `json:"material_id"`
}

// FastenerInstance places a single physical screw, bolt, rivet, or standoff in 3D CAD space.
type FastenerInstance struct {
	ID          string      `json:"id"`
	StandardID  string      `json:"standard_id"`
	LengthMM    float64     `json:"length_mm"`
	PositionCAD math3d.Vec3 `json:"position_cad"` // Under-head bearing plane in meters
	AxisCAD     math3d.Vec3 `json:"axis_cad"`     // Unit vector pointing along shank into joint
	ParentID    string      `json:"parent_id,omitempty"`
	MaterialID  string      `json:"material_id,omitempty"`
}

// FastenerLoadResult reports combined shear/tension aerospace margin for a fastener.
type FastenerLoadResult struct {
	StandardID     string  `json:"standard_id"`
	ShearCapN      float64 `json:"shear_cap_n"`
	TensileCapN    float64 `json:"tensile_cap_n"`
	InteractionMS  float64 `json:"interaction_ms"` // Margin of Safety = (1/R) - 1; >= 0 is PASS
	SafetyFactor   float64 `json:"safety_factor"`
	Pass           bool    `json:"pass"`
}

// FastenerBOMEntry aggregates identical fasteners for blueprint & shop-floor BOM tables.
type FastenerBOMEntry struct {
	StandardID string       `json:"standard_id"`
	Head       FastenerHead `json:"head"`
	LengthMM   float64      `json:"length_mm"`
	MaterialID string       `json:"material_id"`
	Quantity   int          `json:"quantity"`
	UnitMassG  float64      `json:"unit_mass_g"`
	TotalMassG float64      `json:"total_mass_g"`
}

var fastenerMaterials = map[string]FastenerMaterial{
	"ti_6al_4v": {
		ID: "ti_6al_4v", Name: "Ti-6Al-4V Grade 5 Titanium",
		DensityKgM3: 4430, TensileMPa: 950, ShearMPa: 550, MaxTempC: 350,
	},
	"a2_70_ss": {
		ID: "a2_70_ss", Name: "A2-70 Stainless Steel (304)",
		DensityKgM3: 8000, TensileMPa: 700, ShearMPa: 420, MaxTempC: 400,
	},
	"steel_12_9": {
		ID: "steel_12_9", Name: "ISO 12.9 Alloy Steel",
		DensityKgM3: 7850, TensileMPa: 1220, ShearMPa: 720, MaxTempC: 300,
	},
	"al_7075_t6": {
		ID: "al_7075_t6", Name: "7075-T6 Aerospace Aluminum",
		DensityKgM3: 2810, TensileMPa: 572, ShearMPa: 331, MaxTempC: 150,
	},
	"brass_c360": {
		ID: "brass_c360", Name: "C36000 Free-Machining Brass",
		DensityKgM3: 8500, TensileMPa: 385, ShearMPa: 230, MaxTempC: 200,
	},
}

var fastenerCatalog = map[string]FastenerSpec{
	"M2":          {StandardID: "M2", Head: HeadSocketCap, NominalDiaMM: 2.0, PitchMM: 0.40, ClearanceDrillMM: 2.2, HeadDiaMM: 3.8, HeadHeightMM: 2.0, TensileAreaMM2: 2.07, MaterialID: "a2_70_ss"},
	"M2.5":        {StandardID: "M2.5", Head: HeadSocketCap, NominalDiaMM: 2.5, PitchMM: 0.45, ClearanceDrillMM: 2.7, HeadDiaMM: 4.5, HeadHeightMM: 2.5, TensileAreaMM2: 3.39, MaterialID: "a2_70_ss"},
	"M3":          {StandardID: "M3", Head: HeadSocketCap, NominalDiaMM: 3.0, PitchMM: 0.50, ClearanceDrillMM: 3.2, HeadDiaMM: 5.5, HeadHeightMM: 3.0, TensileAreaMM2: 5.03, MaterialID: "ti_6al_4v"},
	"M3-CSK":      {StandardID: "M3-CSK", Head: HeadCountersunk, NominalDiaMM: 3.0, PitchMM: 0.50, ClearanceDrillMM: 3.2, HeadDiaMM: 6.0, HeadHeightMM: 1.7, TensileAreaMM2: 5.03, MaterialID: "ti_6al_4v"},
	"M4":          {StandardID: "M4", Head: HeadSocketCap, NominalDiaMM: 4.0, PitchMM: 0.70, ClearanceDrillMM: 4.3, HeadDiaMM: 7.0, HeadHeightMM: 4.0, TensileAreaMM2: 8.78, MaterialID: "ti_6al_4v"},
	"M5":          {StandardID: "M5", Head: HeadSocketCap, NominalDiaMM: 5.0, PitchMM: 0.80, ClearanceDrillMM: 5.3, HeadDiaMM: 8.5, HeadHeightMM: 5.0, TensileAreaMM2: 14.2, MaterialID: "ti_6al_4v"},
	"M6":          {StandardID: "M6", Head: HeadSocketCap, NominalDiaMM: 6.0, PitchMM: 1.00, ClearanceDrillMM: 6.4, HeadDiaMM: 10.0, HeadHeightMM: 6.0, TensileAreaMM2: 20.1, MaterialID: "ti_6al_4v"},
	"M8":          {StandardID: "M8", Head: HeadHexBolt, NominalDiaMM: 8.0, PitchMM: 1.25, ClearanceDrillMM: 8.4, HeadDiaMM: 13.0, HeadHeightMM: 5.3, TensileAreaMM2: 36.6, MaterialID: "ti_6al_4v"},
	"M10":         {StandardID: "M10", Head: HeadHexBolt, NominalDiaMM: 10.0, PitchMM: 1.50, ClearanceDrillMM: 10.5, HeadDiaMM: 16.0, HeadHeightMM: 6.4, TensileAreaMM2: 58.0, MaterialID: "steel_12_9"},
	"M12":         {StandardID: "M12", Head: HeadHexBolt, NominalDiaMM: 12.0, PitchMM: 1.75, ClearanceDrillMM: 13.0, HeadDiaMM: 18.0, HeadHeightMM: 7.5, TensileAreaMM2: 84.3, MaterialID: "steel_12_9"},
	"AN3":         {StandardID: "AN3", Head: HeadHexBolt, NominalDiaMM: 4.826, PitchMM: 0.794, ClearanceDrillMM: 5.0, HeadDiaMM: 9.52, HeadHeightMM: 3.18, TensileAreaMM2: 12.9, MaterialID: "steel_12_9"},
	"AN4":         {StandardID: "AN4", Head: HeadHexBolt, NominalDiaMM: 6.350, PitchMM: 0.907, ClearanceDrillMM: 6.5, HeadDiaMM: 11.11, HeadHeightMM: 3.97, TensileAreaMM2: 23.5, MaterialID: "steel_12_9"},
	"AN6":         {StandardID: "AN6", Head: HeadHexBolt, NominalDiaMM: 9.525, PitchMM: 1.058, ClearanceDrillMM: 9.8, HeadDiaMM: 14.29, HeadHeightMM: 5.56, TensileAreaMM2: 56.6, MaterialID: "steel_12_9"},
	"HL10-5":      {StandardID: "HL10-5", Head: HeadHiLok, NominalDiaMM: 4.04, PitchMM: 0.794, ClearanceDrillMM: 4.10, HeadDiaMM: 7.40, HeadHeightMM: 2.0, TensileAreaMM2: 10.4, MaterialID: "ti_6al_4v"},
	"HL10-6":      {StandardID: "HL10-6", Head: HeadHiLok, NominalDiaMM: 4.83, PitchMM: 0.794, ClearanceDrillMM: 4.90, HeadDiaMM: 8.80, HeadHeightMM: 2.4, TensileAreaMM2: 14.8, MaterialID: "ti_6al_4v"},
	"STANDOFF-M2.5": {StandardID: "STANDOFF-M2.5", Head: HeadHexStandoff, NominalDiaMM: 2.5, PitchMM: 0.45, ClearanceDrillMM: 2.7, HeadDiaMM: 5.0, HeadHeightMM: 6.0, TensileAreaMM2: 3.39, MaterialID: "brass_c360"},
	"STANDOFF-M3": {StandardID: "STANDOFF-M3", Head: HeadHexStandoff, NominalDiaMM: 3.0, PitchMM: 0.50, ClearanceDrillMM: 3.2, HeadDiaMM: 5.5, HeadHeightMM: 8.0, TensileAreaMM2: 5.03, MaterialID: "al_7075_t6"},
}

// LookupFastener returns the standardized FastenerSpec for standardID (case-insensitive).
func LookupFastener(standardID string) (FastenerSpec, bool) {
	key := strings.ToUpper(strings.TrimSpace(standardID))
	spec, ok := fastenerCatalog[key]
	return spec, ok
}

// ListFastenerSpecs returns all standardized fasteners sorted by StandardID.
func ListFastenerSpecs() []FastenerSpec {
	out := make([]FastenerSpec, 0, len(fastenerCatalog))
	for _, s := range fastenerCatalog {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StandardID < out[j].StandardID })
	return out
}

// LookupFastenerMaterial returns a structural fastener material by ID.
func LookupFastenerMaterial(id string) (FastenerMaterial, bool) {
	m, ok := fastenerMaterials[strings.ToLower(strings.TrimSpace(id))]
	return m, ok
}

// FastenerUnitMassGrams estimates the physical mass in grams of one fastener.
func FastenerUnitMassGrams(spec FastenerSpec, lengthMM float64, materialOverride string) float64 {
	matID := spec.MaterialID
	if materialOverride != "" {
		matID = materialOverride
	}
	mat, ok := LookupFastenerMaterial(matID)
	if !ok {
		mat = fastenerMaterials["ti_6al_4v"]
	}
	rShankM := 0.5 * spec.NominalDiaMM * 1e-3
	rHeadM := 0.5 * spec.HeadDiaMM * 1e-3
	lenM := math.Max(lengthMM, 2.0) * 1e-3
	headHM := spec.HeadHeightMM * 1e-3
	volM3 := math.Pi*rShankM*rShankM*lenM + math.Pi*rHeadM*rHeadM*headHM
	return volM3 * mat.DensityKgM3 * 1000.0
}

// AnalyzeFastenerLoad evaluates combined shear/tension aerospace interaction
// ((Fs/Fsu)^2 + (Ft/Ftu)^2 <= 1) and returns margin of safety & safety factor.
func AnalyzeFastenerLoad(spec FastenerSpec, materialOverride string, shearN, tensionN float64) FastenerLoadResult {
	matID := spec.MaterialID
	if materialOverride != "" {
		matID = materialOverride
	}
	mat, ok := LookupFastenerMaterial(matID)
	if !ok {
		mat = fastenerMaterials["ti_6al_4v"]
	}
	// 1 MPa * 1 mm^2 = 1 N
	shankAreaMM2 := 0.25 * math.Pi * spec.NominalDiaMM * spec.NominalDiaMM
	shearCapN := mat.ShearMPa * shankAreaMM2
	tensileCapN := mat.TensileMPa * spec.TensileAreaMM2

	rs := math.Abs(shearN) / math.Max(shearCapN, 1e-6)
	rt := math.Max(tensionN, 0) / math.Max(tensileCapN, 1e-6)
	comb := math.Hypot(rs, rt)
	sf := 999.0
	if comb > 1e-6 {
		sf = 1.0 / comb
	}
	ms := sf - 1.0
	return FastenerLoadResult{
		StandardID:    spec.StandardID,
		ShearCapN:     shearCapN,
		TensileCapN:   tensileCapN,
		InteractionMS: ms,
		SafetyFactor:  sf,
		Pass:          sf >= 1.5, // Aerospace ultimate factor of safety 1.5
	}
}

// BoltCirclePattern generates count fasteners equally spaced on a bolt circle of
// radiusM centered at center in the plane orthogonal to axis.
func BoltCirclePattern(
	idPrefix, standardID, parentID string,
	center, axis math3d.Vec3,
	radiusM, lengthMM float64,
	count int,
	startAngleDeg float64,
) []FastenerInstance {
	if count <= 0 || radiusM <= 1e-5 {
		return []FastenerInstance{}
	}
	ax := axis.Normalized()
	if ax.Norm() < 1e-6 {
		ax = math3d.Vec3{X: 1, Y: 0, Z: 0}
	}
	u, v := orthoBasis(ax)
	out := make([]FastenerInstance, 0, count)
	for i := 0; i < count; i++ {
		ang := (startAngleDeg + 360.0*float64(i)/float64(count)) * math.Pi / 180.0
		pos := center.Add(u.Scale(radiusM * math.Cos(ang))).Add(v.Scale(radiusM * math.Sin(ang)))
		out = append(out, FastenerInstance{
			ID:          fmt.Sprintf("%s_%02d", idPrefix, i+1),
			StandardID:  standardID,
			LengthMM:    lengthMM,
			PositionCAD: pos,
			AxisCAD:     ax,
			ParentID:    parentID,
		})
	}
	return out
}

// LinearFastenerPattern distributes count fasteners linearly from start to end.
func LinearFastenerPattern(
	idPrefix, standardID, parentID string,
	start, end, axis math3d.Vec3,
	lengthMM float64,
	count int,
) []FastenerInstance {
	if count <= 0 {
		return []FastenerInstance{}
	}
	ax := axis.Normalized()
	if ax.Norm() < 1e-6 {
		ax = math3d.Vec3{X: 0, Y: 0, Z: -1}
	}
	out := make([]FastenerInstance, 0, count)
	for i := 0; i < count; i++ {
		t := 0.5
		if count > 1 {
			t = float64(i) / float64(count-1)
		}
		pos := start.Add(end.Sub(start).Scale(t))
		out = append(out, FastenerInstance{
			ID:          fmt.Sprintf("%s_%02d", idPrefix, i+1),
			StandardID:  standardID,
			LengthMM:    lengthMM,
			PositionCAD: pos,
			AxisCAD:     ax,
			ParentID:    parentID,
		})
	}
	return out
}

// BuildFastenerBOM rolls up all individual fastener instances into a sorted BOM.
func BuildFastenerBOM(instances []FastenerInstance) []FastenerBOMEntry {
	type bomKey struct {
		std string
		len int
		mat string
	}
	grouped := make(map[bomKey]*FastenerBOMEntry, len(instances))
	for _, inst := range instances {
		spec, ok := LookupFastener(inst.StandardID)
		if !ok {
			spec = FastenerSpec{
				StandardID:   strings.ToUpper(inst.StandardID),
				Head:         HeadSocketCap,
				NominalDiaMM: 3.0,
				HeadDiaMM:    5.5,
				HeadHeightMM: 3.0,
				MaterialID:   "ti_6al_4v",
			}
		}
		mat := inst.MaterialID
		if mat == "" {
			mat = spec.MaterialID
		}
		k := bomKey{std: spec.StandardID, len: int(math.Round(inst.LengthMM * 10)), mat: mat}
		e, exists := grouped[k]
		if !exists {
			unitG := FastenerUnitMassGrams(spec, inst.LengthMM, mat)
			e = &FastenerBOMEntry{
				StandardID: spec.StandardID,
				Head:       spec.Head,
				LengthMM:   inst.LengthMM,
				MaterialID: mat,
				UnitMassG:  unitG,
			}
			grouped[k] = e
		}
		e.Quantity++
		e.TotalMassG = float64(e.Quantity) * e.UnitMassG
	}

	out := make([]FastenerBOMEntry, 0, len(grouped))
	for _, e := range grouped {
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StandardID != out[j].StandardID {
			return out[i].StandardID < out[j].StandardID
		}
		return out[i].LengthMM < out[j].LengthMM
	})
	return out
}

func orthoBasis(n math3d.Vec3) (u, v math3d.Vec3) {
	ref := math3d.Vec3{X: 0, Y: 0, Z: 1}
	if math.Abs(n.Dot(ref)) > 0.92 {
		ref = math3d.Vec3{X: 0, Y: 1, Z: 0}
	}
	u = ref.Cross(n).Normalized()
	v = n.Cross(u).Normalized()
	return u, v
}
