// Package mass implements Class I/II weight estimation, exact parallel-axis
// 3x3 inertia tensor composition, SAWE-style mass group aggregation, multi-tank
// fluid burn sequencing & CG travel, retractable/jettisonable items, and
// automated CG Envelope ("potato plot") generation.
package mass

import (
	"errors"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/coord"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// VehicleClass selects Class I/II regression correlations.
type VehicleClass string

const (
	ClassFighter   VehicleClass = "fighter"
	ClassTransport VehicleClass = "transport"
	ClassGA        VehicleClass = "ga"
	ClassUAV       VehicleClass = "uav"
)

// ClassISizingInput drives the iterative Raymer Class I weight convergence loop.
type ClassISizingInput struct {
	Class         VehicleClass `json:"class"`
	CrewKg        float64      `json:"crew_kg"`
	PayloadKg     float64      `json:"payload_kg"`
	FuelFraction  float64      `json:"fuel_fraction"`
	VariableSweep bool         `json:"variable_sweep"`
}

// ClassISizingResult holds converged MTOW, empty weight, and fuel weight.
type ClassISizingResult struct {
	MTOWKg     float64 `json:"mtow_kg"`
	EmptyKg    float64 `json:"empty_kg"`
	FuelKg     float64 `json:"fuel_kg"`
	EmptyFrac  float64 `json:"empty_frac"`
	Iterations int     `json:"iterations"`
	Converged  bool    `json:"converged"`
}

// SolveClassI runs Raymer's iterative empty-weight fraction regression (SI internal).
func SolveClassI(in ClassISizingInput) (ClassISizingResult, error) {
	if math.IsNaN(in.FuelFraction) || math.IsInf(in.FuelFraction, 0) || in.FuelFraction <= 0 || in.FuelFraction >= 0.85 {
		return ClassISizingResult{}, errors.New("mass: invalid fuel fraction")
	}
	if math.IsNaN(in.CrewKg) || math.IsInf(in.CrewKg, 0) || in.CrewKg < 0 ||
		math.IsNaN(in.PayloadKg) || math.IsInf(in.PayloadKg, 0) || in.PayloadKg < 0 ||
		in.CrewKg+in.PayloadKg <= 0 {
		return ClassISizingResult{}, errors.New("mass: invalid non-finite or non-positive crew/payload mass")
	}
	var a, c float64
	switch in.Class {
	case ClassFighter:
		a, c = 2.34, -0.13
	case ClassTransport:
		a, c = 1.02, -0.06
	case ClassUAV:
		a, c = 1.67, -0.09
	default:
		a, c = 2.36, -0.18
	}
	kvs := 1.0
	if in.VariableSweep {
		kvs = 1.04
	}
	const kgToLb = 2.20462262185
	wFixLb := (in.CrewKg + in.PayloadKg) * kgToLb
	w0Lb := math.Max(wFixLb*6.0, 20000.0)
	var weFrac float64
	converged := false
	iters := 0
	for i := 1; i <= 100; i++ {
		iters = i
		weFrac = a * math.Pow(w0Lb, c) * kvs
		denom := 1.0 - in.FuelFraction - weFrac
		if denom <= 0.005 {
			return ClassISizingResult{}, errors.New("mass: Class I sizing diverged (fuel+empty >= 1)")
		}
		wNext := wFixLb / denom
		if math.Abs(wNext-w0Lb)/w0Lb < 1e-7 {
			w0Lb = wNext
			converged = true
			break
		}
		w0Lb = 0.5*w0Lb + 0.5*wNext
	}
	mtowKg := w0Lb / kgToLb
	return ClassISizingResult{
		MTOWKg:     mtowKg,
		EmptyKg:    mtowKg * weFrac,
		FuelKg:     mtowKg * in.FuelFraction,
		EmptyFrac:  weFrac,
		Iterations: iters,
		Converged:  converged,
	}, nil
}

// ClassIIInput provides geometric & load parameters for Raymer/Nicolai Class II regressions.
type ClassIIInput struct {
	Class           VehicleClass `json:"class"`
	DesignGrossKg   float64      `json:"design_gross_kg"`
	UltimateNz      float64      `json:"ultimate_nz"`
	WingAreaM2      float64      `json:"wing_area_m2"`
	AspectRatio     float64      `json:"aspect_ratio"`
	TaperRatio      float64      `json:"taper_ratio"`
	ThicknessRatio  float64      `json:"thickness_ratio"`
	SweepQtrRad     float64      `json:"sweep_qtr_rad"`
	HTailAreaM2     float64      `json:"htail_area_m2"`
	VTailAreaM2     float64      `json:"vtail_area_m2"`
	FuselageLenM    float64      `json:"fuselage_len_m"`
	FuselageWetM2   float64      `json:"fuselage_wet_m2"`
	NumEngines      int          `json:"num_engines"`
	EngineDryKg     float64      `json:"engine_dry_kg"`
	CompositeFactor float64      `json:"composite_factor"`
}

// ClassIIBreakdown contains component-level estimated masses [kg].
type ClassIIBreakdown struct {
	WingKg        float64 `json:"wing_kg"`
	HTailKg       float64 `json:"htail_kg"`
	VTailKg       float64 `json:"vtail_kg"`
	FuselageKg    float64 `json:"fuselage_kg"`
	LandingGearKg float64 `json:"landing_gear_kg"`
	PropulsionKg  float64 `json:"propulsion_kg"`
	SystemsKg     float64 `json:"systems_kg"`
	TotalEmptyKg  float64 `json:"total_empty_kg"`
}

// EstimateClassII computes component weights using Raymer Ch. 15 regressions (SI in/out).
func EstimateClassII(in ClassIIInput) ClassIIBreakdown {
	const (
		kgToLb  = 2.20462262185
		m2ToFt2 = 10.7639104167
		mToFt   = 3.28083989501
	)
	kComp := in.CompositeFactor
	if kComp <= 0 {
		kComp = 1.0
	}
	wDg := math.Max(in.DesignGrossKg*kgToLb, 500.0)
	nz := math.Max(in.UltimateNz, 3.75)
	sW := math.Max(in.WingAreaM2*m2ToFt2, 10.0)
	ar := math.Max(in.AspectRatio, 1.5)
	lam := math.Max(in.TaperRatio, 0.1)
	tc := math.Max(in.ThicknessRatio, 0.03)
	cSw := math.Max(math.Cos(in.SweepQtrRad), 0.35)

	var wWingLb, wFusLb float64
	if in.Class == ClassFighter {
		wWingLb = 0.0103 * math.Pow(wDg*nz, 0.5) * math.Pow(sW, 0.622) * math.Pow(ar, 0.785) *
			math.Pow(tc, -0.4) * math.Pow(1.0+lam, 0.05) * math.Pow(cSw, -1.0) * kComp
		wFusLb = 0.499 * math.Pow(wDg, 0.35) * math.Pow(nz, 0.25) * math.Pow(math.Max(in.FuselageLenM*mToFt, 10), 0.5) *
			math.Pow(math.Max(in.FuselageWetM2*m2ToFt2, 20), 0.55) * kComp
	} else {
		wWingLb = 0.0051 * math.Pow(wDg*nz, 0.557) * math.Pow(sW, 0.649) * math.Pow(ar, 0.5) *
			math.Pow(tc, -0.4) * math.Pow(1.0+lam, 0.1) * math.Pow(cSw, -1.0) * kComp
		wFusLb = 0.328 * math.Pow(wDg*nz, 0.5) * math.Pow(math.Max(in.FuselageLenM*mToFt, 10), 0.25) *
			math.Pow(math.Max(in.FuselageWetM2*m2ToFt2, 20), 0.302) * kComp
	}
	wHTLb := 2.6 * math.Max(in.HTailAreaM2*m2ToFt2, 0) * kComp
	wVTLb := 2.8 * math.Max(in.VTailAreaM2*m2ToFt2, 0) * kComp
	wGearLb := 0.043 * wDg
	wPropKg := float64(max(in.NumEngines, 1)) * in.EngineDryKg * 1.32
	wSysKg := 0.11 * in.DesignGrossKg

	b := ClassIIBreakdown{
		WingKg:        wWingLb / kgToLb,
		HTailKg:       wHTLb / kgToLb,
		VTailKg:       wVTLb / kgToLb,
		FuselageKg:    wFusLb / kgToLb,
		LandingGearKg: wGearLb / kgToLb,
		PropulsionKg:  wPropKg,
		SystemsKg:     wSysKg,
	}
	b.TotalEmptyKg = b.WingKg + b.HTailKg + b.VTailKg + b.FuselageKg + b.LandingGearKg + b.PropulsionKg + b.SystemsKg
	return b
}

// BoxInertia returns the local principal inertia tensor of a uniform solid box
// of mass massKg and side lengths dims (Lx, Ly, Lz) in meters.
func BoxInertia(massKg float64, dims math3d.Vec3) math3d.Mat3 {
	if massKg <= 0 {
		return math3d.Mat3{}
	}
	lx, ly, lz := dims.X, dims.Y, dims.Z
	return math3d.Mat3{
		massKg * (ly*ly + lz*lz) / 12.0, 0, 0,
		0, massKg * (lx*lx + lz*lz) / 12.0, 0,
		0, 0, massKg * (lx*lx + ly*ly) / 12.0,
	}
}

// CylinderInertiaX returns the local principal inertia tensor of a uniform
// solid cylinder aligned along the X axis with massKg, radiusM, and lengthM.
func CylinderInertiaX(massKg, radiusM, lengthM float64) math3d.Mat3 {
	if massKg <= 0 {
		return math3d.Mat3{}
	}
	ixx := 0.5 * massKg * radiusM * radiusM
	it := massKg * (3.0*radiusM*radiusM + lengthM*lengthM) / 12.0
	return math3d.Mat3{
		ixx, 0, 0,
		0, it, 0,
		0, 0, it,
	}
}

// MassItem represents one rigid or dynamic mass contributor in CAD coordinates.
type MassItem struct {
	ID           string      `json:"id"`
	Category     string      `json:"category"` // SAWE group: "structure", "propulsion", "systems", "payload", "store", "gear", "fuel"
	MassKg       float64     `json:"mass_kg"`
	PosCAD       math3d.Vec3 `json:"pos_cad"`
	PosRetracted math3d.Vec3 `json:"pos_retracted_cad,omitempty"`
	LocalI       math3d.Mat3 `json:"local_i_kgm2"`
	Active       bool        `json:"active"`
	Retractable  bool        `json:"retractable"`
	Jettisonable bool        `json:"jettisonable"`
}

// FuelTank defines a single fluid/fuel tank with burn priority and fill-level CG shift.
type FuelTank struct {
	ID          string      `json:"id"`
	CapacityKg  float64     `json:"capacity_kg"`
	CurrentKg   float64     `json:"current_kg"`
	Priority    int         `json:"priority"`
	CGFullCAD   math3d.Vec3 `json:"cg_full_cad"`
	CGEmptyCAD  math3d.Vec3 `json:"cg_empty_cad"`
	DimensionsM math3d.Vec3 `json:"dimensions_m"`
}

// InertiaState is the instantaneous composite rigid-body mass & inertia snapshot in Body FRD.
type InertiaState struct {
	MassKg    float64            `json:"mass_kg"`
	CGCAD     math3d.Vec3        `json:"cg_cad"`
	CGPctMAC  float64            `json:"cg_pct_mac"`
	I         math3d.Mat3        `json:"i_body_kgm2"`
	IInv      math3d.Mat3        `json:"-"`
	FuelKg    float64            `json:"fuel_kg"`
	PayloadKg float64            `json:"payload_kg"`
	ByGroupKg map[string]float64 `json:"by_group_kg,omitempty"`
}

// MassModel manages dynamic mass properties, fuel burn sequencing, gear retraction, and store jettison.
type MassModel struct {
	Items     []MassItem
	Tanks     []FuelTank
	MAC       float64
	LEMACXCAD float64
	GearPos   float64 // 0=retracted, 1=extended
}

// Compute evaluates exact composite mass, 3D CG (CAD), SAWE group totals, and
// full 3x3 parallel-axis inertia tensor (Body FRD).
func (m *MassModel) Compute() (InertiaState, error) {
	var totalM, fuelM, payM float64
	var cgSum math3d.Vec3
	byGroup := make(map[string]float64, 8)

	for _, it := range m.Items {
		if !it.Active || it.MassKg <= 0 {
			continue
		}
		pos := it.PosCAD
		if it.Retractable {
			pos = it.PosRetracted.Lerp(it.PosCAD, m.GearPos)
		}
		totalM += it.MassKg
		cgSum = cgSum.Add(pos.Scale(it.MassKg))
		grp := it.Category
		if grp == "" {
			grp = "uncategorized"
		}
		byGroup[grp] += it.MassKg
		if it.Category == "payload" || it.Category == "store" {
			payM += it.MassKg
		}
	}
	for _, tk := range m.Tanks {
		if tk.CurrentKg <= 0 {
			continue
		}
		frac := math.Max(0, math.Min(1, tk.CurrentKg/math.Max(tk.CapacityKg, 1e-6)))
		pos := tk.CGEmptyCAD.Lerp(tk.CGFullCAD, frac)
		totalM += tk.CurrentKg
		fuelM += tk.CurrentKg
		byGroup["fuel"] += tk.CurrentKg
		cgSum = cgSum.Add(pos.Scale(tk.CurrentKg))
	}
	if totalM <= 0 {
		return InertiaState{}, errors.New("mass: total assembly mass <= 0")
	}
	cgCAD := cgSum.Scale(1.0 / totalM)

	var iTot math3d.Mat3
	addParallelAxis := func(massKg float64, posCAD math3d.Vec3, iLoc math3d.Mat3) {
		d := coord.CADToBodyPoint(posCAD, cgCAD)
		dSq := d.NormSq()
		pa := math3d.Mat3{
			massKg * (dSq - d.X*d.X), -massKg * d.X * d.Y, -massKg * d.X * d.Z,
			-massKg * d.Y * d.X, massKg * (dSq - d.Y*d.Y), -massKg * d.Y * d.Z,
			-massKg * d.Z * d.X, -massKg * d.Z * d.Y, massKg * (dSq - d.Z*d.Z),
		}
		iTot = iTot.Add(iLoc).Add(pa)
	}

	for _, it := range m.Items {
		if !it.Active || it.MassKg <= 0 {
			continue
		}
		pos := it.PosCAD
		if it.Retractable {
			pos = it.PosRetracted.Lerp(it.PosCAD, m.GearPos)
		}
		addParallelAxis(it.MassKg, pos, it.LocalI)
	}
	for _, tk := range m.Tanks {
		if tk.CurrentKg <= 0 {
			continue
		}
		frac := math.Max(0, math.Min(1, tk.CurrentKg/math.Max(tk.CapacityKg, 1e-6)))
		pos := tk.CGEmptyCAD.Lerp(tk.CGFullCAD, frac)
		iLoc := BoxInertia(tk.CurrentKg, math3d.Vec3{X: tk.DimensionsM.X, Y: tk.DimensionsM.Y, Z: tk.DimensionsM.Z * frac})
		addParallelAxis(tk.CurrentKg, pos, iLoc)
	}

	iInv, err := iTot.Inv()
	if err != nil {
		refLen := math.Max(m.MAC, 1.0)
		floorI := 0.05 * totalM * refLen * refLen
		if iTot[0] < floorI {
			iTot[0] = floorI
		}
		if iTot[4] < floorI {
			iTot[4] = floorI
		}
		if iTot[8] < floorI {
			iTot[8] = floorI
		}
		iInv, err = iTot.Inv()
		if err != nil {
			return InertiaState{MassKg: totalM, CGCAD: cgCAD, I: iTot, FuelKg: fuelM, PayloadKg: payM, ByGroupKg: byGroup}, err
		}
	}
	pctMAC := 0.0
	if m.MAC > 1e-6 {
		pctMAC = 100.0 * (cgCAD.X - m.LEMACXCAD) / m.MAC
	}
	return InertiaState{
		MassKg:    totalM,
		CGCAD:     cgCAD,
		CGPctMAC:  pctMAC,
		I:         iTot,
		IInv:      iInv,
		FuelKg:    fuelM,
		PayloadKg: payM,
		ByGroupKg: byGroup,
	}, nil
}

// BurnFuel deducts deltaFuelKg according to tank Priority order (lowest priority number first).
func (m *MassModel) BurnFuel(deltaFuelKg float64) float64 {
	if deltaFuelKg <= 0 {
		return 0
	}
	rem := deltaFuelKg
	for rem > 1e-9 {
		minPrio := math.MaxInt
		for _, tk := range m.Tanks {
			if tk.CurrentKg > 1e-9 && tk.Priority < minPrio {
				minPrio = tk.Priority
			}
		}
		if minPrio == math.MaxInt {
			break
		}
		var avail float64
		for _, tk := range m.Tanks {
			if tk.Priority == minPrio && tk.CurrentKg > 0 {
				avail += tk.CurrentKg
			}
		}
		if avail <= 0 {
			break
		}
		burn := math.Min(rem, avail)
		scale := burn / avail
		for i := range m.Tanks {
			if m.Tanks[i].Priority == minPrio && m.Tanks[i].CurrentKg > 0 {
				m.Tanks[i].CurrentKg = math.Max(0, m.Tanks[i].CurrentKg*(1.0-scale))
			}
		}
		rem -= burn
	}
	return deltaFuelKg - rem
}

// JettisonStore deactivates a jettisonable store/payload item by ID.
func (m *MassModel) JettisonStore(id string) bool {
	for i := range m.Items {
		if m.Items[i].ID == id && m.Items[i].Jettisonable && m.Items[i].Active {
			m.Items[i].Active = false
			return true
		}
	}
	return false
}

// Clone deep-copies MassModel for parallel Monte Carlo or mission workers.
func (m *MassModel) Clone() *MassModel {
	cp := *m
	cp.Items = append([]MassItem(nil), m.Items...)
	cp.Tanks = append([]FuelTank(nil), m.Tanks...)
	return &cp
}

// CGEnvelopePoint represents one point on the CG ("potato") envelope.
type CGEnvelopePoint struct {
	Label    string  `json:"label"`
	MassKg   float64 `json:"mass_kg"`
	CGXCAD   float64 `json:"cg_x_cad_m"`
	CGPctMAC float64 `json:"cg_pct_mac"`
}

// CGEnvelopeReport summarizes forward/aft CG excursion across fuel burn & loading cases.
type CGEnvelopeReport struct {
	Points         []CGEnvelopePoint `json:"points"`
	FwdLimitMAC    float64           `json:"fwd_limit_mac"`
	AftLimitMAC    float64           `json:"aft_limit_mac"`
	MinCGMAC       float64           `json:"min_cg_mac"`
	MaxCGMAC       float64           `json:"max_cg_mac"`
	WithinLimits   bool              `json:"within_limits"`
	ProvenanceHash string            `json:"provenance_hash,omitempty"`
}

// ComputeCGEnvelope sweeps fuel burn from 100% -> 0% to generate the CG travel curve.
func ComputeCGEnvelope(base *MassModel, fwdLimitMAC, aftLimitMAC float64, steps int) (CGEnvelopeReport, error) {
	if steps < 2 {
		steps = 10
	}
	sim := base.Clone()
	var totalFuel float64
	for _, tk := range sim.Tanks {
		totalFuel += tk.CurrentKg
	}
	pts := make([]CGEnvelopePoint, 0, steps+1)
	minMAC, maxMAC := math.Inf(1), math.Inf(-1)
	for i := 0; i <= steps; i++ {
		st, err := sim.Compute()
		if err != nil {
			return CGEnvelopeReport{}, err
		}
		pts = append(pts, CGEnvelopePoint{
			Label:    "fuel_burn_step",
			MassKg:   st.MassKg,
			CGXCAD:   st.CGCAD.X,
			CGPctMAC: st.CGPctMAC,
		})
		if st.CGPctMAC < minMAC {
			minMAC = st.CGPctMAC
		}
		if st.CGPctMAC > maxMAC {
			maxMAC = st.CGPctMAC
		}
		if i < steps {
			sim.BurnFuel(totalFuel / float64(steps))
		}
	}
	within := (fwdLimitMAC == 0 && aftLimitMAC == 0) || (minMAC >= fwdLimitMAC && maxMAC <= aftLimitMAC)
	return CGEnvelopeReport{
		Points:       pts,
		FwdLimitMAC:  fwdLimitMAC,
		AftLimitMAC:  aftLimitMAC,
		MinCGMAC:     minMAC,
		MaxCGMAC:     maxMAC,
		WithinLimits: within,
	}, nil
}
