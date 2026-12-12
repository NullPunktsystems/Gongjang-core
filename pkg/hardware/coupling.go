package hardware

import (
	"fmt"
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/materials"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// IssueKind classifies a packaging or subsystem-balance audit defect.
type IssueKind string

const (
	IssueProtrusion     IssueKind = "PROTRUSION"
	IssueClash          IssueKind = "CLASH"
	IssuePowerDeficit   IssueKind = "POWER_DEFICIT"
	IssueThermalDeficit IssueKind = "THERMAL_DEFICIT"
	IssueInvalidData    IssueKind = "INVALID_DATA"
)

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func sanitizeNonNeg(v float64) float64 {
	if !isFinite(v) || v < 0 {
		return 0
	}
	return v
}

// PackagingIssue describes a single geometric or subsystem packaging violation.
type PackagingIssue struct {
	Kind         IssueKind `json:"kind"`
	ItemID       string    `json:"item_id"`
	OtherItemID  string    `json:"other_item_id,omitempty"`
	OverlapVolM3 float64   `json:"overlap_vol_m3,omitempty"`
	DeficitKW    float64   `json:"deficit_kw,omitempty"`
	Message      string    `json:"message"`
}

// PackagingReport summarizes envelope containment, pairwise 3D AABB interference,
// electrical power balance, and thermal cooling balance.
type PackagingReport struct {
	Pass            bool             `json:"pass"`
	ClearanceM      float64          `json:"clearance_m"`
	Issues          []PackagingIssue `json:"issues,omitempty"`
	Protrusions     []PackagingIssue `json:"protrusions,omitempty"`
	Clashes         []PackagingIssue `json:"clashes,omitempty"`
	ClashIDs        map[string]bool  `json:"clash_ids,omitempty"`
	PowerGenKW      float64          `json:"power_gen_kw"`
	PowerDrawKW     float64          `json:"power_draw_kw"`
	PowerMarginKW   float64          `json:"power_margin_kw"`
	CoolingCapKW    float64          `json:"cooling_cap_kw"`
	HeatRejectKW    float64          `json:"heat_reject_kw"`
	ThermalMarginKW float64          `json:"thermal_margin_kw"`
}

// AuditPackaging audits internal envelope containment (default 0.01 m clearance),
// pairwise 3D AABB clashes, electrical power balance, and thermal cooling balance.
func AuditPackaging(env *Envelope, layout *HardwareLayout) PackagingReport {
	return AuditPackagingWithClearance(env, layout, 0.01)
}

// AuditPackagingWithClearance runs the full packaging audit with a caller-specified
// inward clearance margin in meters.
func AuditPackagingWithClearance(env *Envelope, layout *HardwareLayout, clearanceM float64) PackagingReport {
	rep := PackagingReport{
		Pass:       true,
		ClearanceM: clearanceM,
		ClashIDs:   make(map[string]bool),
	}
	if layout == nil {
		return rep
	}

	if !isFinite(clearanceM) {
		iss := PackagingIssue{
			Kind:    IssueInvalidData,
			Message: fmt.Sprintf("non-finite clearance margin: %v", clearanceM),
		}
		rep.Issues = append(rep.Issues, iss)
		rep.Pass = false
		clearanceM = 0
	}

	type placedBox struct {
		itemID string
		idx    int
		bbox   math3d.BBox3
	}
	var allBoxes []placedBox

	hasEnvelopeGeom := env != nil && (len(env.Bodies) > 0 || len(env.Wings) > 0 || len(env.Bays) > 0)

	for _, it := range layout.Items {
		itemInvalid := !isFinite(it.PositionCAD.X) || !isFinite(it.PositionCAD.Y) || !isFinite(it.PositionCAD.Z) ||
			!isFinite(it.RotationDeg.X) || !isFinite(it.RotationDeg.Y) || !isFinite(it.RotationDeg.Z) ||
			!isFinite(it.LengthM) || !isFinite(it.WidthM) || !isFinite(it.HeightM) ||
			it.LengthM <= 0 || it.WidthM <= 0 || it.HeightM <= 0 ||
			!isFinite(it.DryMassKg) || it.DryMassKg < 0 ||
			!isFinite(it.FuelCapacityKg) || it.FuelCapacityKg < 0 ||
			!isFinite(it.PowerGenKW) || it.PowerGenKW < 0 ||
			!isFinite(it.PowerDrawKW) || it.PowerDrawKW < 0 ||
			!isFinite(it.CoolingCapKW) || it.CoolingCapKW < 0 ||
			!isFinite(it.HeatRejectKW) || it.HeatRejectKW < 0
		if itemInvalid {
			iss := PackagingIssue{
				Kind:    IssueInvalidData,
				ItemID:  it.ID,
				Message: fmt.Sprintf("item %q (%s) has non-finite or non-positive/negative physical properties", it.ID, it.Name),
			}
			rep.Issues = append(rep.Issues, iss)
			rep.ClashIDs[it.ID] = true
			rep.Pass = false
		}

		cnt := float64(it.InstanceCount())
		rep.PowerGenKW += it.PowerGenKW * cnt
		rep.PowerDrawKW += it.PowerDrawKW * cnt
		rep.CoolingCapKW += it.CoolingCapKW * cnt
		rep.HeatRejectKW += it.HeatRejectKW * cnt

		for bi, bb := range it.InstanceBBoxes() {
			allBoxes = append(allBoxes, placedBox{itemID: it.ID, idx: bi, bbox: bb})
		}

		if it.Mount == MountInternal && hasEnvelopeGeom {
			protrudes := false
			for _, corners := range it.InstanceOBBCorners() {
				for _, pt := range corners {
					if !pointInsideEnvelope(env, pt, clearanceM) {
						protrudes = true
						break
					}
				}
				if protrudes {
					break
				}
			}
			if protrudes {
				iss := PackagingIssue{
					Kind:    IssueProtrusion,
					ItemID:  it.ID,
					Message: fmt.Sprintf("internal item %q (%s) protrudes outside envelope (clearance %.3fm)", it.ID, it.Name, clearanceM),
				}
				rep.Protrusions = append(rep.Protrusions, iss)
				rep.Issues = append(rep.Issues, iss)
				rep.ClashIDs[it.ID] = true
				rep.Pass = false
			}
		}
	}

	for i := 0; i < len(allBoxes); i++ {
		for j := i + 1; j < len(allBoxes); j++ {
			a, b := allBoxes[i], allBoxes[j]
			vol := aabbOverlapVolume(a.bbox, b.bbox)
			if vol > 1e-6 {
				iss := PackagingIssue{
					Kind:         IssueClash,
					ItemID:       a.itemID,
					OtherItemID:  b.itemID,
					OverlapVolM3: vol,
					Message:      fmt.Sprintf("3D AABB clash between %q and %q (overlap %.4f m^3)", a.itemID, b.itemID, vol),
				}
				rep.Clashes = append(rep.Clashes, iss)
				rep.Issues = append(rep.Issues, iss)
				rep.ClashIDs[a.itemID] = true
				rep.ClashIDs[b.itemID] = true
				rep.Pass = false
			}
		}
	}

	rep.PowerMarginKW = rep.PowerGenKW - rep.PowerDrawKW
	if !isFinite(rep.PowerMarginKW) || rep.PowerMarginKW < -1e-6 {
		deficit := 0.0
		if isFinite(rep.PowerMarginKW) {
			deficit = -rep.PowerMarginKW
		}
		iss := PackagingIssue{
			Kind:      IssuePowerDeficit,
			DeficitKW: deficit,
			Message:   fmt.Sprintf("electrical power deficit: draw %.1f kW exceeds generation %.1f kW by %.1f kW", rep.PowerDrawKW, rep.PowerGenKW, deficit),
		}
		rep.Issues = append(rep.Issues, iss)
		rep.Pass = false
	}

	rep.ThermalMarginKW = rep.CoolingCapKW - rep.HeatRejectKW
	if !isFinite(rep.ThermalMarginKW) || rep.ThermalMarginKW < -1e-6 {
		deficit := 0.0
		if isFinite(rep.ThermalMarginKW) {
			deficit = -rep.ThermalMarginKW
		}
		iss := PackagingIssue{
			Kind:      IssueThermalDeficit,
			DeficitKW: deficit,
			Message:   fmt.Sprintf("thermal cooling deficit: heat rejection %.1f kW exceeds cooling capacity %.1f kW by %.1f kW", rep.HeatRejectKW, rep.CoolingCapKW, deficit),
		}
		rep.Issues = append(rep.Issues, iss)
		rep.Pass = false
	}

	return rep
}

func aabbOverlapVolume(a, b math3d.BBox3) float64 {
	dx := math.Min(a.Max.X, b.Max.X) - math.Max(a.Min.X, b.Min.X)
	if dx <= 0 {
		return 0
	}
	dy := math.Min(a.Max.Y, b.Max.Y) - math.Max(a.Min.Y, b.Min.Y)
	if dy <= 0 {
		return 0
	}
	dz := math.Min(a.Max.Z, b.Max.Z) - math.Max(a.Min.Z, b.Min.Z)
	if dz <= 0 {
		return 0
	}
	return dx * dy * dz
}

func pointInsideBay(bay BaySpec, pt math3d.Vec3, clearance float64) bool {
	return pt.X >= bay.MinCAD.X+clearance-1e-6 && pt.X <= bay.MaxCAD.X-clearance+1e-6 &&
		pt.Y >= bay.MinCAD.Y+clearance-1e-6 && pt.Y <= bay.MaxCAD.Y-clearance+1e-6 &&
		pt.Z >= bay.MinCAD.Z+clearance-1e-6 && pt.Z <= bay.MaxCAD.Z-clearance+1e-6
}

func pointInsideEnvelope(env *Envelope, pt math3d.Vec3, clearance float64) bool {
	for _, b := range env.Bodies {
		if pointInsideBody(b, pt, clearance) {
			return true
		}
	}
	for _, w := range env.Wings {
		if pointInsideSurface(w, pt, clearance) {
			return true
		}
	}
	for _, bay := range env.Bays {
		if pointInsideBay(bay, pt, clearance) {
			return true
		}
	}
	return false
}

func pointInsideSurface(w SurfaceEnvelope, pt math3d.Vec3, clearance float64) bool {
	if len(w.Sections) < 2 || w.Role == "vstab" || w.Role == "vtail" {
		return false
	}
	dy := pt.Y - w.OriginCAD.Y
	if w.Symmetric {
		dy = math.Abs(pt.Y) - w.OriginCAD.Y
	}
	if dy < -1e-6 {
		return false
	}

	sinD0, cosD0 := math.Sincos(w.Sections[0].Dihedral)
	xLE := w.OriginCAD.X
	yLE := w.Sections[0].SpanY * cosD0
	zLE := w.OriginCAD.Z + w.Sections[0].SpanY*sinD0
	for i := 0; i < len(w.Sections)-1; i++ {
		s0, s1 := w.Sections[i], w.Sections[i+1]
		sinD, cosD := math.Sincos(s1.Dihedral)
		if math.Abs(cosD) < 0.2 {
			return false
		}
		ds := s1.SpanY - s0.SpanY
		dxLE := ds*math.Tan(s1.SweepRad) + s1.SweepFrac*(s0.Chord-s1.Chord)
		dySeg := ds * cosD
		dzLE := ds * sinD

		if dy >= yLE-1e-9 && dy <= yLE+dySeg+1e-9 {
			t := 0.0
			if math.Abs(dySeg) > 1e-9 {
				t = (dy - yLE) / dySeg
			}
			x0 := xLE + t*dxLE
			z0 := zLE + t*dzLE
			chord := s0.Chord + t*(s1.Chord-s0.Chord)
			if chord <= 2*clearance {
				return false
			}
			u := (pt.X - x0) / chord
			if u < clearance/chord || u > 1.0-clearance/chord {
				return false
			}
			tc := surfaceThickRatio(s0)
			halfT := 0.5*chord*tc*4.0*u*(1.0-u) - clearance
			if halfT <= 0 {
				return false
			}
			return math.Abs(pt.Z-z0) <= halfT
		}
		xLE += dxLE
		yLE += dySeg
		zLE += dzLE
	}
	return false
}

func surfaceThickRatio(sec SurfaceSection) float64 {
	if isFinite(sec.ThickMax) && sec.ThickMax > 0.01 && sec.ThickMax < 0.40 {
		return sec.ThickMax
	}
	code := strings.TrimSpace(sec.AirfoilCode)
	if len(code) >= 2 {
		d1, d0 := code[len(code)-2], code[len(code)-1]
		if d1 >= '0' && d1 <= '9' && d0 >= '0' && d0 <= '9' {
			val := float64((d1-'0')*10+(d0-'0')) / 100.0
			if val >= 0.03 && val <= 0.30 {
				return val
			}
		}
	}
	return 0.10
}

// CGEnvelopePoint captures total mass and CG at a specific mission fuel fraction.
type CGEnvelopePoint struct {
	FuelFraction float64     `json:"fuel_fraction"`
	TotalMassKg  float64     `json:"total_mass_kg"`
	CG           math3d.Vec3 `json:"cg"`
}

// BuiltUpMassReport contains the complete built-up mass breakdown, CG,
// parallel-axis inertia tensor (about vehicle CG), and 5-point CG travel envelope.
type BuiltUpMassReport struct {
	MaterialID          string            `json:"material_id"`
	MaterialDensityKgM3 float64           `json:"material_density_kg_m3"`
	WettedAreaM2        float64           `json:"wetted_area_m2"`
	AirframeStructKg    float64           `json:"airframe_struct_kg"`
	HardwareDryKg       float64           `json:"hardware_dry_kg"`
	FuelMassKg          float64           `json:"fuel_mass_kg"`
	OEWKg               float64           `json:"oew_kg"`
	TotalMassKg         float64           `json:"total_mass_kg"`
	CG                  math3d.Vec3       `json:"cg"`
	Ixx                 float64           `json:"ixx"`
	Iyy                 float64           `json:"iyy"`
	Izz                 float64           `json:"izz"`
	Ixz                 float64           `json:"ixz"`
	PotatoEnvelope      []CGEnvelopePoint `json:"potato_envelope"`
	CGShiftM            float64           `json:"cg_shift_m"`
	ForwardCGX          float64           `json:"forward_cg_x"`
	AftCGX              float64           `json:"aft_cg_x"`
}

type massElement struct {
	massKg     float64
	cg         math3d.Vec3
	lx, ly, lz float64
}

func estimateBodyWetAreaAndBBox(b BodyEnvelope) (float64, math3d.BBox3) {
	bb := math3d.EmptyBBox3()
	if len(b.Sections) < 2 {
		return 0, bb
	}
	var area float64
	for i := 0; i < len(b.Sections); i++ {
		s := b.Sections[i]
		x := b.OriginCAD.X + s.StationX
		hw, hh := 0.5*math.Abs(s.Width), 0.5*math.Abs(s.Height)
		cz := b.OriginCAD.Z + s.CenterZ
		bb.Expand(math3d.Vec3{X: x, Y: b.OriginCAD.Y - hw, Z: cz - hh})
		bb.Expand(math3d.Vec3{X: x, Y: b.OriginCAD.Y + hw, Z: cz + hh})
		if i > 0 {
			p := b.Sections[i-1]
			dx := math.Abs(s.StationX - p.StationX)
			p0 := math.Pi * (0.5*(math.Abs(p.Width)+math.Abs(p.Height)) + 0.15*math.Abs(p.Width-p.Height))
			p1 := math.Pi * (0.5*(math.Abs(s.Width)+math.Abs(s.Height)) + 0.15*math.Abs(s.Width-s.Height))
			area += 0.5 * (p0 + p1) * dx
		}
	}
	return area, bb
}

func estimateSurfaceWetAreaAndBBox(w SurfaceEnvelope) (float64, math3d.BBox3, float64) {
	bb := math3d.EmptyBBox3()
	if len(w.Sections) < 2 {
		return 0, bb, 0
	}
	var area, totalSpan float64
	for i := 1; i < len(w.Sections); i++ {
		s0, s1 := w.Sections[i-1], w.Sections[i]
		ds := math.Abs(s1.SpanY - s0.SpanY)
		totalSpan += ds
		area += 2.04 * 0.5 * (s0.Chord + s1.Chord) * ds
	}
	if w.Symmetric {
		area *= 2.0
		totalSpan *= 2.0
	}
	for _, s := range w.Sections {
		x := w.OriginCAD.X + s.OffsetCAD.X
		y := w.OriginCAD.Y + s.SpanY + s.OffsetCAD.Y
		z := w.OriginCAD.Z + s.OffsetCAD.Z
		bb.Expand(math3d.Vec3{X: x, Y: y, Z: z})
		bb.Expand(math3d.Vec3{X: x + s.Chord, Y: y, Z: z})
		if w.Symmetric {
			bb.Expand(math3d.Vec3{X: x, Y: -y, Z: z})
		}
	}
	return area, bb, totalSpan
}

// ComputeBuiltUpMass computes structural mass from envelope wetted area + material
// density, combined with every placed HardwareItem (honoring Symmetric doubling
// and FuelFraction), parallel-axis inertia tensor, and a 5-point CG Travel Envelope.
func ComputeBuiltUpMass(env *Envelope, layout *HardwareLayout, matID string) BuiltUpMassReport {
	mat, ok := materials.Lookup(matID)
	if !ok {
		cls := ""
		if env != nil {
			cls = env.Classification
		}
		mat = materials.DefaultForComponent("fuselage", cls)
	}
	if mat.DensityKgM3 <= 0 {
		mat.DensityKgM3 = 2780.0
	}

	nLimit := 3.8
	if env != nil && env.NLimitPos > 1.0 {
		nLimit = env.NLimitPos
	}
	eqThickM := 0.0045 + 0.00075*nLimit

	var structElements []massElement
	var totalWetArea float64
	var airframeMass float64

	if env != nil {
		for _, b := range env.Bodies {
			wetArea, bb := estimateBodyWetAreaAndBBox(b)
			if wetArea <= 0 {
				continue
			}
			totalWetArea += wetArea
			thickM := eqThickM
			if b.WallThicknessMM > 0 {
				thickM = clampFloat(b.WallThicknessMM/1000.0, 0.0005, 0.25)
			}
			mass := wetArea * thickM * mat.DensityKgM3
			airframeMass += mass
			c := math3d.Vec3{
				X: 0.5 * (bb.Min.X + bb.Max.X),
				Y: 0.5 * (bb.Min.Y + bb.Max.Y),
				Z: 0.5 * (bb.Min.Z + bb.Max.Z),
			}
			structElements = append(structElements, massElement{
				massKg: mass,
				cg:     c,
				lx:     math.Max(bb.Max.X-bb.Min.X, 0.2),
				ly:     math.Max(bb.Max.Y-bb.Min.Y, 0.2),
				lz:     math.Max(bb.Max.Z-bb.Min.Z, 0.2),
			})
		}
		for _, w := range env.Wings {
			wetArea, bb, span := estimateSurfaceWetAreaAndBBox(w)
			if wetArea <= 0 {
				continue
			}
			totalWetArea += wetArea
			wingThickM := eqThickM * 1.15
			if w.SkinThicknessMM > 0 {
				wingThickM = clampFloat(w.SkinThicknessMM/1000.0, 0.0005, 0.25) * 1.15
			}
			mass := wetArea * wingThickM * mat.DensityKgM3
			airframeMass += mass
			c := math3d.Vec3{
				X: 0.5 * (bb.Min.X + bb.Max.X),
				Y: 0.0,
				Z: 0.5 * (bb.Min.Z + bb.Max.Z),
			}
			if !w.Symmetric {
				c.Y = 0.5 * (bb.Min.Y + bb.Max.Y)
			}
			structElements = append(structElements, massElement{
				massKg: mass,
				cg:     c,
				lx:     math.Max(bb.Max.X-bb.Min.X, 0.2),
				ly:     math.Max(span, 0.2),
				lz:     math.Max(bb.Max.Z-bb.Min.Z, 0.1),
			})
		}
	}

	if airframeMass <= 0 && env != nil && len(env.MassItems) > 0 {
		for _, mi := range env.MassItems {
			mKg := sanitizeNonNeg(mi.MassKg) * 0.45
			airframeMass += mKg
			structElements = append(structElements, massElement{
				massKg: mKg, cg: mi.CGCAD, lx: 2.0, ly: 2.0, lz: 1.0,
			})
		}
	}

	evalAtFuel := func(fuelOverride float64) (hwDry, fuelKg, totalKg float64, cg math3d.Vec3, ixx, iyy, izz, ixz float64) {
		elems := make([]massElement, 0, len(structElements)+16)
		elems = append(elems, structElements...)

		if layout != nil {
			for _, it := range layout.Items {
				centers := it.InstanceCenters()
				ff := fuelOverride
				if !isFinite(ff) || ff < 0 {
					ff = it.FuelFraction
				}
				ff = clampFloat(ff, 0, 1)
				dryMass := sanitizeNonNeg(it.DryMassKg)
				fuelCap := sanitizeNonNeg(it.FuelCapacityKg)
				lx := math.Max(sanitizeNonNeg(it.LengthM), 0.05)
				ly := math.Max(sanitizeNonNeg(it.WidthM), 0.05)
				lz := math.Max(sanitizeNonNeg(it.HeightM), 0.05)
				if it.RotationDeg.X != 0 || it.RotationDeg.Y != 0 || it.RotationDeg.Z != 0 {
					if bbs := it.RotatedAABB(); len(bbs) > 0 {
						lx = math.Max(bbs[0].Max.X-bbs[0].Min.X, 0.05)
						ly = math.Max(bbs[0].Max.Y-bbs[0].Min.Y, 0.05)
						lz = math.Max(bbs[0].Max.Z-bbs[0].Min.Z, 0.05)
					}
				}
				for _, c := range centers {
					if !isFinite(c.X) || !isFinite(c.Y) || !isFinite(c.Z) {
						continue
					}
					hwDry += dryMass
					fMass := fuelCap * ff
					fuelKg += fMass
					mTot := dryMass + fMass
					if mTot > 0 {
						elems = append(elems, massElement{massKg: mTot, cg: c, lx: lx, ly: ly, lz: lz})
					}
				}
			}
		}

		for _, e := range elems {
			totalKg += e.massKg
		}
		if !isFinite(totalKg) || totalKg <= 1e-9 {
			return
		}
		var sumPos math3d.Vec3
		for _, e := range elems {
			sumPos = sumPos.Add(e.cg.Scale(e.massKg))
		}
		cg = sumPos.Scale(1.0 / totalKg)

		for _, e := range elems {
			dx, dy, dz := e.cg.X-cg.X, e.cg.Y-cg.Y, e.cg.Z-cg.Z
			ixx += (e.massKg/12.0)*(e.ly*e.ly+e.lz*e.lz) + e.massKg*(dy*dy+dz*dz)
			iyy += (e.massKg/12.0)*(e.lx*e.lx+e.lz*e.lz) + e.massKg*(dx*dx+dz*dz)
			izz += (e.massKg/12.0)*(e.lx*e.lx+e.ly*e.ly) + e.massKg*(dx*dx+dy*dy)
			ixz += e.massKg * dx * dz
		}
		return
	}

	nominalFrac := -1.0
	if layout != nil && isFinite(layout.FuelFraction) && layout.FuelFraction >= 0 && layout.FuelFraction <= 1.0 {
		nominalFrac = layout.FuelFraction
	}
	hwDry, fuelKg, totalKg, cg, ixx, iyy, izz, ixz := evalAtFuel(nominalFrac)

	fracs := [5]float64{0.0, 0.25, 0.50, 0.75, 1.0}
	envelope := make([]CGEnvelopePoint, 5)
	fwdX, aftX := math.Inf(1), math.Inf(-1)
	for i, ff := range fracs {
		_, _, mTot, ptCG, _, _, _, _ := evalAtFuel(ff)
		envelope[i] = CGEnvelopePoint{FuelFraction: ff, TotalMassKg: mTot, CG: ptCG}
		if ptCG.X < fwdX {
			fwdX = ptCG.X
		}
		if ptCG.X > aftX {
			aftX = ptCG.X
		}
	}
	if math.IsInf(fwdX, 1) {
		fwdX, aftX = 0, 0
	}

	return BuiltUpMassReport{
		MaterialID:          mat.ID,
		MaterialDensityKgM3: mat.DensityKgM3,
		WettedAreaM2:        totalWetArea,
		AirframeStructKg:    airframeMass,
		HardwareDryKg:       hwDry,
		FuelMassKg:          fuelKg,
		OEWKg:               airframeMass + hwDry,
		TotalMassKg:         totalKg,
		CG:                  cg,
		Ixx:                 ixx,
		Iyy:                 iyy,
		Izz:                 izz,
		Ixz:                 ixz,
		PotatoEnvelope:      envelope,
		CGShiftM:            aftX - fwdX,
		ForwardCGX:          fwdX,
		AftCGX:              aftX,
	}
}

// CoupledAeroPropDeltas summarizes drag, wave drag, RCS, thrust-line moment,
// installed T/W, and nose radome aperture deltas produced by hardware packaging.
type CoupledAeroPropDeltas struct {
	Mach                 float64  `json:"mach"`
	DeltaCD0             float64  `json:"delta_cd0"`
	DeltaCDWave          float64  `json:"delta_cd_wave"`
	DeltaRCSdB           float64  `json:"delta_rcs_db"`
	DeltaCmThrust        float64  `json:"delta_cm_thrust"`
	TotalThrustSLkN      float64  `json:"total_thrust_sl_kn"`
	InstalledTWR         float64  `json:"installed_twr"`
	RadomeMaxTRM         int      `json:"radome_max_trm"`
	InletRecoveryEta     float64  `json:"inlet_recovery_eta"`
	InstalledThrustScale float64  `json:"installed_thrust_scale"`
	TSFCFactor           float64  `json:"tsfc_factor"`
	PlumbingSummary      []string `json:"plumbing_summary,omitempty"`
	Summary              []string `json:"summary"`
}

// ComputeCoupledDeltas computes coupled drag, transonic external-store wave drag,
// RCS penalties, thrust-line pitching moment, installed T/W, and nose radome TRM capacity.
func ComputeCoupledDeltas(env *Envelope, layout *HardwareLayout, mach float64) CoupledAeroPropDeltas {
	if !isFinite(mach) || mach < 0 {
		mach = 0
	}
	sRef, cRef := 25.0, 3.0
	var mrc math3d.Vec3
	if env != nil {
		if env.SRef > 0.1 {
			sRef = env.SRef
		}
		if env.CRef > 0.1 {
			cRef = env.CRef
		}
		mrc = env.MRCCAD
	}

	massRep := ComputeBuiltUpMass(env, layout, "")
	if massRep.TotalMassKg > 1.0 && mrc.NormSq() == 0 {
		mrc = massRep.CG
	}

	var deltaCD0, extFrontalArea, deltaRCS, totalThrustKN, thrustPitchMomentNm float64
	extStoreCount := 0

	if layout != nil {
		for _, it := range layout.Items {
			cnt := float64(it.InstanceCount())
			if it.DragAreaM2 > 0 {
				scale := 1.0
				if it.Category == CategoryInletNozzle && mach > 0.85 {
					scale = 1.0 + 0.35*math.Min(mach-0.85, 1.2)
				}
				deltaCD0 += (it.DragAreaM2 * cnt * scale) / sRef
			}
			if it.Mount == MountExternal {
				extStoreCount += it.InstanceCount()
				extFrontalArea += (math.Pi * 0.25) * it.WidthM * it.HeightM * cnt
			}
			if it.RCSBoostDBsm > 0 {
				deltaRCS += it.RCSBoostDBsm * cnt
			}
			if it.ThrustSLkN > 0 {
				tN := it.ThrustSLkN * 1000.0 * cnt
				totalThrustKN += it.ThrustSLkN * cnt
				thrustPitchMomentNm += tN * (mrc.Z - it.PositionCAD.Z)
			}
		}
	}

	var deltaCDWave float64
	if extFrontalArea > 0 && mach > 0.72 {
		var kWave float64
		if mach <= 1.10 {
			u := (mach - 0.72) / (1.10 - 0.72)
			kWave = 0.55 * u * u * (3.0 - 2.0*u)
		} else {
			kWave = 0.55 / math.Sqrt(1.0+0.6*(mach-1.10))
		}
		deltaCDWave = kWave * (extFrontalArea / sRef)
	}

	plumbing := ComputePropulsionPlumbing(env, layout, mach)
	if plumbing.AirBreathingCount > 0 {
		totalThrustKN *= plumbing.InstalledThrustScale
		thrustPitchMomentNm *= plumbing.InstalledThrustScale
	}

	vRef := math.Max(mach*340.294, 80.0)
	qRef := 0.5 * 1.225 * vRef * vRef
	deltaCmThrust := thrustPitchMomentNm / (qRef * sRef * cRef)

	var twr float64
	if massRep.TotalMassKg > 1.0 {
		twr = (totalThrustKN * 1000.0) / (massRep.TotalMassKg * 9.80665)
	}
	radomeTRM := estimateRadomeMaxTRM(env)

	summary := []string{
		fmt.Sprintf("Installed Thrust: %.1f kN SL (T/W = %.2f at %.0f kg)", totalThrustKN, twr, massRep.TotalMassKg),
		fmt.Sprintf("Drag Deltas (M=%.2f): dCD0 = +%.5f, dCD_wave = +%.5f (%d ext stores)", mach, deltaCD0, deltaCDWave, extStoreCount),
		fmt.Sprintf("Signature & Trim: dRCS = +%.1f dB, dCm_thrust = %+.5f", deltaRCS, deltaCmThrust),
		fmt.Sprintf("Nose Radome Capacity: ~%d X-band AESA T/R modules", radomeTRM),
	}
	if plumbing.AirBreathingCount > 0 {
		summary = append(summary, fmt.Sprintf(
			"Inlet Breathing: eta_R=%.3f, ThrustScale=%.3f, TSFC=%.3fx",
			plumbing.InletRecoveryEta,
			plumbing.InstalledThrustScale,
			plumbing.TSFCFactor,
		))
	}

	return CoupledAeroPropDeltas{
		Mach:                 mach,
		DeltaCD0:             deltaCD0,
		DeltaCDWave:          deltaCDWave,
		DeltaRCSdB:           deltaRCS,
		DeltaCmThrust:        deltaCmThrust,
		TotalThrustSLkN:      totalThrustKN,
		InstalledTWR:         twr,
		RadomeMaxTRM:         radomeTRM,
		InletRecoveryEta:     plumbing.InletRecoveryEta,
		InstalledThrustScale: plumbing.InstalledThrustScale,
		TSFCFactor:           plumbing.TSFCFactor,
		PlumbingSummary:      plumbing.Summary,
		Summary:              summary,
	}
}

func estimateRadomeMaxTRM(env *Envelope) int {
	f, x0, _, fLen, ok := primaryBodyBounds(env)
	if !ok || fLen < 1.0 {
		return 0
	}
	ev := evalBodyAt(f, x0+0.12*fLen)
	if !ev.valid {
		return 0
	}
	dia := 0.75 * 2.0 * math.Min(ev.halfW, ev.halfH)
	if dia <= 0.15 {
		return 0
	}
	trm := int(math.Round(math.Pi * 0.25 * dia * dia * 3200.0))
	if trm > 4000 {
		trm = 4000
	}
	return trm
}
