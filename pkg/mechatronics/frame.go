package mechatronics

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// FrameMemberKind categorizes a parametric internal structural frame part.
type FrameMemberKind string

const (
	FrameBulkhead     FrameMemberKind = "bulkhead"
	FrameWingRib      FrameMemberKind = "wing_rib"
	FrameWingSpar     FrameMemberKind = "wing_spar"
	FrameStringer     FrameMemberKind = "stringer"
	FrameAvionicsTray FrameMemberKind = "avionics_tray"
)

// LighteningHole cuts a circular weight-reduction hole through a frame web.
type LighteningHole struct {
	LocalUM float64 `json:"local_u_m"`
	LocalVM float64 `json:"local_v_m"`
	RadiusM float64 `json:"radius_m"`
}

// FrameMember defines an editable internal structural frame component (bulkhead,
// spar, rib, stringer, or avionics/PCB mounting tray) in CAD coordinates.
type FrameMember struct {
	ID              string           `json:"id"`
	Name            string           `json:"name"`
	Kind            FrameMemberKind  `json:"kind"`
	CenterCAD       math3d.Vec3      `json:"center_cad"`
	SizeM           math3d.Vec3      `json:"size_m"` // (length along AxisX, width along AxisY, height along AxisX x AxisY)
	AxisX           math3d.Vec3      `json:"axis_x,omitempty"` // Optional local X unit axis (defaults to +X)
	AxisY           math3d.Vec3      `json:"axis_y,omitempty"` // Optional local Y unit axis (defaults to +Y; used for swept spars/ribs)
	WebThicknessMM  float64          `json:"web_thickness_mm"`
	FlangeWidthMM   float64          `json:"flange_width_mm"`
	MaterialID      string           `json:"material_id"` // e.g. "al_7075_t6", "ti_6al_4v", "cfrp_im7"
	LighteningHoles []LighteningHole `json:"lightening_holes,omitempty"`
}

// LocalBasis returns an orthonormal right-handed (ex, ey, ez) basis for f,
// honoring optional swept/tilted AxisX and AxisY vectors.
func (f FrameMember) LocalBasis() (ex, ey, ez math3d.Vec3) {
	ex = f.AxisX
	if ex.Norm() < 1e-6 {
		ex = math3d.Vec3{X: 1, Y: 0, Z: 0}
	} else {
		ex = ex.Normalized()
	}
	ey = f.AxisY
	if ey.Norm() < 1e-6 {
		ey = math3d.Vec3{X: 0, Y: 1, Z: 0}
	}
	// Gram-Schmidt orthogonalize ey against ex.
	ey = ey.Sub(ex.Scale(ey.Dot(ex)))
	if ey.Norm() < 1e-6 {
		ref := math3d.Vec3{X: 0, Y: 1, Z: 0}
		if math.Abs(ex.Dot(ref)) > 0.9 {
			ref = math3d.Vec3{X: 0, Y: 0, Z: 1}
		}
		ey = ref.Sub(ex.Scale(ref.Dot(ex)))
	}
	ey = ey.Normalized()
	ez = ex.Cross(ey).Normalized()
	return ex, ey, ez
}

// FrameMassEstimate reports computed structural mass and lightening-hole savings.
type FrameMassEstimate struct {
	GrossAreaM2 float64 `json:"gross_area_m2"`
	CutoutM2    float64 `json:"cutout_m2"`
	NetVolumeM3 float64 `json:"net_volume_m3"`
	MassKg      float64 `json:"mass_kg"`
}

//syubil:ensures finite(result) && result > 0
//syubil:no_nan
func frameMaterialDensity(materialID string) float64 {
	switch materialID {
	case "ti_6al_4v":
		return 4430.0
	case "cfrp_im7", "cfrp":
		return 1580.0
	case "steel_12_9":
		return 7850.0
	default:
		return 2810.0 // 7075-T6 aluminum default
	}
}

// EstimateMass calculates physical mass accounting for web thickness, perimeter
// stiffening flanges, and weight-saving circular lightening holes.
func (f FrameMember) EstimateMass() FrameMassEstimate {
	webM := math.Max(f.WebThicknessMM, 0.8) * 1e-3
	flangeM := math.Max(f.FlangeWidthMM, 0.0) * 1e-3

	// Choose the two largest bounding dimensions as the structural web plane.
	dims := [3]float64{math.Abs(f.SizeM.X), math.Abs(f.SizeM.Y), math.Abs(f.SizeM.Z)}
	a, b := dims[0], dims[1]
	if dims[2] > a {
		a, dims[2] = dims[2], a
	}
	if dims[2] > b {
		b = dims[2]
	}

	grossArea := math.Max(a*b, 1e-6)
	cutout := 0.0
	for _, h := range f.LighteningHoles {
		if h.RadiusM > 0 {
			cutout += math.Pi * h.RadiusM * h.RadiusM
		}
	}
	if cutout > 0.72*grossArea {
		cutout = 0.72 * grossArea
	}

	netWebArea := grossArea - cutout
	perimeter := 2.0 * (a + b)
	flangeVol := perimeter * flangeM * webM
	netVol := netWebArea*webM + flangeVol
	return FrameMassEstimate{
		GrossAreaM2: grossArea,
		CutoutM2:    cutout,
		NetVolumeM3: netVol,
		MassKg:      netVol * frameMaterialDensity(f.MaterialID),
	}
}

// StructuralAssembly groups editable internal frame members, detail fasteners,
// kinematic joints, and mounted electronic boards into one unified mechanical
// sub-assembly that can be shared across apps via gongjang-core's IPC bus.
type StructuralAssembly struct {
	ID         string             `json:"id"`
	Name       string             `json:"name"`
	Frames     []FrameMember      `json:"frames"`
	Fasteners  []FastenerInstance `json:"fasteners"`
	Joints     []KinematicJoint   `json:"joints"`
	Boards     []MountedBoard     `json:"boards"`
}

// TotalMassKg sums internal frames, fasteners, joints, and mounted PCBs.
func (a *StructuralAssembly) TotalMassKg() float64 {
	if a == nil {
		return 0
	}
	total := 0.0
	for _, f := range a.Frames {
		total += f.EstimateMass().MassKg
	}
	for _, entry := range BuildFastenerBOM(a.Fasteners) {
		total += entry.TotalMassG * 1e-3
	}
	for _, j := range a.Joints {
		total += j.MassKg
	}
	for _, b := range a.Boards {
		total += b.Board.MassG * 1e-3
	}
	return total
}
